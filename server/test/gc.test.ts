import { env } from "cloudflare:workers";
import { evictDurableObject, runDurableObjectAlarm, runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { recordChunk } from "../src/volume/chunks";
import { commit } from "../src/volume/content";
import { writeExtents, type Extent } from "../src/volume/extents";
import {
  GRACE_NS,
  LIMITS,
  MARGIN_NS,
  MARK_BATCH_EXTENTS,
  MARK_BATCH_PAGES,
  RUN_INTERVAL_NS,
  SWEEP_BATCH_CHUNKS,
  markExtents,
  runBatch,
  startRun,
  type Limits,
  type Report,
} from "../src/volume/gc";
import { GC_START_MS, type VolumeObject } from "../src/volume/object";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import { open } from "../src/volume/volume";

const NS_PER_DAY = 24n * 60n * 60n * 1_000_000_000n;
const NOW = 1_000n * NS_PER_DAY;

/** A Volume object of its own, so each test starts with an empty Volume. */
function fresh(): DurableObjectStub<VolumeObject> {
  return env.VOLUMES.get(env.VOLUMES.idFromName(`gc-${crypto.randomUUID()}`));
}

/** A made-up SHA-256, different for each `n`. */
function hashOf(n: number): Uint8Array {
  const hash = new Uint8Array(32);
  new DataView(hash.buffer).setUint32(0, n);
  return hash;
}

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** Records chunks `from` to `to` (exclusive), each `length` bytes, and returns their extents. */
function chunks(sql: SqlStorage, from: number, to: number, length = 100): Extent[] {
  const extents: Extent[] = [];
  for (let n = from; n < to; n++) {
    const sha256 = hashOf(n);
    recordChunk(sql, toHex(sha256), length, 1n);
    extents.push({ sha256, length });
  }
  return extents;
}

/** Chunk `n`'s `unreferenced_since`, as text, or `null`. */
function unreferencedSince(sql: SqlStorage, n: number): string | null {
  return sql
    .exec<{ since: string | null }>(
      "SELECT CAST(unreferenced_since AS TEXT) AS since FROM chunks WHERE hash = ?",
      hashOf(n).slice().buffer,
    )
    .one().since;
}

/** Runs batches from `startRun` to the end, returning each and the report. */
function wholeRun(sql: SqlStorage, now: bigint, limits: Limits = LIMITS): { batches: number; report: Report } {
  startRun(sql, now);
  for (let batches = 1; ; batches++) {
    const batch = runBatch(sql, now, limits);
    if (batch.report !== undefined) {
      return { batches, report: batch.report };
    }
  }
}

describe("a mark run", () => {
  it("reports referenced and unreferenced chunks, and gives the unreferenced ones the run's start", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      writeExtents(sql, 10, 1, chunks(sql, 0, 3, 100));
      chunks(sql, 3, 5, 1000);
      const { report } = wholeRun(sql, NOW);
      return { report, referenced: unreferencedSince(sql, 0), unreferenced: unreferencedSince(sql, 3) };
    });
    expect(result.report).toMatchObject({
      run: 1,
      referenced: 3,
      referencedBytes: 300,
      unreferenced: 2,
      unreferencedBytes: 2000,
      expired: 0,
      expiredBytes: 0,
    });
    expect(result.referenced).toBeNull();
    expect(result.unreferenced).toBe(NOW.toString());
  });

  it("keeps a chunk's first unreferenced time, and clears it once the chunk is referenced again", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      const [chunk] = chunks(sql, 0, 1);
      wholeRun(sql, NOW);
      wholeRun(sql, NOW + NS_PER_DAY);
      const kept = unreferencedSince(sql, 0);
      writeExtents(sql, 10, 1, chunk === undefined ? [] : [chunk]);
      const { report } = wholeRun(sql, NOW + 2n * NS_PER_DAY);
      return { kept, cleared: unreferencedSince(sql, 0), report };
    });
    expect(result.kept).toBe(NOW.toString());
    expect(result.cleared).toBeNull();
    expect(result.report).toMatchObject({ run: 3, referenced: 1, unreferenced: 0 });
  });

  it("counts as expired the chunks unreferenced longer than the grace period and margin, and changes no state", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      chunks(sql, 0, 2, 500);
      wholeRun(sql, NOW);
      chunks(sql, 2, 3, 500);
      const { report } = wholeRun(sql, NOW + GRACE_NS + MARGIN_NS + 1n);
      const states = sql.exec<{ state: number }>("SELECT state FROM chunks").toArray().map((r) => r.state);
      return { report, states };
    });
    expect(result.report).toMatchObject({ unreferenced: 3, expired: 2, expiredBytes: 1000 });
    expect(result.states).toEqual([0, 0, 0]);
  });

  it("keeps the chunks a Commit lands during the run marked, whether the run has passed its pages or not", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      const file = open(
        sql,
        { session: "a", path: ["f"], disposition: Disposition.CREATE, want: Want.FILE, attributes: 0, access: READ | WRITE | DELETE, share: ALL, posix: false },
        NOW,
      );
      const before = chunks(sql, 0, 2);
      commit(sql, { session: "a", id: file.entry.id, handle: file.handle, baseGeneration: 0, size: 200, extents: before }, NOW);
      const after = chunks(sql, 2, 4);
      startRun(sql, NOW);
      // Marks every page, so the run has passed the file's, and starts sweeping.
      while (sql.exec<{ phase: number }>("SELECT phase FROM gc").one().phase === 1) {
        runBatch(sql, NOW);
      }
      commit(sql, { session: "a", id: file.entry.id, handle: file.handle, baseGeneration: 1, size: 200, extents: after }, NOW);
      let report: Report | undefined;
      while (report === undefined) {
        report = runBatch(sql, NOW).report;
      }
      return { report, landed: unreferencedSince(sql, 2), replaced: unreferencedSince(sql, 0) };
    });
    // The replaced chunks are still marked from the run's start: they're
    // found unreferenced by the next run.
    expect(result.report).toMatchObject({ referenced: 4, unreferenced: 0 });
    expect(result.landed).toBeNull();
    expect(result.replaced).toBeNull();
  });

  it("marks nothing for a Commit when no run is in progress", async () => {
    const marked = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      markExtents(sql, chunks(sql, 0, 1));
      return sql.exec<{ marked: number | null }>("SELECT marked FROM chunks").one().marked;
    });
    expect(marked).toBeNull();
  });

  it("stays within the per-batch bounds over a Volume with many files and chunks", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      // 3,000 one-chunk files, a 6,000-chunk file over six pages, and 12,000
      // chunks nothing references: 21,000 chunks in all.
      for (let n = 0; n < 3000; n++) {
        writeExtents(sql, 100 + n, 1, chunks(sql, n, n + 1));
      }
      writeExtents(sql, 10, 1, chunks(sql, 3000, 9000));
      chunks(sql, 9000, 21_000);
      startRun(sql, NOW);
      const batches = [];
      for (;;) {
        const batch = runBatch(sql, NOW);
        batches.push(batch);
        if (batch.report !== undefined) {
          return { batches, report: batch.report };
        }
      }
    });
    for (const batch of result.batches) {
      expect(batch.pages).toBeLessThanOrEqual(MARK_BATCH_PAGES);
      expect(batch.extents).toBeLessThanOrEqual(MARK_BATCH_EXTENTS);
      expect(batch.chunks).toBeLessThanOrEqual(SWEEP_BATCH_CHUNKS);
    }
    expect(result.batches.reduce((n, b) => n + b.extents, 0)).toBe(9000);
    expect(result.batches.reduce((n, b) => n + b.chunks, 0)).toBe(21_000);
    expect(result.report).toMatchObject({ referenced: 9000, unreferenced: 12_000, batches: result.batches.length });
  });
});

