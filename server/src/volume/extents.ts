import { createHash } from "node:crypto";

/**
 * A file's extent list, stored in packed pages rather than a row per chunk
 * (ADR 0039). The lists of a file's current Generation and of those in its
 * history (ADR 0022, history.ts) are kept.
 *
 * A list is cut into pages by its content: where a page ends depends on the
 * extents since the page began, so a change alters the pages around it and
 * the rest stay the same, byte for byte. Each distinct page is stored once,
 * under its SHA-256, and a Generation's row is an index of its pages. A list
 * of one page, as most files have, is stored in the Generation's row itself.
 *
 * Generations stored before ADR 0039 are in `extent_pages`, a copy of
 * the whole list each. They're read from there until they're moved (move.ts).
 */

/** One piece of a file's content: a chunk, by its SHA-256, and its length. */
export interface Extent {
  /** 32 bytes. */
  readonly sha256: Uint8Array;
  readonly length: number;
}

/**
 * The fewest extents a page holds, but for a list's last. Without it, a file
 * repeating one chunk whose hash ends a page, such as a disk image's zeros,
 * would have a page for each extent, and an index past the 2 MB row limit.
 * With it, the index of the 400,000 extents a Commit may carry is at most
 * 275 KB.
 */
export const MIN_PAGE_EXTENTS = 64;

/** The most extents a page holds: about 147 KB. */
export const MAX_PAGE_EXTENTS = 4096;

/** A page ends after an extent whose SHA-256 has these low bits zero: 1 in 1,024. */
const BOUNDARY_MASK = 0x3ff;

/** A SHA-256's length in 4-byte words, and in bytes. */
const HASH_WORDS = 8;
const HASH_LENGTH = 32;

/** Where a packed extent's fields are, all little-endian but the hash. */
interface Layout {
  /** A packed extent's length. */
  readonly stride: number;
  /** Where its chunk's length starts, 4 bytes. */
  readonly length: number;
  /** Where its SHA-256 starts. */
  readonly hash: number;
}

/** An extent in a page: its length, then its SHA-256. */
const PAGE_LAYOUT: Layout = { stride: 4 + HASH_LENGTH, length: 0, hash: 4 };

/** An extent in an `extent_pages` row (ADR 0012): its offset (8 bytes), length and SHA-256. */
const OLD_LAYOUT: Layout = { stride: 8 + 4 + HASH_LENGTH, length: 8, hash: 8 + 4 };

/** A page's entry in an index: its SHA-256, how many extents it holds (4 bytes), and of how many bytes of content (8). */
const ENTRY_LENGTH = HASH_LENGTH + 4 + 8;

/** A page of packed extents, as stored. */
export interface Page {
  readonly view: DataView<ArrayBuffer>;
  readonly layout: Layout;
}

/** Checks a page read from `generations` or `pages`. */
export function pageOf(blob: SqlStorageValue | undefined): Page {
  return checked(blob, PAGE_LAYOUT);
}

/** Checks a page read from `extent_pages`. */
export function oldPageOf(blob: SqlStorageValue | undefined): Page {
  return checked(blob, OLD_LAYOUT);
}

function checked(blob: SqlStorageValue | undefined, layout: Layout): Page {
  if (!(blob instanceof ArrayBuffer) || blob.byteLength % layout.stride !== 0) {
    throw new Error("malformed extent page");
  }
  return { view: new DataView(blob), layout };
}

/** How many extents `page` holds. */
export function countOf({ view, layout }: Page): number {
  return view.byteLength / layout.stride;
}

/** Calls `each` with the first 8 bytes of each of `page`'s hashes, as two big-endian numbers. */
export function eachPrefix({ view, layout }: Page, each: (high: number, low: number) => void): void {
  for (let at = layout.hash; at < view.byteLength; at += layout.stride) {
    each(view.getUint32(at), view.getUint32(at + 4));
  }
}

/** The SHA-256s of the pages an index names, in order. Each is a view onto the index. */
export function pagesNamed(index: SqlStorageValue | undefined): Uint8Array<ArrayBuffer>[] {
  if (!(index instanceof ArrayBuffer) || index.byteLength % ENTRY_LENGTH !== 0) {
    throw new Error("malformed index of extent pages");
  }
  const hashes: Uint8Array<ArrayBuffer>[] = [];
  for (let at = 0; at < index.byteLength; at += ENTRY_LENGTH) {
    hashes.push(new Uint8Array(index, at, HASH_LENGTH));
  }
  return hashes;
}

/**
 * Cuts `extents` into pages, and returns where each ends (exclusive). A page
 * ends after an extent whose hash has its low 10 bits zero, once it holds
 * {@link MIN_PAGE_EXTENTS}, or at {@link MAX_PAGE_EXTENTS}. So the pages from
 * any one's start depend only on the extents from there.
 */
