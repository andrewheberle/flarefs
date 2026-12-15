import { Code } from "../gen/flarefs/v1/flarefs_pb";
import { Refusal } from "./refusal";

/**
 * A Volume's Used space (ADR 0037): the sum of every live file's size,
 * counted until its inode is removed, so a file that's Delete pending still
 * counts. Generation history, deleted files kept for retention and
 * deduplicated chunks don't. The one `usage` row keeps it, and every
 * transaction that changes a file's size changes it too, so reading it
 * never sums `inodes`.
 */

/** Returns the Volume's Used space, in bytes. */
export function usedSpace(sql: SqlStorage): number {
  return sql.exec<{ used: number }>("SELECT used FROM usage").one().used;
}

/**
 * Adds `delta` bytes, which may be negative, to the Used space. A change
 * of nothing writes nothing.
 */
export function addUsed(sql: SqlStorage, delta: number): void {
  if (delta !== 0) {
    sql.exec("UPDATE usage SET used = used + ?", delta);
  }
}

/**
 * Runs `change`, then refuses it if it took the Used space past `size`
 * bytes. Only growth is refused: a change that leaves the Used space the
 * same or smaller succeeds, even over the size, so a full Volume can still
 * be cleaned up. Run it inside the caller's transaction, so a refusal
 * leaves nothing behind.
 *
 * @param size - The Volume size, or `null` for an unlimited Volume, which
 *   refuses nothing.
 * @throws {@link Refusal} with {@link Code.NO_SPACE} if the change grew
 *   the Used space past the size.
 */
export function withinSize<T>(sql: SqlStorage, size: number | null, change: () => T): T {
  if (size === null) {
    return change();
  }
  const before = usedSpace(sql);
  const result = change();
  const after = usedSpace(sql);
  if (after > before && after > size) {
    throw new Refusal(
      Code.NO_SPACE,
      `the Volume is full: the change needs ${String(after - before)} bytes more, and ${String(Math.max(0, size - before))} of its ${String(size)} are free`,
    );
  }
  return result;
}