describe("garbage collection in a Volume's object", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  /** Moves the dev-style object's last run back by `ns`, as if it finished then. */
  function lastRunAgo(stub: DurableObjectStub<VolumeObject>, ns: bigint): Promise<void> {
    return runInDurableObject(stub, (_, state) => {
      state.storage.sql.exec(
        "UPDATE gc SET finished_ns = CAST(? AS INTEGER)",
        (BigInt(Date.now()) * 1_000_000n - ns).toString(),
      );
    });
  }

  function running(stub: DurableObjectStub<VolumeObject>): Promise<boolean> {
    return runInDurableObject(stub, (_, state) => state.storage.sql.exec<{ started: number | null }>("SELECT started_ns AS started FROM gc").one().started !== null);
  }

  function alarm(stub: DurableObjectStub<VolumeObject>): Promise<number | null> {
    return runInDurableObject(stub, (_, state) => state.storage.getAlarm());
  }

  it("doesn't start a run within a day of the last", async () => {
    const stub = fresh();
    await lastRunAgo(stub, RUN_INTERVAL_NS - NS_PER_DAY / 24n);
    expect(await stub.download(1)).toBeNull();
    expect(await running(stub)).toBe(false);
    expect(await alarm(stub)).toBeNull();
  });

  it("starts a run at the first call after a day, with its first batch an alarm a second away", async () => {
    const stub = fresh();
    await lastRunAgo(stub, RUN_INTERVAL_NS + 1n);
    const before = Date.now();
    await stub.download(1);
    expect(await running(stub)).toBe(true);
    const at = await alarm(stub);
    expect(at).not.toBeNull();
    expect(at ?? 0).toBeGreaterThanOrEqual(before + GC_START_MS);
  });

  it("runs its batches in alarms, logs what it found, and leaves no alarm pending", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const stub = fresh();
    await runInDurableObject(stub, (instance, state) => {
      const { sql } = state.storage;
      writeExtents(sql, 10, 1, chunks(sql, 0, 5));
      chunks(sql, 5, 8);
      instance.gcLimits = { markExtents: 2, markPages: 2, sweepChunks: 3 };
    });
    await lastRunAgo(stub, RUN_INTERVAL_NS + 1n);
    await stub.download(1);
    let alarms = 0;
    while (await runDurableObjectAlarm(stub)) {
      alarms++;
    }
    expect(alarms).toBeGreaterThan(2);
    expect(await alarm(stub)).toBeNull();
    expect(await running(stub)).toBe(false);
    expect(log).toHaveBeenCalledWith(
      expect.objectContaining({ message: "garbage collection mark", referenced: 5, unreferenced: 3, batches: alarms }),
    );
    // The next call is within a day of the run.
    await stub.download(1);
    expect(await running(stub)).toBe(false);
  });

  it("schedules a batch again if the object restarts mid-run without an alarm pending", async () => {
    const stub = fresh();
    await lastRunAgo(stub, RUN_INTERVAL_NS + 1n);
    await stub.download(1);
    await runInDurableObject(stub, (_, state) => state.storage.deleteAlarm());
    await evictDurableObject(stub);
    expect(await alarm(stub)).not.toBeNull();
    while (await runDurableObjectAlarm(stub)) {
      // Each runs a batch.
    }
    expect(await running(stub)).toBe(false);
  });

  it("resumes a run where it was after the object restarts", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const stub = fresh();
    await runInDurableObject(stub, (instance, state) => {
      const { sql } = state.storage;
      writeExtents(sql, 10, 1, chunks(sql, 0, 4));
      chunks(sql, 4, 10);
      instance.gcLimits = { markExtents: 1024, markPages: 1, sweepChunks: 3 };
    });
    await lastRunAgo(stub, RUN_INTERVAL_NS + 1n);
    await stub.download(1);
    // Marks the page, then sweeps the first three chunks.
    expect(await runDurableObjectAlarm(stub)).toBe(true);
    expect(await runDurableObjectAlarm(stub)).toBe(true);
    expect(await runDurableObjectAlarm(stub)).toBe(true);

    await evictDurableObject(stub);
    // The restarted object has the default limits, so one batch finishes.
    while (await runDurableObjectAlarm(stub)) {
      // Each runs a batch.
    }
    expect(await running(stub)).toBe(false);
    expect(log).toHaveBeenCalledWith(
      expect.objectContaining({ message: "garbage collection mark", referenced: 4, unreferenced: 6 }),
    );
  });
});
