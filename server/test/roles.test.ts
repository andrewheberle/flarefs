import { env } from "cloudflare:workers";
import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Role as RoleName } from "../src/config";
import { Code, Disposition, Role, Want, type Access, type ClientMessage, type GetExtentsResult, type HelloResult, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { setSessionHeaders } from "../src/mcp/session";
import { chunkCipher } from "../src/volume/cipher";
import type { VolumeObject } from "../src/volume/object";
import { CALLS as TABLE } from "../src/volume/calls/table";
import { connect, hello, restoreObjectVolumes, setObjectVolumes, type Call, type TestClient } from "./client";

/**
 * What the Volume's object lets a Viewer do (ADR 0053). The Worker's own
 * routes, and signing in through them, are in roles-routes.test.ts.
 */

const ALICE = "alice@example.com";
const BOB = "bob@example.com";

const ALL = { read: true, write: true, delete: true };

/** Each test's own Volume, so that what one leaves behind can't reach another. */
let volume = "";

beforeEach(() => {
  volume = `roles-${crypto.randomUUID()}`;
  listing({ users: [ALICE, BOB] });
});

afterEach(() => {
  restoreObjectVolumes();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

interface Lists {
  readonly users?: readonly string[];
  readonly viewers?: readonly string[];
}

/** Gives the object a config whose Volume has `lists`, as a deploy would. */
function listing(lists: Lists): void {
  setObjectVolumes([{ id: volume, label: "Roles", ...lists }]);
}

const BOB_VIEWS: Lists = { users: [ALICE], viewers: [BOB] };
const BOB_EDITS: Lists = { users: [ALICE, BOB] };

const object = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName(volume));

/** Restarts the object, as a deploy or hibernating does: its WebSockets stay open. */
function restart(): Promise<void> {
  return evictDurableObject(object());
}

interface Mounted {
  readonly client: TestClient;
  readonly hello: HelloResult;
}

/**
 * Opens a Session as `principal`, let in by a Worker whose config has
 * `worker`: none tells the object nothing of a role, as an older Worker.
 */
async function mount(principal: string, worker: Lists = {}, from?: Mounted, handles: readonly bigint[] = []): Promise<Mounted> {
  const client = await connect({}, (request) => {
    const headers = new Headers(request.headers);
    setSessionHeaders(headers, { name: principal }, { label: "Roles", ...worker });
    return object().fetch(new Request(request, { headers }));
  });
  const resume =
    from === undefined
      ? {}
      : { resume: { session: from.hello.session, secret: from.hello.resumeSecret, incarnation: from.hello.incarnation, handles: [...handles] } };
  const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: principal, ...resume } });
  return { client, hello: resultOf(reply, "hello") };
}

/** What a Reply of `kind` carries. */
type ResultOf<C> = Extract<Reply["result"], { case: C }> extends { value: infer V } ? V : never;

/** The reply's result, which must be a `kind`. */
function resultOf<C extends NonNullable<Reply["result"]["case"]>>(reply: Reply, kind: C): ResultOf<C> {
  const { result } = reply;
  if (result.case !== kind) {
    throw new Error(`expected ${kind}, got ${JSON.stringify(result, (_, v: unknown) => (typeof v === "bigint" ? String(v) : v))}`);
  }
  // Narrowed by the check above; TypeScript can't carry it through the generic.
  return result.value as ResultOf<C>;
}

function detailOf(reply: Reply): string | undefined {
  return reply.result.case === "error" ? reply.result.value.detail : undefined;
}

function codeOf(reply: Reply): Code | "ok" {
  return reply.result.case === "error" ? reply.result.value.code : "ok";
}

interface Chunk {
  readonly sha256: Uint8Array;
  readonly length: number;
  readonly bytes: Uint8Array<ArrayBuffer>;
}

async function newChunk(): Promise<Chunk> {
  const bytes = crypto.getRandomValues(new Uint8Array(100));
  return { sha256: new Uint8Array(await crypto.subtle.digest("SHA-256", bytes)), length: 100, bytes };
}

