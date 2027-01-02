import { create, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import { BinaryWriter, WireType } from "@bufbuild/protobuf/wire";
import { env } from "cloudflare:workers";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ClientMessageSchema, Code, Disposition, Want, type ExtentSchema, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { setSessionHeaders } from "../src/mcp/session";
import type { CallCase } from "../src/tracing";
import { chunkCipher } from "../src/volume/cipher";
import { MAX_EXTENTS } from "../src/volume/content";
import { HELLO_BYTES, MAX_RESUME_HANDLES, SMALL_CALL_BYTES } from "../src/volume/calls/bytes";
import { byteLimit } from "../src/volume/calls/table";
import { oversized } from "../src/volume/limits";
import { MAX_NAME_LENGTH, MAX_PATH_LENGTH } from "../src/volume/names";
import { TOO_BIG_CLOSE, type VolumeObject } from "../src/volume/object";
import { connect, hello, restoreObjectVolumes, setObjectVolumes, type Call, type TestClient } from "./client";

const EDITOR = "editor@example.com";
const VIEWER = "viewer@example.com";
const LISTS = { users: [EDITOR], viewers: [VIEWER] };
const MAX_UINT64 = 2n ** 64n - 1n;
const ALL = { read: true, write: true, delete: true };

/** The ID the tests' own messages have, which no {@link TestClient} gives a call. */
const ID = 1_000_000n;

let volume = "";

beforeEach(() => {
  volume = `size-${crypto.randomUUID()}`;
  setObjectVolumes([{ id: volume, label: "Size", ...LISTS }]);
});

afterEach(() => {
  restoreObjectVolumes();
  vi.useRealTimers();
});

const object = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName(volume));

/** Opens a WebSocket as `principal`, whose sign-in expires at `expires` if it's given. */
function dial(principal: string, expires?: number): Promise<TestClient> {
  return connect({}, (request) => {
    const headers = new Headers(request.headers);
    setSessionHeaders(headers, { name: principal, ...(expires === undefined ? {} : { expires }) }, { label: "Size", ...LISTS });
    return object().fetch(new Request(request, { headers }));
  });
}

/** Opens a Session as `principal`. */
async function mount(principal: string): Promise<TestClient> {
  const client = await dial(principal);
  expect((await client.call(hello())).result.case).toBe("hello");
  return client;
}

/** Opens a Session that renews its sign-in, which has expired. */
async function expiredSession(): Promise<TestClient> {
  vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
  const client = await dial(EDITOR, Date.now() + 60_000);
  expect((await client.call({ case: "hello", value: { protocolVersion: 1, machine: "m", renewsSignIn: true } })).result.case).toBe("hello");
  vi.setSystemTime(Date.now() + 120_000);
  return client;
}

/** What a reply refuses its call with, or "ok". */
function codeOf(reply: Reply): Code | "ok" {
  return reply.result.case === "error" ? reply.result.value.code : "ok";
}

/** A message that carries `call`. */
function encode(call: Call): Uint8Array {
  return toBinary(ClientMessageSchema, create(ClientMessageSchema, { id: ID, call }));
}

function concat(...parts: readonly Uint8Array[]): Uint8Array<ArrayBuffer> {
  const bytes = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let at = 0;
  for (const part of parts) {
    bytes.set(part, at);
    at += part.length;
  }
  return bytes;
}

/**
 * `message` with a field at its end that no decoder takes. Decoding it gets
 * the reply for an undecodable message, whose ID is 0, so any other answer
 * shows it wasn't decoded.
 */
const undecodable = (message: Uint8Array): Uint8Array<ArrayBuffer> => concat(message, new Uint8Array([0x0f]));

/** A field with `content`, or `count` of them in a row. */
function field(number: number, content: Uint8Array, count = 1): Uint8Array<ArrayBuffer> {
  const one = new BinaryWriter().tag(number, WireType.LengthDelimited).bytes(content).finish();
  const bytes = new Uint8Array(one.length * count);
  for (let i = 0; i < count; i++) {
    bytes.set(one, i * one.length);
  }
  return bytes;
}

