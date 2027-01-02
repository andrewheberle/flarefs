import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it, vi } from "vitest";
import { Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { recordChunk } from "../src/volume/chunks";
import { currentOf, deletedFiles, generations, getExtents, restore } from "../src/volume/content";
import type { Extent } from "../src/volume/extents";
import { Phase } from "../src/volume/gc";
import { DELETED_KEPT_NS, NAMES_LEFT_KEPT_NS, listNamesLeft, type ChangedBy } from "../src/volume/history";
import { MIGRATIONS, migrate } from "../src/volume/schema";
import { openSession } from "../src/volume/sessions";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import { sweepBatch, type SweepStore } from "../src/volume/sweep";
import { ROOT, lookup, open, posixRename, release, rename, setDelete, unlink, type OpenResult } from "../src/volume/volume";
import { commit, createFile } from "./referencing";

const NS_PER_SECOND = 1_000_000_000n;
const NOW = 1_800_000_000n * NS_PER_SECOND;
const DAY = 24n * 60n * 60n * NS_PER_SECOND;

const ANA: ChangedBy = { principal: "ana@example.com", device: "0123456789abcdef0123456789abcdef", machine: "desk-1" };
/** The web app's Session names no Device. */
const BO: ChangedBy = { principal: "bo@example.com", device: null, machine: "Web" };
const UNKNOWN: ChangedBy = { principal: null, device: null, machine: null };

function inVolume<T>(fn: (sql: SqlStorage, storage: DurableObjectStorage) => T | Promise<T>): Promise<T> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, (_, { storage }) => fn(storage.sql, storage));
}

/** Opens a Session for `by`, returning its ID. */
function sessionFor(sql: SqlStorage, by: ChangedBy): string {
  return openSession(sql, { principal: by.principal ?? "", machine: by.machine ?? "", device: by.device, resumeHash: null });
}

/** A made-up chunk the Volume has, different for each `n`. */
function chunk(sql: SqlStorage, n: number): Extent {
  const sha256 = new Uint8Array(32);
  new DataView(sha256.buffer).setUint32(0, n);
  recordChunk(sql, sha256.toHex(), 100, NOW, true);
  return { sha256, length: 100 };
}

function openAt(sql: SqlStorage, session: string, path: string[], now: bigint, disposition = Disposition.OPEN_IF, want = Want.FILE): OpenResult {
  return open(sql, { session, path, disposition, want, attributes: 0, access: READ | WRITE | DELETE, share: ALL, posix: false }, now);
}

function save(sql: SqlStorage, session: string, file: OpenResult, n: number, now: bigint): void {
  const { generation } = sql.exec<{ generation: number }>("SELECT generation FROM inodes WHERE ino = ?", file.entry.id).one();
  commit(sql, { session, id: file.entry.id, handle: file.handle, baseGeneration: generation, size: 100, extents: [chunk(sql, n)] }, now);
}

/** Creates `path` in `session`, saves chunk `n` to it and closes it. */
function write(sql: SqlStorage, session: string, path: string[], n: number, now: bigint): number {
  const file = openAt(sql, session, path, now);
  save(sql, session, file, n, now);
  release(sql, session, file.handle, now);
  return file.entry.id;
}

/** When the Generation became its file's content, and who made it, as history gives them. */
function made(g: { readonly becameNs: bigint | null; readonly principal: string | null; readonly device: string | null; readonly machine: string | null }): unknown {
  return { becameNs: g.becameNs, by: { principal: g.principal, device: g.device, machine: g.machine } };
}

