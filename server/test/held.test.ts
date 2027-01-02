import { AsyncLocalStorage } from "node:async_hooks";
import { env } from "cloudflare:workers";
import { createExecutionContext, runInDurableObject, waitOnExecutionContext } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { create as createMessage, fromBinary, toBinary } from "@bufbuild/protobuf";
import { WireType } from "@bufbuild/protobuf/wire";
import {
  ChangeKind,
  ClientMessageSchema,
  Code,
  Disposition,
  ExtentSchema,
  type Reply,
} from "../src/gen/flarefs/v1/flarefs_pb";
import { ChunkState, markLost } from "../src/volume/chunks";
import * as tracingModule from "../src/tracing";
import { COMMIT_HOLD_MS, MAX_HELD_EXTENTS, VolumeObject, decodeClientMessage } from "../src/volume/object";
import worker from "../src/worker";
import { connect, hello, type TestClient } from "./client";
import { devAuth } from "./key";
import { lockBucket } from "./lock";
import { cipherOf, sealOf, sealedKeyOf } from "./sealed";

const dev = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

/** Sets the dev Volume's hold time and extent cap, which the tests shorten. */
function tune(holdMs: number, maxHeldExtents = MAX_HELD_EXTENTS): Promise<void> {
  return runInDurableObject(dev(), (instance) => {
    instance.held.holdMs = holdMs;
    instance.held.maxExtents = maxHeldExtents;
  });
}

afterEach(() => tune(COMMIT_HOLD_MS));

/** A chunk of random bytes, so each test's chunks are its own. */
interface Chunk {
  readonly bytes: Uint8Array<ArrayBuffer>;
  readonly sha256: Uint8Array;
  readonly hex: string;
}

async function newChunk(length = 100): Promise<Chunk> {
  const bytes = new Uint8Array(length);
  crypto.getRandomValues(bytes);
  const sha256 = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  return { bytes, sha256, hex: Array.from(sha256, (b) => b.toString(16).padStart(2, "0")).join("") };
}

/** Uploads a chunk through the Worker, as a client does. */
async function upload(chunk: Chunk): Promise<void> {
  const ctx = createExecutionContext();
  const response = await worker.fetch(
    new Request<unknown, IncomingRequestCfProperties>(`https://flarefs.test/v1/volumes/dev/chunks/${chunk.hex}`, {
      method: "PUT",
      body: chunk.bytes,
      headers: { ...(await devAuth()), "Content-Length": String(chunk.bytes.byteLength) },
    }),
    env,
    ctx,
  );
  await waitOnExecutionContext(ctx);
  expect(response.ok).toBe(true);
}

async function session(machine: string): Promise<TestClient> {
  const client = await connect();
  await client.call(hello(machine));
  return client;
}

/** The reply's result, which must be a `kind`. */
function resultOf<C extends NonNullable<Reply["result"]["case"]>>(reply: Reply, kind: C): Extract<Reply["result"], { case: C }> {
  const { result } = reply;
  if (result.case !== kind) {
    throw new Error(`expected ${kind}, got ${JSON.stringify(result)}`);
  }
  // Narrowed by the check above; TypeScript can't carry it through the generic.
  return result as Extract<Reply["result"], { case: C }>;
}

/** Creates a file in Session `client`, open for writing. */
async function create(client: TestClient): Promise<{ id: bigint; handle: bigint; name: string }> {
  const name = `t-${crypto.randomUUID()}`;
  const opened = resultOf(
    await client.call({
      case: "open",
      value: {
        path: [name],
        disposition: Disposition.CREATE,
        access: { read: true, write: true },
        share: { read: true, write: true, delete: true },
      },
    }),
    "open",
  ).value;
  return { id: opened.entry?.id ?? 0n, handle: opened.handle, name };
}

/**
 * Sends a Commit of `chunks`, marked await_chunks unless `awaitChunks` is
 * false, listing `uploading` as the chunks uploaded alongside it.
 */
function commitOf(
  client: TestClient,
  file: { id: bigint; handle: bigint },
  chunks: readonly Chunk[],
  {
    awaitChunks = true,
    baseGeneration = 0n,
    size = BigInt(chunks.reduce((n, c) => n + c.bytes.byteLength, 0)),
    uploading = [] as readonly Chunk[],
  } = {},
): Promise<Reply> {
  return client.call({
    case: "commit",
    value: {
      id: file.id,
      handle: file.handle,
      baseGeneration,
      size,
      extents: chunks.map((c) => ({ sha256: c.sha256, length: c.bytes.byteLength })),
      awaitChunks,
      uploading: uploading.map((c) => c.sha256),
    },
  });
}

