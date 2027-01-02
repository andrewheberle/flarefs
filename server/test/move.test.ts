import { env } from "cloudflare:workers";
import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { chunkKey, recordChunk } from "../src/volume/chunks";
import { getExtents } from "../src/volume/content";
import { readExtents, type Extent } from "../src/volume/extents";
import { RUN_INTERVAL_NS } from "../src/volume/gc";
import { MOVE_LIMITS, moveBatch, moveInProgress, needsMove, startMove, type MoveLimits, type MoveReport } from "../src/volume/move";
import type { VolumeObject } from "../src/volume/object";
import { ALL, READ, WRITE } from "../src/volume/share";
import { open } from "../src/volume/volume";
import { runAlarm } from "./alarm";
import { extentOf, listOf, plain, writeOldExtents } from "./lists";
import { commit } from "./referencing";

const NOW = 1_800_000_000_000_000_000n;

/** A Volume's object of its own, named, as a run's later phases need. */
function fresh(): { name: string; stub: DurableObjectStub<VolumeObject> } {
  const name = `move-${crypto.randomUUID()}`;
  return { name, stub: env.VOLUMES.get(env.VOLUMES.idFromName(name)) };
}

function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  return runInDurableObject(fresh().stub, (_, state) => fn(state.storage.sql));
}

function count(sql: SqlStorage, table: "generations" | "pages" | "extent_pages" | "chunks"): number {
  return sql.exec<{ n: number }>(`SELECT COUNT(*) AS n FROM ${table}`).one().n;
}

/** A Generation stored before ADR 0039. */
interface Old {
  readonly ino: number;
  readonly generation: number;
  readonly extents: readonly Extent[];
}

/** Small files, and a large one with an earlier Generation in its history. */
const LARGE = listOf(0, 5000);
const OLD: readonly Old[] = [
  { ino: 10, generation: 1, extents: listOf(10_000, 10_003) },
  { ino: 11, generation: 4, extents: LARGE },
  { ino: 11, generation: 5, extents: LARGE.with(2500, extentOf(20_000)) },
  { ino: 12, generation: 1, extents: listOf(10_003, 10_004) },
];

function store(sql: SqlStorage, olds: readonly Old[] = OLD): void {
  for (const { ino, generation, extents } of olds) {
    writeOldExtents(sql, ino, generation, extents);
  }
}

function expectRead(sql: SqlStorage, olds: readonly Old[] = OLD): void {
  for (const { ino, generation, extents } of olds) {
    expect(plain(readExtents(sql, ino, generation))).toEqual(plain(extents));
  }
}

/** Runs a pass to its end, calling `between` after each batch. */
function pass(sql: SqlStorage, limits: Partial<MoveLimits> = {}, between: () => void = () => undefined): MoveReport {
  startMove(sql, 1, NOW);
  for (;;) {
    const report = moveBatch(sql, NOW + 5_000_000n, { ...MOVE_LIMITS, ...limits });
    between();
    if (report !== null) {
      return report;
    }
  }
}

