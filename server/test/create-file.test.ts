import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it, vi } from "vitest";
import { ChangeKind, Code, Disposition, Want, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { ChunkState, MAX_CHUNK_LENGTH, recordChunk } from "../src/volume/chunks";
import { MAX_EXTENTS } from "../src/volume/content";
import { MIN_PAGE_EXTENTS, type Extent } from "../src/volume/extents";
import { openSession } from "../src/volume/sessions";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import { open, release, unlink } from "../src/volume/volume";
import { connect, hello, toVolume, type Call, type TestClient } from "./client";
import { commit, createFile } from "./referencing";

/** Creating a file with its content in one call (ADR 0050). */

const NOW = 1_800_000_000_000_000_000n;
const LENGTH = 1000;

/** Every table a file, its content or its history is in, and those that must not change. */
const TABLES = ["inodes", "dirents", "generations", "pages", "history", "tunnels", "changes", "usage", "handles", "chunks"] as const;

/** Every row of {@link TABLES}, with blobs as hex. */
function dump(sql: SqlStorage): Record<string, unknown[]> {
  return Object.fromEntries(
    TABLES.map((table) => [
      table,
      sql
        .exec(`SELECT * FROM ${table}`)
        .toArray()
        .map((row) => Object.fromEntries(Object.entries(row).map(([k, v]) => [k, v instanceof ArrayBuffer ? new Uint8Array(v).toHex() : v]))),
    ]),
  );
}

/** A made-up SHA-256, different for each `n`. */
function hashOf(n: number): Uint8Array {
  const hash = new Uint8Array(32);
  new DataView(hash.buffer).setUint32(0, n);
  return hash;
}

/** `count` extents of chunks the Volume has, in the {@link ChunkState} `state`. */
function chunks(sql: SqlStorage, count: number, state: ChunkState = ChunkState.LIVE): Extent[] {
  return Array.from({ length: count }, (_, n) => {
    const sha256 = hashOf(n);
    recordChunk(sql, sha256.toHex(), LENGTH, NOW, true);
    sql.exec("UPDATE chunks SET state = ? WHERE hash = ?", state, sha256.slice().buffer);
    return { sha256, length: LENGTH };
  });
}

/** Runs `fn` against a new Volume's storage, which the object has already migrated. */
function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  return runInDurableObject(env.VOLUMES.get(env.VOLUMES.newUniqueId()), (_, state) => fn(state.storage.sql));
}

