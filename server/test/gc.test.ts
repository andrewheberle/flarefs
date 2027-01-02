import { env } from "cloudflare:workers";
import {
  createExecutionContext,
  evictDurableObject,
  runInDurableObject,
  waitOnExecutionContext,
} from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Disposition, Want, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { recordChunk } from "../src/volume/chunks";
import { writeExtents, type Extent } from "../src/volume/extents";
import {
  GRACE_NS,
  LIMITS,
  MARGIN_NS,
  MARK_BATCH_EXTENTS,
  MARK_BATCH_PAGES,
  RUN_INTERVAL_NS,
  SWEEP_BATCH_CHUNKS,
  clearUnreferenced,
  runBatch,
  startRun,
  type Batch,
  type Limits,
  type Mark,
  type Report,
} from "../src/volume/gc";
import { GC_RETRY_MS, GC_START_MS, type VolumeObject } from "../src/volume/object";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import { open } from "../src/volume/volume";
import worker from "../src/worker";
import { runAlarm } from "./alarm";
import { connect, hello, type TestClient } from "./client";
import { devAuth } from "./key";
import { commit } from "./referencing";

const NS_PER_DAY = 24n * 60n * 60n * 1_000_000_000n;
const NOW = 1_000n * NS_PER_DAY;

/** A Volume object of its own, so each test starts with an empty Volume. */
function fresh(): DurableObjectStub<VolumeObject> {
  return env.VOLUMES.get(env.VOLUMES.idFromName(`gc-${crypto.randomUUID()}`));
}

/** A made-up SHA-256, different for each `n`, and in the order of `n`. */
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
    recordChunk(sql, toHex(sha256), length, 1n, true);
    extents.push({ sha256, length });
  }
  return extents;
}

/** The `unreferenced_since` of the chunk whose SHA-256 is `hash`, as text, or `null`. */
function sinceOf(sql: SqlStorage, hash: Uint8Array): string | null {
  return sql
    .exec<{ since: string | null }>(
      "SELECT CAST(unreferenced_since AS TEXT) AS since FROM chunks WHERE hash = ?",
      hash.slice().buffer,
    )
    .one().since;
}

/** Chunk `n`'s `unreferenced_since`, as text, or `null`. */
function unreferencedSince(sql: SqlStorage, n: number): string | null {
  return sinceOf(sql, hashOf(n));
}

/** A run, driven a batch at a time as the object's alarms drive it. */
class Run {
  private mark: Mark | null = null;
  readonly batches: Batch[] = [];

  constructor(
    private readonly sql: SqlStorage,
    private readonly now: bigint,
    private readonly limits: Limits = LIMITS,
  ) {
    startRun(sql, now);
  }

  /** Runs one batch. */
  step(): Batch {
    const { batch, mark } = runBatch(this.sql, this.mark, this.now, this.limits);
    this.mark = mark;
    this.batches.push(batch);
    return batch;
  }

  /** Runs batches until the slice's set is sealed, by the batch that reads no page. */
  readAll(): void {
    while (this.step().pages > 0) {
      // Each reads more pages.
    }
  }

  /** Runs batches to the end of the run. */
  finish(): Report {
    for (;;) {
      const { report } = this.step();
      if (report !== undefined) {
        return report;
      }
    }
  }

  /** Adds a Commit's chunks to the run's set, as the object does. */
  note(extents: readonly Extent[]): void {
    this.mark?.note(extents);
  }

  /** Whether the run's set has overflowed, so the next batch starts its slice again. */
  get overflowed(): boolean {
    return this.mark?.overflowed ?? false;
  }
}

/** Runs a whole run at `now`. */
function wholeRun(sql: SqlStorage, now: bigint, limits: Limits = LIMITS): Report {
  return new Run(sql, now, limits).finish();
}

/** `sql`, counting the rows its statements write. */
function counting(sql: SqlStorage): { sql: SqlStorage; written: () => number } {
  const cursors: SqlStorageCursor<Record<string, SqlStorageValue>>[] = [];
  const counted = new Proxy(sql, {
    get(target, key, receiver): unknown {
      if (key !== "exec") {
        return Reflect.get(target, key, receiver) as unknown;
      }
      return (query: string, ...bindings: unknown[]) => {
        const cursor = target.exec(query, ...bindings);
        cursors.push(cursor);
        return cursor;
      };
    },
  });
  return { sql: counted, written: () => cursors.reduce((n, c) => n + c.rowsWritten, 0) };
}