describe("moving extent lists", () => {
  it("leaves every Generation reading the same before, during and after", async () => {
    await inVolume((sql) => {
      store(sql);
      expectRead(sql);
      const left: number[] = [];
      const report = pass(sql, { batchGenerations: 1 }, () => {
        left.push(count(sql, "extent_pages"));
        expectRead(sql);
      });
      expect(left).toEqual([11, 6, 1, 0]);
      expect(report).toEqual({ run: 1, moved: 4, remainingPages: 0, batches: 4, durationMs: 5 });
      expect([moveInProgress(sql), needsMove(sql)]).toEqual([false, false]);
      expect(count(sql, "generations")).toBe(4);
    });
  });

  it("shares the pages two Generations of a file have in common", async () => {
    await inVolume((sql) => {
      store(sql, OLD.slice(1, 2));
      pass(sql);
      const pages = count(sql, "pages");
      store(sql, OLD.slice(2, 3));
      pass(sql);
      expect(pages).toBeGreaterThan(2);
      expect(count(sql, "pages") - pages).toBeLessThanOrEqual(2);
    });
  });

  it("moves at most a run's budget, and the next pass goes on from there", async () => {
    await inVolume((sql) => {
      store(sql);
      expect(pass(sql, { perRun: 3, batchGenerations: 2 })).toMatchObject({ moved: 3, remainingPages: 1, batches: 2 });
      expect(needsMove(sql)).toBe(true);
      expectRead(sql);
      expect(pass(sql, { perRun: 3, batchGenerations: 2 })).toMatchObject({ moved: 1, remainingPages: 0, batches: 1 });
      expectRead(sql);
    });
  });

  it("moves no more than a batch's bytes past its first Generation, however large that is", async () => {
    await inVolume((sql) => {
      store(sql);
      const left: number[] = [];
      pass(sql, { batchBytes: 1000 }, () => left.push(count(sql, "extent_pages")));
      expect(left).toEqual([11, 6, 1, 0]);
    });
  });

  it("reads no further than the Generations a batch has room for", async () => {
    await inVolume((sql) => {
      // 3 pages each, 100 Generations.
      for (let generation = 1; generation <= 100; generation++) {
        writeOldExtents(sql, 10, generation, listOf(generation, generation + 3000));
      }
      startMove(sql, 1, NOW);
      const exec = vi.spyOn(sql, "exec");
      expect(moveBatch(sql, NOW, { ...MOVE_LIMITS, batchBytes: 1 })).toBeNull();
      const read = exec.mock.results.reduce((n, { value }) => n + (value as SqlStorageCursor<Record<string, SqlStorageValue>>).rowsRead, 0);
      exec.mockRestore();
      expect(count(sql, "generations")).toBe(1);
      expect(read).toBeLessThan(30);
    });
  });

  it("lets a Commit to a file land before its Generation moves, and keeps both", async () => {
    await inVolume((sql) => {
      const file = open(
        sql,
        { session: "a", path: ["f"], disposition: Disposition.OPEN_IF, want: Want.FILE, attributes: 0, access: READ | WRITE, share: ALL, posix: false },
        NOW,
      );
      const before = listOf(0, 3000);
      const after = before.with(10, extentOf(3000));
      for (const { sha256, length } of listOf(0, 3001)) {
        recordChunk(sql, sha256.toHex(), length, 1n, true);
      }
      const { id } = file.entry;
      const size = (extents: readonly Extent[]): number => extents.reduce((n, e) => n + e.length, 0);
      const base = { session: "a", id, handle: file.handle };
      const first = commit(sql, { ...base, baseGeneration: file.entry.generation, size: size(before), extents: before }, NOW);
      // As if the first Commit had come before ADR 0039.
      sql.exec("DELETE FROM generations");
      sql.exec("DELETE FROM pages");
      writeOldExtents(sql, id, first.generation, before);
      writeOldExtents(sql, 1, 1, listOf(0, 1));

      startMove(sql, 1, NOW);
      expect(moveBatch(sql, NOW, { ...MOVE_LIMITS, batchGenerations: 1 })).toBeNull();
      const second = commit(sql, { ...base, baseGeneration: first.generation, size: size(after), extents: after }, NOW);
      const check = (): void => {
        expect(plain(getExtents(sql, id).extents)).toEqual(plain(after));
        expect(plain(readExtents(sql, id, first.generation))).toEqual(plain(before));
      };
      check();
      expect(moveBatch(sql, NOW, MOVE_LIMITS)).toMatchObject({ moved: 2, remainingPages: 0 });
      check();
      expect(second.generation).toBe(first.generation + 1);
    });
  });
});