describe("createFile", () => {
  interface Case {
    readonly name: string;
    readonly count: number;
    readonly times?: { readonly writtenNs: bigint; readonly changedNs: bigint; readonly createdNs: bigint };
    /** Whether a file with content has just left the name, whose history the new one takes over. */
    readonly taking?: boolean;
  }
  it.each<Case>([
    { name: "a file of two chunks", count: 2 },
    { name: "an empty file", count: 0 },
    { name: "a file of more than one page of extents", count: 4 * MIN_PAGE_EXTENTS },
    { name: "a file with times of its own", count: 1, times: { writtenNs: 5n, changedNs: 6n, createdNs: 4n } },
    { name: "a file taking a name another just left", count: 1, taking: true },
  ])("leaves $name as creating it, a Commit and a release do", async ({ count, times = {}, taking = false }) => {
    const path = ["Docs", "f.txt"];
    /** The Volume's rows after `make` makes the file, from the same start. */
    const after = (make: (sql: SqlStorage, session: string, extents: readonly Extent[]) => void): Promise<Record<string, unknown[]>> =>
      inVolume((sql) => {
        // The root was made with the test's Volume, at the time it was.
        sql.exec("UPDATE inodes SET btime_ns = 0");
        const session = openSession(sql, { principal: "p", machine: "laptop", device: null, resumeHash: null });
        const folder = open(sql, { session, path: ["Docs"], disposition: Disposition.CREATE, want: Want.FOLDER, attributes: 0, access: 0, share: 0, posix: false }, NOW);
        const extents = chunks(sql, count);
        if (taking) {
          const old = open(sql, { session, path, disposition: Disposition.CREATE, want: Want.FILE, attributes: 0, access: WRITE, share: ALL, posix: false }, NOW);
          commit(sql, { session, id: old.entry.id, handle: old.handle, baseGeneration: 0, size: LENGTH, extents: extents.slice(0, 1) }, NOW);
          release(sql, session, old.handle, NOW);
          unlink(sql, { session, folder: folder.entry.id, name: "f.txt", isFolder: false }, NOW);
        }
        make(sql, session, extents);
        return dump(sql);
      });
    const size = count * LENGTH;
    const inTwo = await after((sql, session, extents) => {
      const { entry, handle } = open(
        sql,
        { session, path, disposition: Disposition.CREATE, want: Want.FILE, attributes: 0, access: READ | WRITE | DELETE, share: 0, posix: false },
        NOW,
      );
      commit(sql, { session, id: entry.id, handle, baseGeneration: 0, size, extents, ...times }, NOW);
      release(sql, session, handle, NOW);
    });
    const inOne = await after((sql, session, extents) => {
      expect(createFile(sql, { session, path, size, extents, ...times }, NOW)).toMatchObject({ name: "f.txt", size, generation: 1, ...times });
    });
    expect(inOne).toEqual(inTwo);
    expect(inOne.handles).toEqual([]);
    expect(inOne.history).toHaveLength(taking ? 1 : 0);
  });

  it("clears unreferenced_since from its chunks", async () => {
    const since = await inVolume((sql) => {
      const extents = chunks(sql, 1);
      sql.exec("UPDATE chunks SET unreferenced_since = 5");
      createFile(sql, { session: "a", path: ["f"], size: LENGTH, extents }, NOW);
      return sql.exec("SELECT unreferenced_since AS since FROM chunks").one().since;
    });
    expect(since).toBeNull();
  });
});