/** Sets a recorded chunk's state in the dev Volume, as garbage collection will (ADR 0022). */
function setState(chunk: Chunk, state: ChunkState): Promise<void> {
  return runInDurableObject(dev(), (_, ctx) => {
    ctx.storage.sql.exec(
      "UPDATE chunks SET state = ?, unreferenced_since = 1 WHERE hash = ?",
      state,
      chunk.sha256.slice().buffer,
    );
  });
}

/**
 * Readies `chunk` in the dev Volume as `state`: never uploaded if it's
 * "missing", otherwise uploaded and set to that state.
 */
async function ready(chunk: Chunk, state: "missing" | ChunkState): Promise<void> {
  if (state !== "missing") {
    await upload(chunk);
    await setState(chunk, state);
  }
}

/** Whether `promise` has settled, after the replies already sent have arrived. */
async function settled(promise: Promise<unknown>, client: TestClient): Promise<boolean> {
  let done = false;
  void promise.then(() => (done = true));
  // A call's reply comes after every reply the object sent before it.
  await client.call({ case: "readDir", value: { folder: 1n } });
  return done;
}

describe("a Commit held for its chunks (ADR 0021)", () => {
  it("is offered in Hello's reply", async () => {
    const client = await connect();
    expect(resultOf(await client.call(hello()), "hello").value.holdsCommits).toBe(true);
    client.close();
  });

  it("waits for its chunks while the Session's other calls are answered, then lands and pushes its change", async () => {
    const a = await session("A");
    const b = await session("B");
    const file = await create(a);
    const first = await newChunk();
    const second = await newChunk();

    const committed = commitOf(a, file, [first, second]);
    expect(await settled(committed, a)).toBe(false);
    await upload(first);
    expect(await settled(committed, a)).toBe(false);
    await upload(second);

    expect(resultOf(await committed, "commit").value).toMatchObject({ id: file.id, size: 200n, generation: 1n });
    const content = resultOf(await b.call({ case: "getExtents", value: { id: file.id } }), "getExtents").value;
    expect(content.extents.map((e) => e.length)).toEqual([100, 100]);
    await vi.waitFor(() => {
      expect(b.pushed.filter((c) => c.id === file.id).map((c) => c.kind)).toEqual([ChangeKind.CREATED, ChangeKind.CONTENT]);
    });
    a.close();
    b.close();
  });

  it("lands, when one upload readies several, in the order they arrived, and only those waiting for it", async () => {
    const a = await session("A");
    const shared = await newChunk();
    const other = await newChunk();
    const fileFirst = await create(a);
    const fileElsewhere = await create(a);
    const fileSecond = await create(a);
    const landed: string[] = [];
    const first = commitOf(a, fileFirst, [shared]).then((r) => landed.push(`first ${String(r.result.case)}`));
    const elsewhere = commitOf(a, fileElsewhere, [other]).then((r) => landed.push(`elsewhere ${String(r.result.case)}`));
    const second = commitOf(a, fileSecond, [shared]).then((r) => landed.push(`second ${String(r.result.case)}`));
    expect(await settled(first, a)).toBe(false);

    await upload(shared);
    await Promise.all([first, second]);
    expect(landed).toEqual(["first commit", "second commit"]);
    await upload(other);
    await elsewhere;
    expect(landed).toEqual(["first commit", "second commit", "elsewhere commit"]);
    a.close();
  });

  it("doesn't land once its Session's token has expired, and closes the Session", async () => {
    const a = await session("A");
    const file = await create(a);
    const chunk = await newChunk();
    const committed = commitOf(a, file, [chunk]);
    expect(await settled(committed, a)).toBe(false);
    // As if a token that has since expired had opened the Session.
    await runInDurableObject(dev(), (_, state) => {
      for (const ws of state.getWebSockets()) {
        const attachment: unknown = ws.deserializeAttachment();
        if (typeof attachment === "object" && attachment !== null && Reflect.get(attachment, "session") !== null) {
          ws.serializeAttachment({ ...attachment, expires: Date.now() - 1 });
        }
      }
    });
    await upload(chunk);
    expect(await a.closed).toBe(4401);
    const b = await session("B");
    const stat = await b.call({ case: "getExtents", value: { id: file.id } });
    expect(resultOf(stat, "getExtents").value.extents).toEqual([]);
    b.close();
  });

  it("is refused with SIGN_IN_EXPIRED, unapplied, once its Session's token has expired, if the Session renews (ADR 0041)", async () => {
    const a = await connect();
    await a.call({ case: "hello", value: { protocolVersion: 1, machine: "A", renewsSignIn: true } });
    const file = await create(a);
    const chunk = await newChunk();
    const committed = commitOf(a, file, [chunk]);
    expect(await settled(committed, a)).toBe(false);
    await runInDurableObject(dev(), (_, state) => {
      for (const ws of state.getWebSockets()) {
        const attachment: unknown = ws.deserializeAttachment();
        if (typeof attachment === "object" && attachment !== null && Reflect.get(attachment, "renews") === true) {
          ws.serializeAttachment({ ...attachment, expires: Date.now() - 1 });
        }
      }
    });
    await upload(chunk);
    expect((await committed).result).toMatchObject({ case: "error", value: { code: Code.SIGN_IN_EXPIRED } });
    const b = await session("B");
    const stat = await b.call({ case: "getExtents", value: { id: file.id } });
    expect(resultOf(stat, "getExtents").value.extents).toEqual([]);
    a.close();
    b.close();
  });

  it("lands at once when its chunks are already there", async () => {
    const a = await session("A");
    const file = await create(a);
    const chunk = await newChunk();
    await upload(chunk);
    expect(resultOf(await commitOf(a, file, [chunk]), "commit").value.generation).toBe(1n);
    a.close();
  });

  it("is refused at once without await_chunks, as before", async () => {
    const a = await session("A");
    const file = await create(a);
    const reply = await commitOf(a, file, [await newChunk()], { awaitChunks: false });
    expect(resultOf(reply, "error").value.code).toBe(Code.MISSING_CHUNK);
    a.close();
  });

  it("is refused at once if it's malformed", async () => {
    const a = await session("A");
    const file = await create(a);
    const reply = await commitOf(a, file, [await newChunk()], { size: 1n });
    expect(resultOf(reply, "error").value.code).toBe(Code.INVALID_ARGUMENT);
    a.close();
  });

  it("waits only for the chunks its base Generation lacks, listed or not", async () => {
    const a = await session("A");
    const file = await create(a);
    const kept = await newChunk();
    await upload(kept);
    expect(resultOf(await commitOf(a, file, [kept]), "commit").value.generation).toBe(1n);

    for (const [baseGeneration, listed] of [[1n, true], [2n, false]] as const) {
      const added = await newChunk();
      const committed = commitOf(a, file, [kept, added], { baseGeneration, uploading: listed ? [added] : [] });
      expect(await settled(committed, a)).toBe(false);
      await upload(added);
      expect(resultOf(await committed, "commit").value.generation).toBe(baseGeneration + 1n);
    }
    a.close();
  });

  it("waits for a lost chunk its base Generation holds if it's uploading it again, and is refused at once if not", async () => {
    const a = await session("A");
    const file = await create(a);
    const kept = await newChunk();
    await upload(kept);
    expect(resultOf(await commitOf(a, file, [kept]), "commit").value.generation).toBe(1n);
    await runInDurableObject(dev(), (_, ctx) => {
      const later = BigInt(Date.now() + 60_000) * 1_000_000n;
      expect(markLost(ctx.storage.sql, kept.hex, later, later)).toBe(true);
    });
    const added = await newChunk();

    const refused = await commitOf(a, file, [kept, added], { baseGeneration: 1n, uploading: [added] });
    const error = resultOf(refused, "error").value;
    expect(error.code).toBe(Code.MISSING_CHUNK);
    expect(error.detail).toBe("the Volume lacks 2 of the chunks");

    const committed = commitOf(a, file, [kept, added], { baseGeneration: 1n, uploading: [kept, added] });
    await upload(added);
    expect(await settled(committed, a)).toBe(false);
    await upload(kept);
    expect(resultOf(await committed, "commit").value.generation).toBe(2n);
    a.close();
  });

  it("is checked when it lands, not before it waits", async () => {
    const a = await session("A");
    const file = await create(a);
    const late = await newChunk();
    const held = commitOf(a, file, [late]);
    // Another Commit lands while the first is held, so its base goes stale.
    const present = await newChunk();
    await upload(present);
    expect(resultOf(await commitOf(a, file, [present]), "commit").value.generation).toBe(1n);
    await upload(late);
    expect(resultOf(await held, "error").value.code).toBe(Code.STALE_GENERATION);
    a.close();
  });

  it("is refused with MISSING_CHUNK if a chunk doesn't arrive in time", async () => {
    await tune(50);
    const a = await session("A");
    const file = await create(a);
    const reply = await commitOf(a, file, [await newChunk()]);
    const error = resultOf(reply, "error").value;
    expect(error.code).toBe(Code.MISSING_CHUNK);
    expect(error.detail).toBe("the Volume lacks 1 of the chunks after holding the Commit 0.05 s for them");
    a.close();
  });

  it("has its refusal recorded on its own message's span, though the upload's call refuses it", async () => {
    // Tests run with tracing off, so each call into the object gets a
    // context of its own to stand for its span, which follows the same rules.
    const calls = new AsyncLocalStorage<Record<string, unknown>>();
    const spans: Record<string, unknown>[] = [];
    const inSpan = <T>(work: () => T): T => {
      const span = {};
      spans.push(span);
      return calls.run(span, work);
    };
    // eslint-disable-next-line @typescript-eslint/unbound-method -- called with the object as `this`, below
    const { webSocketMessage, storeSealedChunk } = VolumeObject.prototype;
    vi.spyOn(VolumeObject.prototype, "webSocketMessage").mockImplementation(function (this: VolumeObject, ...args) {
      return inSpan(() => webSocketMessage.apply(this, args));
    });
    vi.spyOn(VolumeObject.prototype, "storeSealedChunk").mockImplementation(function (this: VolumeObject, ...args) {
      return inSpan(() => storeSealedChunk.apply(this, args));
    });
    vi.spyOn(tracingModule, "annotate").mockImplementation((facts) => {
      Object.assign(calls.getStore() ?? {}, facts);
    });
    try {
      const a = await session("A");
      const file = await create(a);
      const late = await newChunk();
      const held = commitOf(a, file, [late], { baseGeneration: 5n });
      // Held, or the upload would refuse nothing: the Commit's own call would.
      expect(await settled(held, a)).toBe(false);
      await upload(late);
      expect(resultOf(await held, "error").value.code).toBe(Code.STALE_GENERATION);
      await vi.waitFor(() => {
        expect(spans).toContainEqual({ call: "commit", chunks: 1, refusal: Code.STALE_GENERATION });
      });
      expect(spans).toContainEqual({ result: "created" });
      a.close();
    } finally {
      vi.restoreAllMocks();
    }
  });

  it("is dropped when its Session's WebSocket closes, freeing its room under the cap", async () => {
    // Room for one held extent, which A's Commit takes until it's dropped.
    await tune(COMMIT_HOLD_MS, 1);
    const a = await session("A");
    const b = await session("B");
    const chunk = await newChunk();
    const fileA = await create(a);
    const fileB = await create(b);
    const droppedA = commitOf(a, fileA, [chunk]);
    expect(await settled(droppedA, a)).toBe(false);
    a.close();
    // The close has reached the object once A's Handle is gone, so B can
    // open the file sharing nothing.
    await vi.waitFor(async () => {
      const reopened = await b.call({
        case: "open",
        value: { path: [fileA.name], disposition: Disposition.OPEN, access: { read: true, write: true }, share: {} },
      });
      expect(reopened.result.case).toBe("open");
    });
    const heldB = commitOf(b, fileB, [chunk]);
    expect(await settled(heldB, b)).toBe(false);
    await upload(chunk);
    expect(resultOf(await heldB, "commit").value.generation).toBe(1n);
    const content = resultOf(await b.call({ case: "getExtents", value: { id: fileA.id } }), "getExtents").value;
    expect(content.generation).toBe(0n);
    b.close();
  });

  it("isn't held past the extent cap, so it's answered at once", async () => {
    await tune(COMMIT_HOLD_MS, 2);
    const a = await session("A");
    const file = await create(a);
    const other = await create(a);
    const held = commitOf(a, file, [await newChunk(), await newChunk()]);
    expect(await settled(held, a)).toBe(false);
    const over = await commitOf(a, other, [await newChunk()]);
    expect(resultOf(over, "error").value.code).toBe(Code.MISSING_CHUNK);
    a.close();
  });
});