describe("when and who for each Generation", () => {
  it.each([
    { what: "a Device", by: ANA },
    { what: "no Device", by: BO },
  ])("records a Commit's, with $what, and keeps it in the history once it's superseded", async ({ by }) => {
    const result = await inVolume((sql) => {
      const a = sessionFor(sql, by);
      const b = sessionFor(sql, ANA);
      const id = write(sql, a, ["doc"], 1, NOW + 10n);
      const now = currentOf(sql, id);
      const content = getExtents(sql, id).made;
      write(sql, b, ["doc"], 2, NOW + 20n);
      return { now, content, history: generations(sql, id), after: getExtents(sql, id).made };
    });
    expect(result.now).toMatchObject({ generation: 1, supersededNs: 0n, becameNs: NOW + 10n, ...by });
    expect(result.content).toEqual({ becameNs: NOW + 10n, by });
    expect(result.history.map(made)).toEqual([{ becameNs: NOW + 10n, by }]);
    expect(result.after).toEqual({ becameNs: NOW + 20n, by: ANA });
  });

  it("records a create's empty Generation, which a delete keeps", async () => {
    const result = await inVolume((sql) => {
      const a = sessionFor(sql, BO);
      const file = openAt(sql, a, ["marker"], NOW + 10n);
      release(sql, a, file.handle, NOW + 10n);
      const created = currentOf(sql, file.entry.id);
      unlink(sql, { session: a, folder: ROOT, name: "marker", isFolder: false }, NOW + 20n);
      return { created, history: generations(sql, file.entry.id) };
    });
    expect(result.created).toMatchObject({ generation: 0, becameNs: NOW + 10n, ...BO });
    expect(result.history.map(made)).toEqual([{ becameNs: NOW + 10n, by: BO }]);
  });

  it.each([
    { what: "a Device", by: ANA },
    { what: "no Device", by: BO },
  ])("records an overwrite at Open, and a create with content, with $what", async ({ by }) => {
    const result = await inVolume((sql) => {
      const a = sessionFor(sql, ANA);
      const b = sessionFor(sql, by);
      const id = write(sql, a, ["doc"], 1, NOW);
      const overwritten = openAt(sql, b, ["doc"], NOW + 10n, Disposition.OVERWRITE_IF);
      release(sql, b, overwritten.handle, NOW + 10n);
      const created = createFile(sql, { session: b, path: ["new"], size: 100, extents: [chunk(sql, 2)] }, NOW + 20n);
      return { overwrite: getExtents(sql, id).made, created: getExtents(sql, created.id).made };
    });
    expect(result.overwrite).toEqual({ becameNs: NOW + 10n, by });
    expect(result.created).toEqual({ becameNs: NOW + 20n, by });
  });

  it.each([
    { what: "a Device", by: ANA },
    { what: "no Device", by: BO },
  ])("records a restore as made by the Session that restored it, at the restore, with $what", async ({ by }) => {
    const result = await inVolume((sql) => {
      const a = sessionFor(sql, BO);
      const b = sessionFor(sql, by);
      const id = write(sql, a, ["doc"], 1, NOW);
      write(sql, a, ["doc"], 2, NOW + 10n);
      const file = openAt(sql, b, ["doc"], NOW + 20n);
      restore(sql, { session: b, id, handle: file.handle, baseGeneration: 2, historyId: id, fromId: id, fromGeneration: 1 }, NOW + 20n);
      return getExtents(sql, id).made;
    });
    expect(result).toEqual({ becameNs: NOW + 20n, by });
  });

  it("gives no current Generation for a file deleted while open", async () => {
    const result = await inVolume((sql) => {
      const a = sessionFor(sql, ANA);
      const file = openAt(sql, a, ["doc"], NOW);
      save(sql, a, file, 1, NOW);
      unlink(sql, { session: a, folder: ROOT, name: "doc", isFolder: false }, NOW + 10n);
      return { current: currentOf(sql, file.entry.id), deleted: deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files.map((f) => f.id) };
    });
    expect(result.deleted).toHaveLength(1);
    expect(result.current).toBeNull();
  });

  it("shows Generations from before the change as unknown, after a Volume migrates", async () => {
    const result = await inVolume(async (sql, storage) => {
      await storage.deleteAll();
      migrate(storage, MIGRATIONS.slice(0, 26));
      // A file Generation 2 of which is current, and a deleted file, each with a Generation in its history.
      sql.exec("INSERT INTO inodes (ino, type, size, generation, btime_ns, mtime_ns, ctime_ns, machine) VALUES (7, 1, 0, 2, 1, 2, 3, 'desk-1')");
      sql.exec("INSERT INTO dirents (parent, name_key, name, ino) VALUES (1, 'DOC', 'doc', 7)");
      sql.exec(
        `INSERT INTO history (lineage, ino, generation, size, btime_ns, mtime_ns, ctime_ns, superseded_ns, machine, parent, name)
         VALUES (7, 7, 1, 0, 1, 2, 3, 4, 'desk-1', 1, 'doc'), (8, 8, 1, 0, 1, 2, 3, 4, 'desk-1', 1, 'gone')`,
      );
      sql.exec("INSERT INTO departed (lineage, ino, path, path_key, deleted_ns) VALUES (8, 8, 'gone', 'GONE', 5)");
      migrate(storage, MIGRATIONS);
      return {
        current: currentOf(sql, 7),
        history: generations(sql, 7),
        deleted: deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files,
      };
    });
    expect(result.current).toMatchObject({ generation: 2, becameNs: null, ...UNKNOWN, machine: "desk-1" });
    expect(result.history.map(made)).toEqual([{ becameNs: null, by: { ...UNKNOWN, machine: "desk-1" } }]);
    expect(result.deleted.map((f) => [f.deletedBy, f.kind === "file" ? made(f.newest) : null])).toEqual([[UNKNOWN, { becameNs: null, by: { ...UNKNOWN, machine: "desk-1" } }]]);
  });
});

