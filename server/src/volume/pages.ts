import { pagesNamed } from "./extents";

/**
 * Collecting extent pages (ADR 0039): the last phase of a garbage collection
 * run, which deletes the pages no Generation names. Generations share pages,
 * so expiring one (history.ts) removes only its own row, and the pages only
 * it named go here. The chunks they name are found unreferenced by the
 * next run's mark.
 *
 * The phase reads the index of every Generation that has one into a set in
 * the object's memory, a {@link PageSweep}, then goes through the pages and
 * deletes those outside it. It runs in batches, as the phases before it do,
 * and Commits land between them. A page that one writes, or finds stored
 * though its base doesn't name it, is marked with the run's number and
 * kept. Any other page its Generation names is named by its base too, which
 * nothing removes before the next run. If the object restarts, the set is
 * lost, and the phase starts again.
 *
 * Counting references instead would write a row for every page of every
 * Commit.
 */

/** How much one batch may do. Tests lower the limits. */
export interface PageLimits {
  /** The most Generations' indexes one batch reads. */
  readonly pageGenerations: number;
  /** The most pages one batch's indexes name, past the first index. */
  readonly pageNames: number;
  /** The most pages one batch looks up in the set. */
  readonly pageRows: number;
}

/** A hash's first 53 bits, as a number. Two pages sharing them only keeps an unnamed one longer. */
function prefixOf(view: DataView, at: number): number {
  return view.getUint32(at) * 2 ** 21 + (view.getUint32(at + 4) >>> 11);
}

/** The phase's part that lives in the object's memory: the pages Generations name, and how far it has got. */
export class PageSweep {
  private readonly named = new Set<number>();

  /** The last Generation whose index was read, or `null` once they all have been. */
  private after: { ino: number; generation: number } | null = { ino: 0, generation: 0 };

  /** The last page looked up. Sorts before every hash to start with. */
  private last = new ArrayBuffer(0);

  constructor(
    /** The run's number. */
    readonly run: number,
  ) {}

  /**
   * Does one batch, inside the caller's transaction. If it throws, this must
   * be set aside: it may have moved on.
   *
   * @returns how many pages it deleted, and whether every page has been
   * looked up.
   */
  batch(sql: SqlStorage, limits: PageLimits): { deleted: number; done: boolean } {
    if (this.after !== null && !this.read(sql, this.after, limits)) {
      return { deleted: 0, done: false };
    }
    // Few Volumes have more indexes than one batch reads, so the same batch
    // starts on the pages, saving an alarm.
    const rows = sql
      .exec<{ hash: ArrayBuffer; run: number }>(
        "SELECT hash, run FROM pages WHERE hash > ? ORDER BY hash LIMIT ?",
        this.last,
        limits.pageRows,
      )
      .toArray();
    let deleted = 0;
    for (const { hash, run } of rows) {
      if (run !== this.run && !this.named.has(prefixOf(new DataView(hash), 0))) {
        sql.exec("DELETE FROM pages WHERE hash = ?", hash);
        deleted++;
      }
    }
    this.last = rows.at(-1)?.hash ?? this.last;
    return { deleted, done: rows.length < limits.pageRows };
  }

  /** Reads the indexes of the Generations after `after` into the set, and returns whether that was the last of them. */
  private read(sql: SqlStorage, after: { ino: number; generation: number }, limits: PageLimits): boolean {
    const rows = sql.exec<{ ino: number; generation: number; extents: ArrayBuffer }>(
      `SELECT ino, generation, extents FROM generations
       WHERE paged = 1 AND (ino, generation) > (?, ?)
       ORDER BY ino, generation LIMIT ?`,
      after.ino,
      after.generation,
      limits.pageGenerations,
    );
    let generations = 0;
    let names = 0;
    for (const { ino, generation, extents } of rows) {
      for (const hash of pagesNamed(extents)) {
        this.named.add(prefixOf(new DataView(hash.buffer, hash.byteOffset), 0));
        names++;
      }
      generations++;
      this.after = { ino, generation };
      if (names >= limits.pageNames) {
        return false;
      }
    }
    if (generations === limits.pageGenerations) {
      return false;
    }
    this.after = null;
    return true;
  }
}