const NOTHING = new Uint8Array(0);
const idField = new BinaryWriter().tag(1, WireType.Varint).uint64(ID).finish();

/** ClientMessage's field for each call used below, from flarefs.proto. */
const HELLO = 2;
const LOOKUP = 3;
const COMMIT = 14;
const MISSING_CHUNKS = 13;
const CREATE_FILE = 20;

/** A message with a call's `content` in ClientMessage's field `call`. */
const message = (call: number, ...content: readonly Uint8Array[]): Uint8Array<ArrayBuffer> => concat(idField, field(call, concat(...content)));

/** A Lookup of one name, of `bytes` bytes. */
const lookupOf = (bytes: number): Call => ({ case: "lookup", value: { path: ["n".repeat(bytes)] } });

const resume = (handles: bigint[]): Call => ({
  case: "hello",
  value: { protocolVersion: 1, machine: "語".repeat(255), deviceId: "", resume: { session: crypto.randomUUID(), secret: new Uint8Array(32), handles, incarnation: new Uint8Array(16) } },
});

describe("the largest message a client can send", () => {
  it("is a Hello that lists the most Handles, each of the largest value", async () => {
    const client = await dial(VIEWER);
    const reply = await client.call(resume(new Array<bigint>(MAX_RESUME_HANDLES).fill(MAX_UINT64)));
    expect(reply.result.case).toBe("hello");
    client.close();
  });

  it("is a Viewer's Lookup and Open of the longest path, of characters of 3 bytes", async () => {
    const editor = await mount(EDITOR);
    const names = new Array<string>(Math.ceil(MAX_PATH_LENGTH / (MAX_NAME_LENGTH + 1))).fill("語".repeat(MAX_NAME_LENGTH));
    names[0] = "語".repeat(MAX_NAME_LENGTH - (names.length * (MAX_NAME_LENGTH + 1) - MAX_PATH_LENGTH));
    expect(names.reduce((n, name) => n + name.length + 1, 0)).toBe(MAX_PATH_LENGTH);
    for (let depth = 1; depth <= names.length; depth++) {
      const reply = await editor.call({
        case: "open",
        value: { path: names.slice(0, depth), disposition: Disposition.CREATE, want: depth === names.length ? Want.FILE : Want.FOLDER },
      });
      expect(codeOf(reply)).toBe("ok");
    }
    const viewer = await mount(VIEWER);
    expect(codeOf(await viewer.call({ case: "lookup", value: { path: names } }))).toBe("ok");
    expect(codeOf(await viewer.call({ case: "open", value: { path: names, disposition: Disposition.OPEN, access: { read: true }, share: ALL } }))).toBe("ok");
    editor.close();
    viewer.close();
  });

  it("is an Editor's Commit of the most extents, whole or as a delta, with each uploading", { timeout: 120_000 }, async () => {
    const chunk = crypto.getRandomValues(new Uint8Array(100));
    const sha256 = new Uint8Array(await crypto.subtle.digest("SHA-256", chunk));
    const key = await object().chunkKey();
    const sealed = await (await chunkCipher(key)).seal(sha256.toHex(), chunk.buffer);
    await object().storeSealedChunk(volume, sha256.toHex(), sealed.buffer, key.id, { principal: EDITOR, grant: null, device: null });

    const client = await mount(EDITOR);
    const opened = await client.call({ case: "open", value: { path: ["big"], disposition: Disposition.CREATE, access: ALL, share: ALL } });
    if (opened.result.case !== "open") {
      throw new Error("the file wasn't created");
    }
    const file = { id: opened.result.value.entry?.id ?? 0n, handle: opened.result.value.handle };
    const extent = { sha256, length: chunk.length };
    const rest = { ...file, size: BigInt(MAX_EXTENTS * chunk.length), awaitChunks: true, uploading: new Array<Uint8Array>(MAX_EXTENTS).fill(sha256) };
    const whole = await client.call({ case: "commit", value: { ...rest, extents: new Array<MessageInitShape<typeof ExtentSchema>>(MAX_EXTENTS).fill(extent) } });
    expect(codeOf(whole)).toBe("ok");
    // In as few splices as it can be. In more, the client sends the whole list once they'd be as large.
    const splices = [{ at: 0, remove: MAX_EXTENTS, insert: new Array<MessageInitShape<typeof ExtentSchema>>(MAX_EXTENTS).fill(extent) }];
    const delta = await client.call({ case: "commit", value: { ...rest, baseGeneration: 1n, delta: { splices, extents: MAX_EXTENTS } } });
    expect(codeOf(delta)).toBe("ok");
    client.close();
  });
});

