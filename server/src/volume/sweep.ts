import { SEAL_OVERHEAD, toHex, type ChunkCipher } from "./cipher";
import { ChunkState, LOCKED, chunkKey, markLost, sealedChunkKey } from "./chunks";
import { SLICE_PREFIXES, GRACE_NS, MARGIN_NS, Phase, type Report } from "./gc";
import { NAMES_LEFT_KEPT_NS, expireBatch, expireFolders, expireNamesLeft, type ExpiryLimits } from "./history";
import { PageSweep, type PageLimits } from "./pages";
/**
 * Garbage collection's phases after the mark (ADR 0022): condemning and
 * deleting chunks, listing R2, and trimming the `changes` log and
 * Generation history. Each runs one
 * bounded batch per alarm, as the mark does, and the `gc` row keeps where it
 * got to.
 *
 * - **Deleting.** A pass over the chunks in hash order condemns each live
 *   chunk the mark found unreferenced, and moves each chunk condemned for
 *   longer than {@link GRACE_NS} plus {@link MARGIN_NS} to deleting. Only
 *   then does it delete their objects, and it removes their rows once R2 has.
 *   Counting from the condemnation rather than from `unreferenced_since`
 *   means a point-in-time restore to any moment in its 30 days finds a
 *   deleted chunk's row condemned, never live, so a client uploads it again
 *   rather than trusting it. That holds for a **Volume** left idle, whose
 *   chunks are condemned long after they lost their last reference. A
 *   delete that fails leaves its rows deleting, and the next run's pass tries
 *   again.
 * - **Listing.** At most once every {@link LIST_INTERVAL_NS}, a run lists the
 *   Volume's chunk prefix in R2, and matches each object against the chunk
 *   rows. Objects are listed in the order of their names, which are keyed
 *   (ADR 0023), so the run computes every row's name and holds them in
 *   memory, in a {@link Listing}, for one slice of the name space at a time.
 *   It reports rows whose object is missing, and objects whose size doesn't
 *   match their row, and marks those chunks lost if they're live (ADR 0030),
 *   and deletes objects without a row more than {@link ORPHAN_AGE_NS} old,
 *   past the bucket lock.
 * - **Trimming.** Rows of `changes` more than {@link CHANGES_KEPT_NS} old go,
 *   and so do names files left more than 30 days ago (history.ts's
 *   {@link NAMES_LEFT_KEPT_NS}) and records of folders deleted as long ago. Then each file's history loses the earlier Generations its schedule no
 *   longer keeps (history.ts's expireBatch).
 * - **Collecting pages.** The extent pages no Generation names any more go
 *   (pages.ts). The next run's mark finds their chunks unreferenced.
 *
 * For 31 days after a Rollback, nothing is deleted from R2, so that it can
 * be undone (rollback.ts's `holds`): the store is {@link SweepStore.held}.
 *
 * An object without a row has no hash to give a row to, only its keyed
 * name, so it's fenced by name instead: a `sweeping` row, written before
 * its delete and removed after. An upload checks it before recording a
 * chunk under that name (chunks.ts's storeChunk), and tells the
 * {@link Listing} of each name it records, so the sweep never fences a name
 * an upload has just recorded.
 */

const NS_PER_MS = 1_000_000n;
const NS_PER_DAY = 24n * 60n * 60n * 1000n * NS_PER_MS;

/** How long after a listing starts the next may: 7 days. */
export const LIST_INTERVAL_NS = 7n * NS_PER_DAY;

/**
 * How old, by R2's upload time, an object without a row must be before it's
 * deleted: past the 7 days of the bucket lock (ADR 0030), with a day to spare.
 */
export const ORPHAN_AGE_NS = 8n * NS_PER_DAY;

/** How long the `changes` log keeps a row: the 30 days of point-in-time recovery. */
export const CHANGES_KEPT_NS = GRACE_NS;

/** One past the largest first 4 bytes of a name: a slice that ends here runs to the end of the name space. */
const TOP = 2 ** 32;

/** An object's name in R2, after the Volume's prefix: a keyed name, or a plaintext chunk's SHA-256. */
const OBJECT_NAME = /^[0-9a-f]{64}$/;

/** Sorts before every chunk's hash. */
const BEFORE_ALL = new ArrayBuffer(0);

/** How much one batch, and one slice, may do. Tests lower the limits to make runs of many batches and slices. */
export interface SweepLimits extends ExpiryLimits, PageLimits {
  /** The most chunk rows one batch of the deletion pass reads. */
  readonly deleteRows: number;
  /** The most chunks one batch deletes, in one call to R2 of two names each. */
  readonly deleteChunks: number;
  /** The most chunk rows one batch of a listing names, and the most lost chunks it looks up. */
  readonly listRows: number;
  /** The most calls one batch makes to R2's list, each of up to 1,000 objects. */
  readonly listPages: number;
  /** The most names one slice of a listing holds in memory. */
  readonly sliceNames: number;
  /** How many objects without a row are deleted at once. */
  readonly orphanConcurrency: number;
  /** The most `changes` rows one batch removes. */
  readonly trimRows: number;
}

/**
 * The limits a run works with. R2 deletes up to 1,000 objects a call, and
 * each chunk has two names. A slice of 1.5M names takes about 36 MB of the
 * object's 128 MB, so the README's office of 5M chunks lists in 4 slices.
 */
export const SWEEP_LIMITS: SweepLimits = {
  deleteRows: 32_768,
  deleteChunks: 500,
  listRows: 16_384,
  listPages: 4,
  sliceNames: 1_500_000,
  orphanConcurrency: 8,
  trimRows: 16_384,
  expiryLineages: 4_096,
  expiryRows: 16_384,
  pageGenerations: 4_096,
  pageNames: 65_536,
  pageRows: 16_384,
  pagePrefixes: SLICE_PREFIXES,
};

