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

/** The changes after `seq`, oldest first. */
export function changesSince(sql: SqlStorage, seq: number): Change[] {
  return sql
    .exec("SELECT seq, ino, parent, kind FROM changes WHERE seq > ? ORDER BY seq", seq)
    .toArray()
    .map((row) => {
      const { seq: s, ino, parent, kind } = row;
      if (
        typeof s !== "number" ||
        typeof ino !== "number" ||
        (parent !== null && typeof parent !== "number") ||
        typeof kind !== "number" ||
        !isChangeKind(kind)
      ) {
        throw new Error(`malformed changes row: ${JSON.stringify(row)}`);
      }
      return { seq: s, ino, parent: parent ?? 0, kind };
    });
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
