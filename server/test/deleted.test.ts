import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Code, Disposition, Want, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { recordChunk } from "../src/volume/chunks";
import { deletedFiles, generations, restore, type CommitRequest } from "../src/volume/content";
import { readExtents, type Extent } from "../src/volume/extents";
import { DELETED_KEPT_NS, UNKNOWN, departFolder, expireBatch, expireFolders, lineageOf } from "../src/volume/history";
import { Refusal } from "../src/volume/refusal";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import {
  ROOT,
  open,
  posixRename,
  release,
  releaseSession,
  rename,
  setDelete,
  setInfo,
  restoreFolder,
  unlink,
  type Entry,
  type OpenResult,
} from "../src/volume/volume";
import { TEST_PRINCIPAL, connect, hello, toVolume, type TestClient } from "./client";
import { commit } from "./referencing";

const NS_PER_SECOND = 1_000_000_000n;
const NS_PER_DAY = 86_400n * NS_PER_SECOND;
const NOW = 1_800_000_000n * NS_PER_SECOND;

function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, (_, state) => fn(state.storage.sql));
}

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

function seconds(n: number): bigint {
  return BigInt(n) * NS_PER_SECOND;
}

/** A made-up chunk the Volume has, different for each `n` and `salt`. */
function chunk(sql: SqlStorage, n: number, salt = 0): Extent {
  const sha256 = new Uint8Array(32);
  new DataView(sha256.buffer).setUint32(0, n);
  new DataView(sha256.buffer).setUint32(4, salt);
  recordChunk(sql, toHex(sha256), 100, NOW, true);
  return { sha256, length: 100 };
}

/** The `n` of the chunk a file's current Generation, or one its history keeps, starts with. */
function firstOf(sql: SqlStorage, ino: number, generation: number): number | undefined {
  const first = readExtents(sql, ino, generation)[0];
  return first === undefined ? undefined : new DataView(first.sha256.buffer, first.sha256.byteOffset).getUint32(0);
}

/** Opens `path` in Session "a" for read, write and delete, sharing everything. */
function openAt(
  sql: SqlStorage,
  path: string[],
  now: bigint,
  { disposition = Disposition.OPEN_IF, want = Want.FILE, access = READ | WRITE | DELETE } = {},
): OpenResult {
  return open(
    sql,
    { session: "a", path, disposition, want, attributes: 0, access, share: ALL, posix: false },
    now,
  );
}

/** Commits chunk `n` to the open file as its next Generation, at `now`. */
function save(sql: SqlStorage, file: OpenResult, n: number, now: bigint): Entry {
  const { generation } = sql.exec<{ generation: number }>("SELECT generation FROM inodes WHERE ino = ?", file.entry.id).one();
  const request: CommitRequest = {
    session: "a",
    id: file.entry.id,
    handle: file.handle,
    baseGeneration: generation,
    size: 100,
    extents: [chunk(sql, n)],
  };
  return commit(sql, request, now);
}

/** Creates `path`, saves chunks `ns` to it one Generation each, at `now`, and closes it. */
function write(sql: SqlStorage, path: string[], ns: readonly number[], now: bigint): Entry {
  const file = openAt(sql, path, now);
  let entry = file.entry;
  for (const n of ns) {
    entry = save(sql, file, n, now);
  }
  release(sql, "a", file.handle, now);
  return entry;
}

/** Creates folder `path`. */
function mkdir(sql: SqlStorage, path: string[], now: bigint): Entry {
  return openAt(sql, path, now, { want: Want.FOLDER, access: 0 }).entry;
}

/** Deletes the file or empty folder at `name` in folder `folder`, as a POSIX delete. */
function remove(sql: SqlStorage, folder: number, name: string, now: bigint, isFolder = false): void {
  unlink(sql, { session: "a", folder, name, isFolder }, now);
}

interface Departed {
  readonly lineage: number;
  readonly ino: number;
  readonly path: string;
  readonly deleted: bigint;
}

/** The records of deleted files, by lineage. */
function departed(sql: SqlStorage): Departed[] {
  return sql
    .exec<{ lineage: number; ino: number; path: string; deleted: string }>(
      "SELECT lineage, ino, path, CAST(deleted_ns AS TEXT) AS deleted FROM departed ORDER BY lineage",
    )
    .toArray()
    .map((r) => ({ ...r, deleted: BigInt(r.deleted) }));
}

/** Every deleted file under `prefix`, page by page, `limit` at a time, as each page lists them. */
function pages(sql: SqlStorage, prefix: string[], limit: number, folders = false): string[][] {
  const all: string[][] = [];
  let after = { afterDeletedNs: 0n, afterId: 0 };
  for (;;) {
    const page = deletedFiles(sql, { prefix, limit, ...after, folders });
    all.push(page.files.map((f) => f.path.join("/")));
    const last = page.files.at(-1);
    if (!page.more || last === undefined) {
      return all;
    }
    after = { afterDeletedNs: last.deletedNs, afterId: last.id };
  }
}

/** Expires every history, as a run's last phase does, and returns how many Generations went. */
function expireAll(sql: SqlStorage, now: bigint): number {
  let after: number | null = 0;
  let count = 0;
  while (after !== null) {
    const batch = expireBatch(sql, after, now, { expiryLineages: 4_096, expiryRows: 16_384 });
    count += batch.expired;
    after = batch.after;
  }
  return count;
}

describe("recording deleted files", () => {
  it.each([
    { name: "a POSIX delete", remove: (sql: SqlStorage, now: bigint) => { remove(sql, ROOT, "doc", now); } },
    {
      name: "a classic delete",
      remove: (sql: SqlStorage, now: bigint) => {
        const file = openAt(sql, ["doc"], now);
        setDelete(sql, { session: "a", id: file.entry.id, handle: file.handle, deletePending: true }, now);
        release(sql, "a", file.handle, now);
      },
    },
  ])("records $name with the path and time, for a file with history", async ({ remove: del }) => {
    const result = await inVolume((sql) => {
      const id = write(sql, ["doc"], [1, 2], NOW).id;
      del(sql, NOW + seconds(30));
      return { id, departed: departed(sql) };
    });
    expect(result.departed).toContainEqual({ lineage: result.id, ino: result.id, path: "doc", deleted: NOW + seconds(30) });
  });

  it("records the path from the root, as the file had it", async () => {
    const result = await inVolume((sql) => {
      const docs = mkdir(sql, ["Docs"], NOW);
      const reports = mkdir(sql, ["Docs", "Reports"], NOW);
      const id = write(sql, ["docs", "REPORTS", "Q1.docx"], [1], NOW).id;
      remove(sql, reports.id, "q1.docx", NOW + seconds(1));
      return { id, docs, departed: departed(sql) };
    });
    expect(result.departed).toEqual([{ lineage: result.id, ino: result.id, path: "Docs/Reports/Q1.docx", deleted: NOW + seconds(1) }]);
  });

  it("records a file that never had content, but not a folder", async () => {
    const result = await inVolume((sql) => {
      const id = write(sql, ["empty"], [], NOW).id;
      mkdir(sql, ["folder"], NOW);
      remove(sql, ROOT, "empty", NOW + seconds(1));
      remove(sql, ROOT, "folder", NOW + seconds(1), true);
      return { id, departed: departed(sql) };
    });
    expect(result.departed).toEqual([{ lineage: result.id, ino: result.id, path: "empty", deleted: NOW + seconds(1) }]);
  });

  it("records a file emptied before its delete, which has history", async () => {
    const result = await inVolume((sql) => {
      const id = write(sql, ["doc"], [1], NOW).id;
      const emptied = openAt(sql, ["doc"], NOW + seconds(1), { disposition: Disposition.OVERWRITE });
      release(sql, "a", emptied.handle, NOW + seconds(1));
      remove(sql, ROOT, "doc", NOW + NS_PER_DAY);
      return { id, departed: departed(sql) };
    });
    expect(result.departed).toEqual([{ lineage: result.id, ino: result.id, path: "doc", deleted: NOW + NS_PER_DAY }]);
  });

  it.each([
    {
      name: "an Office save that renames a new file over it",
      save: (sql: SqlStorage, now: bigint) => {
        const temp = write(sql, ["~WRL0001.tmp"], [2], now);
        const file = openAt(sql, ["~WRL0001.tmp"], now);
        rename(sql, { session: "a", id: temp.id, handle: file.handle, to: ["doc"], replace: true }, now);
        release(sql, "a", file.handle, now);
      },
    },
    {
      name: "an Office save that renames it away, renames a new file to its name and deletes it",
      save: (sql: SqlStorage, now: bigint) => {
        write(sql, ["~WRL0002.tmp"], [2], now);
        posixRename(sql, { session: "a", folder: ROOT, name: "doc", toFolder: ROOT, toName: "~WRD0001.tmp" }, now);
        posixRename(sql, { session: "a", folder: ROOT, name: "~WRL0002.tmp", toFolder: ROOT, toName: "doc" }, now);
        remove(sql, ROOT, "~WRD0001.tmp", now);
      },
    },
    {
      name: "a POSIX rename that replaces it",
      save: (sql: SqlStorage, now: bigint) => {
        write(sql, ["doc.new"], [2], now);
        posixRename(sql, { session: "a", folder: ROOT, name: "doc.new", toFolder: ROOT, toName: "doc" }, now);
      },
    },
  ])("records nothing for $name, whose history the new file inherits", async ({ save: s }) => {
    const rows = await inVolume((sql) => {
      write(sql, ["doc"], [1], NOW);
      s(sql, NOW + seconds(1));
      return departed(sql);
    });
    expect(rows).toEqual([]);
  });

  it("removes the record when a file takes the name within 15 seconds and inherits the history", async () => {
    const result = await inVolume((sql) => {
      const id = write(sql, ["doc"], [1], NOW).id;
      remove(sql, ROOT, "doc", NOW + seconds(1));
      const before = departed(sql).length;
      const again = write(sql, ["DOC"], [2], NOW + seconds(10));
      return { id, before, after: departed(sql), lineage: lineageOf(sql, again.id) };
    });
    expect(result.before).toBe(1);
    expect(result.after).toEqual([]);
    expect(result.lineage).toBe(result.id);
  });

  it("removes the record when a file renamed to the name within 15 seconds inherits the history", async () => {
    const rows = await inVolume((sql) => {
      write(sql, ["doc"], [1], NOW);
      remove(sql, ROOT, "doc", NOW + seconds(1));
      write(sql, ["other"], [2], NOW + seconds(2));
      posixRename(sql, { session: "a", folder: ROOT, name: "other", toFolder: ROOT, toName: "doc" }, NOW + seconds(3));
      return departed(sql);
    });
    expect(rows).toEqual([]);
  });

  it("keeps the record when a file takes the name later than 15 seconds after", async () => {
    const rows = await inVolume((sql) => {
      write(sql, ["doc"], [1], NOW);
      remove(sql, ROOT, "doc", NOW + seconds(1));
      write(sql, ["doc"], [2], NOW + seconds(17));
      return departed(sql);
    });
    expect(rows).toHaveLength(1);
  });

  it("records a file a POSIX delete leaves open at the delete, and keeps it at the close, even if it never had content", async () => {
    const result = await inVolume((sql) => {
      const kept = openAt(sql, ["kept"], NOW);
      save(sql, kept, 1, NOW);
      // Closed since it was created, or its delete would leave nothing.
      write(sql, ["empty"], [], NOW);
      const empty = openAt(sql, ["empty"], NOW);
      remove(sql, ROOT, "kept", NOW + seconds(1));
      remove(sql, ROOT, "empty", NOW + seconds(1));
      const open = departed(sql).map((d) => d.ino);
      save(sql, kept, 2, NOW + seconds(2));
      release(sql, "a", kept.handle, NOW + seconds(3));
      release(sql, "a", empty.handle, NOW + seconds(3));
      return { kept: kept.entry.id, empty: empty.entry.id, open, closed: departed(sql) };
    });
    expect(result.open.sort()).toEqual([result.kept, result.empty].sort());
    expect(result.closed).toEqual(
      [
        { lineage: result.kept, ino: result.kept, path: "kept", deleted: NOW + seconds(1) },
        { lineage: result.empty, ino: result.empty, path: "empty", deleted: NOW + seconds(1) },
      ].sort((x, y) => x.lineage - y.lineage),
    );
  });
});