/** Where a batch finds and deletes chunks: the bucket, the Volume's cipher and its ID. */
export interface SweepStore {
  readonly bucket: R2Bucket;
  /** Asked only when a batch needs a keyed name. */
  readonly cipher: () => Promise<ChunkCipher>;
  readonly volume: string;
  /** Whether nothing may be deleted, as a Rollback can still be undone (ADR 0027). */
  readonly held: boolean;
}

/** What a finished run found and did, which the object logs. */
export interface RunReport extends Report {
  /** Live chunks the run condemned. */
  readonly condemned: number;
  /** Condemned chunks uploads made live again since the last run finished. */
  readonly revived: number;
  /** Chunks the run deleted, and their bytes. */
  readonly deleted: number;
  readonly deletedBytes: number;
  /** Deletes R2 refused or failed, left for the next run. */
  readonly failed: number;
  /** Whether the run listed R2, as it does at most once every {@link LIST_INTERVAL_NS}. */
  readonly listing: boolean;
  /** Objects the listing found. */
  readonly listed: number;
  /** Objects without a row it deleted. */
  readonly orphansDeleted: number;
  /** Objects without a row it kept: too new, still locked, or held for a Rollback's undo. */
  readonly orphansKept: number;
  /** Chunk rows whose object is missing. */
  readonly missing: number;
  /** Objects whose size doesn't match their row. */
  readonly mismatched: number;
  /**
   * Live chunks lost when the run finished, whose object a download or a
   * listing found missing or damaged (ADR 0030).
   */
  readonly lost: number;
  /** Lost chunks uploads stored afresh since the last run finished. */
  readonly healed: number;
  /** `changes` rows the run removed. */
  readonly trimmed: number;
  /** Earlier Generations the run expired from Generation history. */
  readonly generationsExpired: number;
  /** Extent pages the run deleted, as no Generation named them any more. */
  readonly pagesDeleted: number;
}

/** What {@link sweepBatch} returns: the run's report if the batch finished it, and what the object holds for the next batch. */
export interface SweepResult {
  readonly report?: RunReport;
  readonly listing: Listing | null;
  readonly pages: PageSweep | null;
}

/** The `gc` row's state for a batch after the mark. */
interface State {
  readonly run: number;
  readonly started: bigint;
  readonly phase: Phase;
  readonly after: ArrayBuffer | null;
}

function readState(sql: SqlStorage): State {
  const row = sql
    .exec<{
      run: number;
      started: string | null;
      phase: number;
      after: ArrayBuffer | null;
    }>("SELECT run, CAST(started_ns AS TEXT) AS started, phase, after FROM gc")
    .one();
  if (row.started === null) {
    throw new Error("no garbage collection run is in progress");
  }
  if (row.phase !== Phase.DELETE && row.phase !== Phase.LIST && row.phase !== Phase.TRIM && row.phase !== Phase.PAGES) {
    throw new Error(`the garbage collection run in progress is in phase ${String(row.phase)}, not after its mark`);
  }
  return {
    run: row.run,
    started: BigInt(row.started),
    phase: row.phase,
    after: row.after,
  };
}

/**
 * The {@link Listing} the next batch works with: `listing`, if it's for the
 * run's current slice, or a new one, which starts the slice again. `null` if
 * the run isn't listing. The object holds it before the batch starts, so
 * every name an upload records meanwhile reaches it.
 */
export function listingFor(sql: SqlStorage, listing: Listing | null): Listing | null {
  const row = sql
    .exec<{ run: number; running: number; phase: number; list_slice: number; list_slices: number }>(
      "SELECT run, started_ns IS NOT NULL AS running, phase, list_slice, list_slices FROM gc",
    )
    .one();
  if (!row.running || row.phase !== Phase.LIST) {
    return null;
  }
  if (listing?.run === row.run && listing.slice === row.list_slice) {
    return listing;
  }
  return new Listing(row.run, row.list_slice, row.list_slices);
}

/**
 * Does one bounded batch of the run in progress, past its mark, and returns
 * the run's report if the batch finished it, with the {@link Listing} for
 * the next batch. `listing` is what {@link listingFor} returned, which the
 * object holds while the batch runs; any other is set aside, and the slice
 * starts again. `pages` is what the last batch returned, or `null` if the
 * object has none, which starts collecting pages again.
 *
 * If the batch throws, `listing` and `pages` must be set aside: they may
 * have moved on.
 *
 * @throws Error if no run is in progress, or it's still marking, or R2 or
 * the storage fails.
 */
export async function sweepBatch(
  store: SweepStore,
  storage: DurableObjectStorage,
  listing: Listing | null,
  now: () => bigint,
  limits: SweepLimits = SWEEP_LIMITS,
  pages: PageSweep | null = null,
): Promise<SweepResult> {
  const { sql } = storage;
  const state = readState(sql);
  switch (state.phase) {
    case Phase.DELETE:
      await deleteBatch(store, storage, state, now(), limits);
      return { listing: null, pages: null };
    case Phase.LIST: {
      const current = listingFor(sql, listing);
      if (current === null) {
        throw new Error("unreachable: the run is listing");
      }
      return { listing: await listBatch(store, storage, current, now, limits), pages: null };
    }
    case Phase.TRIM: {
      const result = storage.transactionSync(() => trimBatch(sql, state, now(), limits));
      return { ...result, listing: null };
    }
    case Phase.PAGES: {
      const result = storage.transactionSync(() => {
        sql.exec("UPDATE gc SET batches = batches + 1");
        return pagesBatch(sql, state, pages, now(), limits);
      });
      return { ...result, listing: null };
    }
    case Phase.MARK:
      throw new Error("unreachable: readState refuses the mark");
    default: {
      const never: never = state.phase;
      throw new Error(`unknown phase ${String(never)}`);
    }
  }
}

/** A chunk a deletion batch is removing. */
interface Doomed {
  readonly hash: ArrayBuffer;
  readonly len: number;
}

/**
 * Condemns and deletes the chunks after the last the pass handled: see the
 * module's comment. The first batch of a pass also deletes any objects
 * without a row whose fences a run left behind, as when the object stopped
 * between a delete and removing its fence.
 */
