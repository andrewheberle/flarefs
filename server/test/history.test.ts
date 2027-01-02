import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { recordChunk } from "../src/volume/chunks";
import type { CommitRequest } from "../src/volume/content";
import { readExtents, type Extent } from "../src/volume/extents";
import { runBatch, startRun, type Mark, type Report } from "../src/volume/gc";
import { TUNNEL_KEPT_NS, TUNNEL_NS, clearTunnels, lineageOf, tunneledFrom } from "../src/volume/history";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import {
  ROOT,
  open,
  posixRename,
  release,
  rename,
  setDelete,
  unlink,
  type Entry,
  type OpenResult,
} from "../src/volume/volume";
import { commit } from "./referencing";

const NS_PER_SECOND = 1_000_000_000n;
const NOW = 1_800_000_000n * NS_PER_SECOND;

function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, (_, state) => fn(state.storage.sql));
}

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** A made-up chunk the Volume has, different for each `n`, of `length` bytes. */
function chunk(sql: SqlStorage, n: number, length = 100): Extent {
  const sha256 = new Uint8Array(32);
  new DataView(sha256.buffer).setUint32(0, n);
  recordChunk(sql, toHex(sha256), length, NOW, true);
  return { sha256, length };
}

/** Opens `path` in Session "a" for read, write and delete, sharing everything, creating it if need be. */
function openAt(sql: SqlStorage, path: string[], now = NOW, disposition = Disposition.OPEN_IF): OpenResult {
  return open(
    sql,
    {
      session: "a",
      path,
      disposition,
      want: Want.FILE,
      attributes: 0,
      access: READ | WRITE | DELETE,
      share: ALL,
      posix: false,
    },
    now,
  );
}

/** Commits chunks `ns` to the open file as its next Generation, at `now`, and returns the file. */
function save(sql: SqlStorage, file: OpenResult, ns: readonly number[], now: bigint): Entry {
  const current = sql
    .exec<{ generation: number }>("SELECT generation FROM inodes WHERE ino = ?", file.entry.id)
    .one().generation;
  const extents = ns.map((n) => chunk(sql, n));
  const request: CommitRequest = {
    session: "a",
    id: file.entry.id,
    handle: file.handle,
    baseGeneration: current,
    size: extents.reduce((sum, e) => sum + e.length, 0),
    extents,
  };
  return commit(sql, request, now);
}

/** Creates `path`, saves chunks `ns` to it at `now` and closes it. */
function write(sql: SqlStorage, path: string[], ns: readonly number[], now: bigint): Entry {
  const file = openAt(sql, path, now);
  const entry = save(sql, file, ns, now);
  release(sql, "a", file.handle, now);
  return entry;
}

/** A history entry, with the first chunk of its content. */
interface Captured {
  readonly ino: number;
  readonly generation: number;
  readonly size: number;
  readonly superseded: bigint;
  readonly machine: string | null;
  readonly name: string | null;
  readonly first: number | null;
}

/** The history of lineage `lineage`, oldest first. */
function historyOf(sql: SqlStorage, lineage: number): Captured[] {
  return sql
    .exec<{ ino: number; generation: number; size: number; superseded: string; machine: string | null; name: string | null }>(
      `SELECT ino, generation, size, CAST(superseded_ns AS TEXT) AS superseded, machine, name
       FROM history WHERE lineage = ? ORDER BY superseded_ns, ino, generation`,
      lineage,
    )
    .toArray()
    .map((row) => {
      const first = readExtents(sql, row.ino, row.generation)[0];
      return {
        ...row,
        superseded: BigInt(row.superseded),
        first: first === undefined ? null : new DataView(first.sha256.buffer, first.sha256.byteOffset).getUint32(0),
      };
    });
}

/** The history of the file now at `name` in the root. */
function historyAt(sql: SqlStorage, name: string): Captured[] {
  return historyOf(sql, lineageAt(sql, name));
}

/** The lineage of the file `name` in the root. */
function lineageAt(sql: SqlStorage, name: string): number {
  const ino = sql.exec<{ ino: number }>("SELECT ino FROM dirents WHERE parent = ? AND name = ?", ROOT, name).one().ino;
  return lineageOf(sql, ino);
}

/** The first chunks of a history's entries, oldest first. */
function firsts(history: readonly Captured[]): (number | null)[] {
  return history.map((h) => h.first);
}

function seconds(n: number): bigint {
  return BigInt(n) * NS_PER_SECOND;
}

