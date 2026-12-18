import { moveExtents } from "./extents";

/**
 * Moving the extent lists stored before ADR 0039, in `extent_pages`, to
 * Generations' own rows and shared pages. A pass follows each garbage
 * collection run, one bounded batch per alarm, oldest file first, until
 * nothing is left in `extent_pages`. Nothing writes there any more, so
 * finding it empty is all a later run does.
 *
 * Each Generation moves whole, in one transaction, so a reader finds it in
 * one format or the other (extents.ts). No batch runs while a garbage
 * collection run is in progress: its mark reads each table in turn, and could
 * miss a Generation that moved behind it.
 *
 * Moving a Generation deletes its old rows and writes its new ones, all
 * billed as rows written. A pass moves at most {@link MoveLimits.perRun}
 * Generations, which spreads that over days.
 */

/** How much a pass may do. Tests lower the limits to make passes of many batches and runs. */
export interface MoveLimits {
  /** The most Generations one pass moves. */
  readonly perRun: number;
  /** The most Generations one batch moves. */
  readonly batchGenerations: number;
  /** The most bytes of old pages one batch moves, past its first Generation. */
  readonly batchBytes: number;
}

/**
 * The limits a pass works with. 250,000 Generations a run is about 10 days
 * for a Volume of 2 million files. 4 MiB of old pages is about 95,000 extents.
 */
export const MOVE_LIMITS: MoveLimits = {
  perRun: 250_000,
  batchGenerations: 2048,
  batchBytes: 4 * 1024 * 1024,
};

/** What a finished pass did, and what's left, which the object logs. */
export interface MoveReport {
  /** The garbage collection run it followed. */
  readonly run: number;
  /** Generations it moved. */
  readonly moved: number;
  /** Rows still in `extent_pages`: one for each Generation of a small file, more for a large one's. */
  readonly remainingPages: number;
  readonly batches: number;
  readonly durationMs: number;
}

const NS_PER_MS = 1_000_000n;

/** Reports whether any Generation is still in `extent_pages`. */
export function needsMove(sql: SqlStorage): boolean {
  return sql.exec("SELECT 1 FROM extent_pages LIMIT 1").toArray().length > 0;
}

/** Reports whether a pass is in progress, which its alarms drive. */
export function moveInProgress(sql: SqlStorage): boolean {
  return sql.exec<{ run: number | null }>("SELECT run FROM extent_move").one().run !== null;
}

/** Starts a pass at `now`, after garbage collection's run `run`. */
export function startMove(sql: SqlStorage, run: number, now: bigint): void {
  sql.exec(
    "UPDATE extent_move SET run = ?, started_ns = CAST(? AS INTEGER), batches = 0, moved = 0",
    run,
    now.toString(),
  );
}

/** Ends the pass in progress, as after a batch fails: the next run's pass goes on from there. */
export function endMove(sql: SqlStorage): void {
  sql.exec("UPDATE extent_move SET run = NULL, started_ns = NULL");
}

/**
 * Does one batch of the pass in progress, inside the caller's transaction:
 * moves the next Generations, up to the limits. Once none is left, or the
 * pass has moved `limits.perRun`, it ends the pass and returns its report.
 */
export function moveBatch(sql: SqlStorage, now: bigint, limits: MoveLimits = MOVE_LIMITS): MoveReport | null {
  const pass = sql
    .exec<{ run: number | null; started: string | null; batches: number; moved: number }>(
      "SELECT run, CAST(started_ns AS TEXT) AS started, batches, moved FROM extent_move",
    )
    .one();
  if (pass.run === null || pass.started === null) {
    throw new Error("no pass moving extent lists is in progress");
  }
  const limit = Math.min(limits.batchGenerations, limits.perRun - pass.moved);
  // Grouped in key order, so it reads only the rows of the Generations it
  // has returned, and stopping early reads no more. They're picked before any
  // moves, as moving one deletes its rows.
  const picked: { ino: number; generation: number }[] = [];
  let bytes = 0;
  for (const next of sql.exec<{ ino: number; generation: number; bytes: number }>(
    `SELECT ino, generation, SUM(LENGTH(extents)) AS bytes FROM extent_pages
     GROUP BY ino, generation ORDER BY ino, generation LIMIT ?`,
    limit,
  )) {
    bytes += next.bytes;
    if (picked.length > 0 && bytes > limits.batchBytes) {
      break;
    }
    picked.push({ ino: next.ino, generation: next.generation });
  }
  for (const { ino, generation } of picked) {
    moveExtents(sql, ino, generation);
  }
  const moved = pass.moved + picked.length;
  const batches = pass.batches + 1;
  sql.exec("UPDATE extent_move SET batches = ?, moved = ?", batches, moved);
  if (moved < limits.perRun && needsMove(sql)) {
    return null;
  }
  endMove(sql);
  return {
    run: pass.run,
    moved,
    remainingPages: sql.exec<{ n: number }>("SELECT COUNT(*) AS n FROM extent_pages").one().n,
    batches,
    durationMs: Number((now - BigInt(pass.started)) / NS_PER_MS),
  };
}