/** Stores `chunk` as the Worker does for an Editor's upload. */
async function store(chunk: Chunk): Promise<void> {
  const key = await object().chunkKey();
  const hash = chunk.sha256.toHex();
  const sealed = await (await chunkCipher(key)).seal(hash, chunk.bytes.buffer);
  await object().storeSealedChunk(volume, hash, sealed.buffer, key.id, { principal: ALICE, grant: null, device: null });
}

interface OpenFile {
  readonly id: bigint;
  readonly handle: bigint;
}

async function openFile(client: TestClient, name: string, access: Partial<Pick<Access, "read" | "write" | "delete">> = ALL): Promise<OpenFile> {
  const opened = resultOf(await client.call({ case: "open", value: { path: [name], disposition: Disposition.OPEN_IF, access, share: ALL } }), "open");
  return { id: opened.entry?.id ?? 0n, handle: opened.handle };
}

function commit(file: OpenFile, chunk: Chunk, baseGeneration: bigint, held = false): Call {
  return {
    case: "commit",
    value: {
      ...file,
      baseGeneration,
      size: BigInt(chunk.length),
      extents: [{ sha256: chunk.sha256, length: chunk.length }],
      ...(held ? { awaitChunks: true, uploading: [chunk.sha256] } : {}),
    },
  };
}

/** Every row the object has stored. */
function rows(): Promise<string> {
  return runInDurableObject(object(), (_, { storage: { sql } }) => {
    const tables = sql
      .exec<{ name: string }>("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE '_cf_%' ORDER BY name")
      .toArray();
    return JSON.stringify(
      // Read as text, as some times are past what a number holds.
      tables.map(({ name }) => {
        const columns = sql.exec<{ name: string }>(`SELECT name FROM pragma_table_info('${name}')`).toArray();
        return [name, [...sql.exec(`SELECT ${columns.map((c) => `quote("${c.name}")`).join(", ")} FROM "${name}"`).raw()]];
      }),
    );
  });
}

/** What the calls below are made on. */
interface Fixture {
  /** Open for reading, writing and deleting in Bob's Session since before he was made a Viewer, at Generation 2. */
  readonly file: OpenFile;
  /** A chunk the Volume has, that no file uses. */
  readonly chunk: Chunk;
  readonly deletedFile: bigint;
  readonly deletedFolder: bigint;
}

type CallCase = Exclude<ClientMessage["call"]["case"], undefined>;

interface Case {
  readonly name: string;
  readonly may: "a Viewer" | "only an Editor";
  readonly call: (f: Fixture) => Call;
}

const open = (value: Extract<Call, { case: "open" }>["value"]) => (): Call => ({ case: "open", value });