describe("listing deleted files", () => {
  it("lists the files of a folder deleted with them under their old paths", async () => {
    const listed = await inVolume((sql) => {
      const folder = mkdir(sql, ["Projects"], NOW);
      write(sql, ["Projects", "a.txt"], [1], NOW);
      write(sql, ["Projects", "b.txt"], [2], NOW);
      remove(sql, folder.id, "a.txt", NOW + seconds(1));
      remove(sql, folder.id, "b.txt", NOW + seconds(2));
      remove(sql, ROOT, "Projects", NOW + seconds(3), true);
      return deletedFiles(sql, { prefix: ["projects"], limit: 0, afterDeletedNs: 0n, afterId: 0 });
    });
    expect(listed.files.map((f) => [f.path.join("/"), f.deletedNs])).toEqual([
      ["Projects/b.txt", NOW + seconds(2)],
      ["Projects/a.txt", NOW + seconds(1)],
    ]);
    expect(listed.more).toBe(false);
  });

  it("gives each file's last ID and its newest kept Generation's size and written time", async () => {
    const result = await inVolume((sql) => {
      const entry = write(sql, ["doc"], [1, 2], NOW);
      remove(sql, ROOT, "doc", NOW + seconds(5));
      return { entry, listed: deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files };
    });
    expect(result.listed).toHaveLength(1);
    expect(result.listed[0]).toMatchObject({
      id: result.entry.id,
      path: ["doc"],
      deletedNs: NOW + seconds(5),
      newest: { id: result.entry.id, generation: 2, size: 100, writtenNs: result.entry.writtenNs },
    });
  });

  it("lists by path prefix, by whole names, newest first, in pages", async () => {
    const listed = await inVolume((sql) => {
      const a = mkdir(sql, ["a"], NOW);
      const ab = mkdir(sql, ["a", "b"], NOW);
      const abc = mkdir(sql, ["abc"], NOW);
      const files: [Entry, number, string][] = [
        [a, 1, "1.txt"],
        [ab, 2, "2.txt"],
        [abc, 3, "3.txt"],
        [ab, 4, "4.txt"],
        [a, 5, "5.txt"],
        [ab, 6, "6.txt"],
      ];
      for (const [folder, n, name] of files) {
        const path = folder === a ? ["a", name] : folder === ab ? ["a", "b", name] : ["abc", name];
        write(sql, path, [n], NOW);
        remove(sql, folder.id, name, NOW + seconds(n));
      }
      // Two at the same time are ordered by ID, newest first.
      write(sql, ["a", "7.txt"], [7], NOW);
      remove(sql, a.id, "7.txt", NOW + seconds(6));
      return {
        a: pages(sql, ["A"], 2),
        ab: pages(sql, ["a", "b"], 2),
        file: pages(sql, ["a", "5.txt"], 2),
        all: pages(sql, [], 100),
      };
    });
    expect(listed.a).toEqual([["a/7.txt", "a/b/6.txt"], ["a/5.txt", "a/b/4.txt"], ["a/b/2.txt", "a/1.txt"]]);
    expect(listed.ab).toEqual([["a/b/6.txt", "a/b/4.txt"], ["a/b/2.txt"]]);
    expect(listed.file).toEqual([["a/5.txt"]]);
    expect(listed.all).toEqual([["a/7.txt", "a/b/6.txt", "a/5.txt", "a/b/4.txt", "abc/3.txt", "a/b/2.txt", "a/1.txt"]]);
  });

  it.each([
    { name: "a limit over 100", request: { prefix: [], limit: 101, afterDeletedNs: 0n, afterId: 0 }, code: Code.INVALID_ARGUMENT },
    { name: "a page after a time without an ID", request: { prefix: [], limit: 0, afterDeletedNs: 5n, afterId: 0 }, code: Code.INVALID_ARGUMENT },
    { name: "a name Windows can't use", request: { prefix: ["a:b"], limit: 0, afterDeletedNs: 0n, afterId: 0 }, code: Code.INVALID_NAME },
  ])("refuses $name", async ({ request, code }) => {
    const refused = await inVolume((sql) => {
      try {
        deletedFiles(sql, request);
        return null;
      } catch (err) {
        return err instanceof Refusal ? err.code : err;
      }
    });
    expect(refused).toBe(code);
  });
});

describe("expiring a deleted file's history", () => {
  it("counts from the recorded delete for a file emptied before it, and removes the record with the history", async () => {
    const result = await inVolume((sql) => {
      const start = NOW - 60n * NS_PER_DAY;
      const id = write(sql, ["doc"], [1], start).id;
      // Emptied 40 days before now, deleted 20 days later: 20 days ago.
      const emptied = openAt(sql, ["doc"], NOW - 40n * NS_PER_DAY, { disposition: Disposition.OVERWRITE });
      release(sql, "a", emptied.handle, NOW - 40n * NS_PER_DAY);
      remove(sql, ROOT, "doc", NOW - 20n * NS_PER_DAY);
      const early = expireAll(sql, NOW);
      const kept = generations(sql, id).length;
      const late = expireAll(sql, NOW - 20n * NS_PER_DAY + DELETED_KEPT_NS);
      return { early, kept, late, departed: departed(sql) };
    });
    expect(result.early).toBe(0);
    expect(result.kept).toBe(1);
    expect(result.late).toBe(1);
    expect(result.departed).toEqual([]);
  });
});

describe("restoring a deleted file", () => {
  /** Deletes a file "Docs/doc" with Generations 1 and 2 (chunks 1 and 2), and its folder, and returns its ID. */
  function deleted(sql: SqlStorage): number {
    const docs = mkdir(sql, ["Docs"], NOW);
    const id = write(sql, ["Docs", "doc"], [1, 2], NOW).id;
    remove(sql, docs.id, "doc", NOW + seconds(1));
    remove(sql, ROOT, "Docs", NOW + seconds(1), true);
    return id;
  }

  it("lists a deleted file's Generations by its last ID", async () => {
    const result = await inVolume((sql) => {
      const id = deleted(sql);
      return { id, kept: generations(sql, id).map((g) => [g.id, g.generation]) };
    });
    expect(result.kept).toEqual([
      [result.id, 2],
      [result.id, 1],
    ]);
  });

  it("restores into a file created at its path, which gets the history back", async () => {
    const result = await inVolume((sql) => {
      const id = deleted(sql);
      const later = NOW + 2n * NS_PER_DAY;
      mkdir(sql, ["Docs"], later);
      const file = openAt(sql, ["Docs", "doc"], later, { disposition: Disposition.CREATE });
      const { entry } = restore(
        sql,
        { session: "a", id: file.entry.id, handle: file.handle, baseGeneration: 0, historyId: id, fromId: id, fromGeneration: 1 },
        later,
      );
      return {
        id,
        entry,
        content: firstOf(sql, entry.id, entry.generation),
        lineage: lineageOf(sql, entry.id),
        kept: generations(sql, entry.id).map((g) => [g.id, g.generation]),
        departed: departed(sql),
        listed: deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files,
      };
    });
    expect(result.entry).toMatchObject({ generation: 1, size: 100 });
    expect(result.content).toBe(1);
    expect(result.lineage).toBe(result.id);
    expect(result.kept).toEqual([
      [result.id, 2],
      [result.id, 1],
    ]);
    expect(result.departed).toEqual([]);
    expect(result.listed).toEqual([]);
  });

  it("restores beside its path into a new file, which leaves the history with the deleted file", async () => {
    const result = await inVolume((sql) => {
      const id = deleted(sql);
      const later = NOW + 2n * NS_PER_DAY;
      const file = openAt(sql, ["doc (restored)"], later, { disposition: Disposition.CREATE });
      const { entry } = restore(
        sql,
        { session: "a", id: file.entry.id, handle: file.handle, baseGeneration: 0, historyId: id, fromId: id, fromGeneration: 2 },
        later,
      );
      return {
        id,
        entry,
        content: firstOf(sql, entry.id, entry.generation),
        lineage: lineageOf(sql, entry.id),
        listed: deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files.map((f) => f.id),
      };
    });
    expect(result.content).toBe(2);
    expect(result.lineage).toBe(result.entry.id);
    expect(result.listed).toEqual([result.id]);
  });

  it("refuses a Generation the deleted file's history doesn't keep, and an ID no file or deleted file had", async () => {
    const result = await inVolume((sql) => {
      const id = deleted(sql);
      const file = openAt(sql, ["doc"], NOW + seconds(30), { disposition: Disposition.CREATE });
      const attempt = (historyId: number, fromGeneration: number): unknown => {
        try {
          restore(
            sql,
            { session: "a", id: file.entry.id, handle: file.handle, baseGeneration: 0, historyId, fromId: id, fromGeneration },
            NOW + seconds(30),
          );
          return null;
        } catch (err) {
          return err instanceof Refusal ? err.code : err;
        }
      };
      return { kept: attempt(id, 3), unknown: attempt(1_000_000, 1) };
    });
    expect(result).toEqual({ kept: Code.NOT_FOUND, unknown: Code.NOT_FOUND });
  });
});

type ResultOf<C extends NonNullable<Reply["result"]["case"]>> = Extract<Reply["result"], { case: C }>["value"];

function resultOf<C extends NonNullable<Reply["result"]["case"]>>(reply: Reply, kind: C): ResultOf<C> {
  const { result } = reply;
  if (result.case !== kind) {
    throw new Error(`expected ${kind}, got ${JSON.stringify(result)}`);
  }
  // Narrowed by the check above; TypeScript can't carry it through the generic.
  return result.value as ResultOf<C>;
}

const SHARE_ALL = { read: true, write: true, delete: true };

function randomSalt(): number {
  return Math.floor(Math.random() * 2 ** 32);
}

/** Through `client`, saves chunks 1 and 2 (salted) to a new file `name` in `folder` as two Generations, and closes it. */
async function saveOne(client: TestClient, folder: string, name: string, salt: number): Promise<{ id: bigint; folderId: bigint }> {
  const made = resultOf(
    await client.call({
      case: "open",
      value: { path: [folder], disposition: Disposition.OPEN_IF, want: Want.FOLDER, share: SHARE_ALL },
    }),
    "open",
  );
  const opened = resultOf(
    await client.call({
      case: "open",
      value: { path: [folder, name], disposition: Disposition.CREATE, access: { read: true, write: true }, share: SHARE_ALL },
    }),
    "open",
  );
  const id = opened.entry?.id ?? 0n;
  for (const [base, n] of [[0n, 1], [1n, 2]] as const) {
    const sha256 = await runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName("dev")), (_, state) =>
      chunk(state.storage.sql, n, salt).sha256,
    );
    resultOf(
      await client.call({
        case: "commit",
        value: { id, handle: opened.handle, baseGeneration: base, size: 100n, extents: [{ sha256, length: 100 }] },
      }),
      "commit",
    );
  }
  resultOf(await client.call({ case: "release", value: { handle: opened.handle } }), "release");
  return { id, folderId: made.entry?.id ?? 0n };
}

/** Saves a file as {@link saveOne} does, then deletes it. */
async function deleteOne(client: TestClient, folder: string, name: string, salt: number): Promise<bigint> {
  const { id, folderId } = await saveOne(client, folder, name, salt);
  resultOf(await client.call({ case: "unlink", value: { folder: folderId, name } }), "unlink");
  return id;
}