async function deleteBatch(
  store: SweepStore,
  storage: DurableObjectStorage,
  state: State,
  now: bigint,
  limits: SweepLimits,
): Promise<void> {
  const { sql } = storage;
  if (state.after === null && !store.held) {
    await clearFences(store, storage, limits);
  }
  const due = (state.started - GRACE_NS - MARGIN_NS).toString();
  // The time of the condemnation itself, not the run's start: a run held up
  // by retries condemns rows days after it starts, and a restore to any time
  // before then finds them live.
  const condemnedAt = now.toString();
  const { doomed, done, last } = storage.transactionSync(() => {
    const rows = sql
      .exec<{ hash: ArrayBuffer; len: number; state: number; unreferenced: number; due: number | null }>(
        `SELECT hash, len, state, unreferenced_since IS NOT NULL AS unreferenced,
           condemned_ns < CAST(? AS INTEGER) AS due FROM chunks
         WHERE hash > ? ORDER BY hash LIMIT ?`,
        due,
        state.after ?? BEFORE_ALL,
        limits.deleteRows,
      )
      .toArray();
    const doomed: Doomed[] = [];
    let condemned = 0;
    let last: ArrayBuffer | null = null;
    for (const row of rows) {
      if (doomed.length === limits.deleteChunks) {
        break;
      }
      last = row.hash;
      if (row.state === ChunkState.LIVE && row.unreferenced === 1) {
        // Unreferenced, as the mark found or an earlier run did: the time
        // is set. A Commit since would have cleared it.
        sql.exec(
          "UPDATE chunks SET state = ?, condemned_ns = CAST(? AS INTEGER) WHERE hash = ?",
          ChunkState.CONDEMNED,
          condemnedAt,
          row.hash,
        );
        condemned++;
      } else if (row.state === ChunkState.CONDEMNED && row.due === null) {
        // Condemned with no time, as nothing here leaves one: counted from now.
        sql.exec("UPDATE chunks SET condemned_ns = CAST(? AS INTEGER) WHERE hash = ?", condemnedAt, row.hash);
      } else if (row.state === ChunkState.CONDEMNED && row.due === 1 && !store.held) {
        sql.exec("UPDATE chunks SET state = ? WHERE hash = ?", ChunkState.DELETING, row.hash);
        doomed.push({ hash: row.hash, len: row.len });
      } else if (row.state === ChunkState.DELETING && !store.held) {
        // A delete an earlier batch failed, or one cut short.
        doomed.push({ hash: row.hash, len: row.len });
      }
    }
    const done = last === null || (rows.length < limits.deleteRows && last === rows.at(-1)?.hash);
    // The cursor moves past chunks this batch is deleting only once their
    // delete has an outcome, below: a batch cut short by a restart or a
    // failure before then reads them again, and deletes them again.
    if (doomed.length === 0) {
      sql.exec("UPDATE gc SET after = ?", last ?? state.after);
    }
    sql.exec("UPDATE gc SET condemned = condemned + ?, batches = batches + 1", condemned);
    return { doomed, done, last };
  });

  if (doomed.length > 0) {
    const cipher = await store.cipher();
    // Both names, as a chunk's row doesn't say whether a plaintext object
    // is still awaiting migration's delete, or a sealed one was put for a
    // chunk still in plaintext. Deleting a name with no object succeeds.
    const keys = (
      await Promise.all(
        doomed.map(async ({ hash }) => {
          const hex = toHex(hash);
          return [sealedChunkKey(store.volume, await cipher.name(hex)), chunkKey(store.volume, hex)];
        }),
      )
    ).flat();
    const gone = await deleteChunks(store, doomed, keys);
    storage.transactionSync(() => {
      let deleted = 0;
      let bytes = 0;
      for (const { hash, len } of gone) {
        // Only a row still deleting: nothing else moves one on, but the check is cheap.
        const gone = sql
          .exec("DELETE FROM chunks WHERE hash = ? AND state = ? RETURNING hash", hash, ChunkState.DELETING)
          .toArray().length;
        deleted += gone;
        bytes += gone * len;
      }
      sql.exec(
        "UPDATE gc SET after = ?, deleted = deleted + ?, deleted_bytes = deleted_bytes + ?, failed = failed + ?",
        last,
        deleted,
        bytes,
        doomed.length - gone.length,
      );
    });
  }

  if (done) {
    storage.transactionSync(() => {
      const listedAt = sql.exec<{ at: string | null }>("SELECT CAST(listed_ns AS TEXT) AS at FROM gc").one().at;
      if (listedAt === null || state.started - BigInt(listedAt) >= LIST_INTERVAL_NS) {
        startListing(sql, state.started, limits);
      } else {
        sql.exec("UPDATE gc SET phase = ?, after = NULL", Phase.TRIM);
      }
    });
  }
}

/**
 * Deletes the chunks `doomed`, whose objects are named `keys`, two to a
 * chunk, in one call to R2, and returns those it deleted. If R2 refuses the
 * call, as one locked object makes it do, it tries each chunk on its own, so
 * one refusal leaves only its own chunk deleting.
 */
async function deleteChunks(store: SweepStore, doomed: readonly Doomed[], keys: readonly string[]): Promise<readonly Doomed[]> {
  try {
    await store.bucket.delete([...keys]);
    return doomed;
  } catch (err) {
    logDeleteError(store, doomed.length, err);
  }
  const gone: Doomed[] = [];
  for (const [i, chunk] of doomed.entries()) {
    try {
      await store.bucket.delete(keys.slice(2 * i, 2 * i + 2));
      gone.push(chunk);
    } catch (err) {
      logDeleteError(store, 1, err);
    }
  }
  return gone;
}

function logDeleteError(store: SweepStore, chunks: number, err: unknown): void {
  console.error({
    message: "garbage collection delete",
    volume: store.volume,
    chunks,
    error: err instanceof Error ? err.message : String(err),
  });
}

