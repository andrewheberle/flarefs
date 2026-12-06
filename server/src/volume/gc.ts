import { ChunkState } from "./chunks";
import type { Extent } from "./extents";

/**
 * Garbage collection's mark (ADR 0022), reporting only for now: a run finds
 * which chunks nothing references, and since when, without condemning or
 * deleting any. Like volume.ts, these run inside the caller's transaction.
 *
 * A run has two phases. It marks every chunk the extent pages name, a few
 * pages at a time, then sweeps the `chunks` table in hash order, giving each
 * live chunk it didn't mark an `unreferenced_since` and counting what it
 * finds. Its progress is kept in the `gc` row, so it survives the object
 * restarting, and it never holds the set of chunks in memory: a Volume can
 * have millions, and the object has 128 MB.
 */

const NS_PER_MS = 1_000_000n;
const NS_PER_DAY = 24n * 60n * 60n * 1000n * NS_PER_MS;

/** How long after a run finishes the next may start: 24 hours. */
export const RUN_INTERVAL_NS = NS_PER_DAY;

/**
 * How long a chunk is kept after its last reference goes: the 30 days of
 * the object's point-in-time recovery (ADR 0022).
 */
export const GRACE_NS = 30n * NS_PER_DAY;

/**
 * Kept on top of {@link GRACE_NS} before a chunk may be deleted: a day, for
 * a run's lag behind the moment the last reference went.
 */
export const MARGIN_NS = NS_PER_DAY;

/**
 * The most extents one batch marks. Each is an indexed UPDATE of its
 * chunk's row: 4,096 took about 15 ms in SQLite with a million chunks.
 */
export const MARK_BATCH_EXTENTS = 4096;

/** The most extent pages one batch reads, for Volumes of many small files. */
export const MARK_BATCH_PAGES = 256;

/**
 * The most chunks one batch sweeps. A sweep reads and updates a range of
 * rows in hash order, which is far cheaper than marking: 4,096 took about
 * 1.5 ms.
 */
export const SWEEP_BATCH_CHUNKS = 16_384;

/** How much one batch may do. Tests lower the limits to make runs of many batches. */
export interface Limits {
  readonly markExtents: number;
  readonly markPages: number;
  readonly sweepChunks: number;
}

/** The limits a batch runs with: {@link MARK_BATCH_EXTENTS}, {@link MARK_BATCH_PAGES} and {@link SWEEP_BATCH_CHUNKS}. */
export const LIMITS: Limits = {
  markExtents: MARK_BATCH_EXTENTS,
  markPages: MARK_BATCH_PAGES,
  sweepChunks: SWEEP_BATCH_CHUNKS,
};

/** A packed extent's length in a page: see extents.ts (ADR 0012). */
const PACKED_LENGTH = 8 + 4 + 32;

/** The phase of a run in progress, as `gc.phase` stores it. */
const Phase = { MARK: 1, SWEEP: 2 } as const;

/** What a finished run found, which the object logs. */
export interface Report {
  /** The run's number, counting from 1 for the Volume's first. */
  readonly run: number;
  /** Chunks any extent page names, in any state, and their bytes. */
  readonly referenced: number;
  readonly referencedBytes: number;
  /** Live chunks nothing references, and their bytes. */
  readonly unreferenced: number;
  readonly unreferencedBytes: number;
  /**
   * Of those, the chunks unreferenced for longer than {@link GRACE_NS}
   * plus {@link MARGIN_NS} when the run started, which deletion would remove.
   */
  readonly expired: number;
  readonly expiredBytes: number;
  readonly durationMs: number;
  readonly batches: number;
}

/** What one batch did: how much work, and the report if it finished the run. */
export interface Batch {
  readonly pages: number;
  readonly extents: number;
  readonly chunks: number;
  /** Set when this batch finished the run. */
  readonly report?: Report;
}

/**
 * When the next run may start, in nanoseconds, or `null` if one is in
 * progress, which its alarms drive.
 */
export function nextRunAt(sql: SqlStorage): bigint | null {
  const row = sql
    .exec<{ finished: string; running: number }>(
      "SELECT CAST(finished_ns AS TEXT) AS finished, started_ns IS NOT NULL AS running FROM gc",
    )
    .one();
  return row.running ? null : BigInt(row.finished) + RUN_INTERVAL_NS;
}