describe("capturing Generation history", () => {
  it("captures the Generation a Commit supersedes, with its size, times and machine", async () => {
    const result = await inVolume((sql) => {
      sql.exec("INSERT INTO sessions (session, principal, machine, connected) VALUES ('a', 'p', 'laptop', 1)");
      const file = openAt(sql, ["doc"]);
      const first = save(sql, file, [1, 2], NOW + seconds(1));
      save(sql, file, [3], NOW + seconds(2));
      const row = sql
        .exec<{ size: number; mtime: string; btime: string }>(
          "SELECT size, CAST(mtime_ns AS TEXT) AS mtime, CAST(btime_ns AS TEXT) AS btime FROM history",
        )
        .one();
      return { first, row, history: historyOf(sql, file.entry.id) };
    });
    // The empty Generation the create made isn't captured.
    expect(result.history).toEqual([
      { ino: result.first.id, generation: 1, size: 200, superseded: NOW + seconds(2), machine: "laptop", name: "doc", first: 1 },
    ]);
    expect(BigInt(result.row.mtime)).toBe(result.first.writtenNs);
    expect(BigInt(result.row.btime)).toBe(result.first.createdNs);
  });

  it("records no machine where the Session's isn't known", async () => {
    const history = await inVolume((sql) => {
      const file = openAt(sql, ["doc"]);
      save(sql, file, [1], NOW);
      save(sql, file, [2], NOW + seconds(1));
      return historyOf(sql, file.entry.id);
    });
    expect(history.map((h) => h.machine)).toEqual([null]);
  });

  it.each([Disposition.OVERWRITE, Disposition.OVERWRITE_IF, Disposition.SUPERSEDE])(
    "captures the content an Open with disposition %i truncates, but not the empty Generation it makes",
    async (disposition) => {
      const history = await inVolume((sql) => {
        const id = write(sql, ["doc"], [1], NOW).id;
        const reopened = openAt(sql, ["doc"], NOW + seconds(1), disposition);
        save(sql, reopened, [2], NOW + seconds(2));
        save(sql, reopened, [3], NOW + seconds(3));
        return historyOf(sql, id);
      });
      expect(history.map((h) => [h.generation, h.first, h.superseded])).toEqual([
        [1, 1, NOW + seconds(1)],
        [3, 2, NOW + seconds(3)],
      ]);
    },
  );

  it.each([
    {
      name: "a classic rename that replaces it",
      replace: (sql: SqlStorage, now: bigint) => {
        const other = openAt(sql, ["other"], now);
        rename(sql, { session: "a", id: other.entry.id, handle: other.handle, to: ["doc"], replace: true }, now);
      },
    },
    {
      name: "a POSIX rename that replaces it",
      replace: (sql: SqlStorage, now: bigint) => {
        openAt(sql, ["other"], now);
        posixRename(sql, { session: "a", folder: ROOT, name: "other", toFolder: ROOT, toName: "doc" }, now);
      },
    },
    {
      name: "a POSIX delete",
      replace: (sql: SqlStorage, now: bigint) => {
        unlink(sql, { session: "a", folder: ROOT, name: "doc", isFolder: false }, now);
      },
    },
    {
      name: "a classic delete",
      replace: (sql: SqlStorage, now: bigint) => {
        const file = openAt(sql, ["doc"], now);
        setDelete(sql, { session: "a", id: file.entry.id, handle: file.handle, deletePending: true }, now);
        release(sql, "a", file.handle, now);
      },
    },
  ])("captures a file's current Generation when $name removes it", async ({ replace }) => {
    const result = await inVolume((sql) => {
      const id = write(sql, ["doc"], [1], NOW).id;
      replace(sql, NOW + seconds(1));
      return { history: historyOf(sql, id), gone: sql.exec("SELECT 1 FROM inodes WHERE ino = ?", id).toArray().length === 0 };
    });
    expect(result.gone).toBe(true);
    expect(result.history.map((h) => [h.generation, h.first, h.name, h.superseded])).toEqual([
      [1, 1, "doc", NOW + seconds(1)],
    ]);
  });

  it("captures a Delete pending file's Generation when its last Handle goes", async () => {
    const history = await inVolume((sql) => {
      const first = openAt(sql, ["doc"]);
      save(sql, first, [1], NOW);
      const second = openAt(sql, ["doc"]);
      setDelete(sql, { session: "a", id: first.entry.id, handle: first.handle, deletePending: true }, NOW);
      save(sql, second, [2], NOW + seconds(1));
      release(sql, "a", first.handle, NOW + seconds(2));
      const before = historyOf(sql, first.entry.id).length;
      release(sql, "a", second.handle, NOW + seconds(3));
      return { before, after: historyOf(sql, first.entry.id) };
    });
    expect(history.before).toBe(1);
    expect(history.after.map((h) => [h.generation, h.first, h.superseded])).toEqual([
      [1, 1, NOW + seconds(1)],
      [2, 2, NOW + seconds(3)],
    ]);
  });

  it("captures what's committed to a file after a POSIX delete took its name, under that name", async () => {
    const history = await inVolume((sql) => {
      const file = openAt(sql, ["doc"]);
      save(sql, file, [1], NOW);
      unlink(sql, { session: "a", folder: ROOT, name: "doc", isFolder: false }, NOW + seconds(1));
      save(sql, file, [2], NOW + seconds(2));
      release(sql, "a", file.handle, NOW + seconds(3));
      return historyOf(sql, file.entry.id);
    });
    expect(history.map((h) => [h.generation, h.first, h.name])).toEqual([
      [1, 1, "doc"],
      [2, 2, "doc"],
    ]);
  });
});