/** Every call, by its case, so that one added to the schema doesn't compile until it says who may make it. */
const CALLS: Readonly<Record<Exclude<CallCase, "hello" | "renew">, readonly Case[]>> = {
  lookup: [{ name: "looking a file up", may: "a Viewer", call: () => ({ case: "lookup", value: { path: ["file"] } }) }],
  readDir: [{ name: "listing a folder", may: "a Viewer", call: () => ({ case: "readDir", value: { folder: 1n } }) }],
  listHolders: [{ name: "listing who has a file open", may: "a Viewer", call: (f) => ({ case: "listHolders", value: { id: f.file.id } }) }],
  release: [{ name: "releasing a Handle", may: "a Viewer", call: (f) => ({ case: "release", value: { handle: f.file.handle } }) }],
  open: [
    { name: "opening to read", may: "a Viewer", call: open({ path: ["file"], disposition: Disposition.OPEN, access: { read: true }, share: ALL }) },
    { name: "opening to read, as POSIX does", may: "a Viewer", call: open({ path: ["file"], disposition: Disposition.OPEN, access: { read: true }, posix: true }) },
    { name: "opening for neither", may: "a Viewer", call: open({ path: ["file"], disposition: Disposition.OPEN, share: ALL }) },
    { name: "opening a folder", may: "a Viewer", call: open({ path: ["folder"], disposition: Disposition.OPEN, want: Want.FOLDER, access: { read: true }, share: ALL }) },
    { name: "opening or creating what's there, to read", may: "a Viewer", call: open({ path: ["file"], disposition: Disposition.OPEN_IF, access: { read: true }, share: ALL }) },
    { name: "opening to write", may: "only an Editor", call: open({ path: ["file"], disposition: Disposition.OPEN, access: { read: true, write: true }, share: ALL }) },
    { name: "opening to write, as POSIX does", may: "only an Editor", call: open({ path: ["file"], disposition: Disposition.OPEN, access: { write: true }, posix: true }) },
    { name: "opening to delete", may: "only an Editor", call: open({ path: ["file"], disposition: Disposition.OPEN, access: { delete: true }, share: ALL }) },
    { name: "opening or creating what's there, to write", may: "only an Editor", call: open({ path: ["file"], disposition: Disposition.OPEN_IF, access: { write: true }, share: ALL }) },
    { name: "opening or creating what isn't there", may: "only an Editor", call: open({ path: ["new"], disposition: Disposition.OPEN_IF, access: { read: true }, share: ALL }) },
    { name: "creating a file", may: "only an Editor", call: open({ path: ["new"], disposition: Disposition.CREATE, access: { read: true }, share: ALL }) },
    { name: "creating a file, asking for no access", may: "only an Editor", call: open({ path: ["new"], disposition: Disposition.CREATE }) },
    { name: "creating a folder", may: "only an Editor", call: open({ path: ["new"], disposition: Disposition.CREATE, want: Want.FOLDER }) },
    { name: "overwriting", may: "only an Editor", call: open({ path: ["file"], disposition: Disposition.OVERWRITE, share: ALL }) },
    { name: "overwriting or creating", may: "only an Editor", call: open({ path: ["new"], disposition: Disposition.OVERWRITE_IF, share: ALL }) },
    { name: "superseding", may: "only an Editor", call: open({ path: ["file"], disposition: Disposition.SUPERSEDE, share: ALL }) },
  ],
  getExtents: [
    { name: "reading the current content", may: "a Viewer", call: (f) => ({ case: "getExtents", value: { id: f.file.id } }) },
    { name: "reading what changed since a Generation", may: "a Viewer", call: (f) => ({ case: "getExtents", value: { id: f.file.id, sinceGeneration: 1n } }) },
    {
      name: "reading an earlier Generation by its number",
      may: "only an Editor",
      call: (f) => ({ case: "getExtents", value: { id: f.file.id, fromId: f.file.id, fromGeneration: 1n } }),
    },
    {
      name: "reading a deleted file's Generation",
      may: "only an Editor",
      call: (f) => ({ case: "getExtents", value: { id: f.deletedFile, fromId: f.deletedFile, fromGeneration: 1n } }),
    },
    // Neither names a Generation there is, but nor may a Viewer learn that.
    { name: "naming only a Generation", may: "only an Editor", call: (f) => ({ case: "getExtents", value: { id: f.file.id, fromGeneration: 1n } }) },
    { name: "naming only a Generation's file", may: "only an Editor", call: (f) => ({ case: "getExtents", value: { id: f.file.id, fromId: f.file.id } }) },
  ],
  missingChunks: [{ name: "asking which chunks are missing", may: "only an Editor", call: (f) => ({ case: "missingChunks", value: { hashes: [f.chunk.sha256] } }) }],
  createFile: [
    {
      name: "creating a file with its content",
      may: "only an Editor",
      call: (f) => ({ case: "createFile", value: { path: ["new"], size: 100n, extents: [{ sha256: f.chunk.sha256, length: 100 }] } }),
    },
  ],
  commit: [{ name: "committing through a Handle that can write", may: "only an Editor", call: (f) => commit(f.file, f.chunk, 2n) }],
  setInfo: [{ name: "setting attributes and times", may: "only an Editor", call: (f) => ({ case: "setInfo", value: { id: f.file.id, attributes: 2, writtenNs: 5n } }) }],
  setDelete: [
    { name: "marking a file Delete pending", may: "only an Editor", call: (f) => ({ case: "setDelete", value: { ...f.file, deletePending: true } }) },
    { name: "unmarking it", may: "only an Editor", call: (f) => ({ case: "setDelete", value: { ...f.file, deletePending: false } }) },
  ],
  rename: [{ name: "a classic rename", may: "only an Editor", call: (f) => ({ case: "rename", value: { ...f.file, to: ["renamed"] } }) }],
  posixRename: [
    { name: "a POSIX rename", may: "only an Editor", call: () => ({ case: "posixRename", value: { folder: 1n, name: "file", toFolder: 1n, toName: "renamed" } }) },
  ],
  unlink: [
    { name: "deleting a file", may: "only an Editor", call: () => ({ case: "unlink", value: { folder: 1n, name: "file" } }) },
    { name: "deleting a folder", may: "only an Editor", call: () => ({ case: "unlink", value: { folder: 1n, name: "folder", isFolder: true } }) },
  ],
  restore: [
    {
      name: "restoring a Generation",
      may: "only an Editor",
      call: (f) => ({ case: "restore", value: { ...f.file, baseGeneration: 2n, historyId: f.file.id, fromId: f.file.id, fromGeneration: 1n } }),
    },
  ],
  restoreFolder: [
    { name: "restoring a folder", may: "only an Editor", call: (f) => ({ case: "restoreFolder", value: { id: f.deletedFolder } }) },
    { name: "making a path's folders", may: "only an Editor", call: () => ({ case: "restoreFolder", value: { path: ["a", "b"] } }) },
  ],
  listGenerations: [
    { name: "listing a file's history", may: "only an Editor", call: (f) => ({ case: "listGenerations", value: { id: f.file.id } }) },
    { name: "listing a deleted file's history", may: "only an Editor", call: (f) => ({ case: "listGenerations", value: { id: f.deletedFile } }) },
  ],
  listDeleted: [{ name: "listing deleted files", may: "only an Editor", call: () => ({ case: "listDeleted", value: { folders: true } }) }],
};