describe("a message over its limit is refused, without being decoded", () => {
  const tooLong = undecodable(encode(lookupOf(SMALL_CALL_BYTES)));

  it("as a Hello, for its size or its Handles", async () => {
    const client = await dial(EDITOR);
    expect(codeOf(await client.sendRaw(undecodable(encode(hello("m".repeat(HELLO_BYTES)))), ID))).toBe(Code.INVALID_ARGUMENT);
    const handles = encode(resume(new Array<bigint>(MAX_RESUME_HANDLES + 1).fill(MAX_UINT64)));
    expect(handles.length).toBeLessThan(HELLO_BYTES);
    const reply = await client.sendRaw(undecodable(handles), ID);
    expect(reply.result.value).toMatchObject({ code: Code.INVALID_ARGUMENT, detail: "a resume lists at most 100000 Handles" });
    // The WebSocket can still start a Session.
    expect((await client.call(hello())).result.case).toBe("hello");
    expect(codeOf(await client.sendRaw(undecodable(handles), ID))).toBe(Code.SESSION_EXISTS);
    client.close();
  });

  it("before the Session", async () => {
    const client = await dial(EDITOR);
    expect(codeOf(await client.sendRaw(tooLong, ID))).toBe(Code.NO_SESSION);
    client.close();
  });

  it("with an expired sign-in", async () => {
    const client = await expiredSession();
    expect(codeOf(await client.sendRaw(tooLong, ID))).toBe(Code.SIGN_IN_EXPIRED);
    const commit = message(COMMIT, field(10, new Uint8Array(32), 4000));
    expect(codeOf(await client.sendRaw(undecodable(commit), ID))).toBe(Code.SIGN_IN_EXPIRED);
    // Renewing the sign-in wouldn't help.
    expect(codeOf(await client.sendRaw(undecodable(encode({ case: "renew", value: { credential: "c".repeat(SMALL_CALL_BYTES) } })), ID))).toBe(Code.INVALID_ARGUMENT);
    // One within its limit is still answered.
    expect((await client.call({ case: "release", value: { handle: 1n } })).result.case).toBe("release");
    client.close();
  });

  it("from a Viewer", async () => {
    const client = await mount(VIEWER);
    expect(codeOf(await client.sendRaw(tooLong, ID))).toBe(Code.INVALID_NAME);
    const commit = message(COMMIT, field(10, new Uint8Array(32), 4000));
    expect(codeOf(await client.sendRaw(undecodable(commit), ID))).toBe(Code.ACCESS_DENIED);
    client.close();
  });

  it("from an Editor", async () => {
    const client = await mount(EDITOR);
    expect(codeOf(await client.sendRaw(tooLong, ID))).toBe(Code.INVALID_NAME);
    const large = message(COMMIT, field(10, new Uint8Array(byteLimit("commit", true))));
    expect(codeOf(await client.sendRaw(undecodable(large), ID))).toBe(Code.INVALID_ARGUMENT);
    const tiny = message(COMMIT, field(5, NOTHING, MAX_EXTENTS + 2));
    expect((await client.sendRaw(undecodable(tiny), ID)).result.value).toMatchObject({ code: Code.INVALID_ARGUMENT, detail: "a file has at most 400000 extents, and a delta no more splices and extents than that" });
    client.close();
  });

  it("with no call near its start", async () => {
    const client = await dial(VIEWER);
    expect(codeOf(await client.sendRaw(undecodable(concat(idField, field(100, new Uint8Array(SMALL_CALL_BYTES), 10))), ID))).toBe(Code.BAD_MESSAGE);
    client.close();
  });

  it("with the WebSocket closed if its ID can't be read", async () => {
    const client = await mount(EDITOR);
    void client.sendRaw(field(LOOKUP, field(1, new Uint8Array(SMALL_CALL_BYTES))));
    expect(await client.closed).toBe(TOO_BIG_CLOSE);
  });
});