describe("listing and restoring deleted files over a Session", () => {
  it("lists a deleted file and restores it to its path, by its last ID after the new file tunneled into its history", async () => {
    const a = await connect();
    await a.call(hello());
    const folder = `d-${crypto.randomUUID()}`;
    const id = await deleteOne(a, folder, "report.docx", randomSalt());
    const listed = resultOf(await a.call({ case: "listDeleted", value: { path: [folder] } }), "listDeleted");
    expect(listed.more).toBe(false);
    expect(listed.files).toHaveLength(1);
    expect(listed.files[0]).toMatchObject({ id, path: [folder, "report.docx"], newest: { id, generation: 2n, size: 100n } });
    const { generations: kept } = resultOf(await a.call({ case: "listGenerations", value: { id } }), "listGenerations");
    expect(kept.map((g) => g.generation)).toEqual([2n, 1n]);

    // Created within 15 seconds of the delete, the file inherits the history at once.
    const target = resultOf(
      await a.call({
        case: "open",
        value: { path: [folder, "report.docx"], disposition: Disposition.CREATE, access: { write: true, delete: true }, share: { read: true } },
      }),
      "open",
    );
    const entry = resultOf(
      await a.call({
        case: "restore",
        value: { id: target.entry?.id ?? 0n, handle: target.handle, baseGeneration: 0n, historyId: id, fromId: id, fromGeneration: 2n },
      }),
      "restore",
    );
    expect(entry).toMatchObject({ generation: 1n, size: 100n });
    const after = resultOf(await a.call({ case: "listDeleted", value: { path: [folder] } }), "listDeleted");
    expect(after.files).toEqual([]);
    const history = resultOf(await a.call({ case: "listGenerations", value: { id: entry.id } }), "listGenerations");
    expect(history.generations.map((g) => [g.id, g.generation])).toEqual([
      [id, 2n],
      [id, 1n],
    ]);
    a.close();
  });

  it("refuses a restore of a deleted file without write access", async () => {
    const a = await connect();
    await a.call(hello());
    const folder = `d-${crypto.randomUUID()}`;
    const id = await deleteOne(a, folder, "report.docx", randomSalt());
    const target = resultOf(
      await a.call({
        case: "open",
        value: { path: [folder, "report.docx"], disposition: Disposition.CREATE, access: { read: true, delete: true }, share: SHARE_ALL },
      }),
      "open",
    );
    const refused = await a.call({
      case: "restore",
      value: { id: target.entry?.id ?? 0n, handle: target.handle, baseGeneration: 0n, historyId: id, fromId: id, fromGeneration: 2n },
    });
    expect(resultOf(refused, "error").code).toBe(Code.ACCESS_DENIED);
    a.close();
  });
});

describe("logging restores over a Session", () => {
  const DEVICE = "0123456789abcdef0123456789abcdef";
  const MESSAGE = "restored a Generation";

  afterEach(() => {
    vi.restoreAllMocks();
  });

  /** Collects what the object logs, and gives the restore lines among it. */
  function restoreLines(): () => unknown[] {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    return () =>
      log.mock.calls
        .map(([line]: unknown[]) => line)
        .filter((line) => typeof line === "object" && line !== null && "message" in line && line.message === MESSAGE);
  }

  /** Opens a file to restore into, as `flarefs history` does. */
  async function target(client: TestClient, path: string[], disposition: Disposition): Promise<{ id: bigint; handle: bigint }> {
    const opened = resultOf(
      await client.call({
        case: "open",
        value: { path, disposition, access: { write: true, delete: true }, share: { read: true } },
      }),
      "open",
    );
    return { id: opened.entry?.id ?? 0n, handle: opened.handle };
  }

  /** Makes every delete so far too long ago for a new file to take its history. */
  function endTunneling(): Promise<void> {
    return runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName("dev")), (_, state) => {
      state.storage.sql.exec("UPDATE tunnels SET left_ns = 0");
    });
  }

  it("logs a restore over an existing file, with who made it, and not the file's name or path", async () => {
    const lines = restoreLines();
    const a = await connect({}, toVolume("dev", "FlareFS dev", undefined, DEVICE));
    await a.call({ case: "hello", value: { protocolVersion: 1, machine: "desk-7", deviceId: DEVICE } });
    const folder = `secret-${crypto.randomUUID()}`;
    const { id } = await saveOne(a, folder, "Payroll 2026.DOCX", randomSalt());
    const into = await target(a, [folder, "Payroll 2026.DOCX"], Disposition.OPEN);
    expect(lines()).toEqual([]);
    resultOf(
      await a.call({ case: "restore", value: { ...into, baseGeneration: 2n, historyId: id, fromId: id, fromGeneration: 1n } }),
      "restore",
    );
    expect(lines()).toEqual([
      {
        message: MESSAGE,
        volume: "dev",
        principal: TEST_PRINCIPAL,
        device: DEVICE,
        machine: "desk-7",
        into: "existing file",
        file: Number(id),
        generation: 3,
        superseded: 2,
        from: `${String(id)}:1`,
        extension: "*.docx",
      },
    ]);
    expect(JSON.stringify(lines())).not.toMatch(/payroll|secret/i);
    a.close();
  });

  it.each([
    { what: "beside an existing file", deleted: false, tunnels: false, beside: true, into: "another file" },
    { what: "of a deleted file to its old path", deleted: true, tunnels: false, beside: false, into: "deleted file's old path" },
    { what: "of a deleted file beside its old path", deleted: true, tunnels: false, beside: true, into: "another file" },
    { what: "of a file deleted within 15 seconds to its old path", deleted: true, tunnels: true, beside: false, into: "deleted file's old path" },
    { what: "of a file deleted within 15 seconds beside its old path", deleted: true, tunnels: true, beside: true, into: "another file" },
  ])("logs a restore $what", async ({ deleted, tunnels, beside, into }) => {
    const lines = restoreLines();
    const a = await connect();
    await a.call(hello());
    const folder = `secret-${crypto.randomUUID()}`;
    const id = deleted
      ? await deleteOne(a, folder, "Payroll", randomSalt())
      : (await saveOne(a, folder, "Payroll", randomSalt())).id;
    if (!tunnels) {
      await endTunneling();
    }
    const made = await target(a, [folder, beside ? "Payroll (restored)" : "Payroll"], Disposition.CREATE);
    resultOf(
      await a.call({ case: "restore", value: { ...made, baseGeneration: 0n, historyId: id, fromId: id, fromGeneration: 1n } }),
      "restore",
    );
    expect(lines()).toEqual([
      {
        message: MESSAGE,
        volume: "dev",
        principal: TEST_PRINCIPAL,
        device: null,
        machine: "test-machine",
        into,
        file: Number(made.id),
        generation: 1,
        superseded: null,
        from: `${String(id)}:1`,
        extension: "*",
      },
    ]);
    expect(JSON.stringify(lines())).not.toMatch(/payroll|secret/i);
    a.close();
  });

  it("logs a restore by an earlier file's ID as over the file that has its history and content", async () => {
    const lines = restoreLines();
    const a = await connect();
    await a.call(hello());
    const folder = `secret-${crypto.randomUUID()}`;
    const old = await deleteOne(a, folder, "Payroll.xlsx", randomSalt());
    // Saved again within 15 seconds, as Office replaces a document.
    const { id } = await saveOne(a, folder, "Payroll.xlsx", randomSalt());
    const into = await target(a, [folder, "Payroll.xlsx"], Disposition.OPEN);
    resultOf(
      await a.call({ case: "restore", value: { ...into, baseGeneration: 2n, historyId: old, fromId: old, fromGeneration: 1n } }),
      "restore",
    );
    expect(lines()).toMatchObject([
      { into: "existing file", file: Number(id), generation: 3, superseded: 2, from: `${String(old)}:1`, extension: "*.xlsx" },
    ]);
    a.close();
  });

  it("logs a restore into a new file as another file's, though it took a name the file left moments ago", async () => {
    const lines = restoreLines();
    const a = await connect();
    await a.call(hello());
    const folder = `secret-${crypto.randomUUID()}`;
    const { id } = await saveOne(a, folder, "Payroll.docx", randomSalt());
    const old = await target(a, [folder, "Payroll.docx"], Disposition.OPEN);
    resultOf(await a.call({ case: "rename", value: { ...old, to: [folder, "Payroll old.docx"], replace: false } }), "rename");
    const made = await target(a, [folder, "Payroll.docx"], Disposition.CREATE);
    resultOf(
      await a.call({ case: "restore", value: { ...made, baseGeneration: 0n, historyId: id, fromId: id, fromGeneration: 1n } }),
      "restore",
    );
    expect(lines()).toMatchObject([{ into: "another file", file: Number(made.id), generation: 1, superseded: null }]);
    a.close();
  });

  it.each([
    { what: "renamed as another file's", moves: [["", "Payroll old.docx"]], into: "another file" },
    { what: "moved to another folder as another file's", moves: [["-2", "Payroll.docx"]], into: "another file" },
    { what: "renamed and back as to the deleted file's old path", moves: [["", "Payroll old.docx"], ["", "Payroll.docx"]], into: "deleted file's old path" },
  ])("logs a restore into a new file that took a deleted file's history and was $what", async ({ moves, into }) => {
    const lines = restoreLines();
    const a = await connect();
    await a.call(hello());
    const folder = `secret-${crypto.randomUUID()}`;
    const id = await deleteOne(a, folder, "Payroll.docx", randomSalt());
    const made = await target(a, [folder, "Payroll.docx"], Disposition.CREATE);
    await saveOne(a, `${folder}-2`, "other", randomSalt());
    for (const [suffix, name] of moves) {
      resultOf(await a.call({ case: "rename", value: { ...made, to: [`${folder}${suffix ?? ""}`, name ?? ""], replace: false } }), "rename");
    }
    resultOf(
      await a.call({ case: "restore", value: { ...made, baseGeneration: 0n, historyId: id, fromId: id, fromGeneration: 1n } }),
      "restore",
    );
    expect(lines()).toMatchObject([{ into, file: Number(made.id), generation: 1, superseded: null }]);
    a.close();
  });

  it.each([
    { name: "Dr. Smith payroll", extension: "*" },
    { name: "payroll.smith-2026", extension: "*" },
    { name: "payroll.müller", extension: "*" },
    { name: "payroll.abcdefghijk", extension: "*" },
    { name: "payroll.ABCDEFGH10", extension: "*.abcdefgh10" },
    { name: "payroll.tar.7z", extension: "*.7z" },
    { name: ".profile", extension: "*" },
    { name: "app.sqlite-wal", extension: "*.sqlite-wal" },
    // A short part of a name can't be told from an extension.
    { name: "payroll.smith", extension: "*.smith" },
  ])("logs $extension for a file named $name", async ({ name, extension }) => {
    const lines = restoreLines();
    const a = await connect();
    await a.call(hello());
    const folder = `secret-${crypto.randomUUID()}`;
    const { id } = await saveOne(a, folder, name, randomSalt());
    const into = await target(a, [folder, name], Disposition.OPEN);
    resultOf(
      await a.call({ case: "restore", value: { ...into, baseGeneration: 2n, historyId: id, fromId: id, fromGeneration: 1n } }),
      "restore",
    );
    expect(lines()).toMatchObject([{ file: Number(id), extension }]);
    a.close();
  });

  it("logs nothing for a refused restore", async () => {
    const lines = restoreLines();
    const a = await connect();
    await a.call(hello());
    const folder = `secret-${crypto.randomUUID()}`;
    const { id } = await saveOne(a, folder, "Payroll.docx", randomSalt());
    const into = await target(a, [folder, "Payroll.docx"], Disposition.OPEN);
    const stale = await a.call({ case: "restore", value: { ...into, baseGeneration: 1n, historyId: id, fromId: id, fromGeneration: 1n } });
    expect(resultOf(stale, "error").code).toBe(Code.STALE_GENERATION);
    const unkept = await a.call({ case: "restore", value: { ...into, baseGeneration: 2n, historyId: id, fromId: id, fromGeneration: 9n } });
    expect(resultOf(unkept, "error").code).toBe(Code.NOT_FOUND);
    expect(lines()).toEqual([]);
    a.close();
  });

  it("logs nothing for a restore undone because it would pass the Volume's size", async () => {
    const lines = restoreLines();
    const a = await connect();
    await a.call(hello());
    const folder = `secret-${crypto.randomUUID()}`;
    const { id } = await saveOne(a, folder, "Payroll.docx", randomSalt());
    const full = await connect({}, toVolume("dev", "FlareFS dev", 1));
    await full.call(hello());
    const made = await target(full, [folder, "Payroll (restored).docx"], Disposition.CREATE);
    const refused = await full.call({ case: "restore", value: { ...made, baseGeneration: 0n, historyId: id, fromId: id, fromGeneration: 1n } });
    expect(resultOf(refused, "error").code).toBe(Code.NO_SPACE);
    expect(lines()).toEqual([]);
    full.close();
    a.close();
  });
});

