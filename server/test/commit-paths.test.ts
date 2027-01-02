import { env } from "cloudflare:workers";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ChangeKind, Code, Disposition, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { setSessionHeaders } from "../src/mcp/session";
import { chunkCipher } from "../src/volume/cipher";
import * as contentModule from "../src/volume/content";
import { EXPIRED_CLOSE, type VolumeObject } from "../src/volume/object";
import { connect, restoreObjectVolumes, setObjectVolumes, type TestClient } from "./client";

/**
 * That a Commit is checked, answered and pushed alike whether or not it was
 * held for its chunks (ADR 0021). Each test makes one of each. Their note
 * for garbage collection has its test in gc.test.ts.
 */

const WRITER = "writer@example.com";
const READER = "reader@example.com";

/** Each test's own Volume. */
let volume = "";

beforeEach(() => {
  volume = `commit-${crypto.randomUUID()}`;
  listing({ users: [WRITER, READER] });
});

afterEach(() => {
  restoreObjectVolumes();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/** Gives the object a config whose Volume has `lists`, as a deploy would. */
function listing(lists: { users: readonly string[]; viewers?: readonly string[] }): void {
  setObjectVolumes([{ id: volume, label: "Commits", ...lists }]);
}

const object = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName(volume));

/** How a Session in these tests is opened. */
interface Opening {
  readonly renews?: boolean;
  /** When its token expires, in milliseconds since the epoch. */
  readonly expires?: number;
  /** The Volume size in bytes. */
  readonly size?: number;
}

async function mount(principal: string, { renews = false, expires, size }: Opening = {}): Promise<TestClient> {
  const client = await connect({}, (request) => {
    const headers = new Headers(request.headers);
    setSessionHeaders(
      headers,
      { name: principal, ...(expires === undefined ? {} : { expires }) },
      { label: "Commits", ...(size === undefined ? {} : { size }) },
    );
    return object().fetch(new Request(request, { headers }));
  });
  const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "m", renewsSignIn: renews } });
  expect(reply.result.case).toBe("hello");
  return client;
}

interface Chunk {
  readonly sha256: Uint8Array;
  readonly bytes: Uint8Array<ArrayBuffer>;
}

async function newChunk(): Promise<Chunk> {
  const bytes = crypto.getRandomValues(new Uint8Array(100));
  return { sha256: new Uint8Array(await crypto.subtle.digest("SHA-256", bytes)), bytes };
}

/** Stores `chunk` as the Worker does for an upload. */
async function store({ sha256, bytes }: Chunk): Promise<void> {
  const key = await object().chunkKey();
  const hash = sha256.toHex();
  const sealed = await (await chunkCipher(key)).seal(hash, bytes.buffer);
  await object().storeSealedChunk(volume, hash, sealed.buffer, key.id, { principal: WRITER, grant: null, device: null });
}

interface OpenFile {
  readonly id: bigint;
  readonly handle: bigint;
}

async function openFile(client: TestClient, name: string): Promise<OpenFile> {
  const { result } = await client.call({
    case: "open",
    value: {
      path: [name],
      disposition: Disposition.CREATE,
      access: { read: true, write: true },
      share: { read: true, write: true, delete: true },
    },
  });
  if (result.case !== "open") {
    throw new Error(`open: ${String(result.case)}`);
  }
  return { id: result.value.entry?.id ?? 0n, handle: result.value.handle };
}

function send(client: TestClient, file: OpenFile, { sha256, bytes }: Chunk, awaitChunks: boolean, baseGeneration = 0n): Promise<Reply> {
  const length = bytes.byteLength;
  return client.call({
    case: "commit",
    value: { ...file, baseGeneration, size: BigInt(length), extents: [{ sha256, length }], awaitChunks, uploading: awaitChunks ? [sha256] : [] },
  });
}

/**
 * Commits a new chunk to `file` once `meanwhile` has run: held since before
 * then and landed by the chunk's upload, or else sent after it, with the
 * chunk there already.
 */
async function commitAfter(client: TestClient, file: OpenFile, held: boolean, meanwhile: () => unknown, baseGeneration = 0n): Promise<{ reply: Promise<Reply> }> {
  const chunk = await newChunk();
  if (!held) {
    await store(chunk);
    await meanwhile();
    return { reply: send(client, file, chunk, false, baseGeneration) };
  }
  let answered = false;
  const reply = send(client, file, chunk, true, baseGeneration).finally(() => {
    answered = true;
  });
  // A call's reply comes after every reply the object sent before it.
  await client.call({ case: "lookup", value: { path: [] } });
  expect(answered).toBe(false);
  await meanwhile();
  await store(chunk);
  return { reply };
}

/** The Generation file `id` has, as a Session of its own sees it. */
async function generationOf(id: bigint): Promise<bigint> {
  const client = await mount(WRITER);
  const { result } = await client.call({ case: "getExtents", value: { id } });
  client.close();
  if (result.case !== "getExtents") {
    throw new Error(`getExtents: ${String(result.case)}`);
  }
  return result.value.generation;
}

const MINUTE_MS = 60_000;