describe("history following the name", () => {
  it("keeps one history when Office saves by renaming a temporary file over the document", async () => {
    const history = await inVolume((sql) => {
      write(sql, ["Report.docx"], [1], NOW);
      for (const [i, n] of [2, 3, 4].entries()) {
        const at = NOW + seconds(60 * (i + 1));
        const temp = openAt(sql, ["~WRD0001.tmp"], at);
        save(sql, temp, [n], at);
        rename(sql, { session: "a", id: temp.entry.id, handle: temp.handle, to: ["report.DOCX"], replace: true }, at);
        release(sql, "a", temp.handle, at);
      }
      return historyAt(sql, "report.DOCX");
    });
    expect(firsts(history)).toEqual([1, 2, 3]);
  });

  it("keeps one history when Office renames the document away, renames the new file in and deletes the old", async () => {
    const result = await inVolume((sql) => {
      write(sql, ["Report.docx"], [1], NOW);
      for (const [i, n] of [2, 3, 4].entries()) {
        const at = NOW + seconds(60 * (i + 1));
        const temp = openAt(sql, ["~WRD0002.tmp"], at);
        save(sql, temp, [n], at);
        const doc = openAt(sql, ["Report.docx"], at);
        rename(sql, { session: "a", id: doc.entry.id, handle: doc.handle, to: ["~WRL0003.tmp"], replace: false }, at);
        release(sql, "a", doc.handle, at);
        rename(
          sql,
          { session: "a", id: temp.entry.id, handle: temp.handle, to: ["Report.docx"], replace: false },
          at + seconds(1),
        );
        release(sql, "a", temp.handle, at + seconds(1));
        unlink(sql, { session: "a", folder: ROOT, name: "~WRL0003.tmp", isFolder: false }, at + seconds(2));
      }
      return { history: historyAt(sql, "Report.docx"), lineages: sql.exec("SELECT DISTINCT lineage FROM history").toArray().length };
    });
    expect(firsts(result.history)).toEqual([1, 2, 3]);
    expect(result.lineages).toBe(1);
  });

  it("carries a file's history with it when it's renamed to a new name", async () => {
    const history = await inVolume((sql) => {
      const file = openAt(sql, ["doc"]);
      save(sql, file, [1], NOW);
      save(sql, file, [2], NOW + seconds(1));
      rename(sql, { session: "a", id: file.entry.id, handle: file.handle, to: ["renamed"], replace: false }, NOW + seconds(2));
      save(sql, file, [3], NOW + seconds(3));
      return historyAt(sql, "renamed");
    });
    expect(firsts(history)).toEqual([1, 2]);
  });

  it("gives a file created in a deleted file's place, moments later, the deleted file's history", async () => {
    const history = await inVolume((sql) => {
      write(sql, ["doc"], [1], NOW);
      unlink(sql, { session: "a", folder: ROOT, name: "doc", isFolder: false }, NOW + seconds(1));
      const file = openAt(sql, ["doc"], NOW + seconds(1) + TUNNEL_NS, Disposition.CREATE);
      save(sql, file, [2], NOW + seconds(20));
      save(sql, file, [3], NOW + seconds(21));
      return historyAt(sql, "doc");
    });
    expect(firsts(history)).toEqual([1, 2]);
  });

  it.each([
    {
      name: "created",
      arrive: (sql: SqlStorage, now: bigint) => {
        const file = openAt(sql, ["doc"], now, Disposition.CREATE);
        save(sql, file, [2], now);
        save(sql, file, [3], now + seconds(1));
      },
    },
    {
      name: "renamed",
      arrive: (sql: SqlStorage, now: bigint) => {
        const file = openAt(sql, ["new"], now);
        save(sql, file, [2], now);
        save(sql, file, [3], now + seconds(1));
        rename(sql, { session: "a", id: file.entry.id, handle: file.handle, to: ["doc"], replace: false }, now + seconds(2));
      },
    },
  ])("starts a history of its own for a file $name at a name more than 15 seconds after another left it", async ({ arrive }) => {
    const result = await inVolume((sql) => {
      const old = write(sql, ["doc"], [1], NOW).id;
      unlink(sql, { session: "a", folder: ROOT, name: "doc", isFolder: false }, NOW + seconds(1));
      arrive(sql, NOW + seconds(1) + TUNNEL_NS + 1n);
      return { history: historyAt(sql, "doc"), deleted: historyOf(sql, old) };
    });
    expect(firsts(result.history)).toEqual([2]);
    // The deleted file's history stays, under its name.
    expect(result.deleted.map((h) => [h.first, h.name])).toEqual([[1, "doc"]]);
  });

  it("keeps a file's own Generations, and leaves the rest, when it replaces another while sharing a history", async () => {
    const result = await inVolume((sql) => {
      const a = openAt(sql, ["doc"]);
      save(sql, a, [1], NOW);
      save(sql, a, [2], NOW + seconds(1));
      rename(sql, { session: "a", id: a.entry.id, handle: a.handle, to: ["x"], replace: false }, NOW + seconds(2));
      // B takes doc moments after A left it, so shares A's history while A lives on at x.
      const b = openAt(sql, ["doc"], NOW + seconds(3), Disposition.CREATE);
      save(sql, b, [3], NOW + seconds(3));
      save(sql, b, [4], NOW + seconds(4));
      write(sql, ["c"], [5], NOW + seconds(5));
      rename(sql, { session: "a", id: b.entry.id, handle: b.handle, to: ["c"], replace: true }, NOW + seconds(6));
      return { b: historyAt(sql, "c"), a: historyAt(sql, "x") };
    });
    expect(firsts(result.b)).toEqual([3, 5]);
    expect(firsts(result.a)).toEqual([1]);
  });

  it("gives a file created at a name another left, moments after that file replaced a third, the history it moved to", async () => {
    const history = await inVolume((sql) => {
      const b = openAt(sql, ["doc"]);
      save(sql, b, [1], NOW);
      save(sql, b, [2], NOW + seconds(1));
      write(sql, ["c"], [3], NOW + seconds(2));
      rename(sql, { session: "a", id: b.entry.id, handle: b.handle, to: ["c"], replace: true }, NOW + seconds(3));
      const file = openAt(sql, ["doc"], NOW + seconds(4), Disposition.CREATE);
      save(sql, file, [4], NOW + seconds(4));
      save(sql, file, [5], NOW + seconds(5));
      return historyAt(sql, "doc");
    });
    expect(firsts(history)).toEqual([1, 3, 4]);
  });

  /** Renames the file at `from` to `to`, replacing what's there. */
  function move(sql: SqlStorage, from: string, to: string, now: bigint): void {
    const file = openAt(sql, [from], now);
    rename(sql, { session: "a", id: file.entry.id, handle: file.handle, to: [to], replace: true }, now);
    release(sql, "a", file.handle, now);
  }

  it.each([
    { name: "that has a name", gone: false },
    { name: "deleted since", gone: true },
  ])("gives a file created at a name another left the history it moved to since, by more than one rename, for a file $name", async ({ gone }) => {
    const history = await inVolume((sql) => {
      write(sql, ["first"], [1], NOW);
      write(sql, ["c"], [2], NOW);
      write(sql, ["d"], [3], NOW);
      move(sql, "first", "second", NOW + seconds(1));
      // Its history joins c's, and then d's.
      move(sql, "second", "c", NOW + seconds(2));
      move(sql, "c", "d", NOW + seconds(3));
      if (gone) {
        unlink(sql, { session: "a", folder: ROOT, name: "d", isFolder: false }, NOW + seconds(4));
      }
      openAt(sql, ["first"], NOW + seconds(5), Disposition.CREATE);
      return historyAt(sql, "first");
    });
    expect(firsts(history).sort((a, b) => (a ?? 0) - (b ?? 0))).toEqual(gone ? [1, 2, 3] : [2, 3]);
  });

  it("gives a file created at a name another left the history that file shared, once it replaced a third", async () => {
    const lineages = await inVolume((sql) => {
      write(sql, ["doc"], [1], NOW);
      move(sql, "doc", "x", NOW + seconds(1));
      // B shares A's history, and leaves it to A as it moves.
      write(sql, ["doc"], [2], NOW + seconds(2));
      write(sql, ["c"], [3], NOW + seconds(2));
      move(sql, "doc", "c", NOW + seconds(3));
      openAt(sql, ["doc"], NOW + seconds(4), Disposition.CREATE);
      return { created: lineageAt(sql, "doc"), a: lineageAt(sql, "x") };
    });
    expect(lineages.created).toBe(lineages.a);
  });

  it("leads from a deleted file's ID to its history for an hour, through each history that one joined, however often records are cleared", async () => {
    const result = await inVolume((sql) => {
      const doc = write(sql, ["doc"], [1], NOW).id;
      unlink(sql, { session: "a", folder: ROOT, name: "doc", isFolder: false }, NOW + seconds(1));
      const second = write(sql, ["doc"], [2], NOW + seconds(2)).id;
      write(sql, ["c"], [3], NOW + seconds(2));
      move(sql, "doc", "other", NOW + seconds(3));
      move(sql, "other", "c", NOW + seconds(4));
      unlink(sql, { session: "a", folder: ROOT, name: "c", isFolder: false }, NOW + seconds(5));
      const joined = tunneledFrom(sql, second);
      clearTunnels(sql, NOW + seconds(1) + TUNNEL_KEPT_NS);
      const kept = tunneledFrom(sql, second);
      const next = clearTunnels(sql, NOW + seconds(6) + TUNNEL_KEPT_NS);
      return { doc, joined, kept, next, after: tunneledFrom(sql, second), rows: sql.exec("SELECT 1 FROM joined_lineages").toArray().length };
    });
    expect(result.joined).not.toBeNull();
    expect(result.joined).not.toBe(result.doc);
    expect(result.kept).toBe(result.joined);
    expect(result).toMatchObject({ next: null, after: null, rows: 0 });
  });

  it("records a nameless file's Generations under its own last name, not that of a file sharing its history", async () => {
    const result = await inVolume((sql) => {
      const a = openAt(sql, ["doc"]);
      save(sql, a, [1], NOW);
      save(sql, a, [2], NOW + seconds(1));
      rename(sql, { session: "a", id: a.entry.id, handle: a.handle, to: ["x"], replace: false }, NOW + seconds(2));
      const b = openAt(sql, ["doc"], NOW + seconds(3), Disposition.CREATE);
      save(sql, b, [3], NOW + seconds(3));
      unlink(sql, { session: "a", folder: ROOT, name: "doc", isFolder: false }, NOW + seconds(4));
      save(sql, a, [4], NOW + seconds(5));
      save(sql, b, [5], NOW + seconds(6));
      release(sql, "a", b.handle, NOW + seconds(7));
      return { b: b.entry.id, history: historyOf(sql, a.entry.id) };
    });
    expect(result.history.filter((h) => h.ino === result.b).map((h) => [h.first, h.name])).toEqual([
      [3, "doc"],
      [5, "doc"],
    ]);
  });
});

describe("garbage collection's mark", () => {
  it("counts the chunks a file's history references as referenced", async () => {
    const report = await inVolume((sql): Report => {
      const file = openAt(sql, ["doc"]);
      save(sql, file, [1], NOW);
      save(sql, file, [2], NOW + seconds(1));
      release(sql, "a", file.handle, NOW + seconds(1));
      write(sql, ["other"], [3], NOW + seconds(2));
      unlink(sql, { session: "a", folder: ROOT, name: "other", isFolder: false }, NOW + seconds(3));
      chunk(sql, 4);
      startRun(sql, NOW + seconds(4));
      let mark: Mark | null = null;
      for (;;) {
        const step = runBatch(sql, mark, NOW + seconds(4));
        mark = step.mark;
        if (step.batch.report !== undefined) {
          return step.batch.report;
        }
      }
    });
    // 1 is in doc's history, 2 is its content, and 3 the deleted file's history. Only 4 is unreferenced.
    expect(report).toMatchObject({ referenced: 3, unreferenced: 1 });
  });
});