export function cutPages(extents: readonly Extent[]): number[] {
  const ends: number[] = [];
  let start = 0;
  for (const [i, { sha256 }] of extents.entries()) {
    const count = i + 1 - start;
    const low = ((sha256[HASH_LENGTH - 2] ?? 0) << 8) | (sha256[HASH_LENGTH - 1] ?? 0);
    if (count === MAX_PAGE_EXTENTS || (count >= MIN_PAGE_EXTENTS && (low & BOUNDARY_MASK) === 0)) {
      ends.push(i + 1);
      start = i + 1;
    }
  }
  if (start < extents.length) {
    ends.push(extents.length);
  }
  return ends;
}

/** Packs `extents` as one page, and adds up their lengths. */
function pack(extents: readonly Extent[]): { packed: Uint8Array<ArrayBuffer>; bytes: number } {
  const packed = new Uint8Array(extents.length * PAGE_LAYOUT.stride);
  const view = new DataView(packed.buffer);
  let bytes = 0;
  for (const [i, extent] of extents.entries()) {
    const at = i * PAGE_LAYOUT.stride;
    view.setUint32(at + PAGE_LAYOUT.length, extent.length, true);
    packed.set(extent.sha256, at + PAGE_LAYOUT.hash);
    bytes += extent.length;
  }
  return { packed, bytes };
}

/**
 * Stores `extents` as file `ino`'s `generation`, unless there are none: an
 * empty Generation has no row. Of its pages, only those that Generation
 * `base` of the file doesn't name are written, so a Commit writes what it
 * changed. The caller keeps `base`, in the file's history.
 *
 * A page that's stored already, though `base` doesn't name it, may be one
 * nothing names any more, which garbage collection is about to delete. So
 * its row is marked with the current run, which the run then keeps.
 */
export function writeExtents(
  sql: SqlStorage,
  ino: number,
  generation: number,
  extents: readonly Extent[],
  base: number | null = null,
): void {
  const ends = cutPages(extents);
  if (ends.length === 0) {
    return;
  }
  if (ends.length === 1) {
    insertGeneration(sql, ino, generation, 0, pack(extents).packed);
    return;
  }
  const stored = new Set((base === null ? [] : indexOf(sql, ino, base)).map((hash) => hash.toHex()));
  const index = new Uint8Array(ends.length * ENTRY_LENGTH);
  const view = new DataView(index.buffer);
  let start = 0;
  for (const [i, end] of ends.entries()) {
    const { packed, bytes } = pack(extents.slice(start, end));
    // Copied, as Node's digest can be a view onto a larger buffer.
    const hash = new Uint8Array(createHash("sha256").update(packed).digest());
    const at = i * ENTRY_LENGTH;
    index.set(hash, at);
    view.setUint32(at + HASH_LENGTH, end - start, true);
    view.setBigUint64(at + HASH_LENGTH + 4, BigInt(bytes), true);
    const hex = hash.toHex();
    if (!stored.has(hex)) {
      stored.add(hex);
      sql.exec(
        `INSERT INTO pages (hash, run, extents) VALUES (?, (SELECT run FROM gc), ?)
         ON CONFLICT (hash) DO UPDATE SET run = excluded.run WHERE pages.run <> excluded.run`,
        hash.buffer,
        packed.buffer,
      );
    }
    start = end;
  }
  insertGeneration(sql, ino, generation, 1, index);
}

function insertGeneration(sql: SqlStorage, ino: number, generation: number, paged: 0 | 1, extents: Uint8Array<ArrayBuffer>): void {
  sql.exec(
    "INSERT INTO generations (ino, generation, paged, extents) VALUES (?, ?, ?, ?)",
    ino,
    generation,
    paged,
    extents.buffer,
  );
}

/**
 * Stores the extents of file `from`'s `fromGeneration`, which a history
 * keeps, as file `ino`'s `generation` too. It copies the Generation's row,
 * sharing every page.
 */
export function copyExtents(sql: SqlStorage, from: number, fromGeneration: number, ino: number, generation: number): void {
  const copied = sql
    .exec(
      `INSERT INTO generations (ino, generation, paged, extents)
       SELECT ?, ?, paged, extents FROM generations WHERE ino = ? AND generation = ? RETURNING ino`,
      ino,
      generation,
      from,
      fromGeneration,
    )
    .toArray().length;
  if (copied === 0) {
    writeExtents(sql, ino, generation, readExtents(sql, from, fromGeneration));
  }
}

/** Moves file `ino`'s `generation` from `extent_pages` to the format of ADR 0039 (move.ts). */
export function moveExtents(sql: SqlStorage, ino: number, generation: number): void {
  const extents = readExtents(sql, ino, generation);
  sql.exec("DELETE FROM extent_pages WHERE ino = ? AND generation = ?", ino, generation);
  writeExtents(sql, ino, generation, extents);
}

/**
 * Removes file `ino`'s extents for `generation`. Its pages stay, as other
 * Generations may name them: garbage collection deletes those none does
 * (pages.ts).
 */