describe("a Commit and chunks being garbage collected (ADR 0022)", () => {
  it.each([
    { name: "missing", state: "missing" as const },
    { name: "condemned", state: ChunkState.CONDEMNED },
    { name: "deleting", state: ChunkState.DELETING },
  ])("is refused at once, listing uploads, for a chunk outside the list that's $name", async ({ state }) => {
    const a = await session("A");
    const file = await create(a);
    const skipped = await newChunk();
    await ready(skipped, state);
    const alongside = await newChunk();

    // Without the refusal, the Commit would be held for COMMIT_HOLD_MS.
    const reply = await commitOf(a, file, [alongside, skipped], { uploading: [alongside] });
    const error = resultOf(reply, "error").value;
    expect(error.code).toBe(Code.MISSING_CHUNK);
    expect(error.detail).toBe("the Volume lacks 2 of the chunks");
    a.close();
  });

  it("is held for a condemned chunk in the list, and lands once the upload revives it", async () => {
    const a = await session("A");
    const file = await create(a);
    const chunk = await newChunk();
    await ready(chunk, ChunkState.CONDEMNED);

    const committed = commitOf(a, file, [chunk], { uploading: [chunk] });
    expect(await settled(committed, a)).toBe(false);
    await upload(chunk);
    expect(resultOf(await committed, "commit").value.generation).toBe(1n);
    a.close();
  });

  it.each([
    { name: "the Volume has condemned", hasRow: true },
    { name: "R2 has without the Volume having a row", hasRow: false },
  ])("lands once a chunk $name is uploaded while the bucket lock holds its object (ADR 0030)", async ({ hasRow }) => {
    const a = await session("A");
    const file = await create(a);
    const chunk = await newChunk();
    if (hasRow) {
      await ready(chunk, ChunkState.CONDEMNED);
    } else {
      await env.CHUNKS.put(await sealedKeyOf(chunk.hex), await sealOf(await cipherOf(), { hash: chunk.hex, bytes: chunk.bytes }));
    }

    const locked = lockBucket();
    try {
      const committed = commitOf(a, file, [chunk], { uploading: [chunk] });
      expect(await settled(committed, a)).toBe(false);
      await upload(chunk);
      expect(resultOf(await committed, "commit").value.generation).toBe(1n);
    } finally {
      locked.mockRestore();
    }
    a.close();
  });

  it("is held without the list for a condemned chunk, as for one the Volume lacks", async () => {
    const a = await session("A");
    const file = await create(a);
    const condemned = await newChunk();
    await ready(condemned, ChunkState.CONDEMNED);
    const absent = await newChunk();

    const committed = commitOf(a, file, [condemned, absent]);
    expect(await settled(committed, a)).toBe(false);
    await upload(absent);
    expect(await settled(committed, a)).toBe(false);
    await upload(condemned);
    expect(resultOf(await committed, "commit").value.generation).toBe(1n);
    a.close();
  });

  it("is held without the list for a chunk deleting, and refused when the hold ends", async () => {
    await tune(50);
    const a = await session("A");
    const file = await create(a);
    const chunk = await newChunk();
    await ready(chunk, ChunkState.DELETING);

    const reply = await commitOf(a, file, [chunk]);
    expect(resultOf(reply, "error").value.code).toBe(Code.MISSING_CHUNK);
    a.close();
  });

  it("is refused at once without await_chunks for a condemned chunk", async () => {
    const a = await session("A");
    const file = await create(a);
    const chunk = await newChunk();
    await ready(chunk, ChunkState.CONDEMNED);
    const reply = await commitOf(a, file, [chunk], { awaitChunks: false, uploading: [chunk] });
    expect(resultOf(reply, "error").value.code).toBe(Code.MISSING_CHUNK);
    a.close();
  });

  it("is refused if it lists a malformed hash as uploading", async () => {
    const a = await session("A");
    const file = await create(a);
    const chunk = await newChunk();
    const reply = await a.call({
      case: "commit",
      value: {
        id: file.id,
        handle: file.handle,
        size: 100n,
        extents: [{ sha256: chunk.sha256, length: 100 }],
        awaitChunks: true,
        uploading: [new Uint8Array(31)],
      },
    });
    expect(resultOf(reply, "error").value.code).toBe(Code.INVALID_ARGUMENT);
    a.close();
  });
});