describe("a mark run", () => {
  it("reports referenced and unreferenced chunks, and gives the unreferenced ones the run's start", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      writeExtents(sql, 10, 1, chunks(sql, 0, 3, 100));
      chunks(sql, 3, 5, 1000);
      const report = wholeRun(sql, NOW);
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
      written: 2,
      slices: 1,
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
      const report = wholeRun(sql, NOW + 2n * NS_PER_DAY);
      return { kept, cleared: unreferencedSince(sql, 0), report };
    });
    expect(result.kept).toBe(NOW.toString());
    expect(result.cleared).toBeNull();
    expect(result.report).toMatchObject({ run: 3, referenced: 1, unreferenced: 0, written: 1 });
  });

  it("stamps an unreferenced chunk with when the run found it, not when the run started", async () => {
    const since = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      chunks(sql, 0, 1);
      startRun(sql, NOW);
      // A run that took a day and a half to reach its sweep, as one retrying a failed batch might.
      const later = NOW + (3n * NS_PER_DAY) / 2n;
      let mark: Mark | null = null;
      for (;;) {
        const next = runBatch(sql, mark, later);
        if (next.batch.report !== undefined) {
          return unreferencedSince(sql, 0);
        }
        mark = next.mark;
      }
    });
    expect(since).toBe((NOW + (3n * NS_PER_DAY) / 2n).toString());
  });

  it("counts as expired the chunks unreferenced longer than the grace period and margin, and changes no state", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      chunks(sql, 0, 2, 500);
      wholeRun(sql, NOW);
      chunks(sql, 2, 3, 500);
      const report = wholeRun(sql, NOW + GRACE_NS + MARGIN_NS + 1n);
      const states = sql.exec<{ state: number }>("SELECT state FROM chunks").toArray().map((r) => r.state);
      return { report, states };
    });
    expect(result.report).toMatchObject({ unreferenced: 3, expired: 2, expiredBytes: 1000 });
    expect(result.states).toEqual([0, 0, 0]);
  });

  it("writes no chunk's row when no chunk has changed since the last run", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      writeExtents(state.storage.sql, 10, 1, chunks(state.storage.sql, 0, 2000));
      chunks(state.storage.sql, 2000, 3000);
      wholeRun(state.storage.sql, NOW);
      const { sql, written } = counting(state.storage.sql);
      const report = wholeRun(sql, NOW + NS_PER_DAY);
      return { report, written: written() };
    });
    expect(result.report).toMatchObject({ referenced: 2000, unreferenced: 1000, written: 0 });
    // Only the gc row: the run's start, its one slice and its finish.
    expect(result.written).toBe(3);
  });

  it("keeps the chunks a Commit lands during the run referenced, whether the run has swept them or not", async () => {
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
      const run = new Run(sql, NOW, { ...LIMITS, sweepChunks: 3 });
      // The run reads every page, then sweeps chunks 0 to 2. Chunk 2 isn't
      // referenced yet, and chunk 3 isn't swept.
      run.readAll();
      run.step();
      const swept = unreferencedSince(sql, 2);
      commit(sql, { session: "a", id: file.entry.id, handle: file.handle, baseGeneration: 1, size: 200, extents: after }, NOW);
      run.note(after);
      const report = run.finish();
      return { report, swept, landed: [unreferencedSince(sql, 2), unreferencedSince(sql, 3)], replaced: unreferencedSince(sql, 0) };
    });
    expect(result.swept).toBe(NOW.toString());
    // The Commit clears the swept chunk's time, and the run finds the other referenced.
    expect(result.landed).toEqual([null, null]);
    // The replaced chunks were in the set from the run's start, so the next run finds them unreferenced.
    expect(result.replaced).toBeNull();
    expect(result.report).toMatchObject({ referenced: 3, unreferenced: 1 });
  });

  it("starts the slice again when Commits overflow its set during the sweep", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      writeExtents(sql, 10, 1, chunks(sql, 0, 2));
      const run = new Run(sql, NOW, { ...LIMITS, sweepChunks: 1, slicePrefixes: 4 });
      run.readAll();
      run.step();
      // A Commit of ten more chunks lands mid-sweep: more than the set holds.
      const committed = chunks(sql, 2, 12);
      writeExtents(sql, 11, 1, committed);
      run.note(committed);
      const overflowed = run.overflowed;
      const restarted = run.step();
      const report = run.finish();
      const unreferenced = sql.exec<{ n: number }>("SELECT COUNT(*) AS n FROM chunks WHERE unreferenced_since IS NOT NULL").one().n;
      return { overflowed, restarted, report, unreferenced };
    });
    expect(result.overflowed).toBe(true);
    // The next batch reads extent pages again, rather than sweeping.
    expect(result.restarted.pages).toBeGreaterThan(0);
    expect(result.report).toMatchObject({ referenced: 12, unreferenced: 0 });
    expect(result.unreferenced).toBe(0);
  });

  it("clears the time of a chunk a Commit references, and writes nothing for a chunk without one", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      const extents = chunks(state.storage.sql, 0, 2);
      state.storage.sql.exec("UPDATE chunks SET unreferenced_since = 5 WHERE hash = ?", hashOf(0).slice().buffer);
      const { sql, written } = counting(state.storage.sql);
      clearUnreferenced(sql, extents);
      return { written: written(), since: [unreferencedSince(sql, 0), unreferencedSince(sql, 1)] };
    });
    expect(result.since).toEqual([null, null]);
    expect(result.written).toBe(1);
  });

  it("stays within the per-batch bounds over a Volume with many files and chunks", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      // 5,000 one-chunk files, a 40,000-chunk file over 40 pages, and 20,000
      // chunks nothing references: 65,000 chunks in all.
      for (let n = 0; n < 5000; n++) {
        writeExtents(sql, 100 + n, 1, chunks(sql, n, n + 1));
      }
      writeExtents(sql, 10, 1, chunks(sql, 5000, 45_000));
      chunks(sql, 45_000, 65_000);
      const run = new Run(sql, NOW);
      const report = run.finish();
      return { batches: run.batches, report };
    });
    for (const batch of result.batches) {
      expect(batch.pages).toBeLessThanOrEqual(MARK_BATCH_PAGES);
      expect(batch.extents).toBeLessThanOrEqual(MARK_BATCH_EXTENTS);
      expect(batch.chunks).toBeLessThanOrEqual(SWEEP_BATCH_CHUNKS);
    }
    expect(result.batches.reduce((n, b) => n + b.extents, 0)).toBe(45_000);
    expect(result.batches.reduce((n, b) => n + b.chunks, 0)).toBe(65_000);
    expect(result.report).toMatchObject({ referenced: 45_000, unreferenced: 20_000, batches: result.batches.length });
  });

  it("works through slices when the referenced chunks don't fit in one, finding each chunk once", async () => {
    const result = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      // Every other chunk referenced, 100 to a file.
      const all = chunks(sql, 0, 6000);
      for (let file = 0; file < 30; file++) {
        writeExtents(sql, 10 + file, 1, all.slice(file * 200, (file + 1) * 200).filter((_, i) => i % 2 === 0));
      }
      const run = new Run(sql, NOW, { markExtents: 500, markPages: 4, sweepChunks: 700, slicePrefixes: 512 });
      const report = run.finish();
      const unreferenced = sql
        .exec<{ n: number }>("SELECT COUNT(*) AS n FROM chunks WHERE unreferenced_since = CAST(? AS INTEGER)", NOW.toString())
        .one().n;
      return { report, unreferenced, chunks: run.batches.reduce((n, b) => n + b.chunks, 0) };
    });
    expect(result.report.slices).toBeGreaterThan(3);
    expect(result.report).toMatchObject({ referenced: 3000, unreferenced: 3000, written: 3000 });
    expect(result.unreferenced).toBe(3000);
    expect(result.chunks).toBe(6000);
  });

  it("starts the slice again when it has no Mark, counting each chunk once", async () => {
    const report = await runInDurableObject(fresh(), (_, state) => {
      const { sql } = state.storage;
      writeExtents(sql, 10, 1, chunks(sql, 0, 4));
      chunks(sql, 4, 10);
      const limits = { ...LIMITS, sweepChunks: 3 };
      startRun(sql, NOW);
      // Reads the page, seals the set and sweeps three chunks, then loses the Mark, as a restart does.
      let mark: Mark | null = null;
      for (let i = 0; i < 3; i++) {
        mark = runBatch(sql, mark, NOW, limits).mark;
      }
      mark = null;
      for (;;) {
        const next = runBatch(sql, mark, NOW, limits);
        if (next.batch.report !== undefined) {
          return next.batch.report;
        }
        mark = next.mark;
      }
    });
    expect(report).toMatchObject({ referenced: 4, unreferenced: 6, slices: 1 });
  });
});