describe("who deleted a file", () => {
  it.each([
    { what: "a Device", by: ANA },
    { what: "no Device", by: BO },
  ])("records a POSIX delete's Session, with $what", async ({ by }) => {
    const deleted = await inVolume((sql) => {
      const a = sessionFor(sql, ANA);
      write(sql, a, ["doc"], 1, NOW);
      unlink(sql, { session: sessionFor(sql, by), folder: ROOT, name: "doc", isFolder: false }, NOW + 10n);
      return deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files;
    });
    expect(deleted.map((f) => f.deletedBy)).toEqual([by]);
  });

  it("records the Session that marked a file Delete pending, though another's Handle goes last", async () => {
    const deleted = await inVolume((sql) => {
      const a = sessionFor(sql, ANA);
      const b = sessionFor(sql, BO);
      write(sql, a, ["doc"], 1, NOW);
      // Reading, as one Session at a time writes a file, and with delete, so it registers a Handle.
      const held = open(
        sql,
        { session: a, path: ["doc"], disposition: Disposition.OPEN, want: Want.FILE, attributes: 0, access: READ | DELETE, share: ALL, posix: false },
        NOW + 10n,
      );
      const marking = openAt(sql, b, ["doc"], NOW + 10n);
      setDelete(sql, { session: b, id: marking.entry.id, handle: marking.handle, deletePending: true }, NOW + 10n);
      release(sql, b, marking.handle, NOW + 10n);
      release(sql, a, held.handle, NOW + 20n);
      return deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files;
    });
    expect(deleted.map((f) => [f.deletedNs, f.deletedBy])).toEqual([[NOW + 20n, BO]]);
  });
});

