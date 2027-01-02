import { ChunkState } from "./chunks";
import { countOf, eachPrefix, oldPageOf, pageOf, type Extent, type Page } from "./extents";

/**
 * Garbage collection's mark (ADR 0022): the first phase of a run, which finds
 * which chunks nothing references, and since when. The phases after it,
 * which condemn and delete chunks, list R2 and trim the `changes` log, are
 * sweep.ts's. Like volume.ts, the SQL here runs inside the caller's
 * transaction.
 *
 * Rows written are billed and rows read almost free, so a run builds the
 * set of referenced chunks in memory from reads, and writes a chunk's row
 * only when it changes: when it's first found unreferenced, or referenced
 * again. Marking each referenced chunk's row would write a row per chunk per
 * run, about 150 million a month for a Volume of 5 million chunks.
 *
 * The set holds each chunk's first 8 bytes, in a {@link Mark}. Two chunks
 * sharing them only keeps an unreferenced one longer. A Volume can have
 * more chunks than fit, so a run works through the hash space in slices,
 * by the hashes' first 4 bytes, each holding at most
 * {@link Limits.slicePrefixes} referenced chunks. For
 * each slice it reads every extent page, then sweeps the slice's chunks
 * against the set. The `gc` row keeps where the current slice starts and
 * what the finished slices counted. The {@link Mark} is the object's memory,
 * and when the object restarts it's lost, so the run starts its slice again.
 */

const NS_PER_MS = 1_000_000n;
const NS_PER_DAY = 24n * 60n * 60n * 1000n * NS_PER_MS;

/** A run's phases, in order, as `gc.phase` stores them. */
export const Phase = {
  /** Finding which chunks nothing references: this module's. */
  MARK: 0,
  /** Condemning unreferenced chunks, and deleting those condemned long enough: sweep.ts's. */
  DELETE: 1,
  /** Listing R2 for objects without a row, and rows without an object: sweep.ts's. */
  LIST: 2,
  /** Trimming the `changes` log, then expiring earlier Generations: sweep.ts's. */
  TRIM: 3,
  /** Deleting the extent pages no Generation names: pages.ts's. */
  PAGES: 4,
} as const;

/** One of the {@link Phase} values. */
export type Phase = (typeof Phase)[keyof typeof Phase];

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
 * The most extents one batch reads into the set. Each is 8 bytes read from
 * a page already in memory.
 */
export const MARK_BATCH_EXTENTS = 32_768;

/**
 * The most extent pages one batch reads, for Volumes of many small files.
 * Each batch is an alarm, and alarms are billed as requests, so batches of
 * small pages go up to the extent limit too.
 */
export const MARK_BATCH_PAGES = 16_384;

/** The most chunks one batch sweeps. */
export const SWEEP_BATCH_CHUNKS = 16_384;

/**
 * The most referenced chunks one slice holds in memory: 18 MB, of the
 * object's 128 MB, in a table of twice as many slots of 9 bytes each.
 */
export const SLICE_PREFIXES = 1_048_576;

/** How much one batch, and one slice, may do. Tests lower the limits to make runs of many batches and slices. */
export interface Limits {
  readonly markExtents: number;
  readonly markPages: number;
  readonly sweepChunks: number;
  /** A power of 2, at least 2. */
  readonly slicePrefixes: number;
}

/** The limits a run works with: {@link MARK_BATCH_EXTENTS}, {@link MARK_BATCH_PAGES}, {@link SWEEP_BATCH_CHUNKS} and {@link SLICE_PREFIXES}. */
export const LIMITS: Limits = {
  markExtents: MARK_BATCH_EXTENTS,
  markPages: MARK_BATCH_PAGES,
  sweepChunks: SWEEP_BATCH_CHUNKS,
  slicePrefixes: SLICE_PREFIXES,
};

/** One past the largest first 4 bytes of a hash: a slice that ends here runs to the end of the hash space. */
export const TOP = 2 ** 32;

/** What a run's mark found, which the run's report includes. */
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
   * plus {@link MARGIN_NS} when the run started. Deletion counts from when a
   * chunk was condemned instead, which is no earlier.
   */
  readonly expired: number;
  readonly expiredBytes: number;
  /**
   * Chunk rows the run wrote: those it found newly unreferenced or
   * referenced again. A slice started again after a restart counts only
   * the rows its last attempt wrote.
   */
  readonly written: number;
  /** How long the mark took. */
  readonly durationMs: number;
  /** Batches of the slices that finished: a slice started again after a restart counts once. */
  readonly batches: number;
  readonly slices: number;
}