describe("garbage collection in a Volume's object", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  /** Moves the object's last run back by `ns`, as if it finished then. */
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
      instance.background.limits.mark = { ...LIMITS, markExtents: 2, markPages: 2, sweepChunks: 3 };
    });
    await lastRunAgo(stub, RUN_INTERVAL_NS + 1n);
    await stub.download(1);
    let alarms = 0;
    while (await runAlarm(stub)) {
      alarms++;
    }
    expect(alarms).toBeGreaterThan(2);
    expect(await alarm(stub)).toBeNull();
    expect(await running(stub)).toBe(false);
    expect(log).toHaveBeenCalledWith(
      expect.objectContaining({ message: "garbage collection", referenced: 5, unreferenced: 3, batches: alarms }),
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
    while (await runAlarm(stub)) {
      // Each runs a batch.
    }
    expect(await running(stub)).toBe(false);
  });

  it("tries a failed batch again a minute later, starting its slice again", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const stub = fresh();
    await runInDurableObject(stub, (instance, state) => {
      const { sql } = state.storage;
      writeExtents(sql, 10, 1, chunks(sql, 0, 3));
      chunks(sql, 3, 5);
      // A malformed page after the good one, so the second batch fails partway through the read.
      sql.exec("INSERT INTO extent_pages (ino, generation, page, extents) VALUES (11, 1, 0, ?)", new ArrayBuffer(7));
      instance.background.limits.mark = { ...LIMITS, markPages: 1 };
    });
    await lastRunAgo(stub, RUN_INTERVAL_NS + 1n);
    await stub.download(1);
    expect(await runAlarm(stub)).toBe(true);
    const before = Date.now();
    expect(await runAlarm(stub)).toBe(true);
    expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "garbage collection batch" }));
    expect(await alarm(stub) ?? 0).toBeGreaterThanOrEqual(before + GC_RETRY_MS);
    expect(await running(stub)).toBe(true);

    await runInDurableObject(stub, (_, state) => {
      state.storage.sql.exec("DELETE FROM extent_pages WHERE ino = 11");
    });
    while (await runAlarm(stub)) {
      // Each runs a batch.
    }
    expect(await running(stub)).toBe(false);
    // The set the failed batch had begun is set aside: the slice reads its page again, seals and sweeps,
    // and then the run deletes, names the chunks and lists R2, and trims.
    expect(log).toHaveBeenCalledWith(
      expect.objectContaining({ message: "garbage collection", referenced: 3, unreferenced: 2, batches: 7 }),
    );
  });

  it("rolls back a batch that fails after writing to a chunk, and tries it again", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const stub = fresh();
    await runInDurableObject(stub, (instance, state) => {
      const { sql } = state.storage;
      chunks(sql, 0, 2);
      // Chunk 1's time isn't a number, so the sweep fails on it, after stamping chunk 0.
      sql.exec("UPDATE chunks SET unreferenced_since = 'x' WHERE hash = ?", hashOf(1).slice().buffer);
      instance.background.limits.mark = { ...LIMITS, sweepChunks: 2 };
    });
    await lastRunAgo(stub, RUN_INTERVAL_NS + 1n);
    await stub.download(1);
    // Reads the pages, which there are none of, and seals the set.
    expect(await runAlarm(stub)).toBe(true);
    const before = Date.now();
    expect(await runAlarm(stub)).toBe(true);
    expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "garbage collection batch" }));
    expect(await alarm(stub) ?? 0).toBeGreaterThanOrEqual(before + GC_RETRY_MS);
    // The batch's stamp of chunk 0 rolled back with it.
    expect(await runInDurableObject(stub, (_, state) => unreferencedSince(state.storage.sql, 0))).toBeNull();

    await runInDurableObject(stub, (_, state) => {
      state.storage.sql.exec("UPDATE chunks SET unreferenced_since = NULL WHERE hash = ?", hashOf(1).slice().buffer);
    });
    while (await runAlarm(stub)) {
      // Each runs a batch.
    }
    expect(await running(stub)).toBe(false);
    expect(log).toHaveBeenCalledWith(
      expect.objectContaining({ message: "garbage collection", unreferenced: 2, written: 2 }),
    );
  });

  it("starts its slice again after the object restarts, and counts each chunk once", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const stub = fresh();
    await runInDurableObject(stub, (instance, state) => {
      const { sql } = state.storage;
      writeExtents(sql, 10, 1, chunks(sql, 0, 4));
      chunks(sql, 4, 10);
      instance.background.limits.mark = { ...LIMITS, markPages: 1, sweepChunks: 3 };
    });
    await lastRunAgo(stub, RUN_INTERVAL_NS + 1n);
    await stub.download(1);
    // Reads the page, seals the set, then sweeps the first three chunks.
    expect(await runAlarm(stub)).toBe(true);
    expect(await runAlarm(stub)).toBe(true);
    expect(await runAlarm(stub)).toBe(true);

    await evictDurableObject(stub);
    // The restarted object has the default limits: one batch reads, one seals and one sweeps.
    while (await runAlarm(stub)) {
      // Each runs a batch.
    }
    expect(await running(stub)).toBe(false);
    expect(log).toHaveBeenCalledWith(
      expect.objectContaining({ message: "garbage collection", referenced: 4, unreferenced: 6 }),
    );
  });
});

