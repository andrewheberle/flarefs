import { pagesNamed } from "./extents";
import { Prefixes, TOP, sliceKey } from "./gc";

/**
 * Collecting extent pages (ADR 0039): the last phase of a garbage collection
 * run, which deletes the pages no Generation names. Generations share pages,
 * so expiring one (history.ts) removes only its own row, and the pages only
 * it named go here. The chunks they name are found unreferenced by the
 * next run's mark.
 *
 * The phase reads the index of every Generation that has one into a set in
 * the object's memory, a {@link PageSweep}, then goes through the pages and
 * deletes those outside it. The set has a fixed size, so it covers a slice
 * of the hash space, as the mark's does (gc.ts), and the phase reads the
 * indexes again for each slice. Only a Volume naming more than a million
 * distinct pages needs a second. It runs in batches, as the phases before it do,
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
  /** The most pages one slice holds in memory, at 18 bytes each. A power of 2, at least 2. */
  readonly pagePrefixes: number;
}

/** Sorts after every hash. */
const PAST_HASHES = new Uint8Array(33).fill(0xff).buffer;

/**
 * The phase's part that lives in the object's memory: the pages of one slice
 * that Generations name, and how far it has got.
 */
export class PageSweep {
  /** The slice's pages that Generations name, by their hashes' first 8 bytes. Two pages sharing them only keeps an unnamed one longer. */
  private named: Prefixes;

  /** The last Generation whose index was read for the slice, or `null` once they all have been. */
  private after: { ino: number; generation: number } | null = { ino: 0, generation: 0 };

  /** The last page looked up, or a key that sorts before the slice's first. */
  private last = sliceKey(0);

  constructor(
    /** The run's number. */
    readonly run: number,
    /** {@link PageLimits.pagePrefixes}. */
    private readonly capacity: number,
  ) {
    this.named = new Prefixes(0, capacity);
  }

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
    const { end } = this.named;
    const rows = sql
      .exec<{ hash: ArrayBuffer; run: number }>(
        "SELECT hash, run FROM pages WHERE hash > ? AND hash < ? ORDER BY hash LIMIT ?",
        this.last,
        end < TOP ? sliceKey(end) : PAST_HASHES,
        limits.pageRows,
      )
      .toArray();
    let deleted = 0;
    for (const { hash, run } of rows) {
      const view = new DataView(hash);
      if (run !== this.run && !this.named.has(view.getUint32(0), view.getUint32(4))) {
        sql.exec("DELETE FROM pages WHERE hash = ?", hash);
        deleted++;
      }
    }
    this.last = rows.at(-1)?.hash ?? this.last;
    if (rows.length === limits.pageRows) {
      return { deleted, done: false };
    }
    if (end < TOP) {
      this.named = new Prefixes(end, this.capacity);
      this.after = { ino: 0, generation: 0 };
      this.last = sliceKey(end);
      return { deleted, done: false };
    }
    return { deleted, done: true };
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
        const view = new DataView(hash.buffer, hash.byteOffset);
        this.named.add(view.getUint32(0), view.getUint32(4));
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