describe("a message that starts as a Hello", () => {
  const start = concat(idField, field(HELLO, NOTHING));

  it("and decodes as another call gets no further than that call", async () => {
    const lookup = concat(start, field(LOOKUP, NOTHING));
    const fresh = await dial(EDITOR);
    expect(codeOf(await fresh.sendRaw(lookup, ID))).toBe(Code.NO_SESSION);
    fresh.close();
    const viewer = await mount(VIEWER);
    expect((await viewer.sendRaw(lookup, ID)).result.case).toBe("lookup");
    expect(codeOf(await viewer.sendRaw(concat(start, field(COMMIT, NOTHING)), ID))).toBe(Code.ACCESS_DENIED);
    viewer.close();
  });

  it("doesn't give a later call a Hello's limit, nor an earlier one a later call's", () => {
    const large = field(1, new Uint8Array(SMALL_CALL_BYTES));
    expect(large.length).toBeLessThan(HELLO_BYTES);
    expect(oversized(concat(start, field(LOOKUP, large)), true)).toMatchObject({ id: ID, call: "lookup" });
    expect(oversized(concat(idField, field(LOOKUP, NOTHING), field(COMMIT, field(10, new Uint8Array(32), 4000))), true)).toMatchObject({ id: ID, call: "lookup" });
  });
});

/** What a message with each call may be, and what one that's larger is refused with. */
interface Limit {
  /** ClientMessage's field for the call, from flarefs.proto. */
  readonly field: number;
  /** The most bytes from an Editor whose sign-in hasn't expired. */
  readonly editor: number;
  /** The most bytes from anyone else. */
  readonly others: number;
  /** What a larger one from an Editor is refused with. */
  readonly tooLong: Code;
  /** What a larger one from a Viewer is refused with. */
  readonly fromViewer: Code;
}

const SMALL = { editor: 131_072, others: 131_072 };

/** Every call, by its case, so that one added to the schema doesn't compile until its limit is here. */
const LIMITS: Readonly<Record<CallCase, Limit>> = {
  hello: { field: 2, editor: 1_004_096, others: 1_004_096, tooLong: Code.SESSION_EXISTS, fromViewer: Code.SESSION_EXISTS },
  renew: { field: 19, ...SMALL, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.INVALID_ARGUMENT },
  lookup: { field: 3, ...SMALL, tooLong: Code.INVALID_NAME, fromViewer: Code.INVALID_NAME },
  readDir: { field: 4, ...SMALL, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.INVALID_ARGUMENT },
  listHolders: { field: 18, ...SMALL, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.INVALID_ARGUMENT },
  // What these two need depends on what they ask for, so a Viewer's is refused for its size.
  open: { field: 5, ...SMALL, tooLong: Code.INVALID_NAME, fromViewer: Code.INVALID_NAME },
  getExtents: { field: 12, ...SMALL, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.INVALID_ARGUMENT },
  release: { field: 7, ...SMALL, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.INVALID_ARGUMENT },
  setInfo: { field: 6, ...SMALL, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.ACCESS_DENIED },
  setDelete: { field: 8, ...SMALL, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.ACCESS_DENIED },
  rename: { field: 9, ...SMALL, tooLong: Code.INVALID_NAME, fromViewer: Code.ACCESS_DENIED },
  posixRename: { field: 10, ...SMALL, tooLong: Code.INVALID_NAME, fromViewer: Code.ACCESS_DENIED },
  unlink: { field: 11, ...SMALL, tooLong: Code.INVALID_NAME, fromViewer: Code.ACCESS_DENIED },
  missingChunks: { field: 13, editor: 13_731_072, others: 131_072, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.ACCESS_DENIED },
  commit: { field: 14, editor: 30_131_072, others: 131_072, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.ACCESS_DENIED },
  createFile: { field: 20, editor: 16_531_072, others: 131_072, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.ACCESS_DENIED },
  restore: { field: 16, ...SMALL, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.ACCESS_DENIED },
  restoreFolder: { field: 21, ...SMALL, tooLong: Code.INVALID_NAME, fromViewer: Code.ACCESS_DENIED },
  listGenerations: { field: 15, ...SMALL, tooLong: Code.INVALID_ARGUMENT, fromViewer: Code.ACCESS_DENIED },
  listDeleted: { field: 17, ...SMALL, tooLong: Code.INVALID_NAME, fromViewer: Code.ACCESS_DENIED },
};

