import { toHex, type ChunkCipher } from "./cipher";
import { ChunkState, chunkKey, putSealed, sealedChunkKey } from "./chunks";
import { GRACE_NS, MARGIN_NS } from "./gc";

/**
 * Migrating chunks stored before ADR 0023, in plaintext under their SHA-256,
 * to sealed objects under their keyed names. A pass follows each garbage
 * collection run, one bounded batch per alarm, and works through the
 * Volume's chunks in hash order. The `migration` row keeps how far it got,
 * so a pass survives the object restarting.
 *
 * For each chunk whose row isn't marked encrypted, a batch reads its
 * plaintext object, checks it against the row, seals it and puts it under
 * its keyed name, then marks the row encrypted, with when it migrated: one
 * row written for each. A run migrates at most {@link MigrationLimits.perRun}
 * chunks, which spreads the R2 puts of a large Volume over weeks.
 *
 * The plaintext object is kept {@link GRACE_NS} plus {@link MARGIN_NS}
 * after its chunk migrates, under ADR 0022's rule, so a point-in-time
 * restore to before the migration still finds it: the restored row isn't
 * marked encrypted, and downloads fall back to the plaintext name. A later
 * pass then deletes it, and clears the row's time: a second row written.
 * Nothing writes a plaintext name any more, so no upload can race the
 * delete, and the chunk's row stays live throughout.
 */

/** How much a pass may do. Tests lower the limits to make passes of many batches and runs. */
export interface MigrationLimits {
  /** The most chunks one pass migrates. */
  readonly perRun: number;
  /** The most chunks one batch migrates. */
  readonly batchChunks: number;
  /** How many of a batch's chunks are read and put at once. */
  readonly concurrency: number;
  /** The most plaintext objects one batch deletes, when it migrates none. */
  readonly deleteBatch: number;
}

/**
 * The limits a pass works with. 100,000 chunks a run is about 50 days for
 * a Volume of 5 million. Batches of 64 chunks, 4 at a time, hold at most
 * 32 MiB of chunks of the largest size, 4 MiB, in the object's memory. R2
 * deletes up to 1,000 objects in one call.
 */
export const MIGRATION_LIMITS: MigrationLimits = {
  perRun: 100_000,
  batchChunks: 64,
  concurrency: 4,
  deleteBatch: 1000,
};

/** What a finished pass did, and what's left, which the object logs. */
export interface MigrationReport {
  /** The garbage collection run it followed. */
  readonly run: number;
  /** Chunks it sealed, and their bytes. */
  readonly migrated: number;
  readonly migratedBytes: number;
  /** Chunks it couldn't seal: their plaintext object is missing or doesn't match its row. */
  readonly failed: number;
  /** Plaintext objects it deleted. */
  readonly deleted: number;
  /** Chunks still in plaintext, and their bytes. */
  readonly remaining: number;
  readonly remainingBytes: number;
  /** Plaintext objects kept for chunks already sealed, awaiting deletion. */
  readonly awaitingDeletion: number;
  readonly batches: number;
  readonly durationMs: number;
}

const NS_PER_MS = 1_000_000n;

/** Sorts before every chunk's hash, for a pass that hasn't handled any. */
const BEFORE_ALL = new ArrayBuffer(0);

/**
 * Reports whether a pass has anything to do or to report: a chunk still in
 * plaintext, or a plaintext object awaiting deletion. Once neither is
 * left, it records that the migration is done, and from then on answers
 * without reading the chunks, which no index would spare it reading in
 * full. Nothing makes a chunk plaintext again: every new chunk is sealed,
 * and a point-in-time restore brings back the `migration` row with the
 * chunks.
 */
export function needsPass(sql: SqlStorage): boolean {
  if (sql.exec<{ done: number }>("SELECT done FROM migration").one().done === 1) {
    return false;
  }
  const left =
    sql
      .exec(
        `SELECT 1 FROM chunks WHERE (encrypted = 0 AND state != ?) OR migrated_ns IS NOT NULL LIMIT 1`,
        ChunkState.DELETING,
      )
      .toArray().length > 0;
  if (!left) {
    sql.exec("UPDATE migration SET done = 1");
  }
  return left;
}

/** Reports whether a pass is in progress, which its alarms drive. */
export function passInProgress(sql: SqlStorage): boolean {
  return sql.exec<{ run: number | null }>("SELECT run FROM migration").one().run !== null;
}