/** Sets the calls' files up in Bob's Session, while he's an Editor. */
async function fixture(client: TestClient): Promise<Fixture> {
  const [first, second, chunk] = [await newChunk(), await newChunk(), await newChunk()];
  for (const c of [first, second, chunk]) {
    await store(c);
  }
  const folder = async (name: string): Promise<bigint> =>
    resultOf(await client.call({ case: "open", value: { path: [name], disposition: Disposition.CREATE, want: Want.FOLDER } }), "open").entry?.id ?? 0n;
  await folder("folder");
  const deletedFolder = await folder("deleted-folder");
  resultOf(await client.call({ case: "unlink", value: { folder: 1n, name: "deleted-folder", isFolder: true } }), "unlink");
  const deleted = await openFile(client, "deleted-file");
  resultOf(await client.call(commit(deleted, first, 0n)), "commit");
  resultOf(await client.call({ case: "release", value: { handle: deleted.handle } }), "release");
  resultOf(await client.call({ case: "unlink", value: { folder: 1n, name: "deleted-file" } }), "unlink");
  const file = await openFile(client, "file");
  resultOf(await client.call(commit(file, first, 0n)), "commit");
  resultOf(await client.call(commit(file, second, 1n)), "commit");
  return { file, chunk, deletedFile: deleted.id, deletedFolder };
}