describe("each call's limit", () => {
  /** A message of `bytes` bytes, with a call in `call` that holds only a field the schema doesn't have. */
  const ofSize = (call: number, bytes: number): Uint8Array<ArrayBuffer> => {
    const padded = (padding: number): Uint8Array<ArrayBuffer> => message(call, field(100, new Uint8Array(padding)));
    const sized = padded(2 * bytes - padded(bytes).length);
    expect(sized.length).toBe(bytes);
    return sized;
  };
  const limits = Object.entries(LIMITS).map(([name, limit]) => ({ name, ...limit }));

  it.each(limits)("allows a $name of its limit, and no more", ({ name, field: call, editor, others }) => {
    for (const [editing, most] of [[true, editor], [false, others]] as const) {
      expect(oversized(ofSize(call, most), editing)).toBeNull();
      expect(oversized(ofSize(call, most + 1), editing)).toMatchObject({ id: ID, call: name });
    }
  });

  it("refuses a larger one with the code for who sent it", async () => {
    const editor = await mount(EDITOR);
    const viewer = await mount(VIEWER);
    for (const limit of limits) {
      expect(codeOf(await editor.sendRaw(undecodable(ofSize(limit.field, limit.editor)), ID)), limit.name).toBe(limit.tooLong);
      expect(codeOf(await viewer.sendRaw(undecodable(ofSize(limit.field, limit.others)), ID)), limit.name).toBe(limit.fromViewer);
    }
    editor.close();
    viewer.close();
  });
});