/** Starts a pass at `now`, after garbage collection's run `run`, from the first chunk. */
export function startPass(sql: SqlStorage, run: number, now: bigint): void {
  sql.exec(
    `UPDATE migration SET run = ?, started_ns = CAST(? AS INTEGER), after = NULL,
       batches = 0, migrated = 0, migrated_bytes = 0, failed = 0, deleted = 0`,
    run,
    now.toString(),
  );
}

/** Ends the pass in progress, as after a batch fails: the next run's pass starts again from the first chunk. */
export function endPass(sql: SqlStorage): void {
  sql.exec("UPDATE migration SET run = NULL, started_ns = NULL, after = NULL");
}

/** One chunk a batch handles: one to migrate, or one whose plaintext object is due for deletion. */
interface Candidate {
  readonly hash: ArrayBuffer;
  readonly len: number;
  readonly encrypted: number;
  readonly migrated: string | null;
}

/** What became of one chunk a batch tried to migrate. */
type Outcome =
  | { readonly kind: "sealed"; readonly hash: ArrayBuffer; readonly len: number; readonly created: boolean }
  | { readonly kind: "failed"; readonly name: string | null; readonly error: string };

/** Where a batch reads and puts chunks: the bucket, the Volume's cipher and its ID. */
export interface MigrationStore {
  readonly bucket: R2Bucket;
  readonly cipher: ChunkCipher;
  readonly volume: string;
}

/**
 * Does one batch of the pass in progress: migrates up to
 * `limits.batchChunks` chunks still in plaintext, while the pass is under
 * `limits.perRun`, and deletes the plaintext objects of chunks sealed
 * longer ago than {@link GRACE_NS} plus {@link MARGIN_NS}, after the last
 * chunk the pass handled. Once past the last chunk, it ends the pass and
 * returns its report.
 *
 * A chunk whose plaintext object is missing, or doesn't match its row, is
 * counted as failed and left as it is, as is one whose R2 put fails. A
 * chunk that garbage collection moved to deleting while this batch awaited
 * R2 isn't marked, and the sealed object this batch made for it is deleted.
 *
 * @throws Error if R2's delete or the storage fails, leaving the pass
 * where the last batch left it.
 */
export async function migrateBatch(
  store: MigrationStore,
  storage: DurableObjectStorage,
  now: () => bigint,
  limits: MigrationLimits = MIGRATION_LIMITS,
): Promise<MigrationReport | null> {
  const { sql } = storage;
  const state = sql
    .exec<{ run: number | null; after: ArrayBuffer | null; migrated: number }>("SELECT run, after, migrated FROM migration")
    .one();
  if (state.run === null) {
    throw new Error("no migration pass is in progress");
  }
  const after = state.after ?? BEFORE_ALL;
  const due = (now() - GRACE_NS - MARGIN_NS).toString();
  const budget = Math.max(0, limits.perRun - state.migrated);
  const limit = budget > 0 ? Math.min(limits.batchChunks, budget) : limits.deleteBatch;
  // Once the run's budget is spent, the pass goes on only to delete.
  const sealable = budget > 0 ? "(encrypted = 0 AND state != ?)" : "?";
  const candidates: Candidate[] = sql
    .exec<{ hash: ArrayBuffer; len: number; encrypted: number; migrated: string | null }>(
      `SELECT hash, len, encrypted, CAST(migrated_ns AS TEXT) AS migrated FROM chunks
       WHERE hash > ? AND (${sealable} OR migrated_ns < CAST(? AS INTEGER))
       ORDER BY hash LIMIT ?`,
      after,
      budget > 0 ? ChunkState.DELETING : 0,
      due,
      limit,
    )
    .toArray();

  const toSeal = candidates.filter((c) => c.encrypted === 0);
  const toDelete = candidates.filter((c) => c.encrypted === 1 && c.migrated !== null);
  const outcomes: Outcome[] = [];
  for (let i = 0; i < toSeal.length; i += limits.concurrency) {
    outcomes.push(...(await Promise.all(toSeal.slice(i, i + limits.concurrency).map((c) => seal(store, c)))));
  }
  if (toDelete.length > 0) {
    await store.bucket.delete(toDelete.map((c) => chunkKey(store.volume, toHex(c.hash))));
  }

  const stamp = now().toString();
  const orphans: ArrayBuffer[] = [];
  const report = storage.transactionSync(() => {
    let migrated = 0;
    let migratedBytes = 0;
    let failed = 0;
    for (const outcome of outcomes) {
      if (outcome.kind === "failed") {
        failed++;
        // By its keyed name, as its SHA-256 would confirm a known file.
        console.error({ message: "chunk migration", chunk: outcome.name, error: outcome.error });
        continue;
      }
      // The row is checked again, as garbage collection may have moved it
      // on while this batch awaited R2.
      const marked = sql
        .exec(
          `UPDATE chunks SET encrypted = 1, migrated_ns = CAST(? AS INTEGER)
           WHERE hash = ? AND encrypted = 0 AND state != ? RETURNING hash`,
          stamp,
          outcome.hash,
          ChunkState.DELETING,
        )
        .toArray().length;
      if (marked > 0) {
        migrated++;
        migratedBytes += outcome.len;
      } else if (outcome.created) {
        orphans.push(outcome.hash);
      }
    }
    for (const c of toDelete) {
      sql.exec(
        "UPDATE chunks SET migrated_ns = NULL WHERE hash = ? AND migrated_ns = CAST(? AS INTEGER)",
        c.hash,
        c.migrated,
      );
    }
    sql.exec(
      `UPDATE migration SET after = ?, batches = batches + 1, migrated = migrated + ?,
         migrated_bytes = migrated_bytes + ?, failed = failed + ?, deleted = deleted + ?`,
      candidates.at(-1)?.hash ?? after,
      migrated,
      migratedBytes,
      failed,
      toDelete.length,
    );
    return candidates.length < limit ? finishPass(sql, now()) : null;
  });
  if (orphans.length > 0) {
    await store.bucket.delete(
      await Promise.all(orphans.map(async (hash) => sealedChunkKey(store.volume, await store.cipher.name(toHex(hash))))),
    );
  }
  return report;
}