describe("a Viewer's calls (ADR 0053)", () => {
  const cases = Object.values(CALLS).flat();

  it("are all in a group", () => {
    expect([...Object.keys(CALLS), "hello", "renew"].sort()).toEqual(Object.keys(TABLE).sort());
  });

  it.each(cases.filter((c) => c.may === "a Viewer"))("may be $name", async ({ call }) => {
    const bob = await mount(BOB);
    const f = await fixture(bob.client);
    listing(BOB_VIEWS);
    expect(codeOf(await bob.client.call(call(f)))).toBe("ok");
    bob.client.close();
  });

  it.each(cases.filter((c) => c.may === "only an Editor"))("are refused, changing no row, for $name", async ({ call }) => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const bob = await mount(BOB);
    const alice = await mount(ALICE);
    const f = await fixture(bob.client);
    await alice.client.call({ case: "lookup", value: { path: [] } });
    const pushed = alice.client.pushed.length;

    listing(BOB_VIEWS);
    const before = await rows();
    log.mockClear();
    const refused = await bob.client.call(call(f));
    expect(codeOf(refused)).toBe(Code.ACCESS_DENIED);
    expect(detailOf(refused)).toMatch(/Viewer|only an Editor/);
    expect(await rows()).toBe(before);
    expect(log).not.toHaveBeenCalled();
    await alice.client.call({ case: "lookup", value: { path: [] } });
    expect(alice.client.pushed).toHaveLength(pushed);

    // It's the role that refused it: the same call isn't once he's an Editor again.
    listing(BOB_EDITS);
    expect(codeOf(await bob.client.call(call(f)))).not.toBe(Code.ACCESS_DENIED);
    bob.client.close();
    alice.client.close();
  });

  it("find a name that's taken, or a folder that's missing, as an Editor's do", async () => {
    listing(BOB_VIEWS);
    const alice = await mount(ALICE);
    const bob = await mount(BOB);
    await openFile(alice.client, "taken");
    const create = (path: string[]): Call => ({ case: "open", value: { path, disposition: Disposition.CREATE } });
    // As mkdir -p needs to tell an existing folder from one it can't make.
    expect(codeOf(await bob.client.call(create(["taken"])))).toBe(Code.EXISTS);
    expect(codeOf(await bob.client.call(create(["missing", "new"])))).toBe(Code.PATH_NOT_FOUND);
    alice.client.close();
    bob.client.close();
  });

  it("can keep a file Locked against an Editor, with a Share mode that refuses writes", async () => {
    listing(BOB_VIEWS);
    const alice = await mount(ALICE);
    const bob = await mount(BOB);
    const { handle } = await openFile(alice.client, "shared");
    await alice.client.call({ case: "release", value: { handle } });
    const opened = resultOf(
      await bob.client.call({ case: "open", value: { path: ["shared"], disposition: Disposition.OPEN, access: { read: true }, share: { read: true } } }),
      "open",
    );
    expect(opened.handle).not.toBe(0n);
    const write: Call = { case: "open", value: { path: ["shared"], disposition: Disposition.OPEN, access: { write: true }, share: ALL } };
    expect(codeOf(await alice.client.call(write))).toBe(Code.SHARING_VIOLATION);
    resultOf(await bob.client.call({ case: "release", value: { handle: opened.handle } }), "release");
    expect(codeOf(await alice.client.call(write))).toBe("ok");
    alice.client.close();
    bob.client.close();
  });
});

describe("who saved a file's current Generation", () => {
  /** What a GetExtentsResult says of who saved the content, and when. */
  const saver = ({ becameNs, principal, device, machine }: GetExtentsResult): unknown => ({ becameNs, principal, device, machine });
  const UNTOLD = { becameNs: undefined, principal: undefined, device: undefined, machine: undefined };

  it.each([
    { reply: "a full list", sinceGeneration: 0n, delta: false },
    { reply: "a delta", sinceGeneration: 1n, delta: true },
  ])("is told to an Editor and not to a Viewer, with $reply", async ({ sinceGeneration, delta }) => {
    const alice = await mount(ALICE);
    const bob = await mount(BOB);
    const file = await openFile(alice.client, "saved");
    const chunks = await Promise.all(Array.from({ length: 9 }, newChunk));
    await Promise.all(chunks.map(store));
    const save = async (extents: Chunk[], baseGeneration: bigint): Promise<void> => {
      const size = BigInt(extents.length * 100);
      const value = { ...file, baseGeneration, size, extents: extents.map(({ sha256, length }) => ({ sha256, length })) };
      resultOf(await alice.client.call({ case: "commit", value }), "commit");
    };
    await save(chunks.slice(0, 8), 0n);
    await save([...chunks.slice(0, 7), ...chunks.slice(8)], 1n);
    const ask = async ({ client }: Mounted): Promise<GetExtentsResult> => {
      const result = resultOf(await client.call({ case: "getExtents", value: { id: file.id, sinceGeneration } }), "getExtents");
      expect(result.delta !== undefined).toBe(delta);
      return result;
    };

    listing(BOB_EDITS);
    const told = await ask(bob);
    expect(told.becameNs).toBeGreaterThan(0n);
    expect(told).toMatchObject({ principal: ALICE, machine: ALICE });
    listing(BOB_VIEWS);
    const viewer = await ask(bob);
    expect(saver(viewer)).toEqual(UNTOLD);
    // The content is the same for both.
    expect(viewer).toMatchObject({ generation: told.generation, size: told.size, extents: told.extents });
    expect(viewer.delta).toEqual(told.delta);
    expect(saver(await ask(alice))).toEqual(saver(told));
  });

  it("is told to no one while the object can't read its config", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const alice = await mount(ALICE);
    const { file } = await fixture(alice.client);
    setObjectVolumes("not JSON");
    await restart();
    expect(saver(resultOf(await alice.client.call({ case: "getExtents", value: { id: file.id } }), "getExtents"))).toEqual(UNTOLD);
  });
});