describe("deletes of files open without a name", () => {
  it("keeps the first record when a Delete pending file is POSIX-deleted and then closed", async () => {
    const result = await inVolume((sql) => {
      const file = openAt(sql, ["doc"], NOW);
      save(sql, file, 1, NOW);
      setDelete(sql, { session: "a", id: file.entry.id, handle: file.handle, deletePending: true }, NOW + seconds(1));
      remove(sql, ROOT, "doc", NOW + seconds(2));
      release(sql, "a", file.handle, NOW + seconds(30));
      return { id: file.entry.id, departed: departed(sql) };
    });
    expect(result.departed).toEqual([{ lineage: result.id, ino: result.id, path: "doc", deleted: NOW + seconds(2) }]);
  });

  it("records a delete whose history only an earlier file, open without a name, still holds", async () => {
    const result = await inVolume((sql) => {
      const a = openAt(sql, ["doc"], NOW);
      remove(sql, ROOT, "doc", NOW + seconds(1));
      const b = write(sql, ["doc"], [], NOW + seconds(2));
      save(sql, a, 1, NOW + seconds(3));
      remove(sql, ROOT, "doc", NOW + seconds(4));
      release(sql, "a", a.handle, NOW + seconds(5));
      return { a: a.entry.id, b: b.id, departed: departed(sql) };
    });
    expect(result.departed).toEqual([{ lineage: result.a, ino: result.b, path: "doc", deleted: NOW + seconds(4) }]);
  });

  it("keeps a record while another file open without a name holds its history", async () => {
    const result = await inVolume((sql) => {
      const a = openAt(sql, ["doc"], NOW);
      remove(sql, ROOT, "doc", NOW + seconds(1));
      write(sql, ["doc"], [], NOW + seconds(2));
      const b = openAt(sql, ["doc"], NOW + seconds(2));
      save(sql, a, 1, NOW + seconds(3));
      remove(sql, ROOT, "doc", NOW + seconds(4));
      release(sql, "a", b.handle, NOW + seconds(5));
      release(sql, "a", a.handle, NOW + seconds(6));
      return { a: a.entry.id, b: b.entry.id, departed: departed(sql) };
    });
    expect(result.departed).toEqual([{ lineage: result.a, ino: result.b, path: "doc", deleted: NOW + seconds(4) }]);
  });

  it("lists no record without history, and lets none take a place in a page", async () => {
    const listed = await inVolume((sql) => {
      write(sql, ["kept"], [1], NOW);
      remove(sql, ROOT, "kept", NOW + seconds(1));
      for (const name of ["e1", "e2"]) {
        openAt(sql, [name], NOW);
        remove(sql, ROOT, name, NOW + seconds(2));
      }
      return deletedFiles(sql, { prefix: [], limit: 1, afterDeletedNs: 0n, afterId: 0 });
    });
    expect(listed.files.map((f) => f.path)).toEqual([["kept"]]);
    expect(listed.more).toBe(false);
  });

  it("expires a deleted file's history 30 days after the delete while it's still open", async () => {
    const result = await inVolume((sql) => {
      const deleted = NOW - DELETED_KEPT_NS;
      const file = openAt(sql, ["doc"], deleted - seconds(10));
      save(sql, file, 1, deleted - seconds(10));
      remove(sql, ROOT, "doc", deleted);
      const count = expireAll(sql, NOW);
      return {
        count,
        kept: sql.exec("SELECT 1 FROM history").toArray().length,
        // The record stays until the file closes, but with nothing to restore, it isn't listed.
        recorded: departed(sql).length,
        listed: deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files,
      };
    });
    expect(result).toEqual({ count: 1, kept: 0, recorded: 1, listed: [] });
  });
});

describe("restoring by a last ID whose record tunneling removed", () => {
  it("restores by the ID of a deleted file that never had content of its own", async () => {
    const result = await inVolume((sql) => {
      const a = write(sql, ["doc"], [1], NOW).id;
      remove(sql, ROOT, "doc", NOW + seconds(1));
      // Recreated empty within 15 seconds, it inherits the history, then is deleted itself.
      const b = write(sql, ["doc"], [], NOW + seconds(2)).id;
      remove(sql, ROOT, "doc", NOW + seconds(3));
      const listed = deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files.map((f) => f.id);
      // Restored to its path within 15 seconds, the new file inherits the history at once.
      const c = openAt(sql, ["doc"], NOW + seconds(4), { disposition: Disposition.CREATE });
      const { entry } = restore(
        sql,
        { session: "a", id: c.entry.id, handle: c.handle, baseGeneration: 0, historyId: b, fromId: a, fromGeneration: 1 },
        NOW + seconds(4),
      );
      return { b, listed, content: firstOf(sql, entry.id, entry.generation) };
    });
    expect(result.listed).toEqual([result.b]);
    expect(result.content).toBe(1);
  });

  /** Restores Generation 1 of the deleted file `id` into a new file at `name`, and says where it went. */
  function restoredAt(sql: SqlStorage, id: number, name: string, now: bigint): string {
    const made = openAt(sql, [name], now, { disposition: Disposition.CREATE });
    return restore(
      sql,
      { session: "a", id: made.entry.id, handle: made.handle, baseGeneration: 0, historyId: id, fromId: id, fromGeneration: 1 },
      now,
    ).into;
  }

  it("tells its old path after another file took the name and was deleted too", async () => {
    const into = await inVolume((sql) => {
      const a = write(sql, ["doc"], [1], NOW).id;
      remove(sql, ROOT, "doc", NOW + seconds(1));
      write(sql, ["doc"], [2], NOW + seconds(2));
      remove(sql, ROOT, "doc", NOW + seconds(3));
      return restoredAt(sql, a, "DOC", NOW + seconds(4));
    });
    expect(into).toBe("deleted file's old path");
  });

  it("tells its old path for a file first saved after its delete, while still open", async () => {
    const into = await inVolume((sql) => {
      const file = openAt(sql, ["doc"], NOW);
      remove(sql, ROOT, "doc", NOW + seconds(1));
      // The Generation its close captures has no name.
      save(sql, file, 1, NOW + seconds(2));
      release(sql, "a", file.handle, NOW + seconds(3));
      return restoredAt(sql, file.entry.id, "doc", NOW + seconds(4));
    });
    expect(into).toBe("deleted file's old path");
  });

  it.each([
    { name: "old", into: "another file" },
    { name: "new", into: "deleted file's old path" },
  ])("tells its old path from a name it had before, for a file emptied, renamed and deleted: $name", async ({ name, into }) => {
    const result = await inVolume((sql) => {
      const file = openAt(sql, ["old"], NOW);
      save(sql, file, 1, NOW);
      // Emptied, so its delete captures no Generation under its last name.
      openAt(sql, ["old"], NOW + seconds(1), { disposition: Disposition.OVERWRITE });
      rename(sql, { session: "a", id: file.entry.id, handle: file.handle, to: ["new"], replace: false }, NOW + seconds(2));
      remove(sql, ROOT, "new", NOW + seconds(3));
      releaseSession(sql, "a", NOW + seconds(3));
      return restoredAt(sql, file.entry.id, name, NOW + seconds(4));
    });
    expect(result).toBe(into);
  });
});

describe("deleted files' records across expiry and tunnel cleanup", () => {
  it("expires again at once what a file's close captures after its deleted history expired", async () => {
    const result = await inVolume((sql) => {
      const deleted = NOW - DELETED_KEPT_NS;
      const file = openAt(sql, ["doc"], deleted - seconds(10));
      save(sql, file, 1, deleted - seconds(10));
      remove(sql, ROOT, "doc", deleted);
      const first = expireAll(sql, NOW);
      release(sql, "a", file.handle, NOW + seconds(1));
      const second = expireAll(sql, NOW + seconds(2));
      return { first, second, kept: sql.exec("SELECT 1 FROM history").toArray().length, departed: departed(sql) };
    });
    expect(result).toEqual({ first: 1, second: 1, kept: 0, departed: [] });
  });

  it("restores by a last ID whose record tunneling removed, after another delete cleans up old tunnels", async () => {
    const result = await inVolume((sql) => {
      write(sql, ["other"], [9], NOW);
      const a = write(sql, ["doc"], [1], NOW).id;
      remove(sql, ROOT, "doc", NOW + seconds(1));
      const b = write(sql, ["doc"], [], NOW + seconds(2)).id;
      remove(sql, ROOT, "doc", NOW + seconds(3));
      const c = openAt(sql, ["doc"], NOW + seconds(14), { disposition: Disposition.CREATE });
      // Another delete, past 15 seconds after the last, between the CLI's Open and Restore.
      remove(sql, ROOT, "other", NOW + seconds(19));
      const { entry } = restore(
        sql,
        { session: "a", id: c.entry.id, handle: c.handle, baseGeneration: 0, historyId: b, fromId: a, fromGeneration: 1 },
        NOW + seconds(19),
      );
      return firstOf(sql, entry.id, entry.generation);
    });
    expect(result).toBe(1);
  });
});

/** The size of each Generation the history of `lineage` keeps, newest first. */
function keptSizes(sql: SqlStorage, lineage: number): number[] {
  return sql
    .exec<{ size: number }>("SELECT size FROM history WHERE lineage = ? ORDER BY superseded_ns DESC, generation DESC", lineage)
    .toArray()
    .map((r) => r.size);
}

/** Every deleted file in the Volume, as the first page lists them. */
function listedAll(sql: SqlStorage): { id: number; path: string; size: number; generation: number }[] {
  return deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files.map((f) => ({
    id: f.id,
    path: f.path.join("/"),
    size: f.kind === "file" ? f.newest.size : -1,
    generation: f.kind === "file" ? f.newest.generation : -1,
  }));
}

