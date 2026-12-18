/**
 * A file's extent list, stored in packed pages rather than a row per chunk
 * (ADR 0012). A file's current Generation's pages are kept, and those of
 * the Generations in its history (ADR 0022, history.ts).
 */

/** One piece of a file's content: a chunk, by its SHA-256, and its length. */
export interface Extent {
  /** 32 bytes. */
  readonly sha256: Uint8Array;
  readonly length: number;
}

/** How many extents a page holds: about 45 KB, against a 2 MB row limit (ADR 0012). */
export const EXTENTS_PER_PAGE = 1024;

/** A packed extent: its offset (8 bytes), length (4) and SHA-256 (32), little-endian. */
const PACKED_LENGTH = 8 + 4 + 32;

/** Where a packed extent's length and SHA-256 start. */
const PACKED_LENGTH_AT = 8;
const PACKED_HASH_AT = 8 + 4;

/** A SHA-256's length in 4-byte words. */
const HASH_WORDS = 8;

/**
 * Stores `extents` as file `ino`'s pages for `generation`. Each extent's
 * offset is stored with it, so a range read can search a page.
 */
export function writeExtents(
  sql: SqlStorage,
  ino: number,
  generation: number,
  extents: readonly Extent[],
): void {
  let offset = 0;
  for (let page = 0; page * EXTENTS_PER_PAGE < extents.length; page++) {
    const slice = extents.slice(page * EXTENTS_PER_PAGE, (page + 1) * EXTENTS_PER_PAGE);
    const packed = new Uint8Array(slice.length * PACKED_LENGTH);
    const view = new DataView(packed.buffer);
    for (const [i, extent] of slice.entries()) {
      const at = i * PACKED_LENGTH;
      view.setBigUint64(at, BigInt(offset), true);
      view.setUint32(at + 8, extent.length, true);
      packed.set(extent.sha256, at + 12);
      offset += extent.length;
    }
    sql.exec(
      "INSERT INTO extent_pages (ino, generation, page, extents) VALUES (?, ?, ?, ?)",
      ino,
      generation,
      page,
      packed.buffer,
    );
  }
}

/** Reads file `ino`'s packed pages for `generation`, in order. */
function readPages(sql: SqlStorage, ino: number, generation: number): DataView[] {
  const pages: DataView[] = [];
  const rows = sql.exec(
    "SELECT extents FROM extent_pages WHERE ino = ? AND generation = ? ORDER BY page",
    ino,
    generation,
  );
  for (const { extents: blob } of rows) {
    if (!(blob instanceof ArrayBuffer) || blob.byteLength % PACKED_LENGTH !== 0) {
      throw new Error(`malformed extent page of ${String(ino)}`);
    }
    pages.push(new DataView(blob));
  }
  return pages;
}

/** Reads file `ino`'s extents for `generation`, in order. */
export function readExtents(sql: SqlStorage, ino: number, generation: number): Extent[] {
  const extents: Extent[] = [];
  for (const page of readPages(sql, ino, generation)) {
    for (let at = 0; at < page.byteLength; at += PACKED_LENGTH) {
      // A view onto the page rather than a copy: a file can have hundreds of
      // thousands of extents, and the Volume object has 128 MB.
      extents.push({
        length: page.getUint32(at + PACKED_LENGTH_AT, true),
        sha256: new Uint8Array(page.buffer, at + PACKED_HASH_AT, HASH_WORDS * 4),
      });
    }
  }
  return extents;
}

/** Reads the chunks file `ino`'s `generation` names, to look up by hash. None if its pages aren't kept. */
export function readHeldChunks(sql: SqlStorage, ino: number, generation: number): HeldChunks {
  return new HeldChunks(readPages(sql, ino, generation));
}

/** A slot of {@link HeldChunks} whose chunk was forgotten: not empty, so a probe goes on past it. */
const FORGOTTEN = 0xffffffff;