describe("Commits to a Volume's object during a run", () => {
  const dev = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

  interface Chunk {
    readonly bytes: Uint8Array<ArrayBuffer>;
    readonly sha256: Uint8Array;
    readonly hex: string;
  }

  async function newChunk(): Promise<Chunk> {
    const bytes = new Uint8Array(100);
    crypto.getRandomValues(bytes);
    const sha256 = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
    return { bytes, sha256, hex: toHex(sha256) };
  }

  /** Uploads a chunk to the dev Volume through the Worker, as a client does. */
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

  /**
   * Creates a file open for writing, and sends a Commit of `chunk` to it,
   * held for the chunk's upload if `held`.
   */
  async function commitTo(client: TestClient, chunk: Chunk, held: boolean): Promise<{ reply: Promise<Reply> }> {
    const opened = await client.call({
      case: "open",
      value: {
        path: [`gc-${crypto.randomUUID()}`],
        disposition: Disposition.CREATE,
        access: { read: true, write: true },
        share: { read: true, write: true, delete: true },
      },
    });
    if (opened.result.case !== "open") {
      throw new Error(`open: ${JSON.stringify(opened.result)}`);
    }
    const reply = client.call({
      case: "commit",
      value: {
        id: opened.result.value.entry?.id ?? 0n,
        handle: opened.result.value.handle,
        baseGeneration: 0n,
        size: BigInt(chunk.bytes.byteLength),
        extents: [{ sha256: chunk.sha256, length: chunk.bytes.byteLength }],
        awaitChunks: held,
        uploading: held ? [chunk.sha256] : [],
      },
    });
    return { reply };
  }

  afterEach(() =>
    runInDurableObject(dev(), (instance) => {
      instance.background.limits.mark = LIMITS;
    }),
  );

  it("adds their chunks to the run's set, whether they land at once or are held, and a CreateFile's too", async () => {
    const client = await connect();
    await client.call(hello("gc"));
    // A file, so the run has a page to read.
    const page = await newChunk();
    await upload(page);
    expect((await (await commitTo(client, page, false)).reply).result.case).toBe("commit");
    const landed = await newChunk();
    const created = await newChunk();
    const held = await newChunk();
    await upload(landed);
    await upload(created);
    await runInDurableObject(dev(), async (instance, state) => {
      // Every page in one batch, and every chunk in one sweep.
      instance.background.limits.mark = { ...LIMITS, markExtents: 1e9, markPages: 1e9, sweepChunks: 1e9 };
      startRun(state.storage.sql, BigInt(Date.now()) * 1_000_000n);
      await state.storage.setAlarm(Date.now());
    });
    // Reads every page, then seals the set: none of the chunks is in it.
    expect(await runAlarm(dev())).toBe(true);
    expect(await runAlarm(dev())).toBe(true);

    expect((await (await commitTo(client, landed, false)).reply).result.case).toBe("commit");
    const creating = await client.call({
      case: "createFile",
      value: { path: [`gc-${crypto.randomUUID()}`], size: 100n, extents: [{ sha256: created.sha256, length: 100 }] },
    });
    expect(creating.result.case).toBe("createFile");
    const committed = await commitTo(client, held, true);
    await upload(held);
    expect((await committed.reply).result.case).toBe("commit");
    // Sweeps every chunk in one batch, then finishes the run.
    while (await runAlarm(dev())) {
      // Each runs a batch.
    }
    client.close();

    const after = await runInDurableObject(dev(), (_, state) => ({
      landed: sinceOf(state.storage.sql, landed.sha256),
      created: sinceOf(state.storage.sql, created.sha256),
      held: sinceOf(state.storage.sql, held.sha256),
      running: state.storage.sql.exec<{ started: number | null }>("SELECT started_ns AS started FROM gc").one().started,
    }));
    expect(after).toEqual({ landed: null, created: null, held: null, running: null });
  });
});