describe("a Viewer's Commit marked await_chunks", () => {
  it("is refused at once, and never held", async () => {
    const bob = await mount(BOB);
    const file = await openFile(bob.client, "file");
    listing(BOB_VIEWS);
    // The Volume lacks its chunk, so an Editor's would be held.
    expect(codeOf(await bob.client.call(commit(file, await newChunk(), 0n, true)))).toBe(Code.ACCESS_DENIED);
    bob.client.close();
  });

  it("is refused as its chunk arrives, if it was held since before they were made a Viewer", async () => {
    const bob = await mount(BOB);
    const file = await openFile(bob.client, "file");
    const chunk = await newChunk();
    const held = bob.client.call(commit(file, chunk, 0n, true));
    await bob.client.call({ case: "lookup", value: { path: [] } });
    listing(BOB_VIEWS);
    await store(chunk);
    expect(codeOf(await held)).toBe(Code.ACCESS_DENIED);
    expect(resultOf(await bob.client.call({ case: "getExtents", value: { id: file.id } }), "getExtents").generation).toBe(0n);
    bob.client.close();
  });
});

describe("a role that changes", () => {
  it.each([
    { name: "an Editor made a Viewer", before: BOB_EDITS, after: BOB_VIEWS, first: "ok", then: Code.ACCESS_DENIED, role: Role.VIEWER },
    { name: "a Viewer made an Editor", before: BOB_VIEWS, after: BOB_EDITS, first: Code.ACCESS_DENIED, then: "ok", role: Role.EDITOR },
  ])("applies to the Session $name has open, once the object has the new config, and as it's resumed", async ({ before, after, first, then, role }) => {
    listing(before);
    const bob = await mount(BOB, before);
    const make = (name: string): Call => ({ case: "open", value: { path: [name], disposition: Disposition.CREATE } });
    expect(codeOf(await bob.client.call(make("first")))).toBe(first);
    // So the Session has something to be resumed for.
    const alice = await mount(ALICE);
    const { handle } = await openFile(alice.client, "kept");
    await alice.client.call({ case: "release", value: { handle } });
    const kept = resultOf(
      await bob.client.call({ case: "open", value: { path: ["kept"], disposition: Disposition.OPEN, access: { read: true }, share: { read: true, write: true } } }),
      "open",
    );

    listing(after);
    await restart();
    expect(codeOf(await bob.client.call(make("second")))).toBe(then);

    bob.client.drop();
    await bob.client.closed;
    // The Worker still has the older config, which the object's own overrides.
    const again = await mount(BOB, before, bob, [kept.handle]);
    expect(again.hello.resumed).toBe(true);
    expect(again.hello.role).toBe(role);
    expect(codeOf(await again.client.call(make("third")))).toBe(then);
    again.client.close();
    alice.client.close();
  });

  it("leaves someone made a Viewer the Handles they have, which others still meet, until they release them", async () => {
    const bob = await mount(BOB);
    const alice = await mount(ALICE);
    const file = await openFile(bob.client, "file");
    listing(BOB_VIEWS);
    const write: Call = { case: "open", value: { path: ["file"], disposition: Disposition.OPEN, access: { write: true }, share: ALL } };
    expect(codeOf(await alice.client.call(write))).toBe(Code.SHARING_VIOLATION);
    resultOf(await bob.client.call({ case: "release", value: { handle: file.handle } }), "release");
    expect(codeOf(await alice.client.call(write))).toBe("ok");
    bob.client.close();
    alice.client.close();
  });
});