/**
 * The chunks a Generation names, each with its length, looked up by hash in
 * the packed pages themselves. A `Map` would hold a string and an entry for
 * each of up to 400,000 extents, beside the Commit that's compared with
 * them, in the Volume object's 128 MB. This holds the pages, 44 bytes an
 * extent, and a table of at most 16 more.
 */
export class HeldChunks {
  /**
   * An open-addressed table, at most half full. Each slot is 0 if it's
   * empty, {@link FORGOTTEN}, or 1 more than the place of the first extent
   * naming its chunk: the page times {@link EXTENTS_PER_PAGE}, plus the
   * extent's place in the page.
   */
  private readonly slots: Uint32Array;

  constructor(private readonly pages: readonly DataView[]) {
    const extents = pages.reduce((n, page) => n + page.byteLength / PACKED_LENGTH, 0);
    let size = 2;
    while (size < extents * 2) {
      size *= 2;
    }
    this.slots = new Uint32Array(size);
    for (const [p, page] of pages.entries()) {
      for (let i = 0; i * PACKED_LENGTH < page.byteLength; i++) {
        const slot = this.slotOf(page, i * PACKED_LENGTH + PACKED_HASH_AT);
        if (this.slots[slot] === 0) {
          this.slots[slot] = p * EXTENTS_PER_PAGE + i + 1;
        }
      }
    }
  }

  /** The length of the chunk whose SHA-256 is `sha256` (32 bytes), or `null` if the Generation doesn't name it, or it was forgotten. */
  lengthOf(sha256: Uint8Array): number | null {
    const extent = this.extentAt(this.slotOf(new DataView(sha256.buffer, sha256.byteOffset, sha256.byteLength), 0));
    return extent === null ? null : extent.page.getUint32(extent.at + PACKED_LENGTH_AT, true);
  }

  /** Leaves the chunk whose SHA-256 is `sha256` (32 bytes) out of later lookups, if the Generation names it. */
  forget(sha256: Uint8Array): void {
    const slot = this.slotOf(new DataView(sha256.buffer, sha256.byteOffset, sha256.byteLength), 0);
    if (this.slots[slot] !== 0) {
      this.slots[slot] = FORGOTTEN;
    }
  }

  /** The slot holding the hash at `at` in `view`, or the empty slot that ends its probe. */
  private slotOf(view: DataView, at: number): number {
    const mask = this.slots.length - 1;
    // Both words count, as test hashes may differ in either alone.
    const mixed = Math.imul(view.getUint32(at) ^ Math.imul(view.getUint32(at + 4), 0x85ebca6b), 0x9e3779b1);
    let slot = (mixed ^ (mixed >>> 16)) & mask;
    while (this.slots[slot] !== 0) {
      const extent = this.extentAt(slot);
      if (extent !== null && sameHash(view, at, extent.page, extent.at + PACKED_HASH_AT)) {
        break;
      }
      slot = (slot + 1) & mask;
    }
    return slot;
  }

  /** The page and offset of the extent a slot names, or `null` if it's empty or forgotten. */
  private extentAt(slot: number): { page: DataView; at: number } | null {
    const value = this.slots[slot] ?? 0;
    if (value === 0 || value === FORGOTTEN) {
      return null;
    }
    const page = this.pages[Math.floor((value - 1) / EXTENTS_PER_PAGE)];
    return page === undefined ? null : { page, at: ((value - 1) % EXTENTS_PER_PAGE) * PACKED_LENGTH };
  }
}

/** Whether the SHA-256 at `aAt` in `a` is the one at `bAt` in `b`. */
function sameHash(a: DataView, aAt: number, b: DataView, bAt: number): boolean {
  for (let word = 0; word < HASH_WORDS; word++) {
    if (a.getUint32(aAt + word * 4) !== b.getUint32(bAt + word * 4)) {
      return false;
    }
  }
  return true;
}