describe("CreateFile over the WebSocket", () => {
  /** A Volume of the test's own, of `size` bytes if it's given, and a Session on it. */
  async function start(size?: number): Promise<{ readonly client: TestClient; readonly other: () => Promise<TestClient>; readonly inside: <T>(fn: (sql: SqlStorage) => T) => Promise<T> }> {
    const id = `create-${crypto.randomUUID()}`;
    const begin = async (): Promise<TestClient> => {
      const client = await connect({}, toVolume(id, "Create", size));
      await client.call(hello());
      return client;
    };
    return {
      client: await begin(),
      other: begin,
      inside: (fn) => runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName(id)), (_, { storage }) => fn(storage.sql)),
    };
  }

  const calling = (path: readonly string[], extents: readonly Extent[], size = extents.reduce((sum, e) => sum + e.length, 0)): Call => ({
    case: "createFile",
    value: { path: [...path], size: BigInt(size), extents: [...extents] },
  });

  const codeOf = ({ result }: Reply): Code | "ok" => (result.case === "error" ? result.value.code : "ok");

  it("answers with the file and its folder, leaves no Handle, and pushes the file whole", async () => {
    const { client, other, inside } = await start();
    const b = await other();
    const extents = await inside((sql) => chunks(sql, 2));
    const reply = await client.call(calling(["f.txt"], extents));
    expect(reply).toMatchObject({ result: { case: "createFile", value: { name: "f.txt", size: 2000n, generation: 1n } }, folders: [{ id: 1n }] });
    const id = reply.result.case === "createFile" ? reply.result.value.id : 0n;
    expect(await inside((sql) => sql.exec("SELECT * FROM handles").toArray())).toEqual([]);
    await vi.waitFor(() => {
      expect(b.pushed.map((c) => c.kind)).toEqual([ChangeKind.CREATED, ChangeKind.CONTENT]);
    });
    // Never as an empty file.
    expect(b.pushed.map((c) => c.entry?.size)).toEqual([2000n, 2000n]);
    const read = await b.call({ case: "getExtents", value: { id } });
    expect(read.result).toMatchObject({ case: "getExtents", value: { generation: 1n, size: 2000n, extents: extents.map(({ length }) => ({ length })) } });
    // Nothing holds it, so another Session can delete it at once.
    expect(codeOf(await b.call({ case: "unlink", value: { folder: 1n, name: "f.txt" } }))).toBe("ok");
    client.close();
    b.close();
  });

  interface Refused {
    readonly name: string;
    readonly code: Code;
    /** The Volume size, if it has one. */
    readonly size?: number;
    readonly path?: readonly string[];
    readonly extents?: (sql: SqlStorage) => Extent[];
    readonly claimed?: number;
  }
  it.each<Refused>([
    { name: "a name that's taken", code: Code.EXISTS, path: ["Taken.txt"] },
    { name: "a name that's taken in another case", code: Code.EXISTS, path: ["TAKEN.TXT"] },
    { name: "a folder's name", code: Code.EXISTS, path: ["Folder"] },
    { name: "the root", code: Code.EXISTS, path: [] },
    { name: "a name Windows can't use", code: Code.INVALID_NAME, path: ["a:b"] },
    { name: "a folder that isn't there", code: Code.PATH_NOT_FOUND, path: ["Gone", "f.txt"] },
    { name: "a folder that's Delete pending", code: Code.DELETE_PENDING, path: ["Going", "f.txt"] },
    { name: "a chunk the Volume lacks", code: Code.MISSING_CHUNK, extents: (sql) => [...chunks(sql, 1), { sha256: hashOf(99), length: LENGTH }] },
    { name: "a condemned chunk", code: Code.MISSING_CHUNK, extents: (sql) => chunks(sql, 1, ChunkState.CONDEMNED) },
    { name: "a chunk of the wrong length", code: Code.MISSING_CHUNK, extents: (sql) => chunks(sql, 1).map((e) => ({ ...e, length: 1 })) },
    { name: "a size that isn't the extents' sum", code: Code.INVALID_ARGUMENT, claimed: LENGTH + 1 },
    { name: "an extent over 4 MiB", code: Code.INVALID_ARGUMENT, extents: () => [{ sha256: hashOf(0), length: MAX_CHUNK_LENGTH + 1 }] },
    { name: "a hash that isn't 32 bytes", code: Code.INVALID_ARGUMENT, extents: () => [{ sha256: new Uint8Array(31), length: 1 }] },
    { name: "too many extents", code: Code.INVALID_ARGUMENT, extents: () => new Array<Extent>(MAX_EXTENTS + 1).fill({ sha256: hashOf(0), length: 1 }) },
    { name: "more than the Volume has room for", code: Code.NO_SPACE, size: LENGTH - 1 },
  ])("refuses $name, and leaves nothing behind", async ({ code, size, path = ["f.txt"], extents = (sql) => chunks(sql, 1), claimed }) => {
    const { client, inside } = await start(size);
    await client.call({ case: "open", value: { path: ["Taken.txt"], disposition: Disposition.CREATE } });
    await client.call({ case: "open", value: { path: ["Folder"], disposition: Disposition.CREATE, want: Want.FOLDER } });
    const going = await client.call({
      case: "open",
      value: { path: ["Going"], disposition: Disposition.CREATE, want: Want.FOLDER, access: { delete: true }, share: { read: true, write: true, delete: true } },
    });
    if (going.result.case !== "open") {
      throw new Error(`open: ${JSON.stringify(going.result)}`);
    }
    await client.call({ case: "setDelete", value: { id: going.result.value.entry?.id ?? 0n, handle: going.result.value.handle, deletePending: true } });
    const given = await inside(extents);
    const before = await inside(dump);
    expect(codeOf(await client.call(calling(path, given, claimed)))).toBe(code);
    expect(await inside(dump)).toEqual(before);
    client.close();
  });
});