describe("deleted empty files", () => {
  it.each([
    { name: "a POSIX delete", del: (sql: SqlStorage, now: bigint) => { remove(sql, ROOT, "marker", now); } },
    {
      name: "a classic delete",
      del: (sql: SqlStorage, now: bigint) => {
        const file = openAt(sql, ["marker"], now);
        setDelete(sql, { session: "a", id: file.entry.id, handle: file.handle, deletePending: true }, now);
        release(sql, "a", file.handle, now);
      },
    },
  ])("lists one deleted by $name, and restores it to its path", async ({ del }) => {
    const result = await inVolume((sql) => {
      const id = write(sql, ["marker"], [], NOW).id;
      del(sql, NOW + seconds(1));
      const listed = listedAll(sql);
      const later = NOW + NS_PER_DAY;
      const file = openAt(sql, ["marker"], later, { disposition: Disposition.CREATE });
      const restored = restore(
        sql,
        { session: "a", id: file.entry.id, handle: file.handle, baseGeneration: 0, historyId: id, fromId: id, fromGeneration: 0, created: true },
        later,
      );
      return { id, listed, restored, lineage: lineageOf(sql, file.entry.id), after: listedAll(sql) };
    });
    expect(result.listed).toEqual([{ id: result.id, path: "marker", size: 0, generation: 0 }]);
    expect(result.restored.into).toBe("deleted file's old path");
    expect(result.restored.entry).toMatchObject({ generation: 1, size: 0, createdNs: NOW, writtenNs: NOW });
    expect(result.lineage).toBe(result.id);
    expect(result.after).toEqual([]);
  });

  it("expires its record 30 days after the delete, with its history", async () => {
    const result = await inVolume((sql) => {
      const deleted = NOW - DELETED_KEPT_NS;
      write(sql, ["marker"], [], deleted - seconds(1));
      remove(sql, ROOT, "marker", deleted);
      const early = expireAll(sql, NOW - seconds(1));
      const listedEarly = listedAll(sql).length;
      const late = expireAll(sql, NOW);
      return { early, listedEarly, late, kept: sql.exec("SELECT 1 FROM history").toArray().length, departed: departed(sql) };
    });
    expect(result).toEqual({ early: 0, listedEarly: 1, late: 1, kept: 0, departed: [] });
  });

  it("lists a file emptied before its delete once, with its last content", async () => {
    const result = await inVolume((sql) => {
      const id = write(sql, ["doc"], [1], NOW).id;
      const emptied = openAt(sql, ["doc"], NOW + seconds(1), { disposition: Disposition.OVERWRITE });
      release(sql, "a", emptied.handle, NOW + seconds(1));
      remove(sql, ROOT, "doc", NOW + seconds(2));
      return { id, listed: listedAll(sql), sizes: keptSizes(sql, id) };
    });
    expect(result.listed).toEqual([{ id: result.id, path: "doc", size: 100, generation: 1 }]);
    expect(result.sizes).toEqual([100]);
  });

  it.each([
    {
      name: "a classic rename",
      replace: (sql: SqlStorage, now: bigint) => {
        const temp = write(sql, ["doc.tmp"], [2], now);
        const file = openAt(sql, ["doc.tmp"], now);
        rename(sql, { session: "a", id: temp.id, handle: file.handle, to: ["doc"], replace: true }, now);
        release(sql, "a", file.handle, now);
      },
    },
    {
      name: "a POSIX rename",
      replace: (sql: SqlStorage, now: bigint) => {
        write(sql, ["doc.tmp"], [2], now);
        posixRename(sql, { session: "a", folder: ROOT, name: "doc.tmp", toFolder: ROOT, toName: "doc" }, now);
      },
    },
    {
      name: "an Office save that renames it away, renames a new file to its name and deletes it",
      replace: (sql: SqlStorage, now: bigint) => {
        write(sql, ["~WRL0002.tmp"], [2], now);
        posixRename(sql, { session: "a", folder: ROOT, name: "doc", toFolder: ROOT, toName: "~WRD0001.tmp" }, now);
        posixRename(sql, { session: "a", folder: ROOT, name: "~WRL0002.tmp", toFolder: ROOT, toName: "doc" }, now);
        remove(sql, ROOT, "~WRD0001.tmp", now);
      },
    },
    {
      name: "a POSIX rename while the empty file is open",
      replace: (sql: SqlStorage, now: bigint) => {
        const held = openAt(sql, ["doc"], now);
        write(sql, ["doc.tmp"], [2], now);
        posixRename(sql, { session: "a", folder: ROOT, name: "doc.tmp", toFolder: ROOT, toName: "doc" }, now);
        release(sql, "a", held.handle, now + seconds(30));
      },
    },
  ])("doesn't record an empty file replaced by $name", async ({ replace }) => {
    const result = await inVolume((sql) => {
      write(sql, ["doc"], [], NOW);
      replace(sql, NOW + seconds(1));
      return { departed: departed(sql), empty: sql.exec("SELECT 1 FROM history WHERE size = 0").toArray().length };
    });
    expect(result).toEqual({ departed: [], empty: 0 });
  });

  it("captures no empty Generation that a create or an overwrite at Open makes, as the file is saved and deleted", async () => {
    const result = await inVolume((sql) => {
      const id = write(sql, ["doc"], [1], NOW).id;
      const over = openAt(sql, ["doc"], NOW + seconds(1), { disposition: Disposition.OVERWRITE });
      save(sql, over, 2, NOW + seconds(2));
      release(sql, "a", over.handle, NOW + seconds(2));
      remove(sql, ROOT, "doc", NOW + seconds(3));
      return { listed: listedAll(sql), sizes: keptSizes(sql, id) };
    });
    expect(result.sizes).toEqual([100, 100]);
    expect(result.listed).toHaveLength(1);
  });

  it("lists a file POSIX-deleted while open and empty, then saved, once with its content", async () => {
    const result = await inVolume((sql) => {
      const file = openAt(sql, ["doc"], NOW);
      remove(sql, ROOT, "doc", NOW + seconds(1));
      save(sql, file, 1, NOW + seconds(2));
      release(sql, "a", file.handle, NOW + seconds(3));
      return { id: file.entry.id, listed: listedAll(sql), sizes: keptSizes(sql, file.entry.id) };
    });
    expect(result.listed).toEqual([{ id: result.id, path: "doc", size: 100, generation: 1 }]);
    expect(result.sizes).toEqual([100]);
  });

  it.each([
    { name: "the replaced file closes first", replacedFirst: true },
    { name: "the deleted file closes first", replacedFirst: false },
  ])("captures only the deleted file's empty Generation, not that of the empty file it replaced, when $name", async ({ replacedFirst }) => {
    const result = await inVolume((sql) => {
      write(sql, ["doc"], [], NOW);
      write(sql, ["doc.tmp"], [], NOW);
      const replaced = openAt(sql, ["doc"], NOW);
      const deleted = openAt(sql, ["doc.tmp"], NOW);
      // The rename's file takes the replaced file's history, and is then deleted while open.
      posixRename(sql, { session: "a", folder: ROOT, name: "doc.tmp", toFolder: ROOT, toName: "doc" }, NOW + seconds(1));
      remove(sql, ROOT, "doc", NOW + seconds(2));
      const order = replacedFirst ? [replaced, deleted] : [deleted, replaced];
      for (const file of order) {
        release(sql, "a", file.handle, NOW + seconds(3));
      }
      return {
        deleted: deleted.entry.id,
        kept: sql.exec<{ ino: number }>("SELECT ino FROM history").toArray().map((r) => r.ino),
        listed: listedAll(sql).map((f) => f.id),
      };
    });
    expect(result.kept).toEqual([result.deleted]);
    expect(result.listed).toEqual([result.deleted]);
  });

  it("passes its history on to a file taking its name within 15 seconds", async () => {
    const result = await inVolume((sql) => {
      const id = write(sql, ["marker"], [], NOW).id;
      remove(sql, ROOT, "marker", NOW + seconds(1));
      const again = write(sql, ["marker"], [1], NOW + seconds(10));
      return { id, lineage: lineageOf(sql, again.id), departed: departed(sql), listed: listedAll(sql) };
    });
    expect(result.lineage).toBe(result.id);
    expect(result.departed).toEqual([]);
    expect(result.listed).toEqual([]);
  });
});

/** Marks the open file Delete pending through its Handle, in the Session that has it. */
function markDeleted(sql: SqlStorage, file: OpenResult, now: bigint, session = "a"): void {
  setDelete(sql, { session, id: file.entry.id, handle: file.handle, deletePending: true }, now);
}

/** Opens `path` as {@link openAt} does, in Session `session`, to read and delete, as only one Session can write a file. */
function openIn(sql: SqlStorage, session: string, path: string[], now: bigint, disposition = Disposition.OPEN): OpenResult {
  return open(
    sql,
    { session, path, disposition, want: Want.FILE, attributes: 0, access: READ | DELETE, share: ALL, posix: false },
    now,
  );
}

/** Rows that `act` reads and writes. */
function rowsOf(sql: SqlStorage, act: () => void): { read: number; written: number } {
  const cursors: SqlStorageCursor<Record<string, SqlStorageValue>>[] = [];
  const exec = sql.exec.bind(sql);
  const spy = vi.spyOn(sql, "exec").mockImplementation((query: string, ...bindings: unknown[]) => {
    const cursor = exec(query, ...bindings);
    cursors.push(cursor);
    return cursor;
  });
  act();
  spy.mockRestore();
  return cursors.reduce((n, c) => ({ read: n.read + c.rowsRead, written: n.written + c.rowsWritten }), { read: 0, written: 0 });
}

/** Rows that `act` writes. */
function rowsWrittenBy(sql: SqlStorage, act: () => void): number {
  return rowsOf(sql, act).written;
}