/** Starts a run at `now`, from its first extent page. */
export function startRun(sql: SqlStorage, now: bigint): void {
  sql.exec(
    `UPDATE gc SET run = run + 1, started_ns = CAST(? AS INTEGER), phase = ?,
       page_ino = 0, page_generation = 0, page = 0, chunk = x'', batches = 0,
       referenced = 0, referenced_bytes = 0, unreferenced = 0, unreferenced_bytes = 0,
       expired = 0, expired_bytes = 0`,
    now.toString(),
    Phase.MARK,
  );
}

/**
 * Marks the chunks `extents` name as referenced, if a run is in progress:
 * a Commit calls it as it lands, so a run can't miss chunks written to
 * pages it has already passed. A marked chunk's `unreferenced_since` is
 * cleared.
 */
export function markExtents(sql: SqlStorage, extents: readonly Extent[]): void {
  const run = runInProgress(sql);
  if (run === null) {
    return;
  }
  for (const extent of extents) {
    mark(sql, run, extent.sha256.slice().buffer);
  }
}

/**
 * Does one bounded batch of the run in progress: marks the extents of up to
 * `limits.markPages` pages, and up to `limits.markExtents` of them unless one
 * page holds more, or sweeps up to `limits.sweepChunks` chunks. It finishes
 * the run once the sweep passes the last chunk.
 *
 * @throws Error if no run is in progress.
 */
export function runBatch(sql: SqlStorage, now: bigint, limits: Limits = LIMITS): Batch {
  const state = sql
    .exec<{ run: number; phase: number | null; ino: number; generation: number; page: number; chunk: ArrayBuffer }>(
      "SELECT run, phase, page_ino AS ino, page_generation AS generation, page, chunk FROM gc",
    )
    .one();
  sql.exec("UPDATE gc SET batches = batches + 1");
  switch (state.phase) {
    case Phase.MARK:
      return markBatch(sql, state.run, state, limits);
    case Phase.SWEEP:
      return sweepBatch(sql, state.run, state.chunk, now, limits);
    case null:
      throw new Error("no garbage collection run is in progress");
    default:
      throw new Error(`a garbage collection run in an unknown phase ${String(state.phase)}`);
  }
}

/** The run in progress's number, or `null` if there's none. */
function runInProgress(sql: SqlStorage): number | null {
  const row = sql.exec<{ run: number; running: number }>("SELECT run, started_ns IS NOT NULL AS running FROM gc").one();
  return row.running ? row.run : null;
}

/** Marks the chunk whose SHA-256 is `key` as referenced by run `run`. */
function mark(sql: SqlStorage, run: number, key: ArrayBuffer): void {
  // Skips a chunk this run has marked already, so repeats write nothing.
  sql.exec(
    "UPDATE chunks SET marked = ?, unreferenced_since = NULL WHERE hash = ? AND marked IS NOT ?",
    run,
    key,
    run,
  );
}

/** Marks the extents of the pages after the cursor, then moves it on. */
function markBatch(
  sql: SqlStorage,
  run: number,
  cursor: { readonly ino: number; readonly generation: number; readonly page: number },
  limits: Limits,
): Batch {
  const rows = sql.exec<{ ino: number; generation: number; page: number; extents: ArrayBuffer }>(
    `SELECT ino, generation, page, extents FROM extent_pages
     WHERE (ino, generation, page) > (?, ?, ?)
     ORDER BY ino, generation, page LIMIT ?`,
    cursor.ino,
    cursor.generation,
    cursor.page,
    limits.markPages,
  );
  let pages = 0;
  let extents = 0;
  let last: { ino: number; generation: number; page: number } | null = null;
  for (const row of rows) {
    const { extents: blob } = row;
    if (!(blob instanceof ArrayBuffer) || blob.byteLength % PACKED_LENGTH !== 0) {
      throw new Error(`malformed extent page of ${String(row.ino)}`);
    }
    const count = blob.byteLength / PACKED_LENGTH;
    // The first page is always marked, however many extents it holds.
    if (pages > 0 && extents + count > limits.markExtents) {
      break;
    }
    for (let at = 0; at < blob.byteLength; at += PACKED_LENGTH) {
      mark(sql, run, blob.slice(at + 12, at + 12 + 32));
    }
    pages++;
    extents += count;
    last = { ino: row.ino, generation: row.generation, page: row.page };
  }
  if (last === null) {
    sql.exec("UPDATE gc SET phase = ?", Phase.SWEEP);
  } else {
    sql.exec("UPDATE gc SET page_ino = ?, page_generation = ?, page = ?", last.ino, last.generation, last.page);
  }
  return { pages, extents, chunks: 0 };
}