/** Seals one chunk still in plaintext and puts it under its keyed name. */
async function seal(store: MigrationStore, candidate: Candidate): Promise<Outcome> {
  const { hash, len } = candidate;
  const hex = toHex(hash);
  let name: string | null = null;
  try {
    name = await store.cipher.name(hex);
    const plain = await store.bucket.get(chunkKey(store.volume, hex));
    if (plain === null) {
      return { kind: "failed", name, error: "its plaintext object is missing" };
    }
    const body = await plain.arrayBuffer();
    if (body.byteLength !== len || toHex(await crypto.subtle.digest("SHA-256", body)) !== hex) {
      return { kind: "failed", name, error: "its plaintext object doesn't match its row" };
    }
    const sealed = await store.cipher.seal(hex, body);
    const created = await putSealed(store.bucket, sealedChunkKey(store.volume, name), sealed);
    return { kind: "sealed", hash, len, created };
  } catch (err) {
    return { kind: "failed", name, error: err instanceof Error ? err.message : String(err) };
  }
}

/** Ends the pass in progress at `now`, and returns what it did and what's left. */
function finishPass(sql: SqlStorage, now: bigint): MigrationReport {
  const pass = sql
    .exec<{
      run: number;
      started: string;
      batches: number;
      migrated: number;
      migrated_bytes: number;
      failed: number;
      deleted: number;
    }>("SELECT run, CAST(started_ns AS TEXT) AS started, batches, migrated, migrated_bytes, failed, deleted FROM migration")
    .one();
  const left = sql
    .exec<{ remaining: number; remaining_bytes: number | null; awaiting: number }>(
      `SELECT COUNT(*) FILTER (WHERE encrypted = 0 AND state != ?) AS remaining,
         SUM(len) FILTER (WHERE encrypted = 0 AND state != ?) AS remaining_bytes,
         COUNT(*) FILTER (WHERE migrated_ns IS NOT NULL) AS awaiting
       FROM chunks`,
      ChunkState.DELETING,
      ChunkState.DELETING,
    )
    .one();
  endPass(sql);
  if (left.remaining === 0 && left.awaiting === 0) {
    sql.exec("UPDATE migration SET done = 1");
  }
  return {
    run: pass.run,
    migrated: pass.migrated,
    migratedBytes: pass.migrated_bytes,
    failed: pass.failed,
    deleted: pass.deleted,
    remaining: left.remaining,
    remainingBytes: left.remaining_bytes ?? 0,
    awaitingDeletion: left.awaiting,
    batches: pass.batches,
    durationMs: Number((now - BigInt(pass.started)) / NS_PER_MS),
  };
}