describe("deleting a file that was never saved", () => {
  /** What's left of the deletes that `act` makes. */
  async function left(act: (sql: SqlStorage) => void): Promise<{ listed: string[]; records: number; history: number; names: number }> {
    return inVolume((sql) => {
      act(sql);
      return {
        listed: listedAll(sql).map((f) => `${f.path} ${String(f.size)}`),
        records: departed(sql).length,
        history: sql.exec("SELECT 1 FROM history").toArray().length,
        names: sql.exec("SELECT 1 FROM names_left").toArray().length,
      };
    });
  }

  const at = (n: number): bigint => NOW + seconds(n);

  it.each<{ name: string; act: (sql: SqlStorage) => void }>([
    {
      name: "through the open that created it",
      act: (sql) => {
        const file = openAt(sql, ["temp"], NOW);
        markDeleted(sql, file, at(1));
        release(sql, "a", file.handle, at(2));
      },
    },
    {
      name: "on Linux while the program that created it has it open",
      act: (sql) => {
        const file = openAt(sql, ["temp"], NOW);
        remove(sql, ROOT, "temp", at(1));
        release(sql, "a", file.handle, at(2));
      },
    },
    {
      name: "after another Session opened it and closed it first",
      act: (sql) => {
        const file = openAt(sql, ["temp"], NOW);
        const other = openIn(sql, "b", ["temp"], at(1));
        markDeleted(sql, file, at(2));
        release(sql, "b", other.handle, at(3));
        release(sql, "a", file.handle, at(4));
      },
    },
    {
      name: "after it was renamed",
      act: (sql) => {
        const file = openAt(sql, ["temp"], NOW);
        rename(sql, { session: "a", id: file.entry.id, handle: file.handle, to: ["temp2"], replace: false }, at(1));
        markDeleted(sql, file, at(2));
        release(sql, "a", file.handle, at(3));
      },
    },
    {
      name: "after it was renamed, on Linux",
      act: (sql) => {
        const file = openAt(sql, ["temp"], NOW);
        posixRename(sql, { session: "a", folder: ROOT, name: "temp", toFolder: ROOT, toName: "temp2" }, at(1));
        remove(sql, ROOT, "temp2", at(2));
        release(sql, "a", file.handle, at(3));
      },
    },
    {
      name: "after its attributes were changed",
      act: (sql) => {
        const file = openAt(sql, ["temp"], NOW);
        setInfo(sql, { id: file.entry.id, attributes: 0x2 }, at(1));
        markDeleted(sql, file, at(2));
        release(sql, "a", file.handle, at(3));
      },
    },
    {
      name: "as its Session's grace runs out after the delete was asked for",
      act: (sql) => {
        const file = openAt(sql, ["temp"], NOW);
        markDeleted(sql, file, at(1));
        releaseSession(sql, "a", at(60));
      },
    },
  ])("leaves nothing when it's deleted $name", async ({ act }) => {
    expect(await left(act)).toEqual({ listed: [], records: 0, history: 0, names: 0 });
  });

  it.each<{ name: string; act: (sql: SqlStorage) => void; listed: string }>([
    {
      name: "that's saved before its last close, though deleted while open",
      act: (sql) => {
        const file = openAt(sql, ["doc"], NOW);
        remove(sql, ROOT, "doc", at(1));
        save(sql, file, 1, at(2));
        release(sql, "a", file.handle, at(3));
      },
      listed: "doc 100",
    },
    {
      name: "that's saved empty",
      act: (sql) => {
        const file = openAt(sql, ["doc"], NOW);
        commit(sql, { session: "a", id: file.entry.id, handle: file.handle, baseGeneration: 0, size: 0, extents: [] }, at(1));
        markDeleted(sql, file, at(2));
        release(sql, "a", file.handle, at(3));
      },
      listed: "doc 0",
    },
    {
      name: "that's closed, then deleted moments later",
      act: (sql) => {
        write(sql, ["doc"], [], NOW);
        const file = openAt(sql, ["doc"], at(1));
        markDeleted(sql, file, at(1));
        release(sql, "a", file.handle, at(1));
      },
      listed: "doc 0",
    },
    {
      name: "that's overwritten at a second open",
      act: (sql) => {
        const file = openAt(sql, ["doc"], NOW);
        const second = openAt(sql, ["doc"], at(1), { disposition: Disposition.OVERWRITE });
        markDeleted(sql, file, at(2));
        release(sql, "a", second.handle, at(3));
        release(sql, "a", file.handle, at(4));
      },
      listed: "doc 0",
    },
    {
      name: "that another Session closes last",
      act: (sql) => {
        const file = openAt(sql, ["doc"], NOW);
        const other = openIn(sql, "b", ["doc"], at(1));
        markDeleted(sql, file, at(2));
        release(sql, "a", file.handle, at(3));
        release(sql, "b", other.handle, at(4));
      },
      listed: "doc 0",
    },
    {
      name: "that a new Session opens again and deletes, as its first was lost",
      act: (sql) => {
        openAt(sql, ["doc"], NOW);
        releaseSession(sql, "a", at(60));
        const again = openIn(sql, "b", ["doc"], at(61), Disposition.OPEN_IF);
        markDeleted(sql, again, at(62), "b");
        release(sql, "b", again.handle, at(63));
      },
      listed: "doc 0",
    },
  ])("records a file $name", async ({ act, listed }) => {
    expect(await left(act)).toEqual({ listed: [listed], records: 1, history: 1, names: 0 });
  });

  /** Creates a file at `name` for a restore of Generation 77 of the file `id`, which is refused, and removes it as the client does. */
  function refusedRestore(sql: SqlStorage, id: number, name: string, now: bigint): void {
    const made = openAt(sql, [name], now, { disposition: Disposition.CREATE });
    expect(() =>
      restore(
        sql,
        { session: "a", id: made.entry.id, handle: made.handle, baseGeneration: 0, historyId: id, fromId: id, fromGeneration: 77, created: true },
        now,
      ),
    ).toThrow(Refusal);
    markDeleted(sql, made, now + seconds(1));
    release(sql, "a", made.handle, now + seconds(1));
  }

  it.each([
    { name: "beside it", target: "doc (restored)", after: NS_PER_DAY },
    { name: "to its own path a day after the delete", target: "doc", after: NS_PER_DAY },
    { name: "to its own path within 15 seconds, when the new file takes over its history", target: "doc", after: seconds(5) },
  ])("leaves a deleted file's history and record as they were after a refused restore $name", async ({ target, after }) => {
    const result = await inVolume((sql) => {
      sql.exec("INSERT INTO sessions (session, principal, machine, connected) VALUES ('b', 'ben@example.com', 'desk-2', 1)");
      const id = write(sql, ["doc"], [1], NOW).id;
      unlink(sql, { session: "b", folder: ROOT, name: "doc", isFolder: false }, at(1));
      const state = (): unknown => ({
        listed: deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files,
        history: sql.exec("SELECT * FROM history").toArray(),
        departed: sql.exec("SELECT * FROM departed").toArray(),
      });
      const before = state();
      refusedRestore(sql, id, target, at(1) + after);
      return { id, before, after: state(), listed: listedAll(sql) };
    });
    expect(result.after).toEqual(result.before);
    expect(result.listed).toEqual([{ id: result.id, path: "doc", size: 100, generation: 1 }]);
  });

  it.each<{ name: string; act: (sql: SqlStorage) => void }>([
    {
      name: "is deleted on Linux while it's open",
      act: (sql) => {
        const file = openAt(sql, ["doc"], at(2));
        remove(sql, ROOT, "doc", at(3));
        release(sql, "a", file.handle, at(4));
      },
    },
    {
      name: "is renamed to it, not created at it",
      act: (sql) => {
        const file = openAt(sql, ["temp"], at(2));
        rename(sql, { session: "a", id: file.entry.id, handle: file.handle, to: ["doc"], replace: false }, at(3));
        markDeleted(sql, file, at(4));
        release(sql, "a", file.handle, at(5));
      },
    },
  ])("gives back the record of the deleted file whose name it took when it $name", async ({ act }) => {
    const result = await inVolume((sql) => {
      const id = write(sql, ["doc"], [1], NOW).id;
      remove(sql, ROOT, "doc", at(1));
      act(sql);
      return { id, departed: departed(sql), sizes: keptSizes(sql, id) };
    });
    expect(result.departed).toEqual([{ lineage: result.id, ino: result.id, path: "doc", deleted: at(1) }]);
    expect(result.sizes).toEqual([100]);
  });

  it.each([
    { name: "the first closes before the second is deleted", removedAt: 6, closes: [5, 7] },
    { name: "the first closes after the second is deleted", removedAt: 5, closes: [6, 7] },
    { name: "the second closes first", removedAt: 5, closes: [7, 6] },
  ])("gives back the record of the deleted file whose name two took in turn, on Linux while both are open, when $name", async ({ removedAt, closes }) => {
    const result = await inVolume((sql) => {
      const id = write(sql, ["doc"], [1], NOW).id;
      remove(sql, ROOT, "doc", at(1));
      const first = openAt(sql, ["doc"], at(2));
      remove(sql, ROOT, "doc", at(3));
      const second = openAt(sql, ["doc"], at(4));
      for (let n = 5; n <= 7; n++) {
        if (n === removedAt) {
          remove(sql, ROOT, "doc", at(n));
        } else {
          release(sql, "a", (n === closes[0] ? first : second).handle, at(n));
        }
      }
      return { id, departed: departed(sql) };
    });
    expect(result.departed).toEqual([{ lineage: result.id, ino: result.id, path: "doc", deleted: at(1) }]);
  });

  it("removes the names it left without reading those other files left", async () => {
    const result = await inVolume((sql) => {
      const cost = (path: string): number => {
        const file = openAt(sql, [path], NOW);
        for (const [n, to] of [`${path}2`, `${path}3`].entries()) {
          rename(sql, { session: "a", id: file.entry.id, handle: file.handle, to: [to], replace: false }, at(n + 1));
        }
        markDeleted(sql, file, at(50));
        return rowsOf(sql, () => { release(sql, "a", file.handle, at(50)); }).read;
      };
      const alone = cost("a");
      sql.exec(
        `WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 500)
         INSERT INTO names_left (left_ns, ino, parent, name) SELECT CAST(? AS INTEGER) + i, 1000 + i, 1, 'x' FROM n`,
        NOW.toString(),
      );
      return { more: cost("b") - alone, left: sql.exec("SELECT 1 FROM names_left").toArray().length };
    });
    expect(result.left).toBe(500);
    // Other rows can differ by a few, as each file's leave a trace elsewhere.
    expect(result.more).toBeLessThan(10);
  });

  it("still records content that only its history holds", async () => {
    const result = await inVolume((sql) => {
      write(sql, ["doc"], [1], NOW);
      const temp = openAt(sql, ["temp"], at(1));
      // It takes the history of the file it replaces, whose own delete isn't recorded.
      rename(sql, { session: "a", id: temp.entry.id, handle: temp.handle, to: ["doc"], replace: true }, at(2));
      markDeleted(sql, temp, at(3));
      release(sql, "a", temp.handle, at(4));
      return listedAll(sql).map((f) => `${f.path} ${String(f.size)}`);
    });
    expect(result).toEqual(["doc 100"]);
  });

  it("records content saved to its name since, from when that was deleted, rather than the earlier delete", async () => {
    const result = await inVolume((sql) => {
      write(sql, ["doc"], [1], NOW);
      remove(sql, ROOT, "doc", at(1));
      const temp = openAt(sql, ["doc"], at(2));
      rename(sql, { session: "a", id: temp.entry.id, handle: temp.handle, to: ["temp"], replace: false }, at(3));
      write(sql, ["doc"], [2], at(4));
      remove(sql, ROOT, "doc", at(5));
      markDeleted(sql, temp, at(6));
      release(sql, "a", temp.handle, at(7));
      return departed(sql).map((d) => d.deleted);
    });
    expect(result).toEqual([at(7)]);
  });

  it("records content saved to its name since by a file that's still open, from the later delete", async () => {
    const result = await inVolume((sql) => {
      write(sql, ["doc"], [1], NOW);
      remove(sql, ROOT, "doc", at(1));
      const temp = openAt(sql, ["doc"], at(2));
      rename(sql, { session: "a", id: temp.entry.id, handle: temp.handle, to: ["temp"], replace: false }, at(3));
      const second = openAt(sql, ["doc"], at(4));
      remove(sql, ROOT, "doc", at(5));
      save(sql, second, 2, at(6));
      markDeleted(sql, temp, at(7));
      release(sql, "a", temp.handle, at(8));
      release(sql, "a", second.handle, at(9));
      return departed(sql).map((d) => d.deleted);
    });
    expect(result).toEqual([at(8)]);
  });

  it("still lists an empty file that was saved, and closed after another file took its name", async () => {
    const result = await inVolume((sql) => {
      write(sql, ["doc"], [], NOW);
      const saved = openAt(sql, ["doc"], NOW);
      commit(sql, { session: "a", id: saved.entry.id, handle: saved.handle, baseGeneration: 0, size: 0, extents: [] }, NOW);
      remove(sql, ROOT, "doc", at(1));
      const temp = openAt(sql, ["doc"], at(2));
      release(sql, "a", saved.handle, at(3));
      markDeleted(sql, temp, at(4));
      release(sql, "a", temp.handle, at(4));
      return listedAll(sql).map((f) => `${f.path} ${String(f.size)}`);
    });
    expect(result).toEqual(["doc 0"]);
  });

  it("writes 7 rows fewer than for one closed first, 5 fewer on Linux while it's open, and creating a file writes no more", async () => {
    const result = await inVolume((sql) => {
      const log = (): number => sql.exec<{ n: number }>("SELECT COUNT(*) AS n FROM changes").one().n;
      /** Rows written for one file's delete, its expiry, and the removal of what they log. */
      const cost = (del: () => void): number => {
        const logged = log();
        const deleting = rowsWrittenBy(sql, del);
        const expiry = rowsWrittenBy(sql, () => { expireAll(sql, NOW + 2n * DELETED_KEPT_NS); });
        return deleting + expiry + log() - logged;
      };
      const classic = (file: OpenResult): number =>
        cost(() => {
          markDeleted(sql, file, at(1));
          release(sql, "a", file.handle, at(1));
        });
      const posix = (file: OpenResult, name: string): number =>
        cost(() => {
          remove(sql, ROOT, name, at(1));
          release(sql, "a", file.handle, at(1));
        });
      const reopened = (name: string): OpenResult => {
        write(sql, [name], [], NOW);
        return openAt(sql, [name], NOW);
      };
      return {
        classic: classic(reopened("a")) - classic(openAt(sql, ["b"], NOW)),
        posix: posix(reopened("c"), "c") - posix(openAt(sql, ["d"], NOW), "d"),
        create: rowsWrittenBy(sql, () => { openAt(sql, ["e"], NOW); }),
      };
    });
    expect(result).toEqual({ classic: 7, posix: 5, create: 11 });
  });
});