/** What one batch did: how much work, and the mark's report if it finished the mark. */
export interface Batch {
  readonly pages: number;
  readonly extents: number;
  readonly chunks: number;
  /** Set when this batch finished the mark, and the run moved on to deletion. */
  readonly report?: Report;
}

/**
 * A set of 8-byte hash prefixes, as their high and low 32 bits, for hashes
 * whose first 4 bytes are from `start` up to a bound. It's a hash table with
 * linear probing, which grows to twice its capacity in slots. Full, it
 * halves its range: the bound comes down to the middle, and the prefixes
 * above it go. Once sealed it no longer does, so a sweep's range holds.
 * A prefix a Commit adds then that it has no room for marks it overflowed
 * instead, and its {@link Mark} is set aside.
 */
export class Prefixes {
  private highs: Uint32Array;
  private lows: Uint32Array;
  private used: Uint8Array;
  private size = 0;
  private sealed = false;

  /** One past the largest first 4 bytes it may hold. */
  end = TOP;

  /** Whether a prefix was added after sealing with no room left for it, so it can no longer be trusted. */
  overflowed = false;

  constructor(
    private readonly start: number,
    private readonly capacity: number,
  ) {
    const slots = Math.min(4096, 2 * capacity);
    this.highs = new Uint32Array(slots);
    this.lows = new Uint32Array(slots);
    this.used = new Uint8Array(slots);
  }

  add(high: number, low: number): void {
    if (high < this.start || high >= this.end) {
      return;
    }
    if (this.slot(high, low) >= 0) {
      return;
    }
    if (2 * (this.size + 1) > this.used.length) {
      if (this.used.length < 2 * this.capacity) {
        this.rebuild(this.used.length * 2);
      } else if (this.sealed) {
        this.overflowed = true;
        return;
      } else {
        this.halve();
        if (high >= this.end) {
          return;
        }
        if (2 * (this.size + 1) > this.used.length) {
          // Never in practice: the slice's chunks all share their first 4 bytes.
          this.rebuild(this.used.length * 2);
        }
      }
    }
    this.insert(high, low);
  }

  has(high: number, low: number): boolean {
    return this.slot(high, low) >= 0;
  }

  /** Stops it halving its range, for the sweep. */
  seal(): void {
    this.sealed = true;
  }

  /** The prefix's slot, or -1 if it isn't held. */
  private slot(high: number, low: number): number {
    const mask = this.used.length - 1;
    for (let i = indexOf(high, low, mask); this.used[i] === 1; i = (i + 1) & mask) {
      if (this.highs[i] === high && this.lows[i] === low) {
        return i;
      }
    }
    return -1;
  }

  private insert(high: number, low: number): void {
    const mask = this.used.length - 1;
    let i = indexOf(high, low, mask);
    while (this.used[i] === 1) {
      i = (i + 1) & mask;
    }
    this.used[i] = 1;
    this.highs[i] = high;
    this.lows[i] = low;
    this.size++;
  }

  /** Brings the bound down to the middle of the range, until it frees some room. */
  private halve(): void {
    const before = this.size;
    while (this.size === before && this.end - this.start > 1) {
      this.end = this.start + Math.floor((this.end - this.start) / 2);
      this.rebuild(this.used.length);
    }
  }

  /** Puts the prefixes below the bound in a table of `slots` slots. */
  private rebuild(slots: number): void {
    const { highs, lows, used } = this;
    this.highs = new Uint32Array(slots);
    this.lows = new Uint32Array(slots);
    this.used = new Uint8Array(slots);
    this.size = 0;
    for (let i = 0; i < used.length; i++) {
      const high = highs[i] ?? 0;
      if (used[i] === 1 && high < this.end) {
        this.insert(high, lows[i] ?? 0);
      }
    }
  }
}

/** The table slot a prefix's probe starts from: a mix of both halves, as test hashes may differ in either alone. */
function indexOf(high: number, low: number, mask: number): number {
  return Math.imul(high ^ Math.imul(low, 0x85ebca6b), 0x9e3779b1) & mask;
}
/** A table the mark reads extents from. */
interface Source {
  /** Takes {@link Source.key}'s values, then the most rows to read. */
  readonly query: string;
  /** Sorts before every row's key. */
  readonly start: readonly SqlStorageValue[];
  readonly key: (row: Record<string, SqlStorageValue>) => readonly SqlStorageValue[];
  /** The page a row holds, or `null` for an index, whose pages are rows of their own. */
  readonly page: (row: Record<string, SqlStorageValue>) => Page | null;
}