/**
 * Deletes the objects whose `sweeping` rows a run left behind, a batch at a
 * time in the order of their names, and removes the rows of those R2
 * deleted or still locks. A fence whose delete failed stays, for the next
 * run, and doesn't stop the rest. A fence is written only for an object
 * without a row that was old enough to delete, and an upload of its name
 * has been refused since, so it's still one.
 */
async function clearFences(store: SweepStore, storage: DurableObjectStorage, limits: SweepLimits): Promise<void> {
  const { sql } = storage;
  let after = "";
  for (;;) {
    const names = sql
      .exec<{ name: string }>("SELECT name FROM sweeping WHERE name > ? ORDER BY name LIMIT ?", after, limits.deleteChunks)
      .toArray()
      .map((row) => row.name);
    const last = names.at(-1);
    if (last === undefined) {
      return;
    }
    after = last;
    const outcomes = await deleteOrphans(store, names, limits);
    storage.transactionSync(() => {
      for (const [name, outcome] of outcomes) {
        if (outcome !== "failed") {
          sql.exec("DELETE FROM sweeping WHERE name = ?", name);
        }
      }
      sql.exec(
        "UPDATE gc SET orphans_deleted = orphans_deleted + ?, orphans_kept = orphans_kept + ?, failed = failed + ?",
        count(outcomes, "deleted"),
        count(outcomes, "locked"),
        count(outcomes, "failed"),
      );
    });
  }
}

/** What became of one object without a row the sweep tried to delete. */
type OrphanOutcome = "deleted" | "locked" | "failed";

/**
 * Deletes the objects named `names` one at a time, a few at once, as R2's
 * binding reports one error for a call naming many. A delete the bucket
 * lock refuses is left for a later listing.
 */
async function deleteOrphans(
  store: SweepStore,
  names: readonly string[],
  limits: SweepLimits,
): Promise<Map<string, OrphanOutcome>> {
  const outcomes = new Map<string, OrphanOutcome>();
  for (let i = 0; i < names.length; i += limits.orphanConcurrency) {
    await Promise.all(
      names.slice(i, i + limits.orphanConcurrency).map(async (name) => {
        try {
          await store.bucket.delete(sealedChunkKey(store.volume, name));
          outcomes.set(name, "deleted");
        } catch (err) {
          if (LOCKED.test(err instanceof Error ? err.message : String(err))) {
            outcomes.set(name, "locked");
            return;
          }
          // Without its name: that's a chunk's SHA-256 if it's in plaintext,
          // which would confirm a known file, and nothing here says so.
          logDeleteError(store, 1, err);
          outcomes.set(name, "failed");
        }
      }),
    );
  }
  return outcomes;
}

function count(outcomes: Map<string, OrphanOutcome>, outcome: OrphanOutcome): number {
  let n = 0;
  for (const o of outcomes.values()) {
    if (o === outcome) {
      n++;
    }
  }
  return n;
}

/**
 * Starts the run's listing at `started`, in as many slices of the name
 * space as its names need: each chunk has its keyed name, and a chunk
 * whose plaintext object is still in R2 has that name too.
 */
function startListing(sql: SqlStorage, started: bigint, limits: SweepLimits): void {
  const { names } = sql
    .exec<{ names: number }>(
      `SELECT COUNT(*) + COUNT(*) FILTER (WHERE encrypted = 0 OR migrated_ns IS NOT NULL) AS names FROM chunks`,
    )
    .one();
  const slices = Math.max(1, Math.ceil(names / limits.sliceNames));
  sql.exec(
    "UPDATE gc SET phase = ?, after = NULL, list_slice = 0, list_slices = ?, listed_ns = CAST(? AS INTEGER)",
    Phase.LIST,
    slices,
    started.toString(),
  );
}

/** Where slice `slice` of `slices` starts: the first 4 bytes of its lowest name. */
function sliceStart(slice: number, slices: number): number {
  return Math.floor((slice * TOP) / slices);
}

/** The first 4 bytes of a hash, as the 4-byte big-endian key that sorts before every hash it starts. */
function prefixKey(prefix: number): ArrayBuffer {
  const key = new ArrayBuffer(4);
  new DataView(key).setUint32(0, prefix);
  return key;
}

/** The first 4 bytes of a name, as 8 lowercase hex characters. */
function hex8(n: number): string {
  return n.toString(16).padStart(8, "0");
}

/** A name a {@link Names} holds is in use. */
const USED = 1;
/** The name's chunk is live or condemned, so its object should be in R2. */
const REQUIRED = 2;
/** The listing found the name's object. */
const SEEN = 4;
/** The name's object should be the size the {@link Names} holds. */
const SIZED = 8;
/** The listing found the name's object, required, at the wrong size. */
const DAMAGED = 16;

/**
 * The names a slice of a listing expects in R2, by their first 8 bytes, with
 * the size of each one's object and the first 4 bytes of its chunk's
 * SHA-256, which lead back to the chunk's row: a hash table with linear
 * probing, which doubles when three quarters full. Two names sharing their
 * first 8 bytes only makes the listing miss an object without a row, or
 * report a missing object as found, for one of them.
 */
class Names {
  private highs = new Uint32Array(1024);
  private lows = new Uint32Array(1024);
  private sizes = new Uint32Array(1024);
  private hashes = new Uint32Array(1024);
  private flags = new Uint8Array(1024);
  private size = 0;

  constructor(
    /** The first 4 bytes of the lowest name it holds. */
    readonly start: number,
    /** One past the first 4 bytes of the highest. */
    readonly end: number,
  ) {}