const READONLY = 0x1;
const HIDDEN = 0x2;
const SYSTEM = 0x4;
const ARCHIVE = 0x20;
const TEMPORARY = 0x100;

describe("restoring attributes and times", () => {
  const WRITTEN = NOW - 300n * NS_PER_DAY;
  const CREATED = NOW - 400n * NS_PER_DAY;
  const LATER = NOW + NS_PER_DAY;

  /** Writes "doc" with Generations 1 and 2 (chunks 1 and 2), and gives it `attributes` and old times. */
  function made(sql: SqlStorage, attributes: number): number {
    const id = write(sql, ["doc"], [1, 2], NOW).id;
    setInfo(sql, { id, attributes, createdNs: CREATED, writtenNs: WRITTEN }, NOW);
    return id;
  }

  /** Restores Generation `generation` of file `from`, in the history of `historyId`, into `path` opened with `disposition`. */
  function restoreTo(
    sql: SqlStorage,
    path: string[],
    disposition: Disposition,
    historyId: number,
    from: number,
    generation: number,
    created: boolean | undefined,
  ): Entry {
    const file = openAt(sql, path, LATER, { disposition, access: WRITE | DELETE });
    const { entry } = restore(
      sql,
      {
        session: "a",
        id: file.entry.id,
        handle: file.handle,
        baseGeneration: file.entry.generation,
        historyId,
        fromId: from,
        fromGeneration: generation,
        ...(created === undefined ? {} : { created }),
      },
      LATER,
    );
    release(sql, "a", file.handle, LATER);
    return entry;
  }

  it("brings a deleted file back to its path with read-only, hidden and system set, its content, and its times", async () => {
    const result = await inVolume((sql) => {
      const id = made(sql, HIDDEN | SYSTEM | READONLY | ARCHIVE);
      remove(sql, ROOT, "doc", NOW + seconds(1));
      const entry = restoreTo(sql, ["doc"], Disposition.CREATE, id, id, 2, true);
      return { entry, content: firstOf(sql, entry.id, entry.generation) };
    });
    expect(result.content).toBe(2);
    expect(result.entry.attributes & (READONLY | HIDDEN | SYSTEM | ARCHIVE)).toBe(READONLY | HIDDEN | SYSTEM | ARCHIVE);
    expect(result.entry).toMatchObject({ createdNs: CREATED, writtenNs: WRITTEN, changedNs: LATER });
  });

  it("puts the attributes on a file restored beside one, which keeps its own", async () => {
    const result = await inVolume((sql) => {
      const id = made(sql, HIDDEN);
      save(sql, openAt(sql, ["doc"], NOW + seconds(1)), 3, NOW + seconds(1));
      setInfo(sql, { id, attributes: ARCHIVE }, NOW + seconds(2));
      const beside = restoreTo(sql, ["doc (restored)"], Disposition.CREATE, id, id, 2, true);
      return { beside, doc: sql.exec<{ a: number }>("SELECT win_attrs AS a FROM inodes WHERE ino = ?", id).one().a };
    });
    expect(result.beside.attributes & HIDDEN).toBe(HIDDEN);
    expect(result.beside).toMatchObject({ createdNs: CREATED, writtenNs: WRITTEN });
    expect(result.doc & HIDDEN).toBe(0);
  });

  it.each([
    { name: "a file with content", empty: false },
    { name: "an empty file", empty: true },
  ])("leaves the attributes of $name restored over alone, and gives it the Generation's times", async ({ empty }) => {
    const result = await inVolume((sql) => {
      const id = made(sql, HIDDEN | SYSTEM);
      if (empty) {
        release(sql, "a", openAt(sql, ["doc"], NOW + seconds(1), { disposition: Disposition.OVERWRITE, access: WRITE }).handle, NOW + seconds(1));
      }
      setInfo(sql, { id, attributes: TEMPORARY }, NOW + seconds(2));
      // As the CLI asks: the file wasn't created for the restore.
      return restoreTo(sql, ["doc"], Disposition.OPEN, id, id, 1, false);
    });
    expect(result.attributes & (READONLY | HIDDEN | SYSTEM | TEMPORARY)).toBe(TEMPORARY);
    // Generation 1's, from before the times were changed.
    expect(result).toMatchObject({ createdNs: NOW, writtenNs: NOW, changedNs: LATER });
  });

  it("leaves the attributes of a file that has been saved to alone, even if the client says it created it", async () => {
    const result = await inVolume((sql) => {
      const id = made(sql, HIDDEN);
      remove(sql, ROOT, "doc", NOW + seconds(1));
      // An empty file at the path, saved to and emptied since it was made.
      write(sql, ["doc"], [5], NOW + seconds(30));
      release(sql, "a", openAt(sql, ["doc"], NOW + seconds(31), { disposition: Disposition.OVERWRITE, access: WRITE }).handle, NOW + seconds(31));
      return restoreTo(sql, ["doc"], Disposition.OPEN, id, id, 2, true);
    });
    expect(result.attributes & HIDDEN).toBe(0);
  });

  it("puts back no attributes for a client that doesn't say it created the file", async () => {
    const result = await inVolume((sql) => {
      const id = made(sql, HIDDEN | READONLY);
      remove(sql, ROOT, "doc", NOW + seconds(1));
      return restoreTo(sql, ["doc"], Disposition.CREATE, id, id, 2, undefined);
    });
    expect(result.attributes & (HIDDEN | READONLY)).toBe(0);
    expect(result).toMatchObject({ createdNs: CREATED, writtenNs: WRITTEN });
  });

  it("puts back no attributes for a Generation captured before history kept them", async () => {
    const result = await inVolume((sql) => {
      const id = made(sql, HIDDEN);
      remove(sql, ROOT, "doc", NOW + seconds(1));
      sql.exec("UPDATE history SET win_attrs = NULL");
      return restoreTo(sql, ["doc"], Disposition.CREATE, id, id, 2, true);
    });
    expect(result.attributes & HIDDEN).toBe(0);
    expect(result).toMatchObject({ createdNs: CREATED, writtenNs: WRITTEN });
  });

  it("records the attributes and times with each Generation captured", async () => {
    const rows = await inVolume((sql) => {
      const id = made(sql, HIDDEN | ARCHIVE);
      remove(sql, ROOT, "doc", NOW + seconds(1));
      return sql
        .exec<{ generation: number; win_attrs: number; btime: string; mtime: string; superseded: string }>(
          `SELECT generation, win_attrs, CAST(btime_ns AS TEXT) AS btime, CAST(mtime_ns AS TEXT) AS mtime,
             CAST(superseded_ns AS TEXT) AS superseded FROM history WHERE lineage = ? ORDER BY generation`,
          id,
        )
        .toArray();
    });
    expect(rows).toEqual([
      { generation: 1, win_attrs: ARCHIVE, btime: String(NOW), mtime: String(NOW), superseded: String(NOW) },
      { generation: 2, win_attrs: HIDDEN | ARCHIVE, btime: String(CREATED), mtime: String(WRITTEN), superseded: String(NOW + seconds(1)) },
    ]);
  });
});

/** A deleted folder as a listing that asks for folders gives it. */
function folderAt(sql: SqlStorage, path: string): Record<string, unknown> | undefined {
  const { files } = deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0, folders: true });
  const found = files.find((f) => f.kind === "folder" && f.path.join("/") === path);
  return found === undefined ? undefined : { ...found };
}

/** Deletes the empty folder `path`, as Windows does: it's marked, and goes with its last Handle. */
function removeClassic(sql: SqlStorage, path: string[], now: bigint): void {
  const folder = openAt(sql, path, now, { want: Want.FOLDER, access: DELETE });
  setDelete(sql, { session: "a", id: folder.entry.id, handle: folder.handle, deletePending: true }, now);
  release(sql, "a", folder.handle, now);
}

const EVERYTHING = { folders: true, limit: 0, prefix: [], afterDeletedNs: 0n, afterId: 0 };

describe("recording deleted folders", () => {
  it.each([
    { name: "a POSIX delete", removeFolder: (sql: SqlStorage, path: string[], parent: number, now: bigint) => { remove(sql, parent, path.at(-1) ?? "", now, true); } },
    { name: "a classic delete", removeFolder: (sql: SqlStorage, path: string[], _: number, now: bigint) => { removeClassic(sql, path, now); } },
  ])("records each folder of a tree $name removes, with its attributes and times", async ({ removeFolder }) => {
    const result = await inVolume((sql) => {
      const template = mkdir(sql, ["Template"], NOW);
      const sub = mkdir(sql, ["Template", "Drawings"], NOW);
      write(sql, ["Template", "Drawings", "a.dwg"], [1], NOW);
      setInfo(sql, { id: sub.id, attributes: HIDDEN, createdNs: 5n }, NOW);
      remove(sql, sub.id, "a.dwg", NOW + seconds(1));
      removeFolder(sql, ["Template", "Drawings"], template.id, NOW + seconds(2));
      removeFolder(sql, ["Template"], ROOT, NOW + seconds(3));
      return { template, sub, records: [folderAt(sql, "Template"), folderAt(sql, "Template/Drawings")] };
    });
    // Deleting what a folder held moved its written time.
    expect(result.records).toEqual([
      expect.objectContaining({ id: result.template.id, deletedNs: NOW + seconds(3), attributes: 0, createdNs: NOW, writtenNs: NOW + seconds(2) }),
      expect.objectContaining({ id: result.sub.id, deletedNs: NOW + seconds(2), attributes: HIDDEN, createdNs: 5n, writtenNs: NOW + seconds(1) }),
    ]);
  });

  it("keeps one record for a path, the newer, whatever the case of its names", async () => {
    const result = await inVolume((sql) => {
      mkdir(sql, ["Build"], NOW);
      remove(sql, ROOT, "Build", NOW + seconds(1), true);
      const again = mkdir(sql, ["BUILD"], NOW + seconds(2));
      remove(sql, ROOT, "BUILD", NOW + seconds(3), true);
      return { again, listed: deletedFiles(sql, EVERYTHING).files };
    });
    expect(result.listed).toHaveLength(1);
    expect(result.listed[0]).toMatchObject({ id: result.again.id, path: ["BUILD"], deletedNs: NOW + seconds(3) });
  });

  it("records nothing for an empty folder a rename replaces", async () => {
    const listed = await inVolume((sql) => {
      mkdir(sql, ["old"], NOW);
      mkdir(sql, ["new"], NOW);
      posixRename(sql, { session: "a", folder: ROOT, name: "new", toFolder: ROOT, toName: "old" }, NOW + seconds(1));
      return deletedFiles(sql, EVERYTHING).files;
    });
    expect(listed).toEqual([]);
  });

  it("removes a record 30 days after the delete, a batch at a time", async () => {
    const result = await inVolume((sql) => {
      for (const [i, name] of ["a", "b", "c"].entries()) {
        mkdir(sql, [name], NOW);
        remove(sql, ROOT, name, NOW + seconds(i), true);
      }
      const paths = (): string[] => deletedFiles(sql, EVERYTHING).files.map((f) => f.path.join("/"));
      const early = [expireFolders(sql, NOW + DELETED_KEPT_NS - 1n, 100, NOW), paths()];
      const first = [expireFolders(sql, NOW + DELETED_KEPT_NS + seconds(1), 1, NOW), paths().length];
      const rest = [expireFolders(sql, NOW + DELETED_KEPT_NS + seconds(1), 100, NOW), paths()];
      return { early, first, rest };
    });
    expect(result).toEqual({ early: [0, ["c", "b", "a"]], first: [1, 2], rest: [1, ["c"]] });
  });
});