/**
 * Where extents are stored (extents.ts), in the order the mark reads them:
 * the lists in their Generation's own row, each distinct page once, then the
 * pages from before ADR 0039. A page no Generation names any more still
 * counts, until the run deletes it (pages.ts).
 */
const SOURCES: readonly [Source, ...Source[]] = [
  {
    query: `SELECT ino, generation, paged, extents FROM generations
            WHERE (ino, generation) > (?, ?) ORDER BY ino, generation LIMIT ?`,
    start: [0, 0],
    key: (row) => [row.ino ?? null, row.generation ?? null],
    page: (row) => (row.paged === 1 ? null : pageOf(row.extents)),
  },
  {
    query: "SELECT hash, extents FROM pages WHERE hash > ? ORDER BY hash LIMIT ?",
    start: [new ArrayBuffer(0)],
    key: (row) => [row.hash ?? null],
    page: (row) => pageOf(row.extents),
  },
  {
    query: `SELECT ino, generation, page, extents FROM extent_pages
            WHERE (ino, generation, page) > (?, ?, ?) ORDER BY ino, generation, page LIMIT ?`,
    start: [0, 0, 0],
    key: (row) => [row.ino ?? null, row.generation ?? null, row.page ?? null],
    page: (row) => oldPageOf(row.extents),
  },
];

/** How far the mark has read: the last row read of one of {@link SOURCES}. */
interface Cursor {
  readonly source: number;
  readonly after: readonly SqlStorageValue[];
}

/**
 * The part of a run that lives in the object's memory: the referenced
 * chunks of one slice, and how far the run has read and swept it. The
 * object (background.ts) keeps it between batches, and a Commit adds its chunks to it.
 */
export class Mark {
  private readonly prefixes: Prefixes;

  /** Where the next batch reads extents from, or `null` once they've all been read into the set and the slice is being swept. */
  private cursor: Cursor | null = { source: 0, after: SOURCES[0].start };

  /** The last chunk swept, or `null` before the first. */
  private swept: ArrayBuffer | null = null;

  private referenced = 0;
  private referencedBytes = 0;
  private unreferenced = 0;
  private unreferencedBytes = 0;
  private expired = 0;
  private expiredBytes = 0;
  private written = 0;
  private batches = 0;

  constructor(
    /** The run's number. */
    readonly run: number,
    /** The first 4 bytes of the slice's lowest hash. */
    readonly start: number,
    capacity: number,
  ) {
    this.prefixes = new Prefixes(start, capacity);
  }

  /**
   * Whether a Commit added more chunks than the set holds, during the sweep.
   * The next batch sets this aside and starts the slice again, from extent
   * pages that by then hold the Commit's chunks.
   */
  get overflowed(): boolean {
    return this.prefixes.overflowed;
  }

  /**
   * Adds the chunks a Commit has just referenced to the set, as the run may
   * have read the file's pages already. Those its base Generation doesn't
   * hold are enough: the file's history keeps the base until the run is past
   * its mark, so the run finds the rest there.
   */
  note(extents: readonly Extent[]): void {
    for (const { sha256 } of extents) {
      const view = new DataView(sha256.buffer, sha256.byteOffset, 8);
      this.prefixes.add(view.getUint32(0), view.getUint32(4));
    }
  }

  /** Does one batch: reads pages into the set, or sweeps chunks. */
  batch(sql: SqlStorage, now: bigint, limits: Limits): { batch: Batch; next: Mark | null } {
    this.batches++;
    if (this.cursor !== null) {
      return { batch: this.read(sql, this.cursor, limits), next: this };
    }
    return this.sweep(sql, now, limits);
  }

  /**
   * Reads the extents after `from` into the set, going on to the next of
   * {@link SOURCES} as each ends. A batch that finds no more seals the set.
   */
  private read(sql: SqlStorage, from: Cursor, limits: Limits): Batch {
    let pages = 0;
    let extents = 0;
    let { after } = from;
    for (const [i, source] of SOURCES.entries()) {
      if (i < from.source) {
        continue;
      }
      if (i > from.source) {
        after = source.start;
      }
      const limit = limits.markPages - pages;
      let read = 0;
      for (const row of sql.exec(source.query, ...after, limit)) {
        const page = source.page(row);
        const count = page === null ? 0 : countOf(page);
        // The first page is always read, however many extents it holds.
        if (pages > 0 && extents + count > limits.markExtents) {
          this.cursor = { source: i, after };
          return { pages, extents, chunks: 0 };
        }
        if (page !== null) {
          eachPrefix(page, (high, low) => {
            this.prefixes.add(high, low);
          });
        }
        read++;
        pages++;
        extents += count;
        after = source.key(row);
      }
      if (read === limit) {
        this.cursor = { source: i, after };
        return { pages, extents, chunks: 0 };
      }
    }
    if (pages === 0) {
      this.prefixes.seal();
      this.cursor = null;
    } else {
      this.cursor = { source: SOURCES.length - 1, after };
    }
    return { pages, extents, chunks: 0 };
  }