describe("who deleted a folder", () => {
  it("is the Session that did, or that marked it Delete pending", async () => {
    const listed = await inVolume((sql) => {
      const [a, b] = [sessionFor(sql, ANA), sessionFor(sql, BO)];
      for (const name of ["posix", "classic"]) {
        open(sql, { session: a, path: [name], disposition: Disposition.CREATE, want: Want.FOLDER, attributes: 0, access: 0, share: ALL, posix: false }, NOW);
      }
      unlink(sql, { session: b, folder: ROOT, name: "posix", isFolder: true }, NOW);
      const openFolder = (session: string): OpenResult =>
        open(sql, { session, path: ["classic"], disposition: Disposition.OPEN, want: Want.FOLDER, attributes: 0, access: DELETE, share: ALL, posix: false }, NOW);
      const [marking, last] = [openFolder(b), openFolder(a)];
      setDelete(sql, { session: b, id: marking.entry.id, handle: marking.handle, deletePending: true }, NOW);
      release(sql, b, marking.handle, NOW);
      release(sql, a, last.handle, NOW);
      return deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0, folders: true }).files;
    });
    expect(listed.map((f) => [f.path[0], f.deletedBy])).toEqual([
      ["classic", BO],
      ["posix", BO],
    ]);
  });

  it("goes with the record 30 days after the delete, in garbage collection's daily run", async () => {
    const left = await inVolume(async (sql, storage) => {
      const a = sessionFor(sql, ANA);
      for (const [name, at] of [["old", NOW], ["new", NOW + DAY]] as const) {
        open(sql, { session: a, path: [name], disposition: Disposition.CREATE, want: Want.FOLDER, attributes: 0, access: 0, share: ALL, posix: false }, at);
        unlink(sql, { session: a, folder: ROOT, name, isFolder: true }, at);
      }
      // Trimming uses nothing of R2.
      const none = new Proxy({} as SweepStore, {
        get: (): never => {
          throw new Error("trimming used R2");
        },
      });
      const started = NOW + DELETED_KEPT_NS;
      sql.exec("UPDATE gc SET run = run + 1, started_ns = CAST(? AS INTEGER), phase = ?, history_after = NULL", started.toString(), Phase.TRIM);
      await sweepBatch(none, storage, null, () => started);
      return deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0, folders: true }).files.map((f) => f.path[0]);
    });
    expect(left).toEqual(["new"]);
  });
});