describe("oversized", () => {
  /** Each list a long call holds, as `count` of the smallest items it can. */
  const lists: readonly { readonly name: string; readonly max: number; readonly of: (count: number) => Uint8Array }[] = [
    { name: "a Hello's packed Handles", max: MAX_RESUME_HANDLES, of: (n) => message(HELLO, field(5, field(3, new Uint8Array(n)))) },
    { name: "a Hello's Handles, unpacked", max: MAX_RESUME_HANDLES, of: (n) => message(HELLO, field(5, new Uint8Array(2 * n).map((_, i) => (i % 2 === 0 ? 0x18 : 0)))) },
    { name: "a Hello's Handles, in many lists", max: MAX_RESUME_HANDLES, of: (n) => message(HELLO, field(5, field(3, new Uint8Array(n - 1))), field(5, field(3, new Uint8Array(1)))) },
    { name: "a Commit's extents", max: MAX_EXTENTS + 1, of: (n) => message(COMMIT, field(5, NOTHING, n)) },
    { name: "a Commit's extents, in many Commits", max: MAX_EXTENTS + 1, of: (n) => concat(message(COMMIT, field(5, NOTHING, n - 1)), field(COMMIT, field(5, NOTHING))) },
    { name: "a Commit's chunks uploading", max: MAX_EXTENTS, of: (n) => message(COMMIT, field(10, NOTHING, n)) },
    { name: "a delta's splices", max: MAX_EXTENTS + 1, of: (n) => message(COMMIT, field(11, field(1, NOTHING, n))) },
    { name: "a delta's splices and what they insert", max: MAX_EXTENTS + 1, of: (n) => message(COMMIT, field(11, field(1, NOTHING, n % 2)), field(11, field(1, field(3, NOTHING), Math.floor(n / 2)))) },
    { name: "a Commit's extents and its delta's", max: MAX_EXTENTS + 1, of: (n) => message(COMMIT, field(5, NOTHING, n - 2), field(11, field(1, field(3, NOTHING)))) },
    { name: "the hashes of a Commit and a later call", max: MAX_EXTENTS, of: (n) => concat(message(COMMIT, field(10, NOTHING, n - 1)), field(MISSING_CHUNKS, field(1, NOTHING))) },
    { name: "a new file's extents", max: MAX_EXTENTS + 1, of: (n) => message(CREATE_FILE, field(3, NOTHING, n)) },
    { name: "a new file's path", max: 16_384, of: (n) => message(CREATE_FILE, field(1, NOTHING, n)) },
    { name: "the hashes asked about", max: MAX_EXTENTS, of: (n) => message(MISSING_CHUNKS, field(1, NOTHING, n)) },
  ];

  it.each(lists)("counts $name", ({ max, of }) => {
    expect(oversized(of(max), true)).toBeNull();
    expect(oversized(of(max + 1), true)).toMatchObject({ id: ID });
  });

  it("allows a message of exactly its limit, and no more", () => {
    const renew = (bytes: number): Uint8Array => encode({ case: "renew", value: { credential: "c".repeat(bytes) } });
    const other = renew(SMALL_CALL_BYTES - 100).length - (SMALL_CALL_BYTES - 100);
    for (const editing of [true, false]) {
      expect(oversized(renew(SMALL_CALL_BYTES - other), editing)).toBeNull();
      expect(oversized(renew(SMALL_CALL_BYTES - other + 1), editing)).toMatchObject({ id: ID, call: "renew", code: Code.INVALID_ARGUMENT });
    }
  });

  it("finds an ID just after the call, and not one far from it", () => {
    const call = field(LOOKUP, field(1, new Uint8Array(SMALL_CALL_BYTES)));
    expect(oversized(concat(call, idField), true)).toMatchObject({ id: ID });
    expect(oversized(concat(call, field(100, NOTHING, 100), idField), true)).toMatchObject({ id: null });
  });

  it("looks for the call only near the start of a large message", () => {
    const unknown = field(100, NOTHING, 100);
    const large = field(100, new Uint8Array(SMALL_CALL_BYTES));
    const lookup = field(LOOKUP, NOTHING);
    expect(oversized(concat(idField, unknown, lookup), false)).toBeNull();
    expect(oversized(concat(idField, unknown, large, lookup), true)).toMatchObject({ id: ID, call: null, code: Code.BAD_MESSAGE });
    expect(oversized(concat(unknown, large, idField, lookup), true)).toMatchObject({ id: null, call: null });
  });

  it.each([
    // Read as a list, its first extent's hash takes in the start of the next field.
    { name: "a field that runs past the end of its message", bytes: message(COMMIT, new Uint8Array([0x2a, 2, 0x0a, 5]), new Uint8Array(40)) },
    { name: "a field of another wire type than the schema's", bytes: message(COMMIT, new Uint8Array([0x0a, 0])) },
    { name: "a list of Handles that ends partway through one", bytes: message(HELLO, field(5, field(3, new Uint8Array([0x80])))) },
    { name: "a call that ends partway", bytes: message(LOOKUP, field(1, new Uint8Array(100))).subarray(0, 50) },
  ])("throws for $name, which the decoder would read otherwise than it does", ({ bytes }) => {
    expect(() => oversized(bytes, true)).toThrow();
  });
});