describe("decodeClientMessage", () => {
  it("drops fields this server doesn't know, which a held Commit would keep", () => {
    const extent = createMessage(ExtentSchema, { sha256: new Uint8Array(32), length: 1 });
    extent.$unknown = [{ no: 99, wireType: WireType.LengthDelimited, data: new Uint8Array([3, 1, 2, 3]) }];
    const bytes = toBinary(
      ClientMessageSchema,
      createMessage(ClientMessageSchema, { id: 1n, call: { case: "commit", value: { size: 1n, extents: [extent] } } }),
    );
    const kept = fromBinary(ClientMessageSchema, bytes);
    const decoded = decodeClientMessage(bytes);
    if (kept.call.case !== "commit" || decoded.call.case !== "commit") {
      throw new Error("not a Commit");
    }
    // Without the option, the extent keeps the field.
    expect(kept.call.value.extents[0]?.$unknown).toHaveLength(1);
    expect(decoded.call.value.extents[0]?.$unknown).toBeUndefined();
    expect(decoded.call.value.extents[0]?.length).toBe(1);
  });
});

describe("a held delta Commit", () => {
  it("is advertised at Hello, waits for the chunk it inserts, and counts what it carries", async () => {
    const client = await connect();
    expect(resultOf(await client.call(hello("DELTA")), "hello").value.acceptsDeltas).toBe(true);
    const file = await create(client);
    const base = await Promise.all([newChunk(), newChunk(), newChunk()]);
    await Promise.all(base.map(upload));
    resultOf(await commitOf(client, file, base), "commit");

    // Room for one extent more than the delta counts: its splice, and the extent it inserts.
    await tune(COMMIT_HOLD_MS, 3);
    const added = await newChunk();
    const landing = client.call({
      case: "commit",
      value: {
        id: file.id,
        handle: file.handle,
        baseGeneration: 1n,
        size: 400n,
        delta: { splices: [{ at: 1, remove: 0, insert: [{ sha256: added.sha256, length: 100 }] }], extents: 4 },
        awaitChunks: true,
        uploading: [added.sha256],
      },
    });
    // Answered while the Commit, sent first, is held.
    const during = resultOf(await client.call({ case: "getExtents", value: { id: file.id } }), "getExtents").value;
    expect(during.generation).toBe(1n);
    const another = await create(client);
    const two = [await newChunk(), await newChunk()];
    expect(resultOf(await commitOf(client, another, two), "error").value.code).toBe(Code.MISSING_CHUNK);
    const one = commitOf(client, another, two.slice(0, 1));
    expect(await settled(one, client)).toBe(false);
    await upload(added);
    expect(resultOf(await landing, "commit").value).toMatchObject({ generation: 2n, size: 400n });
    const after = resultOf(await client.call({ case: "getExtents", value: { id: file.id } }), "getExtents").value;
    const [first, ...rest] = base;
    expect(after.extents.map((e) => e.sha256)).toEqual([first, added, ...rest].map((c) => c.sha256));
    // The delta's room is free again.
    expect(await settled(commitOf(client, await create(client), two), client)).toBe(false);
    client.close();
  });

  it("counts the lost chunks it waits for, though it carries none of them", async () => {
    const client = await session("DELTA-LOST");
    const file = await create(client);
    const base = await Promise.all([newChunk(), newChunk(), newChunk()]);
    await Promise.all(base.map(upload));
    resultOf(await commitOf(client, file, base), "commit");
    const lost = base.slice(0, 2);
    await runInDurableObject(dev(), (_, { storage }) => {
      const later = BigInt(Date.now() + 1000) * 1_000_000n;
      for (const { hex } of lost) {
        expect(markLost(storage.sql, hex, later, later)).toBe(true);
      }
    });
    /** A delta that changes nothing, so it keeps the lost chunks. */
    const same = (): Promise<Reply> =>
      client.call({
        case: "commit",
        value: {
          id: file.id,
          handle: file.handle,
          baseGeneration: 1n,
          size: 300n,
          delta: { splices: [], extents: 3 },
          awaitChunks: true,
          uploading: lost.map((c) => c.sha256),
        },
      });
    await tune(COMMIT_HOLD_MS, 3);
    const landing = same();
    expect(await settled(landing, client)).toBe(false);
    // There's no room to hold another, so it's refused at once.
    expect(resultOf(await same(), "error").value.code).toBe(Code.MISSING_CHUNK);
    await Promise.all(lost.map(upload));
    expect(resultOf(await landing, "commit").value.generation).toBe(2n);
    // All the room is free again.
    const three = [await newChunk(), await newChunk(), await newChunk()];
    expect(await settled(commitOf(client, await create(client), three), client)).toBe(false);
    client.close();
  });
});