describe("the role a HelloResult gives", () => {
  it.each([
    { name: "an Editor", lists: BOB_EDITS, want: Role.EDITOR },
    { name: "a Viewer", lists: BOB_VIEWS, want: Role.VIEWER },
    { name: "a Viewer by *", lists: { users: [ALICE], viewers: ["*"] }, want: Role.VIEWER },
  ])("is that of $name", async ({ lists, want }) => {
    listing(lists);
    const bob = await mount(BOB);
    expect(bob.hello.role).toBe(want);
    bob.client.close();
  });
});

describe("an object whose config doesn't list the Principal yet", () => {
  // The Worker can have a newer config for some minutes after a deploy.
  const make: Call = { case: "open", value: { path: ["new"], disposition: Disposition.CREATE } };

  it.each<{ name: string; worker: Lists; role: Role; want: Code | "ok" }>([
    { name: "a Viewer, when that's what it let them in as", worker: { viewers: [BOB] }, role: Role.VIEWER, want: Code.ACCESS_DENIED },
    { name: "an Editor, when that's what it let them in as", worker: { users: [BOB] }, role: Role.EDITOR, want: "ok" },
    { name: "an Editor, as before roles, when it's too old to say", worker: {}, role: Role.EDITOR, want: "ok" },
  ])("takes the Worker's word that they're $name", async ({ worker, role, want }) => {
    listing({ users: [ALICE] });
    const bob = await mount(BOB, worker);
    expect(bob.hello.role).toBe(role);
    expect(codeOf(await bob.client.call(make))).toBe(want);
    bob.client.close();
  });

  it("goes by its own config once that lists them, whatever the Worker said", async () => {
    listing({ users: [ALICE] });
    const roles: [RoleName, Lists, Code | "ok"][] = [
      ["editor", BOB_VIEWS, Code.ACCESS_DENIED],
      ["viewer", BOB_EDITS, "ok"],
    ];
    for (const [said, own, want] of roles) {
      listing({ users: [ALICE] });
      const bob = await mount(BOB, said === "editor" ? { users: [BOB] } : { viewers: [BOB] });
      listing(own);
      expect(codeOf(await bob.client.call(make)), said).toBe(want);
      bob.client.close();
    }
  });

  it("ignores a role the client claims, as the Worker overwrites it", () => {
    const headers = new Headers({ "X-FlareFS-Role": "editor" });
    setSessionHeaders(headers, { name: BOB }, { label: "Roles", viewers: [BOB] });
    expect(headers.get("X-FlareFS-Role")).toBe("viewer");
    setSessionHeaders(headers, { name: BOB }, { label: "Roles" });
    expect(headers.get("X-FlareFS-Role")).toBeNull();
  });
});

describe("an object whose config can't be read", () => {
  it.each([{ setting: "not JSON" }, { setting: undefined }])("refuses what needs an Editor, and answers the rest, with $setting", async ({ setting }) => {
    const errors = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const bob = await mount(BOB);
    const file = await openFile(bob.client, "file");
    setObjectVolumes(setting);
    await restart();
    const refused = await bob.client.call(commit(file, await newChunk(), 0n, true));
    expect(codeOf(refused)).toBe(Code.ACCESS_DENIED);
    expect(detailOf(refused)).toContain("can't read its config");
    expect(codeOf(await bob.client.call({ case: "open", value: { path: ["new"], disposition: Disposition.CREATE } }))).toBe(Code.ACCESS_DENIED);
    expect(codeOf(await bob.client.call({ case: "listDeleted", value: {} }))).toBe(Code.ACCESS_DENIED);
    expect(codeOf(await bob.client.call({ case: "getExtents", value: { id: file.id } }))).toBe("ok");
    expect(errors).toHaveBeenCalled();
    const late = await connect({}, (request) => {
      const headers = new Headers(request.headers);
      setSessionHeaders(headers, { name: ALICE }, { label: "Roles", users: [ALICE] });
      return object().fetch(new Request(request, { headers }));
    });
    expect(resultOf(await late.call(hello()), "hello").role).toBe(Role.UNSPECIFIED);
    late.close();

    listing(BOB_EDITS);
    expect(codeOf(await bob.client.call({ case: "listDeleted", value: {} }))).toBe("ok");
    bob.client.close();
  });
});