  /**
   * Adds `name` if it's in the slice. `bytes` is its object's size, or
   * `null` if it isn't known, and `hash` the first 4 bytes of its chunk's
   * SHA-256, for a name that's `required`. A name already held keeps what
   * it has.
   */
  add(name: string, bytes: number | null, required: boolean, hash = 0): void {
    const high = Number.parseInt(name.slice(0, 8), 16);
    if (high < this.start || high >= this.end || this.find(name) >= 0) {
      return;
    }
    if (4 * (this.size + 1) > 3 * this.flags.length) {
      this.grow();
    }
    const low = Number.parseInt(name.slice(8, 16), 16);
    const mask = this.flags.length - 1;
    let i = slotOf(high, low, mask);
    while (((this.flags[i] ?? 0) & USED) !== 0) {
      i = (i + 1) & mask;
    }
    this.highs[i] = high;
    this.lows[i] = low;
    this.sizes[i] = bytes ?? 0;
    this.hashes[i] = hash;
    this.flags[i] = USED | (required ? REQUIRED : 0) | (bytes === null ? 0 : SIZED);
    this.size++;
  }

  /**
   * Marks the object named `name`, `bytes` long, found. Returns `null` if
   * no row expects it, or whether its size is the expected one.
   */
  see(name: string, bytes: number): boolean | null {
    const i = this.find(name);
    if (i < 0) {
      return null;
    }
    const flags = this.flags[i] ?? 0;
    const sized = (flags & SIZED) === 0 || this.sizes[i] === bytes;
    this.flags[i] = flags | SEEN | (!sized && (flags & REQUIRED) !== 0 ? DAMAGED : 0);
    return sized;
  }

  /**
   * Notes that an upload has just recorded the chunk named `name`, whose
   * object R2 now holds whole: a name already held is marked found, and
   * not damaged, as the upload may have stored it afresh (ADR 0030), and a
   * name not held is added if `add`.
   */
  recorded(name: string, add = true): void {
    const i = this.find(name);
    if (i < 0) {
      if (add) {
        this.add(name, null, false);
      }
      return;
    }
    this.flags[i] = ((this.flags[i] ?? 0) | SEEN) & ~DAMAGED;
  }

  /**
   * The required names from slot `from` on whose object the listing didn't
   * find, or found damaged, up to `limit` of them, with the slot to go on
   * from, or `null` past the last.
   */
  lost(from: number, limit: number): { names: LostName[]; next: number | null } {
    const names: LostName[] = [];
    for (let i = from; i < this.flags.length; i++) {
      if (names.length === limit) {
        return { names, next: i };
      }
      const flags = this.flags[i] ?? 0;
      if ((flags & (USED | REQUIRED)) === (USED | REQUIRED) && ((flags & SEEN) === 0 || (flags & DAMAGED) !== 0)) {
        names.push({ high: this.highs[i] ?? 0, low: this.lows[i] ?? 0, hash: this.hashes[i] ?? 0 });
      }
    }
    return { names, next: null };
  }

  /** Reports whether a row expects an object named `name`. */
  has(name: string): boolean {
    return this.find(name) >= 0;
  }

  /**
   * Reports whether `name`, which it holds with its size, is a plaintext
   * chunk's SHA-256 rather than a keyed name: if so it starts as its
   * chunk's does, which a keyed name does only once in 4 billion.
   */
  isPlaintext(name: string): boolean {
    const i = this.find(name);
    return this.highs[i] === this.hashes[i];
  }

  /** How many names whose object should be in R2 the listing didn't find. */
  missing(): number {
    let n = 0;
    for (const flags of this.flags) {
      if ((flags & (USED | REQUIRED | SEEN)) === (USED | REQUIRED)) {
        n++;
      }
    }
    return n;
  }

  private find(name: string): number {
    const high = Number.parseInt(name.slice(0, 8), 16);
    const low = Number.parseInt(name.slice(8, 16), 16);
    const mask = this.flags.length - 1;
    for (let i = slotOf(high, low, mask); ((this.flags[i] ?? 0) & USED) !== 0; i = (i + 1) & mask) {
      if (this.highs[i] === high && this.lows[i] === low) {
        return i;
      }
    }
    return -1;
  }

  private grow(): void {
    const { highs, lows, sizes, hashes, flags } = this;
    const slots = flags.length * 2;
    this.highs = new Uint32Array(slots);
    this.lows = new Uint32Array(slots);
    this.sizes = new Uint32Array(slots);
    this.hashes = new Uint32Array(slots);
    this.flags = new Uint8Array(slots);
    const mask = slots - 1;
    for (let j = 0; j < flags.length; j++) {
      const f = flags[j] ?? 0;
      if ((f & USED) === 0) {
        continue;
      }
      const high = highs[j] ?? 0;
      const low = lows[j] ?? 0;
      let i = slotOf(high, low, mask);
      while (((this.flags[i] ?? 0) & USED) !== 0) {
        i = (i + 1) & mask;
      }
      this.highs[i] = high;
      this.lows[i] = low;
      this.sizes[i] = sizes[j] ?? 0;
      this.hashes[i] = hashes[j] ?? 0;
      this.flags[i] = f;
    }
  }
}

/** The table slot a name's probe starts from. */
function slotOf(high: number, low: number, mask: number): number {
  return Math.imul(high ^ Math.imul(low, 0x85ebca6b), 0x9e3779b1) & mask;
}

/** A name whose object a listing didn't find, or found damaged: its first 8 bytes, and its chunk's first 4. */
interface LostName {
  readonly high: number;
  readonly low: number;
  readonly hash: number;
}

/**
 * The part of a listing that lives in the object's memory: the names one
 * slice expects in R2, and how far the slice has got: naming the chunk rows,
 * listing R2, then marking lost the chunks whose object it didn't find, or
 * found damaged (ADR 0030). The object keeps it between batches, and an
 * upload tells it of each name it records. When the object restarts it's
 * lost, and the slice starts again.
 */
export class Listing {
  private readonly names: Names;

  /** The last chunk row named, or `null` once all have been and R2 is being listed. */
  private row: ArrayBuffer | null = BEFORE_ALL;

  /** R2's cursor for the next page, or `undefined` before the first. */
  private cursor: string | undefined;

  /** The slot of the names to look for lost chunks from, or `null` while R2 is still being listed. */
  private marking: number | null = null;