describe.each([
  { name: "a Commit that isn't held", held: false },
  { name: "a held Commit", held: true },
])("$name", ({ held }) => {
  it("is answered, then tells every Session of the Used space, and then the others of the change", async () => {
    const client = await mount(WRITER);
    const other = await mount(READER);
    const file = await openFile(client, "file");
    const { reply } = await commitAfter(client, file, held, () => undefined);
    const toldBefore = reply.then(() => client.usage.length);
    expect((await reply).result).toMatchObject({ case: "commit", value: { id: file.id, size: 100n, generation: 1n } });
    expect(await toldBefore).toBe(0);
    await vi.waitFor(() => {
      expect(client.usage.map((u) => u.used)).toEqual([100n]);
      expect(other.usage.map((u) => u.used)).toEqual([100n]);
      expect(other.pushed.map((c) => c.kind)).toEqual([ChangeKind.CREATED, ChangeKind.CONTENT]);
    });
    expect(client.pushed).toEqual([]);
    client.close();
    other.close();
  });

  it("isn't applied once its sign-in has expired, and closes the Session, which doesn't renew", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const client = await mount(WRITER, { expires: Date.now() + MINUTE_MS });
    const file = await openFile(client, "file");
    await commitAfter(client, file, held, () => vi.setSystemTime(Date.now() + MINUTE_MS + 1));
    expect(await client.closed).toBe(EXPIRED_CLOSE);
    expect(await generationOf(file.id)).toBe(0n);
  });

  it("is refused once its sign-in has expired, if the Session renews, which stays open (ADR 0041)", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const client = await mount(WRITER, { expires: Date.now() + MINUTE_MS, renews: true });
    const file = await openFile(client, "file");
    const { reply } = await commitAfter(client, file, held, () => vi.setSystemTime(Date.now() + MINUTE_MS + 1));
    expect((await reply).result).toMatchObject({
      case: "error",
      value: { code: Code.SIGN_IN_EXPIRED, detail: "the sign-in's token has expired: renew it, then send the call again" },
    });
    expect((await client.call({ case: "release", value: { handle: file.handle } })).result.case).toBe("release");
    expect(await generationOf(file.id)).toBe(0n);
    client.close();
  });

  it("is refused once its Principal has been made a Viewer (ADR 0053)", async () => {
    const client = await mount(READER);
    const file = await openFile(client, "file");
    const { reply } = await commitAfter(client, file, held, () => {
      listing({ users: [WRITER], viewers: [READER] });
    });
    expect((await reply).result).toMatchObject({
      case: "error",
      value: { code: Code.ACCESS_DENIED, detail: "you're a Viewer of this Volume, so you can only read its current content" },
    });
    expect(await generationOf(file.id)).toBe(0n);
    client.close();
  });

  it("is refused while the object can't read its config, so can't tell the role", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const client = await mount(WRITER);
    const file = await openFile(client, "file");
    const { reply } = await commitAfter(client, file, held, () => {
      setObjectVolumes("not JSON");
    });
    expect((await reply).result).toMatchObject({
      case: "error",
      value: { code: Code.ACCESS_DENIED, detail: "the server can't read its config, so can't tell whether you may do this: try again later" },
    });
    listing({ users: [WRITER] });
    expect(await generationOf(file.id)).toBe(0n);
    client.close();
  });

  it("is refused if it would take the Volume past its size (ADR 0037)", async () => {
    const client = await mount(WRITER, { size: 99 });
    const file = await openFile(client, "file");
    const { reply } = await commitAfter(client, file, held, () => undefined);
    expect((await reply).result).toMatchObject({
      case: "error",
      value: { code: Code.NO_SPACE, detail: "the Volume is full: the change needs 100 bytes more, and 99 of its 99 are free" },
    });
    expect(await generationOf(file.id)).toBe(0n);
    client.close();
  });

  it("is refused if its base Generation isn't current by then", async () => {
    const client = await mount(WRITER);
    const file = await openFile(client, "file");
    const { reply } = await commitAfter(client, file, held, async () => {
      const first = await newChunk();
      await store(first);
      expect((await send(client, file, first, false)).result.case).toBe("commit");
    });
    expect((await reply).result).toMatchObject({ case: "error", value: { code: Code.STALE_GENERATION } });
    expect(await generationOf(file.id)).toBe(1n);
    client.close();
  });
});

describe("held Commits", () => {
  it("that one chunk lands are pushed in the order they arrived", async () => {
    const client = await mount(WRITER);
    const other = await mount(READER);
    const files = [await openFile(client, "first"), await openFile(client, "second"), await openFile(client, "third")];
    const chunk = await newChunk();
    // Not in the order of their files.
    const sent = [files[2], files[0], files[1]].flatMap((file) => (file === undefined ? [] : [file]));
    const replies = sent.map((file) => send(client, file, chunk, true));
    await client.call({ case: "lookup", value: { path: [] } });
    await store(chunk);
    expect((await Promise.all(replies)).map((r) => r.result.case)).toEqual(["commit", "commit", "commit"]);
    await vi.waitFor(() => {
      expect(other.pushed.filter((c) => c.kind === ChangeKind.CONTENT).map((c) => c.id)).toEqual(sent.map((f) => f.id));
    });
    client.close();
    other.close();
  });

  it("close their WebSocket, so the client commits again, if the object fails to land them, and the upload is still stored", async () => {
    const logged = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const client = await mount(WRITER);
    const file = await openFile(client, "file");
    await commitAfter(client, file, true, () => {
      vi.spyOn(contentModule, "commit").mockImplementation(() => {
        throw new Error("no room on the disk");
      });
    });
    expect(await client.closed).toBe(1011);
    expect(logged).toHaveBeenCalledWith({ message: "landing a held Commit", error: "no room on the disk" });
    expect(await generationOf(file.id)).toBe(0n);
  });
});