  /**
   * Sweeps the slice's chunks after the last swept, in hash order: counts
   * them, gives each live chunk outside the set an `unreferenced_since` of
   * `now`, when it found the chunk, if it has none, and clears it from each
   * chunk in the set. Once past the slice's last chunk, adds its counts to
   * the `gc` row and returns the next slice's {@link Mark}, or finishes the
   * mark.
   */
  private sweep(sql: SqlStorage, now: bigint, limits: Limits): { batch: Batch; next: Mark | null } {
    const { end } = this.prefixes;
    const started = sql.exec<{ started: string }>("SELECT CAST(started_ns AS TEXT) AS started FROM gc").one().started;
    const expiredBefore = BigInt(started) - GRACE_NS - MARGIN_NS;

    // A 4-byte key sorts before every hash it starts, so the slice is the
    // hashes >= start's key and < end's.
    const bounds = ["hash >= ?"];
    const params: ArrayBuffer[] = [sliceKey(this.start)];
    if (this.swept !== null) {
      bounds.push("hash > ?");
      params.push(this.swept);
    }
    if (end < TOP) {
      bounds.push("hash < ?");
      params.push(sliceKey(end));
    }
    const rows = sql
      .exec<{ hash: ArrayBuffer; len: number; state: number; since: string | null }>(
        `SELECT hash, len, state, CAST(unreferenced_since AS TEXT) AS since FROM chunks
         WHERE ${bounds.join(" AND ")} ORDER BY hash LIMIT ?`,
        ...params,
        limits.sweepChunks,
      )
      .toArray();
    for (const { hash, len, state, since } of rows) {
      const view = new DataView(hash);
      if (this.prefixes.has(view.getUint32(0), view.getUint32(4))) {
        this.referenced++;
        this.referencedBytes += len;
        if (since !== null) {
          sql.exec("UPDATE chunks SET unreferenced_since = NULL WHERE hash = ?", hash);
          this.written++;
        }
      } else if (state === ChunkState.LIVE) {
        this.unreferenced++;
        this.unreferencedBytes += len;
        if (since === null) {
          sql.exec("UPDATE chunks SET unreferenced_since = CAST(? AS INTEGER) WHERE hash = ?", now.toString(), hash);
          this.written++;
        } else if (BigInt(since) < expiredBefore) {
          this.expired++;
          this.expiredBytes += len;
        }
      }
    }
    this.swept = rows.at(-1)?.hash ?? this.swept;
    const batch = { pages: 0, extents: 0, chunks: rows.length };
    if (rows.length === limits.sweepChunks) {
      return { batch, next: this };
    }

    // The slice is swept: its counts join the run's, and the next slice starts where it ended.
    sql.exec(
      `UPDATE gc SET slice = ?, slices = slices + 1, batches = batches + ?,
         referenced = referenced + ?, referenced_bytes = referenced_bytes + ?,
         unreferenced = unreferenced + ?, unreferenced_bytes = unreferenced_bytes + ?,
         expired = expired + ?, expired_bytes = expired_bytes + ?, written = written + ?`,
      end,
      this.batches,
      this.referenced,
      this.referencedBytes,
      this.unreferenced,
      this.unreferencedBytes,
      this.expired,
      this.expiredBytes,
      this.written,
    );
    if (end < TOP) {
      return { batch, next: new Mark(this.run, end, limits.slicePrefixes) };
    }
    return { batch: { ...batch, report: finishMark(sql, now) }, next: null };
  }
}