describe("the names files leave", () => {
  it("are kept for a rename, a move and a rename over another file, but not a change of case or a folder's files", async () => {
    const result = await inVolume((sql) => {
      const a = sessionFor(sql, ANA);
      const b = sessionFor(sql, BO);
      const folder = openAt(sql, a, ["f"], NOW, Disposition.OPEN_IF, Want.FOLDER).entry.id;
      const doc = openAt(sql, a, ["doc"], NOW);
      rename(sql, { session: a, id: doc.entry.id, handle: doc.handle, to: ["renamed"], replace: false }, NOW + 1n);
      rename(sql, { session: a, id: doc.entry.id, handle: doc.handle, to: ["RENAMED"], replace: false }, NOW + 2n);
      posixRename(sql, { session: b, folder: ROOT, name: "RENAMED", toFolder: folder, toName: "moved" }, NOW + 3n);
      write(sql, a, ["f", "over"], 2, NOW);
      posixRename(sql, { session: b, folder, name: "moved", toFolder: folder, toName: "over" }, NOW + 4n);
      const inside = openAt(sql, a, ["f"], NOW, Disposition.OPEN, Want.FOLDER);
      rename(sql, { session: a, id: folder, handle: inside.handle, to: ["g"], replace: false }, NOW + 5n);
      return { names: listNamesLeft(sql, 0n, NOW + DAY), doc: doc.entry.id, folder };
    });
    expect(result.names).toEqual([
      { leftNs: NOW + 1n, id: result.doc, parent: ROOT, name: "doc", by: ANA },
      { leftNs: NOW + 3n, id: result.doc, parent: ROOT, name: "RENAMED", by: BO },
      { leftNs: NOW + 4n, id: result.doc, parent: result.folder, name: "moved", by: BO },
    ]);
  });

  it("are all kept when a file leaves several in the same moment", async () => {
    const result = await inVolume((sql) => {
      const a = sessionFor(sql, ANA);
      const doc = openAt(sql, a, ["doc"], NOW);
      rename(sql, { session: a, id: doc.entry.id, handle: doc.handle, to: ["b"], replace: false }, NOW);
      rename(sql, { session: a, id: doc.entry.id, handle: doc.handle, to: ["c"], replace: false }, NOW);
      return listNamesLeft(sql, 0n, NOW + DAY).map((n) => n.name);
    });
    expect(result.sort()).toEqual(["b", "doc"]);
  });

  it("go 30 days after they were left, in garbage collection's daily run", async () => {
    const left = await inVolume(async (sql, storage) => {
      const a = sessionFor(sql, ANA);
      const doc = openAt(sql, a, ["doc"], NOW);
      rename(sql, { session: a, id: doc.entry.id, handle: doc.handle, to: ["old"], replace: false }, NOW);
      rename(sql, { session: a, id: doc.entry.id, handle: doc.handle, to: ["new"], replace: false }, NOW + DAY);
      // Trimming uses nothing of R2.
      const none = new Proxy({} as SweepStore, {
        get: (): never => {
          throw new Error("trimming used R2");
        },
      });
      const started = NOW + NAMES_LEFT_KEPT_NS + 1n;
      sql.exec("UPDATE gc SET run = run + 1, started_ns = CAST(? AS INTEGER), phase = ?, history_after = NULL", started.toString(), Phase.TRIM);
      await sweepBatch(none, storage, null, () => started);
      return listNamesLeft(sql, 0n, NOW + 2n * NAMES_LEFT_KEPT_NS).map((n) => n.name);
    });
    expect(left).toEqual(["old"]);
  });

  it("leave an Office save's history as it was, with 100,000 kept", async () => {
    const result = await inVolume((sql) => {
      const a = sessionFor(sql, ANA);
      sql.exec(
        `WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 100000)
         INSERT INTO names_left (left_ns, ino, parent, name) SELECT CAST(? AS INTEGER) - i, 1000 + i, 1, 'x' FROM n`,
        NOW.toString(),
      );
      write(sql, a, ["doc.docx"], 1, NOW);
      // Word: the new content in a temporary file, the document renamed away,
      // the temporary file renamed to its name, and the old one deleted.
      write(sql, a, ["~WRL0001.tmp"], 2, NOW + 10n);
      posixRename(sql, { session: a, folder: ROOT, name: "doc.docx", toFolder: ROOT, toName: "~WRL0002.tmp" }, NOW + 20n);
      posixRename(sql, { session: a, folder: ROOT, name: "~WRL0001.tmp", toFolder: ROOT, toName: "doc.docx" }, NOW + 30n);
      unlink(sql, { session: a, folder: ROOT, name: "~WRL0002.tmp", isFolder: false }, NOW + 40n);
      return generations(sql, lookup(sql, ["doc.docx"]).entry.id).map(made);
    });
    expect(result).toEqual([{ becameNs: NOW, by: ANA }]);
  });

  it("make a rename read no more rows with 100,000 kept than with none", async () => {
    const read = await inVolume((sql) => {
      const a = sessionFor(sql, ANA);
      const doc = openAt(sql, a, ["doc"], NOW);
      const renameReads = (to: string, at: bigint): number => {
        const cursors: SqlStorageCursor<Record<string, SqlStorageValue>>[] = [];
        const exec = sql.exec.bind(sql);
        const spy = vi.spyOn(sql, "exec").mockImplementation((query: string, ...bindings: unknown[]) => {
          const cursor = exec(query, ...bindings);
          cursors.push(cursor);
          return cursor;
        });
        rename(sql, { session: a, id: doc.entry.id, handle: doc.handle, to: [to], replace: false }, at);
        spy.mockRestore();
        return cursors.reduce((n, c) => n + c.rowsRead, 0);
      };
      // An hour apart, so neither finds the other's record of the name it left.
      const none = renameReads("a", NOW + DAY);
      sql.exec(
        `WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 100000)
         INSERT INTO names_left (left_ns, ino, parent, name) SELECT CAST(? AS INTEGER) + i, 1000 + i, 1, 'x' FROM n`,
        NOW.toString(),
      );
      const many = renameReads("b", NOW + 2n * DAY);
      return { none, many };
    });
    expect(read.many).toBeLessThanOrEqual(read.none);
  });
});