describe("listing deleted folders", () => {
  /** Two files and two folders, deleted in pairs at the same moments. */
  function mixed(sql: SqlStorage): void {
    const folder = mkdir(sql, ["Site"], NOW);
    for (const name of ["one", "two"]) {
      write(sql, ["Site", `${name}.txt`], [1], NOW);
      mkdir(sql, ["Site", name], NOW);
    }
    for (const [i, name] of ["one", "two"].entries()) {
      remove(sql, folder.id, `${name}.txt`, NOW + seconds(1 + i));
      remove(sql, folder.id, name, NOW + seconds(1 + i), true);
    }
  }

  it("gives a client that doesn't ask for them the same listing as before", async () => {
    const listed = await inVolume((sql) => {
      mixed(sql);
      return pages(sql, [], 1);
    });
    expect(listed).toEqual([["Site/two.txt"], ["Site/one.txt"]]);
  });

  it.each([1, 2, 3])("gives each file and folder once, in order, %d to a page", async (limit) => {
    const listed = await inVolume((sql) => {
      mixed(sql);
      return pages(sql, ["site"], limit, true).flat();
    });
    // Deleted at the same moment, the folder has the higher ID.
    expect(listed).toEqual(["Site/two", "Site/two.txt", "Site/one", "Site/one.txt"]);
  });

  it("lists by whole names, the folder at the path among them", async () => {
    const listed = await inVolume((sql) => {
      for (const path of [["Docs"], ["Docs", "Old"], ["Docs2"]]) {
        mkdir(sql, path, NOW);
      }
      removeClassic(sql, ["Docs", "Old"], NOW + seconds(1));
      removeClassic(sql, ["Docs"], NOW + seconds(2));
      removeClassic(sql, ["Docs2"], NOW + seconds(3));
      return pages(sql, ["docs"], 100, true);
    });
    expect(listed).toEqual([["Docs", "Docs/Old"]]);
  });
});

describe("restoring deleted folders", () => {
  const LATER = NOW + 100n * seconds(1);

  /** Makes "A/B/C", gives each folder times and attributes of its own, and deletes all three. */
  function deleteTree(sql: SqlStorage): { a: number; b: number; c: number } {
    const [a, b, c] = [["A"], ["A", "B"], ["A", "B", "C"]].map((path) => mkdir(sql, path, NOW).id);
    if (a === undefined || b === undefined || c === undefined) {
      throw new Error("unreachable");
    }
    removeWith(sql, ["A", "B", "C"], c, 3n, 0x1 | HIDDEN);
    removeWith(sql, ["A", "B"], b, 2n, HIDDEN);
    removeWith(sql, ["A"], a, 1n, 0x4);
    return { a, b, c };
  }

  /** Deletes folder `path` just after giving it `attributes`, and times made from `n`. */
  function removeWith(sql: SqlStorage, path: string[], id: number, n: bigint, attributes: number): void {
    const parent = sql.exec<{ parent: number }>("SELECT parent FROM dirents WHERE ino = ?", id).one().parent;
    setInfo(sql, { id, attributes, createdNs: n * 10n, writtenNs: n * 100n }, NOW + seconds(Number(4n - n)));
    remove(sql, parent, path.at(-1) ?? "", NOW + seconds(Number(4n - n)), true);
  }

  function infoOf(sql: SqlStorage, path: string[]): { attributes: number; createdNs: bigint; writtenNs: bigint } {
    const { attributes, createdNs, writtenNs } = openAt(sql, path, LATER, { disposition: Disposition.OPEN, want: Want.FOLDER, access: 0 }).entry;
    return { attributes, createdNs, writtenNs };
  }

  const A = { attributes: 0x4, createdNs: 10n, writtenNs: 100n };
  const B = { attributes: HIDDEN, createdNs: 20n, writtenNs: 200n };
  const C = { attributes: 0x1 | HIDDEN, createdNs: 30n, writtenNs: 300n };

  it("makes the folder and those missing above it, each with its attributes and times, and drops their records", async () => {
    const result = await inVolume((sql) => {
      const { b } = deleteTree(sql);
      const made = restoreFolder(sql, "a", { kind: "deleted", id: b }, LATER);
      return { b, made, a: infoOf(sql, ["A"]), restored: infoOf(sql, ["A", "B"]), left: deletedFiles(sql, EVERYTHING).files.map((f) => f.path.join("/")) };
    });
    expect(result.a).toEqual(A);
    expect(result.restored).toEqual(B);
    expect(result.made.map((m) => [m.entry.name, m.from !== null])).toEqual([["A", true], ["B", true]]);
    expect(result.made[1]?.from).toBe(result.b);
    // What was in it doesn't come back.
    expect(result.left).toEqual(["A/B/C"]);
  });

  it("makes the folders missing from a path, a plain one where no delete is recorded, and changes none that's there", async () => {
    const result = await inVolume((sql) => {
      deleteTree(sql);
      const plain = mkdir(sql, ["a"], NOW + seconds(50));
      setInfo(sql, { id: plain.id, createdNs: 7n }, NOW + seconds(50));
      const path = ["A", "B", "C", "New"];
      const made = restoreFolder(sql, "a", { kind: "missing", path }, LATER);
      const again = restoreFolder(sql, "a", { kind: "missing", path }, LATER);
      return { made, again, there: infoOf(sql, ["A"]), b: infoOf(sql, ["A", "B"]), c: infoOf(sql, ["A", "B", "C"]), plain: infoOf(sql, path) };
    });
    expect(result.made.map((m) => [m.entry.name, m.from !== null])).toEqual([["B", true], ["C", true], ["New", false]]);
    expect(result.again).toEqual([]);
    expect(result.there).toMatchObject({ attributes: 0, createdNs: 7n });
    expect(result.b).toEqual(B);
    expect(result.c).toEqual(C);
    expect(result.plain).toEqual({ attributes: 0, createdNs: LATER, writtenNs: LATER });
  });

  it.each([
    { what: "a name a folder has", code: Code.EXISTS, setUp: (sql: SqlStorage) => mkdir(sql, ["A", "B"], LATER), id: "b" as const, parents: true },
    { what: "a name a file has", code: Code.EXISTS, setUp: (sql: SqlStorage) => write(sql, ["A", "B"], [1], LATER), id: "b" as const, parents: true },
    { what: "a path a file is on", code: Code.NOT_A_FOLDER, setUp: (sql: SqlStorage) => write(sql, ["A"], [1], LATER), id: "b" as const, parents: false },
    { what: "an ID no deleted folder had", code: Code.NOT_FOUND, setUp: () => undefined, id: null, parents: false },
  ])("refuses $what, and changes nothing", async ({ code, setUp, id, parents }) => {
    const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
    await runInDurableObject(stub, (_, { storage }) => {
      const { sql } = storage;
      const ids = deleteTree(sql);
      if (parents) {
        mkdir(sql, ["A"], LATER);
      }
      setUp(sql);
      const state = (): unknown => [
        sql.exec("SELECT ino, win_attrs, CAST(mtime_ns AS TEXT) AS mtime FROM inodes ORDER BY ino").toArray(),
        deletedFiles(sql, EVERYTHING).files,
      ];
      const before = state();
      let refused: unknown;
      try {
        // As the object runs each call.
        storage.transactionSync(() => restoreFolder(sql, "a", { kind: "deleted", id: id === null ? 9_999 : ids[id] }, LATER));
      } catch (err) {
        refused = err;
      }
      expect(refused).toBeInstanceOf(Refusal);
      expect(refused).toMatchObject({ code });
      expect(state()).toEqual(before);
    });
  });
});

describe("restoring deleted folders over a Session", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  async function deleteFolder(client: TestClient, folder: string, name: string): Promise<{ id: bigint; parent: bigint }> {
    const make = async (path: string[]): Promise<bigint> =>
      resultOf(await client.call({ case: "open", value: { path, disposition: Disposition.OPEN_IF, want: Want.FOLDER } }), "open").entry?.id ?? 0n;
    const parent = await make([folder]);
    const id = await make([folder, name]);
    resultOf(await client.call({ case: "setInfo", value: { id, attributes: HIDDEN, createdNs: 10n, writtenNs: 20n } }), "setInfo");
    resultOf(await client.call({ case: "unlink", value: { folder: parent, name, isFolder: true } }), "unlink");
    return { id, parent };
  }

  it("lists a folder only when asked, restores it by its ID, and logs who did, without its name or path", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const a = await connect();
    await a.call(hello());
    const folder = `secret-${crypto.randomUUID()}`;
    const { id, parent } = await deleteFolder(a, folder, "Payroll");
    const unasked = resultOf(await a.call({ case: "listDeleted", value: { path: [folder] } }), "listDeleted");
    expect(unasked.files).toEqual([]);
    const { files } = resultOf(await a.call({ case: "listDeleted", value: { path: [folder], folders: true } }), "listDeleted");
    expect(files).toHaveLength(1);
    expect(files[0]).toMatchObject({
      id, path: [folder, "Payroll"], principal: TEST_PRINCIPAL, machine: "test-machine", folder: { attributes: HIDDEN, createdNs: 10n, writtenNs: 20n },
    });
    expect(files[0]?.newest).toBeUndefined();

    const reply = await a.call({ case: "restoreFolder", value: { id } });
    const { folders } = resultOf(reply, "restoreFolder");
    expect(folders).toHaveLength(1);
    expect(folders[0]).toMatchObject({ recorded: true, entry: { parent, name: "Payroll", attributes: HIDDEN, createdNs: 10n, writtenNs: 20n } });
    // The caller isn't pushed its own changes, so it's told the folder above moved.
    expect(reply.folders.map((f) => f.id)).toEqual([parent]);
    const lines = log.mock.calls.map(([line]: unknown[]) => line).filter((line) => JSON.stringify(line).includes("restored a folder"));
    expect(lines).toEqual([
      {
        message: "restored a folder",
        volume: "dev",
        principal: TEST_PRINCIPAL,
        device: null,
        machine: "test-machine",
        folder: Number(folders[0]?.entry?.id),
        from: Number(id),
        asked: true,
      },
    ]);
    expect(JSON.stringify(lines)).not.toMatch(/payroll|secret/i);
    a.close();
  });

  it("refuses a name that's taken, keeps the record and logs nothing", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const a = await connect();
    await a.call(hello());
    const folder = `secret-${crypto.randomUUID()}`;
    const { id } = await deleteFolder(a, folder, "Payroll");
    await a.call({ case: "open", value: { path: [folder, "payroll"], disposition: Disposition.CREATE, want: Want.FILE } });
    expect(resultOf(await a.call({ case: "restoreFolder", value: { id } }), "error").code).toBe(Code.EXISTS);
    const both = await a.call({ case: "restoreFolder", value: { id, path: ["Docs"] } });
    expect(resultOf(both, "error").code).toBe(Code.INVALID_ARGUMENT);
    const { files } = resultOf(await a.call({ case: "listDeleted", value: { path: [folder], folders: true } }), "listDeleted");
    expect(files.map((f) => f.id)).toEqual([id]);
    expect(JSON.stringify(log.mock.calls)).not.toContain("restored a folder");
    a.close();
  });
});

describe("what recording a deleted folder costs", () => {
  it("is 5 rows written: one at the delete, three as it expires and that's logged, and one as the log row goes", async () => {
    const rows = await inVolume((sql) => {
      const written = (act: () => void): number => rowsWrittenBy(sql, act);
      const { id } = mkdir(sql, ["doc"], NOW);
      const record = { id, path: ["doc"], attributes: 0, createdNs: NOW, writtenNs: NOW, deletedNs: NOW, deletedBy: UNKNOWN };
      return {
        delete: written(() => { departFolder(sql, record); }),
        again: written(() => { departFolder(sql, { ...record, id: id + 1 }); }),
        expiry: written(() => { expireFolders(sql, NOW + DELETED_KEPT_NS, 10, NOW); }),
        log: written(() => { sql.exec("DELETE FROM changes WHERE seq = (SELECT MAX(seq) FROM changes)"); }),
      };
    });
    expect(rows).toEqual({ delete: 1, again: 3, expiry: 3, log: 1 });
  });
});