  /**
   * When the first page of R2 was listed, or `null` before: a chunk stored
   * since may have an object the listing missed, so it isn't marked lost.
   */
  private started: bigint | null = null;

  private listed = 0;
  private orphansDeleted = 0;
  private orphansKept = 0;
  private mismatched = 0;
  private failed = 0;

  constructor(
    /** The run's number. */
    readonly run: number,
    /** The slice's number, from 0. */
    readonly slice: number,
    /** How many slices the listing has. */
    readonly slices: number,
  ) {
    this.names = new Names(sliceStart(slice, slices), slice + 1 < slices ? sliceStart(slice + 1, slices) : TOP);
  }

  /**
   * Adds the name of a chunk an upload has just recorded, whose object is
   * in R2, so the listing doesn't take it for an object without a row.
   */
  note(name: string): void {
    // Once R2 is listed, a name new to the listing can't be lost, and adding
    // it could move the names the marking hasn't reached behind it.
    this.names.recorded(name, this.marking === null);
  }

  /** Names a batch of the chunk rows after the last named. */
  async nameRows(store: SweepStore, sql: SqlStorage, limits: SweepLimits): Promise<void> {
    const after = this.row ?? BEFORE_ALL;
    const rows = sql
      .exec<{ hash: ArrayBuffer; len: number; state: number; encrypted: number; migrated: number }>(
        `SELECT hash, len, state, encrypted, migrated_ns IS NOT NULL AS migrated FROM chunks
         WHERE hash > ? ORDER BY hash LIMIT ?`,
        after,
        limits.listRows,
      )
      .toArray();
    const cipher = rows.some((row) => row.encrypted === 1) ? await store.cipher() : null;
    const sealedNames = await Promise.all(
      rows.map((row) => (row.encrypted === 1 && cipher !== null ? cipher.name(toHex(row.hash)) : Promise.resolve(null))),
    );
    for (const [i, row] of rows.entries()) {
      const present = row.state !== ChunkState.DELETING;
      const hash = new DataView(row.hash).getUint32(0);
      const sealed = sealedNames[i];
      if (sealed != null) {
        this.names.add(sealed, row.len + SEAL_OVERHEAD, present, hash);
      }
      if (row.encrypted === 0 || row.migrated === 1) {
        // A plaintext object: the chunk's, or one kept after migration
        // sealed it, which isn't needed.
        this.names.add(toHex(row.hash), row.len, present && row.encrypted === 0, hash);
      }
    }
    this.row = rows.length < limits.listRows ? null : (rows.at(-1)?.hash ?? null);
  }

  /** Whether every chunk row has been named, so R2 is being listed. */
  get named(): boolean {
    return this.row === null;
  }

  /** Whether R2 has been listed to the end of the slice, so lost chunks are being marked. */
  get markingLost(): boolean {
    return this.marking !== null;
  }

  /**
   * Marks lost up to `limits.listRows` of the live chunks whose required
   * object the listing didn't find, or found at the wrong size, at `now`,
   * each looked up by the first 4 bytes of its SHA-256 and matched by its
   * name. A chunk lost already, or no longer live, is left as it is. Returns
   * whether it reached the last of them.
   */
  async markLost(store: SweepStore, storage: DurableObjectStorage, now: () => bigint, limits: SweepLimits): Promise<boolean> {
    const { sql } = storage;
    const { names, next } = this.names.lost(this.marking ?? 0, limits.listRows);
    const rows: { hash: ArrayBuffer; encrypted: number; high: number; low: number }[] = [];
    for (const { high, low, hash } of names) {
      const bounds = hash < TOP - 1 ? "hash >= ? AND hash < ?" : "hash >= ?";
      const params = hash < TOP - 1 ? [prefixKey(hash), prefixKey(hash + 1)] : [prefixKey(hash)];
      for (const row of sql
        .exec<{ hash: ArrayBuffer; encrypted: number }>(
          `SELECT hash, encrypted FROM chunks WHERE ${bounds} AND state = ? AND lost_ns IS NULL`,
          ...params,
          ChunkState.LIVE,
        )
        .toArray()) {
        rows.push({ ...row, high, low });
      }
    }
    const cipher = rows.some((row) => row.encrypted === 1) ? await store.cipher() : null;
    const objectNames = await Promise.all(
      rows.map((row) =>
        row.encrypted === 1 && cipher !== null ? cipher.name(toHex(row.hash)) : Promise.resolve(toHex(row.hash)),
      ),
    );
    const lost = rows.filter((row, i) => {
      const name = objectNames[i] ?? "";
      return Number.parseInt(name.slice(0, 8), 16) === row.high && Number.parseInt(name.slice(8, 16), 16) === row.low;
    });
    if (lost.length > 0) {
      const at = now();
      storage.transactionSync(() => {
        for (const { hash } of lost) {
          markLost(sql, hash, at, this.started ?? 0n);
        }
      });
    }
    this.marking = next;
    return next === null;
  }