describe("a Volume's object moving extent lists", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  /** Makes a garbage collection run due, and starts it. */
  async function startRun(stub: DurableObjectStub<VolumeObject>): Promise<void> {
    await runInDurableObject(stub, (_, state) => {
      state.storage.sql.exec(
        "UPDATE gc SET finished_ns = CAST(? AS INTEGER)",
        (BigInt(Date.now()) * 1_000_000n - RUN_INTERVAL_NS - 1n).toString(),
      );
    });
    await stub.chunkKey(); // Any call starts the run.
  }

  async function drain(stub: DurableObjectStub<VolumeObject>): Promise<void> {
    while (await runAlarm(stub));
  }

  it("follows a run, goes on after a restart, then migrates chunks, and the next run keeps every page and chunk", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    const bytes = new Uint8Array(100).fill(7);
    const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes)).toHex();
    await env.CHUNKS.put(chunkKey(name, hash), bytes);
    const chunks = await runInDurableObject(stub, (instance, state) => {
      const { sql } = state.storage;
      instance.background.limits.move = { ...MOVE_LIMITS, batchGenerations: 1 };
      store(sql);
      for (const { sha256, length } of new Map(OLD.flatMap((o) => o.extents).map((e) => [e.sha256.toHex(), e])).values()) {
        recordChunk(sql, sha256.toHex(), length, 1n, true);
      }
      recordChunk(sql, hash, bytes.byteLength, 1n, false);
      return count(sql, "chunks");
    });
    await startRun(stub);
    while (!(await runInDurableObject(stub, (_, state) => moveInProgress(state.storage.sql)))) {
      expect(await runAlarm(stub)).toBe(true);
    }
    expect(await runAlarm(stub)).toBe(true);
    expect(await runInDurableObject(stub, (_, state) => count(state.storage.sql, "generations"))).toBe(1);
    // A restart that loses the alarm too, which the object schedules again.
    await runInDurableObject(stub, (_, state) => state.storage.deleteAlarm());
    await evictDurableObject(stub);
    expect(await runInDurableObject(stub, (_, state) => state.storage.getAlarm())).not.toBeNull();
    await drain(stub);
    expect(log).toHaveBeenCalledWith(
      expect.objectContaining({ message: "extent list migration", volume: name, run: 1, moved: 4, remainingPages: 0, batches: 2 }),
    );
    expect(log).toHaveBeenLastCalledWith(expect.objectContaining({ message: "chunk migration", migrated: 1 }));

    log.mockClear();
    await startRun(stub);
    await drain(stub);
    expect(log).toHaveBeenCalledWith(expect.objectContaining({ message: "garbage collection", run: 2, referenced: chunks - 1, pagesDeleted: 0 }));
    expect(log).not.toHaveBeenCalledWith(expect.objectContaining({ message: "extent list migration" }));
    await runInDurableObject(stub, (_, state) => {
      expectRead(state.storage.sql);
    });
  });

  it("goes on after a restart that loses the alarm, with nothing else pending", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { stub } = fresh();
    await runInDurableObject(stub, async (instance, state) => {
      instance.background.limits.move = { ...MOVE_LIMITS, batchGenerations: 1 };
      store(state.storage.sql);
      startMove(state.storage.sql, 1, NOW);
      await state.storage.setAlarm(Date.now() + 1000);
    });
    expect(await runAlarm(stub)).toBe(true);
    expect(await runInDurableObject(stub, (_, state) => state.storage.getAlarm())).not.toBeNull();
    await runInDurableObject(stub, (_, state) => state.storage.deleteAlarm());
    await evictDurableObject(stub);
    expect(await runInDurableObject(stub, (_, state) => state.storage.getAlarm())).not.toBeNull();
    await drain(stub);
    expect(log).toHaveBeenLastCalledWith(expect.objectContaining({ message: "extent list migration", moved: 4, batches: 2 }));
  });

  it("ends a pass whose batch fails, moving nothing in it", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    await runInDurableObject(stub, async (_, state) => {
      const { sql } = state.storage;
      store(sql);
      sql.exec("INSERT INTO extent_pages (ino, generation, page, extents) VALUES (13, 1, 0, ?)", new ArrayBuffer(5));
      startMove(sql, 1, NOW);
      await state.storage.setAlarm(Date.now() + 1000);
    });
    await drain(stub);
    expect(error).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ message: "extent list migration batch", volume: name, error: "malformed extent page" }),
    );
    await runInDurableObject(stub, (_, state) => {
      expect(moveInProgress(state.storage.sql)).toBe(false);
      expect(count(state.storage.sql, "generations")).toBe(0);
      expectRead(state.storage.sql);
    });
  });
});
