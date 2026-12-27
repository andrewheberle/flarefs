import { ChangeKind } from "../gen/flarefs/v1/flarefs_pb";

/**
 * Reading the `changes` log back, to push it to other Sessions (design
 * review §3.2.4). Rows are appended by the calls that make the changes, in
 * the same transaction.
 */

/** One row of `changes`. */
export interface Change {
  /** Increases with every change, and is never reused. */
  readonly seq: number;
  readonly ino: number;
  /** 0 when there's none: for the root, and for a file without a name. */
  readonly parent: number;
  readonly kind: ChangeKind;
}

/**
 * The `kind` of a row that records only that a Generation history changed,
 * for a Backup's export (export.ts). It isn't a {@link ChangeKind}, as no
 * Session is told of it, nor of any kind from here up.
 */
export const HISTORY_CHANGED = 100;

/** Records that the history of `lineage` changed at `now` in a call that records no other change of it, along with file `ino`. */
export function recordHistoryChange(sql: SqlStorage, ino: number, lineage: number, now: bigint): void {
  sql.exec(
    "INSERT INTO changes (ino, kind, at_ns, lineage) VALUES (?, ?, CAST(? AS INTEGER), ?)",
    ino,
    HISTORY_CHANGED,
    now.toString(),
    lineage,
  );
}

/**
 * Records that the record of deleted folder `ino` went, or gave way to a
 * later one, at `now`, for a Backup's export: a {@link HISTORY_CHANGED} row
 * without a lineage, as a folder has none.
 */
export function recordFolderRecordGone(sql: SqlStorage, ino: number, now: bigint): void {
  sql.exec("INSERT INTO changes (ino, kind, at_ns) VALUES (?, ?, CAST(? AS INTEGER))", ino, HISTORY_CHANGED, now.toString());
}

/**
 * The `kind` of a row that records only that names files left in an hour
 * were removed before they expired, for a Backup's export: its `parent` is
 * the hour, counted from the Unix epoch. No Session is told of it.
 */
export const NAMES_REMOVED = 101;

/** Records that names file `ino` left in `hour` were removed at `now`. */
export function recordNamesRemoved(sql: SqlStorage, ino: number, hour: number, now: bigint): void {
  sql.exec("INSERT INTO changes (ino, parent, kind, at_ns) VALUES (?, ?, ?, CAST(? AS INTEGER))", ino, hour, NAMES_REMOVED, now.toString());
}

/** Whether the log still holds every change after `seq` up to `to`, with none trimmed from among them. */
export function holdsAll(sql: SqlStorage, seq: number, to: number): boolean {
  return sql.exec<{ n: number }>("SELECT COUNT(*) AS n FROM changes WHERE seq > ? AND seq <= ?", seq, to).one().n === to - seq;
}

/** Whether the log still holds every change after `seq`, given that there are some. */
export function reachesBack(sql: SqlStorage, seq: number): boolean {
  // The log's sequence numbers count up by one, so a gap is what trimming took.
  return sql.exec("SELECT seq FROM changes WHERE seq > ? ORDER BY seq LIMIT 1", seq).toArray()[0]?.seq === seq + 1;
}

/** The sequence number of the latest change, or 0 if there's none yet. */
export function lastSeq(sql: SqlStorage): number {
  const row = sql.exec("SELECT seq FROM changes ORDER BY seq DESC LIMIT 1").toArray()[0];
  if (row === undefined) {
    return 0;
  }
  if (typeof row.seq !== "number") {
    throw new Error(`malformed changes row: ${JSON.stringify(row)}`);
  }
  return row.seq;
}

/**
 * The latest change's sequence number, from SQLite's own counter for the
 * `changes` log, so it's right once trimming has emptied the log, unlike
 * {@link lastSeq}, which every call reads more cheaply. Sequence numbers
 * count up by one, as a rolled-back transaction rolls the counter back too.
 */
export function latestSeq(sql: SqlStorage): number {
  const row = sql.exec("SELECT seq FROM sqlite_sequence WHERE name = 'changes'").toArray()[0];
  return typeof row?.seq === "number" ? row.seq : 0;
}

/** The changes after `seq` that Sessions are told of, oldest first. */
export function changesSince(sql: SqlStorage, seq: number): Change[] {
  return sql
    .exec("SELECT seq, ino, parent, kind FROM changes WHERE seq > ? AND kind < ? ORDER BY seq", seq, HISTORY_CHANGED)
    .toArray()
    .map(toChange);
}

/**
 * The changes after `seq` up to `to` that Sessions are told of, oldest
 * first, or `null` if trimming took any change from among them. It reads
 * each row once, unlike {@link holdsAll} and then {@link changesSince}.
 */
export function changesBetween(sql: SqlStorage, seq: number, to: number): Change[] | null {
  const rows = sql.exec("SELECT seq, ino, parent, kind FROM changes WHERE seq > ? AND seq <= ? ORDER BY seq", seq, to).toArray();
  // Sequence numbers count up by one, so any missing were trimmed.
  return rows.length === to - seq ? rows.filter((row) => Number(row.kind) < HISTORY_CHANGED).map(toChange) : null;
}

function toChange(row: Record<string, SqlStorageValue>): Change {
  const { seq, ino, parent, kind } = row;
  if (
    typeof seq !== "number" ||
    typeof ino !== "number" ||
    (parent !== null && typeof parent !== "number") ||
    typeof kind !== "number" ||
    !isChangeKind(kind)
  ) {
    throw new Error(`malformed changes row: ${JSON.stringify(row)}`);
  }
  return { seq, ino, parent: parent ?? 0, kind };
}

const KINDS: ReadonlySet<number> = new Set([
  ChangeKind.CREATED,
  ChangeKind.INFO,
  ChangeKind.RENAMED_FROM,
  ChangeKind.RENAMED_TO,
  ChangeKind.UNLINKED,
  ChangeKind.CONTENT,
]);

function isChangeKind(kind: number): kind is ChangeKind {
  return KINDS.has(kind);
}