  /**
   * Lists up to `limits.listPages` pages of the slice's objects, checks
   * each against the names, and deletes those without a row more than
   * {@link ORPHAN_AGE_NS} old at `now`. Returns whether it reached the end
   * of the slice.
   */
  async list(store: SweepStore, storage: DurableObjectStorage, now: () => bigint, limits: SweepLimits): Promise<boolean> {
    const prefix = sealedChunkKey(store.volume, "");
    const end = this.names.end < TOP ? hex8(this.names.end) : null;
    const fenced: string[] = [];
    this.started ??= now();
    let finished = false;
    for (let page = 0; page < limits.listPages && !finished; page++) {
      const options: R2ListOptions = { prefix, limit: 1000 };
      if (this.cursor !== undefined) {
        options.cursor = this.cursor;
      } else if (this.names.start > 0) {
        // Before every name in the slice, and after every name before it.
        options.startAfter = prefix + hex8(this.names.start);
      }
      const listed = await store.bucket.list(options);
      const oldest = now() - ORPHAN_AGE_NS;      // From here to the fences being written, nothing else runs, so no
      // upload can record a name between its check and its fence.
      const orphans: string[] = [];
      for (const object of listed.objects) {
        const name = object.key.slice(prefix.length);
        if (end !== null && name >= end) {
          finished = true;
          break;
        }
        if (!OBJECT_NAME.test(name)) {
          continue;
        }
        this.listed++;
        const matched = this.names.see(name, object.size);
        if (matched === false) {
          this.mismatched++;
          // One in plaintext is named by its SHA-256, which would confirm a known file.
          const shown = this.names.isPlaintext(name) ? "in plaintext" : name;
          console.error({ message: "garbage collection listing", volume: store.volume, object: shown, size: object.size, problem: "wrong size" });
        } else if (matched === null) {
          if (!store.held && BigInt(object.uploaded.getTime()) * NS_PER_MS < oldest) {
            orphans.push(name);
          } else {
            this.orphansKept++;
          }
        }
      }
      if (orphans.length > 0) {
        storage.transactionSync(() => {
          for (const name of orphans) {
            storage.sql.exec("INSERT OR IGNORE INTO sweeping (name) VALUES (?)", name);
          }
          storage.sql.exec("UPDATE gc SET fences = fences + 1");
        });
        fenced.push(...orphans);
      }
      if (listed.truncated) {
        this.cursor = listed.cursor;
      } else {
        finished = true;
      }
    }
    if (finished) {
      this.marking = 0;
    }

    if (fenced.length > 0) {
      const outcomes = await deleteOrphans(store, fenced, limits);
      storage.transactionSync(() => {
        for (const name of fenced) {
          storage.sql.exec("DELETE FROM sweeping WHERE name = ?", name);
        }
      });
      this.orphansDeleted += count(outcomes, "deleted");
      this.orphansKept += count(outcomes, "locked");
      this.failed += count(outcomes, "failed");
    }
    return finished;
  }

  /** Adds the slice's counts to the `gc` row, and moves the run on to the next slice, or to trimming. */
  finish(sql: SqlStorage): void {
    const missing = this.names.missing();
    sql.exec(
      `UPDATE gc SET list_slice = list_slice + 1, listed = listed + ?, orphans_deleted = orphans_deleted + ?,
         orphans_kept = orphans_kept + ?, missing = missing + ?, mismatched = mismatched + ?, failed = failed + ?`,
      this.listed,
      this.orphansDeleted,
      this.orphansKept,
      missing,
      this.mismatched,
      this.failed,
    );
    if (this.slice + 1 >= this.slices) {
      sql.exec("UPDATE gc SET phase = ?", Phase.TRIM);
    }
  }
}

/** Does one batch of a listing's slice, and returns the {@link Listing} for the next batch, or `null` once the slice is done. */
async function listBatch(
  store: SweepStore,
  storage: DurableObjectStorage,
  listing: Listing,
  now: () => bigint,
  limits: SweepLimits,
): Promise<Listing | null> {
  const { sql } = storage;
  if (!listing.named) {
    await listing.nameRows(store, sql, limits);
    storage.transactionSync(() => {
      sql.exec("UPDATE gc SET batches = batches + 1");
    });
    return listing;
  }
  if (!listing.markingLost) {
    const listed = await listing.list(store, storage, now, limits);
    if (!listed) {
      storage.transactionSync(() => {
        sql.exec("UPDATE gc SET batches = batches + 1");
      });
      return listing;
    }
    // The same batch starts marking lost chunks, which a Volume without
    // many finishes at once, saving an alarm.
  }
  const finished = await listing.markLost(store, storage, now, limits);
  storage.transactionSync(() => {
    sql.exec("UPDATE gc SET batches = batches + 1");
    if (finished) {
      listing.finish(sql);
    }
  });
  return finished ? null : listing;
}

/**
 * Removes the `changes` rows more than {@link CHANGES_KEPT_NS} older than
 * the run's start from the oldest batch of rows, and the names files left
 * more than {@link NAMES_LEFT_KEPT_NS} before it, then the records of folders
 * deleted as long before, and moves on to expiring
 * Generation history once a batch finds a row of each new enough. Rows are written
 * in the order of their times, so each batch reads only its own rows,
 * rather than the rest of the log, which has no index on time. A row whose
 * time went backwards is only kept until a later run.
 */
function trimBatch(sql: SqlStorage, state: State, now: bigint, limits: SweepLimits): Omit<SweepResult, "listing"> {
  const { history_after: after } = sql.exec<{ history_after: number | null }>("SELECT history_after FROM gc").one();
  if (after !== null) {
    sql.exec("UPDATE gc SET batches = batches + 1");
    return expiryBatch(sql, after, state, now, limits);
  }
  const trimmed = sql
    .exec(
      `DELETE FROM changes WHERE seq IN (SELECT seq FROM changes ORDER BY seq LIMIT ?)
         AND at_ns < CAST(? AS INTEGER) RETURNING seq`,
      limits.trimRows,
      (state.started - CHANGES_KEPT_NS).toString(),
    )
    .toArray().length;
  const names = expireNamesLeft(sql, state.started - NAMES_LEFT_KEPT_NS, limits.trimRows);
  sql.exec("UPDATE gc SET trimmed = trimmed + ?, batches = batches + 1", trimmed);
  if (trimmed >= limits.trimRows || names >= limits.trimRows) {
    return { pages: null };
  }
  // Last, as each batch that looks for old records of folders reads them all.
  // Then the same batch starts on the histories, which a Volume without many
  // finishes at once, saving an alarm.
  const folders = expireFolders(sql, state.started, limits.expiryLineages, now);
  return folders < limits.expiryLineages ? expiryBatch(sql, 0, state, now, limits) : { pages: null };
}

/**
 * Expires the earlier Generations after lineage `after` that the schedule
 * no longer keeps at the run's start, and moves on to collecting pages once
 * every history is done. The same batch starts on that, which a Volume
 * without many large files finishes at once, saving an alarm.
 */