export function removeExtents(sql: SqlStorage, ino: number, generation: number): void {
  sql.exec("DELETE FROM generations WHERE ino = ? AND generation = ?", ino, generation);
  sql.exec("DELETE FROM extent_pages WHERE ino = ? AND generation = ?", ino, generation);
}

/** The SHA-256s of the pages file `ino`'s `generation` names: none if its list is in its own row, or isn't kept. */
function indexOf(sql: SqlStorage, ino: number, generation: number): Uint8Array<ArrayBuffer>[] {
  const row = sql
    .exec("SELECT extents FROM generations WHERE ino = ? AND generation = ? AND paged = 1", ino, generation)
    .toArray()[0];
  return row === undefined ? [] : pagesNamed(row.extents);
}

/** Reads file `ino`'s pages for `generation`, in order. */
function readPages(sql: SqlStorage, ino: number, generation: number): Page[] {
  const row = sql
    .exec("SELECT paged, extents FROM generations WHERE ino = ? AND generation = ?", ino, generation)
    .toArray()[0];
  if (row === undefined) {
    return sql
      .exec("SELECT extents FROM extent_pages WHERE ino = ? AND generation = ? ORDER BY page", ino, generation)
      .toArray()
      .map((old) => oldPageOf(old.extents));
  }
  if (row.paged === 0) {
    return [pageOf(row.extents)];
  }
  // A list can name a page many times, as a disk image's zeros do: it's read once.
  const read = new Map<string, Page>();
  return pagesNamed(row.extents).map((hash) => {
    const hex = hash.toHex();
    let page = read.get(hex);
    if (page === undefined) {
      const stored = sql.exec("SELECT extents FROM pages WHERE hash = ?", hash.slice().buffer).toArray()[0];
      if (stored === undefined) {
        throw new Error(`file ${String(ino)}'s Generation ${String(generation)} names extent page ${hex}, which isn't stored`);
      }
      page = pageOf(stored.extents);
      read.set(hex, page);
    }
    return page;
  });
}

/** Reads file `ino`'s extents for `generation`, in order. */
export function readExtents(sql: SqlStorage, ino: number, generation: number): Extent[] {
  const extents: Extent[] = [];
  for (const { view, layout } of readPages(sql, ino, generation)) {
    for (let at = 0; at < view.byteLength; at += layout.stride) {
      // A view onto the page rather than a copy: a file can have hundreds of
      // thousands of extents, and the Volume object has 128 MB.
      extents.push({
        length: view.getUint32(at + layout.length, true),
        sha256: new Uint8Array(view.buffer, at + layout.hash, HASH_LENGTH),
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
 * them, in the Volume object's 128 MB. This holds the pages, at most 44
 * bytes an extent, and a table of at most 16 more.
 */
export class HeldChunks {
  /**
   * An open-addressed table, at most half full. Each slot is 0 if it's
   * empty, {@link FORGOTTEN}, or 1 more than the place of the first extent
   * naming its chunk: the page times {@link MAX_PAGE_EXTENTS}, plus the
   * extent's place in the page.
   */
  private readonly slots: Uint32Array;

  constructor(private readonly pages: readonly Page[]) {
    const extents = pages.reduce((n, page) => n + countOf(page), 0);
    let size = 2;
    while (size < extents * 2) {
      size *= 2;
    }
    this.slots = new Uint32Array(size);
    for (const [p, page] of pages.entries()) {
      for (let i = 0; i < countOf(page); i++) {
        const slot = this.slotOf(page.view, i * page.layout.stride + page.layout.hash);
        if (this.slots[slot] === 0) {
          this.slots[slot] = p * MAX_PAGE_EXTENTS + i + 1;
        }
      }
    }
  }

  /** The length of the chunk whose SHA-256 is `sha256` (32 bytes), or `null` if the Generation doesn't name it, or it was forgotten. */
  lengthOf(sha256: Uint8Array): number | null {
    const extent = this.extentAt(this.slotOf(new DataView(sha256.buffer, sha256.byteOffset, sha256.byteLength), 0));
    return extent === null ? null : extent.page.view.getUint32(extent.at + extent.page.layout.length, true);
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
      if (extent !== null && sameHash(view, at, extent.page.view, extent.at + extent.page.layout.hash)) {
        break;
      }
      slot = (slot + 1) & mask;
    }
    return slot;
  }

  /** The page and offset of the extent a slot names, or `null` if it's empty or forgotten. */
  private extentAt(slot: number): { page: Page; at: number } | null {
    const value = this.slots[slot] ?? 0;
    if (value === 0 || value === FORGOTTEN) {
      return null;
    }
    const page = this.pages[Math.floor((value - 1) / MAX_PAGE_EXTENTS)];
    return page === undefined ? null : { page, at: ((value - 1) % MAX_PAGE_EXTENTS) * page.layout.stride };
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
