import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it, vi } from "vitest";
import { Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { recordChunk } from "../src/volume/chunks";
import { commit } from "../src/volume/content";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import { ROOT, open, release, rename, unlink, type OpenResult } from "../src/volume/volume";

/**
 * What a file leaving its name costs: the rows that a rename, a delete and a
 * save that replaces a file read and write, however many names files have
 * left in the last hour (#896).
 */

const NS_PER_SECOND = 1_000_000_000n;
const NOW = 1_800_000_000n * NS_PER_SECOND;

interface Rows {
  readonly read: number;
  readonly written: number;
}

/** A Volume whose files left `left` other names in the last hour, before {@link NOW}. */
function inVolume<T>(left: number, fn: (sql: SqlStorage) => T): Promise<T> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, (_, { storage: { sql } }) => {
    // As many real renames would take minutes.
    sql.exec(
      `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
       INSERT INTO tunnels (parent, name_key, lineage, left_ns, ino)
       SELECT 1, 'LEFT' || i, 1000000 + i, CAST(? AS INTEGER) - i * 1000000, 1000000 + i FROM n`,
      left,
      NOW.toString(),
    );
    return fn(sql);
  });
}

/** Returns the rows that `act` reads and writes. */
function rowsOf(sql: SqlStorage, act: () => void): Rows {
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

function openAt(sql: SqlStorage, name: string, now: bigint): OpenResult {
  return open(
    sql,
    {
      session: "a",
      path: [name],
      disposition: Disposition.OPEN_IF,
      want: Want.FILE,
      attributes: 0,
      access: READ | WRITE | DELETE,
      share: ALL,
      posix: false,
    },
    now,
  );
}

/** Creates `name`, saves a chunk to it and closes it. */
function write(sql: SqlStorage, name: string, now: bigint): void {
  const file = openAt(sql, name, now);
  const sha256 = new Uint8Array(32).fill(7);
  recordChunk(sql, "07".repeat(32), 100, NOW, true);
  commit(
    sql,
    { session: "a", id: file.entry.id, handle: file.handle, baseGeneration: 0, size: 100, extents: [{ sha256, length: 100 }] },
    now,
  );
  release(sql, "a", file.handle, now);
}

/** Renames `from` to `to`, through a Handle as a client does. */
function move(sql: SqlStorage, from: string, to: string, now: bigint): void {
  const file = openAt(sql, from, now);
  rename(sql, { session: "a", id: file.entry.id, handle: file.handle, to: [to], replace: true }, now);
  release(sql, "a", file.handle, now);
}

function remove(sql: SqlStorage, name: string, now: bigint): void {
  unlink(sql, { session: "a", folder: ROOT, name, isFolder: false }, now);
}

interface Action {
  readonly name: string;
  /** Makes the files the action needs, their names starting with `p`. */
  readonly before: (sql: SqlStorage, p: string) => void;
  readonly act: (sql: SqlStorage, p: string) => void;
}

const LATER = NOW + NS_PER_SECOND;

const ACTIONS: readonly Action[] = [
  {
    name: "a rename",
    before: (sql, p) => { write(sql, `${p}doc`, NOW); },
    act: (sql, p) => { move(sql, `${p}doc`, `${p}renamed`, LATER); },
  },
  {
    name: "a delete",
    before: (sql, p) => { write(sql, `${p}doc`, NOW); },
    act: (sql, p) => { remove(sql, `${p}doc`, LATER); },
  },
  {
    name: "a save that renames a new file over the document",
    before: (sql, p) => { write(sql, `${p}doc`, NOW); },
    act: (sql, p) => {
      write(sql, `${p}new`, LATER);
      move(sql, `${p}new`, `${p}doc`, LATER);
    },
  },
  {
    name: "a save that renames the document away, the new file in, and deletes the old one",
    before: (sql, p) => { write(sql, `${p}doc`, NOW); },
    act: (sql, p) => {
      write(sql, `${p}new`, LATER);
      move(sql, `${p}doc`, `${p}old`, LATER);
      move(sql, `${p}new`, `${p}doc`, LATER);
      remove(sql, `${p}old`, LATER);
    },
  },
  {
    name: "a file renamed before, renamed over another",
    before: (sql, p) => {
      write(sql, `${p}doc`, NOW);
      write(sql, `${p}first`, NOW);
      move(sql, `${p}first`, `${p}second`, NOW);
    },
    act: (sql, p) => { move(sql, `${p}second`, `${p}doc`, LATER); },
  },
];

describe("the rows of a file leaving its name", () => {
  it.each(ACTIONS)("are the same for $name with 100 and 10,000 names left in the last hour, and each time", async ({ before, act }) => {
    const cost = (left: number): Promise<Rows[]> =>
      inVolume(left, (sql) => {
        for (const p of ["a-", "b-"]) {
          before(sql, p);
        }
        // SQLite reads one row past an index's match, unless it's the last: so no action's file is.
        write(sql, "last", NOW);
        return ["a-", "b-"].map((p) => rowsOf(sql, () => { act(sql, p); }));
      });
    const [few, many] = [await cost(100), await cost(10_000)];
    expect(few[1]).toEqual(few[0]);
    expect(many).toEqual(few);
  });
});