function expiryBatch(sql: SqlStorage, after: number, state: State, now: bigint, limits: SweepLimits): Omit<SweepResult, "listing"> {
  const batch = expireBatch(sql, after, state.started, limits, now);
  sql.exec(
    "UPDATE gc SET generations_expired = generations_expired + ?, history_after = ?",
    batch.expired,
    batch.after ?? after,
  );
  if (batch.after !== null) {
    return { pages: null };
  }
  sql.exec("UPDATE gc SET phase = ?", Phase.PAGES);
  return pagesBatch(sql, state, null, now, limits);
}

/**
 * Deletes a batch of the extent pages no Generation names, going on from
 * `pages` if it's the run's, and finishes the run once every page has been
 * looked at.
 */
function pagesBatch(
  sql: SqlStorage,
  state: State,
  pages: PageSweep | null,
  now: bigint,
  limits: SweepLimits,
): Omit<SweepResult, "listing"> {
  const current = pages?.run === state.run ? pages : new PageSweep(state.run, limits.pagePrefixes);
  const { deleted, done } = current.batch(sql, limits);
  sql.exec("UPDATE gc SET pages_deleted = pages_deleted + ?", deleted);
  return done ? { report: finishRun(sql, now), pages: null } : { pages: current };
}

/** Ends the run in progress at `now`, and returns what it found and did. */
function finishRun(sql: SqlStorage, now: bigint): RunReport {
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
      condemned: number;
      revived: number;
      deleted: number;
      deleted_bytes: number;
      failed: number;
      list_slices: number;
      listed: number;
      orphans_deleted: number;
      orphans_kept: number;
      missing: number;
      mismatched: number;
      trimmed: number;
      generations_expired: number;
      pages_deleted: number;
      healed: number;
    }>(
      `SELECT run, CAST(started_ns AS TEXT) AS started, batches, slices, referenced, referenced_bytes,
         unreferenced, unreferenced_bytes, expired, expired_bytes, written, condemned, revived, deleted,
         deleted_bytes, failed, list_slices, listed, orphans_deleted, orphans_kept, missing, mismatched, trimmed,
         generations_expired, pages_deleted, healed
       FROM gc`,
    )
    .one();
  // Through the partial index, which holds only lost chunks.
  const { lost } = sql
    .exec<{ lost: number }>("SELECT COUNT(*) AS lost FROM chunks WHERE lost_ns IS NOT NULL AND state = ?", ChunkState.LIVE)
    .one();
  sql.exec(
    "UPDATE gc SET finished_ns = CAST(? AS INTEGER), started_ns = NULL, phase = ?, revived = 0, healed = 0",
    now.toString(),
    Phase.MARK,
  );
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
    condemned: row.condemned,
    revived: row.revived,
    deleted: row.deleted,
    deletedBytes: row.deleted_bytes,
    failed: row.failed,
    listing: row.list_slices > 0,
    listed: row.listed,
    orphansDeleted: row.orphans_deleted,
    orphansKept: row.orphans_kept,
    missing: row.missing,
    mismatched: row.mismatched,
    trimmed: row.trimmed,
    generationsExpired: row.generations_expired,
    pagesDeleted: row.pages_deleted,
    lost,
    healed: row.healed,
  };
}

/**
 * The most lost chunks a run's push lists (ADR 0030). Past it, healing
 * from clients is no longer the way back, and the object logs that the
 * Volume needs a restore from a Backup instead.
 */
export const MAX_LOST_PUSHED = 1000;

/**
 * The live chunks that are lost, as their SHA-256, if there are any and at
 * most {@link MAX_LOST_PUSHED}; `null` if there are more. Read through the
 * partial index, which holds only lost chunks.
 */
export function lostChunks(sql: SqlStorage): Uint8Array[] | null {
  const rows = sql
    .exec<{ hash: ArrayBuffer }>(
      "SELECT hash FROM chunks WHERE lost_ns IS NOT NULL AND state = ? LIMIT ?",
      ChunkState.LIVE,
      MAX_LOST_PUSHED + 1,
    )
    .toArray();
  return rows.length > MAX_LOST_PUSHED ? null : rows.map((row) => new Uint8Array(row.hash));
}

/** Where a listing of lost chunks has got to: the last chunk it gave, and when that was found lost. */
export interface LostPosition {
  /** `chunks.lost_ns`, in decimal, as it's past what a number holds exactly. */
  readonly lostNs: string;
  /** The chunk's SHA-256, in lowercase hex. */
  readonly hash: string;
}

/** How many lost chunks one page of a listing gives. */
export const LOST_PAGE = 1000;

/**
 * Up to {@link LOST_PAGE} of the live chunks that are lost, after `after` or
 * from the first, however many are (ADR 0030), as their SHA-256 in hex, and
 * where the next page starts, or `null` on the last. They're in the order
 * they were found lost, which the partial index holds them in, so each page
 * reads only its own, and repairing a chunk moves no other.
 */
export function lostPage(sql: SqlStorage, after: LostPosition | null): { chunks: string[]; next: LostPosition | null } {
  const rows = sql
    .exec<{ lost: string; hash: ArrayBuffer }>(
      `SELECT CAST(lost_ns AS TEXT) AS lost, hash FROM chunks
       WHERE lost_ns IS NOT NULL AND state = ? AND (lost_ns, hash) > (CAST(? AS INTEGER), ?)
       ORDER BY lost_ns, hash LIMIT ?`,
      ChunkState.LIVE,
      after?.lostNs ?? "-1",
      Uint8Array.fromHex(after?.hash ?? "").buffer,
      LOST_PAGE,
    )
    .toArray()
    .map((row) => ({ lostNs: row.lost, hash: new Uint8Array(row.hash).toHex() }));
  return { chunks: rows.map((row) => row.hash), next: rows.length < LOST_PAGE ? null : (rows.at(-1) ?? null) };
}