/** The first 4 bytes of a hash, as the 4-byte big-endian key that sorts before every hash it starts. */
export function sliceKey(start: number): ArrayBuffer {
  const key = new ArrayBuffer(4);
  new DataView(key).setUint32(0, start);
  return key;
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

/**
 * Starts a run at `now`, from its mark's first slice. `revived` isn't reset:
 * it counts since the last run finished.
 */
export function startRun(sql: SqlStorage, now: bigint): void {
  sql.exec(
    `UPDATE gc SET run = run + 1, started_ns = CAST(? AS INTEGER), phase = ?, slice = 0, slices = 0, batches = 0,
       referenced = 0, referenced_bytes = 0, unreferenced = 0, unreferenced_bytes = 0,
       expired = 0, expired_bytes = 0, written = 0, after = NULL, list_slice = 0, list_slices = 0,
       condemned = 0, deleted = 0, deleted_bytes = 0, failed = 0, listed = 0, orphans_deleted = 0,
       orphans_kept = 0, missing = 0, mismatched = 0, trimmed = 0, history_after = NULL, generations_expired = 0, pages_deleted = 0`,
    now.toString(),
    Phase.MARK,
  );
}

/**
 * Clears `unreferenced_since` from the chunks `extents` name, as a Commit
 * lands: a chunk referenced again is no longer on its way to deletion,
 * whether or not a run has swept it. Only chunks that have the time are
 * written.
 */
export function clearUnreferenced(sql: SqlStorage, extents: readonly Extent[]): void {
  for (const extent of extents) {
    sql.exec(
      "UPDATE chunks SET unreferenced_since = NULL WHERE hash = ? AND unreferenced_since IS NOT NULL",
      extent.sha256.slice().buffer,
    );
  }
}

/**
 * Reports whether the run in progress is still marking, so its next batch
 * is {@link runBatch}'s, rather than sweep.ts's.
 */
export function marking(sql: SqlStorage): boolean {
  return sql.exec<{ phase: number }>("SELECT phase FROM gc").one().phase === Phase.MARK;
}

/**
 * Does one bounded batch of the mark of the run in progress, and returns it
 * with the {@link Mark} for the next. `mark` is what the last batch returned, or
 * `null` if the object has none. A `mark` for another run or slice than
 * the `gc` row's, or one that has {@link Mark.overflowed}, is set aside, and
 * the slice starts again.
 *
 * A batch reads the extents of up to `limits.markPages` pages into the set,
 * and up to `limits.markExtents` of them unless one page holds more, or
 * sweeps up to `limits.sweepChunks` chunks. The mark finishes once the last
 * slice is swept, and that batch returns its report and no {@link Mark}. The
 * run then moves on to sweep.ts's phases.
 *
 * If the batch throws, the caller's transaction rolls back, and `mark`
 * must be set aside: it may have moved on.
 *
 * @throws Error if no run is in progress, or it has finished its mark.
 */
export function runBatch(
  sql: SqlStorage,
  mark: Mark | null,
  now: bigint,
  limits: Limits = LIMITS,
): { batch: Batch; mark: Mark | null } {
  const row = sql
    .exec<{ run: number; running: number; slice: number; phase: number }>(
      "SELECT run, started_ns IS NOT NULL AS running, slice, phase FROM gc",
    )
    .one();
  if (!row.running) {
    throw new Error("no garbage collection run is in progress");
  }
  if (row.phase !== Phase.MARK) {
    throw new Error("the garbage collection run in progress has finished its mark");
  }
  const current =
    mark?.run === row.run && mark.start === row.slice && !mark.overflowed
      ? mark
      : new Mark(row.run, row.slice, limits.slicePrefixes);
  const { batch, next } = current.batch(sql, now, limits);
  return { batch, mark: next };
}

/**
 * Ends the mark of the run in progress at `now`, moving the run on to
 * deleting, and returns what the mark found.
 */
function finishMark(sql: SqlStorage, now: bigint): Report {
  const row = sql
    .exec<{
      run: number;
      started: string;
      batches: number;
      slices: number;
      referenced: number;
      referenced_bytes: number;
      unreferenced: number;
      unreferenced_bytes: number;
      expired: number;
      expired_bytes: number;
      written: number;
    }>(
      `SELECT run, CAST(started_ns AS TEXT) AS started, batches, slices, referenced, referenced_bytes,
         unreferenced, unreferenced_bytes, expired, expired_bytes, written FROM gc`,
    )
    .one();
  sql.exec("UPDATE gc SET phase = ?, after = NULL", Phase.DELETE);
  return {
    run: row.run,
    referenced: row.referenced,
    referencedBytes: row.referenced_bytes,
    unreferenced: row.unreferenced,
    unreferencedBytes: row.unreferenced_bytes,
    expired: row.expired,
    expiredBytes: row.expired_bytes,
    written: row.written,
    durationMs: Number((now - BigInt(row.started)) / NS_PER_MS),
    batches: row.batches,
    slices: row.slices,
  };
}