/**
 * Sweeps the chunks after `after` in hash order: counts them, and gives
 * each live chunk this run didn't mark an `unreferenced_since` of the run's
 * start, if it has none. Finishes the run after the last chunk.
 */
function sweepBatch(sql: SqlStorage, run: number, after: ArrayBuffer, now: bigint, limits: Limits): Batch {
  const bound = sql
    .exec<{ hash: ArrayBuffer }>(
      "SELECT hash FROM chunks WHERE hash > ? ORDER BY hash LIMIT 1 OFFSET ?",
      after,
      limits.sweepChunks - 1,
    )
    .toArray()[0]?.hash;
  // The range is (after, bound], or everything after `after` in the run's last batch.
  const range = bound === undefined ? [after] : [after, bound];
  const started = sql.exec<{ started: string }>("SELECT CAST(started_ns AS TEXT) AS started FROM gc").one().started;
  const expiredBefore = (BigInt(started) - GRACE_NS - MARGIN_NS).toString();

  // ?1 is the run, ?2 the live state, ?3 the expiry time, and ?4 and ?5 the range.
  const inRange = bound === undefined ? "hash > ?4" : "hash > ?4 AND hash <= ?5";
  const unmarkedLive = "marked IS NOT ?1 AND state = ?2";
  const expired = `${unmarkedLive} AND unreferenced_since < CAST(?3 AS INTEGER)`;
  const counts = sql
    .exec<{
      chunks: number;
      referenced: number;
      referenced_bytes: number;
      unreferenced: number;
      unreferenced_bytes: number;
      expired: number;
      expired_bytes: number;
    }>(
      `SELECT
         COUNT(*) AS chunks,
         COALESCE(SUM(marked IS ?1), 0) AS referenced,
         COALESCE(SUM(CASE WHEN marked IS ?1 THEN len END), 0) AS referenced_bytes,
         COALESCE(SUM(${unmarkedLive}), 0) AS unreferenced,
         COALESCE(SUM(CASE WHEN ${unmarkedLive} THEN len END), 0) AS unreferenced_bytes,
         COALESCE(SUM(${expired}), 0) AS expired,
         COALESCE(SUM(CASE WHEN ${expired} THEN len END), 0) AS expired_bytes
       FROM chunks WHERE ${inRange}`,
      run,
      ChunkState.LIVE,
      expiredBefore,
      ...range,
    )
    .one();
  sql.exec(
    `UPDATE chunks SET unreferenced_since = CAST(?3 AS INTEGER)
     WHERE ${inRange} AND ${unmarkedLive} AND unreferenced_since IS NULL`,
    run,
    ChunkState.LIVE,
    started,
    ...range,
  );
  sql.exec(
    `UPDATE gc SET referenced = referenced + ?, referenced_bytes = referenced_bytes + ?,
       unreferenced = unreferenced + ?, unreferenced_bytes = unreferenced_bytes + ?,
       expired = expired + ?, expired_bytes = expired_bytes + ?`,
    counts.referenced,
    counts.referenced_bytes,
    counts.unreferenced,
    counts.unreferenced_bytes,
    counts.expired,
    counts.expired_bytes,
  );
  if (bound !== undefined) {
    sql.exec("UPDATE gc SET chunk = ?", bound);
    return { pages: 0, extents: 0, chunks: counts.chunks };
  }
  return { pages: 0, extents: 0, chunks: counts.chunks, report: finish(sql, now) };
}

/** Ends the run in progress at `now`, and returns what it found. */
function finish(sql: SqlStorage, now: bigint): Report {
  const row = sql
    .exec<{
      run: number;
      started: string;
      batches: number;
      referenced: number;
      referenced_bytes: number;
      unreferenced: number;
      unreferenced_bytes: number;
      expired: number;
      expired_bytes: number;
    }>(
      `SELECT run, CAST(started_ns AS TEXT) AS started, batches, referenced, referenced_bytes,
         unreferenced, unreferenced_bytes, expired, expired_bytes FROM gc`,
    )
    .one();
  sql.exec("UPDATE gc SET finished_ns = CAST(? AS INTEGER), started_ns = NULL, phase = NULL", now.toString());
  return {
    run: row.run,
    referenced: row.referenced,
    referencedBytes: row.referenced_bytes,
    unreferenced: row.unreferenced,
    unreferencedBytes: row.unreferenced_bytes,
    expired: row.expired,
    expiredBytes: row.expired_bytes,
    durationMs: Number((now - BigInt(row.started)) / NS_PER_MS),
    batches: row.batches,
  };
}
