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
  return entriesOf(index).map((entry) => entry.hash);
}

/** A page, as an index names it. */
interface IndexEntry {
  /** The page's SHA-256. */
  readonly hash: Uint8Array<ArrayBuffer>;
  /** How many extents it holds. */
  readonly count: number;
  /** How many bytes of content they cover. */
  readonly bytes: number;
}

/** Reads an index's entries, in order. */
function entriesOf(index: SqlStorageValue | undefined): IndexEntry[] {
  if (!(index instanceof ArrayBuffer) || index.byteLength % ENTRY_LENGTH !== 0) {
    throw new Error("malformed index of extent pages");
  }
  const view = new DataView(index);
  const entries: IndexEntry[] = [];
  for (let at = 0; at < index.byteLength; at += ENTRY_LENGTH) {
    entries.push({
      hash: new Uint8Array(index, at, HASH_LENGTH),
      count: view.getUint32(at + HASH_LENGTH, true),
      bytes: Number(view.getBigUint64(at + HASH_LENGTH + 4, true)),
    });
  }
  return entries;
}

/** Packs an index of `entries`. */
function packIndex(entries: readonly IndexEntry[]): Uint8Array<ArrayBuffer> {
  const index = new Uint8Array(entries.length * ENTRY_LENGTH);
  const view = new DataView(index.buffer);
  for (const [i, { hash, count, bytes }] of entries.entries()) {
    const at = i * ENTRY_LENGTH;
    index.set(hash, at);
    view.setUint32(at + HASH_LENGTH, count, true);
    view.setBigUint64(at + HASH_LENGTH + 4, BigInt(bytes), true);
  }
  return index;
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
  for (const [i, extent] of extents.entries()) {
    if (endsPage(i + 1 - start, extent)) {
      ends.push(i + 1);
      start = i + 1;
    }
  }
  if (start < extents.length) {
    ends.push(extents.length);
  }
  return ends;
}

/** Whether a page ends after `extent`, its `count`th. */
function endsPage(count: number, { sha256 }: Extent): boolean {
  const low = ((sha256[HASH_LENGTH - 2] ?? 0) << 8) | (sha256[HASH_LENGTH - 1] ?? 0);
  return count === MAX_PAGE_EXTENTS || (count >= MIN_PAGE_EXTENTS && (low & BOUNDARY_MASK) === 0);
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
  const stored = namedBy(base === null ? [] : indexOf(sql, ino, base));
  const entries: IndexEntry[] = [];
  let start = 0;
  for (const end of ends) {
    const { packed, bytes } = pack(extents.slice(start, end));
    entries.push({ hash: storePage(sql, packed, stored), count: end - start, bytes });
    start = end;
  }
  insertGeneration(sql, ino, generation, 1, packIndex(entries));
}

/** The pages `entries` name, by their SHA-256s in hex. */
function namedBy(entries: readonly IndexEntry[]): Set<string> {
  return new Set(entries.map(({ hash }) => hash.toHex()));
}

/** Writes a page unless it's among `stored`, which it then joins, and returns its SHA-256. */
function storePage(sql: SqlStorage, packed: Uint8Array<ArrayBuffer>, stored: Set<string>): Uint8Array<ArrayBuffer> {
  // Copied, as Node's digest can be a view onto a larger buffer.
  const hash = new Uint8Array(createHash("sha256").update(packed).digest());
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
  return hash;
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

/** A Generation's extent list as `generations` stores it, or would. */
export interface StoredList {
  /** Whether `packed` is an index of pages, rather than the extents themselves. */
  readonly paged: boolean;
  readonly packed: Uint8Array<ArrayBuffer>;
  /** The pages it names, each once. Each is read when it's needed. */
  readonly pages: readonly { readonly hash: Uint8Array<ArrayBuffer>; readonly read: () => Uint8Array<ArrayBuffer> }[];
}

/**
 * Reads file `ino`'s list for `generation` as it's stored, or `null` if it
 * has none. One still in `extent_pages` is cut as {@link moveExtents} will
 * store it, so it's the same before and after it moves.
 */
export function storedList(sql: SqlStorage, ino: number, generation: number): StoredList | null {
  const row = sql
    .exec<{ paged: number; extents: ArrayBuffer }>("SELECT paged, extents FROM generations WHERE ino = ? AND generation = ?", ino, generation)
    .toArray()[0];
  if (row !== undefined) {
    const packed = new Uint8Array(row.extents);
    if (row.paged === 0) {
      return { paged: false, packed, pages: [] };
    }
    const named = new Map(pagesNamed(row.extents).map((hash) => [hash.toHex(), hash]));
    const pages = [...named.values()].map((hash) => ({ hash, read: () => new Uint8Array(readPage(sql, hash).view.buffer) }));
    return { paged: true, packed, pages };
  }
  const extents = readExtents(sql, ino, generation);
  const ends = cutPages(extents);
  if (ends.length <= 1) {
    return ends.length === 0 ? null : { paged: false, packed: pack(extents).packed, pages: [] };
  }
  const entries: IndexEntry[] = [];
  const pages = new Map<string, StoredList["pages"][number]>();
  let start = 0;
  for (const end of ends) {
    const { packed, bytes } = pack(extents.slice(start, end));
    const hash = new Uint8Array(createHash("sha256").update(packed).digest());
    entries.push({ hash, count: end - start, bytes });
    pages.set(hash.toHex(), { hash, read: () => packed });
    start = end;
  }
  return { paged: true, packed: packIndex(entries), pages: [...pages.values()] };
}

/** The SHA-256s of the chunks packed extents name, each once, end to end. */
export function chunksNamed(packed: Uint8Array<ArrayBuffer>): Uint8Array<ArrayBuffer> {
  const page = pageOf(packed.slice().buffer);
  const named = new Map<string, Uint8Array>();
  for (let i = 0; i < countOf(page); i++) {
    const { sha256 } = extentAt(page, i);
    named.set(sha256.toHex(), sha256);
  }
  const joined = new Uint8Array(named.size * HASH_LENGTH);
  [...named.values()].forEach((hash, i) => {
    joined.set(hash, i * HASH_LENGTH);
  });
  return joined;
}

/** The pages file `ino`'s `generation` names: none if its list is in its own row, or isn't kept. */
function indexOf(sql: SqlStorage, ino: number, generation: number): IndexEntry[] {
  const row = sql
    .exec("SELECT extents FROM generations WHERE ino = ? AND generation = ? AND paged = 1", ino, generation)
    .toArray()[0];
  return row === undefined ? [] : entriesOf(row.extents);
}

/** Reads the page whose SHA-256 is `hash`. */
function readPage(sql: SqlStorage, hash: Uint8Array<ArrayBuffer>): Page {
  const stored = sql.exec("SELECT extents FROM pages WHERE hash = ?", hash.slice().buffer).toArray()[0];
  if (stored === undefined) {
    // Without its hash, which stays out of logs, as a chunk's does.
    throw new Error("an extent page is named, but isn't stored");
  }
  return pageOf(stored.extents);
}

/** Reads a page by its SHA-256. */
export type PageReader = (hash: Uint8Array<ArrayBuffer>) => Page;

/**
 * A {@link PageReader} that reads each page once. A list can name a page many
 * times, as a disk image's zeros do.
 */
export function pageReader(sql: SqlStorage): PageReader {
  const read = new Map<string, Page>();
  return (hash) => {
    const hex = hash.toHex();
    let page = read.get(hex);
    if (page === undefined) {
      page = readPage(sql, hash);
      read.set(hex, page);
    }
    return page;
  };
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
  return pagesNamed(row.extents).map(pageReader(sql));
}

/** Reads file `ino`'s extents for `generation`, in order. */
export function readExtents(sql: SqlStorage, ino: number, generation: number): Extent[] {
  const extents: Extent[] = [];
  for (const page of readPages(sql, ino, generation)) {
    for (let i = 0; i < countOf(page); i++) {
      extents.push(extentAt(page, i));
    }
  }
  return extents;
}

/** An extent list as two arrays, in order. */
export interface PackedExtents {
  /** Each chunk's SHA-256, one after the other. */
  readonly hashes: Uint8Array<ArrayBuffer>;
  /** Each chunk's length. */
  readonly lengths: Uint32Array<ArrayBuffer>;
}

/**
 * Reads file `ino`'s extents for `generation` as {@link readExtents} does,
 * but packed, without an object for each: hundreds of thousands of those
 * take tens of megabytes.
 */
export function readPackedExtents(sql: SqlStorage, ino: number, generation: number): PackedExtents {
  const pages = readPages(sql, ino, generation);
  const count = pages.reduce((n, page) => n + countOf(page), 0);
  const hashes = new Uint8Array(count * HASH_LENGTH);
  const lengths = new Uint32Array(count);
  let i = 0;
  for (const { view, layout } of pages) {
    const bytes = new Uint8Array(view.buffer);
    for (let at = 0; at < bytes.length; at += layout.stride) {
      hashes.set(bytes.subarray(at + layout.hash, at + layout.hash + HASH_LENGTH), i * HASH_LENGTH);
      lengths[i] = view.getUint32(at + layout.length, true);
      i++;
    }
  }
  return { hashes, lengths };
}

/**
 * The `i`th extent of `page`. Its hash is a view onto the page rather than a
 * copy: a file can have hundreds of thousands of extents, and the Volume
 * object has 128 MB.
 */
function extentAt({ view, layout }: Page, i: number): Extent {
  const at = i * layout.stride;
  return {
    length: view.getUint32(at + layout.length, true),
    sha256: new Uint8Array(view.buffer, at + layout.hash, HASH_LENGTH),
  };
}

/** A change to a Generation's extent list: `remove` extents from index `at`, replaced by `insert`. */
export interface Splice {
  readonly at: number;
  readonly remove: number;
  readonly insert: readonly Extent[];
}

/** A page of a {@link SplicedList}: one the base names, or a new one, packed. */
type SplicedPage =
  | ({ readonly kind: "kept" } & IndexEntry)
  | { readonly kind: "new"; readonly packed: Uint8Array<ArrayBuffer>; readonly count: number; readonly bytes: number };

/** The list {@link spliceExtents} makes, cut into pages and not yet stored. */
export interface SplicedList {
  /** How many extents it has. */
  readonly count: number;
  /** How many bytes of content they cover. */
  readonly bytes: number;
  readonly pages: readonly SplicedPage[];
  /** The pages the base names, by their SHA-256s in hex. */
  readonly stored: ReadonlySet<string>;
}

/** A Generation's extents, for {@link spliceExtents} to change or {@link splicesBetween} to compare. */
export interface SpliceBase {
  /** How many it has. */
  readonly length: number;
  /** Its pages in order, each with where it starts and ends in the list, and its index entry if it's a row of its own. */
  readonly sources: readonly {
    readonly start: number;
    readonly end: number;
    readonly entry: IndexEntry | null;
    readonly read: () => Page;
  }[];
  /** The pages its index names, by their SHA-256s in hex. */
  readonly stored: ReadonlySet<string>;
}

/**
 * Opens file `ino`'s `generation` to be spliced or compared. It has no
 * extents if it's empty, or isn't kept. It reads its index alone,
 * and each page through `read` when it's needed: two Generations compared
 * share one, as they share pages. A Generation of one page, or one stored
 * before ADR 0039, is read whole.
 */
export function openBase(sql: SqlStorage, ino: number, generation: number, read: PageReader = pageReader(sql)): SpliceBase {
  const index = indexOf(sql, ino, generation);
  const sources: SpliceBase["sources"][number][] = [];
  let length = 0;
  const source = (count: number, entry: IndexEntry | null, read: () => Page): void => {
    sources.push({ start: length, end: length + count, entry, read });
    length += count;
  };
  for (const entry of index) {
    source(entry.count, entry, () => read(entry.hash));
  }
  if (index.length === 0) {
    for (const page of readPages(sql, ino, generation)) {
      source(countOf(page), null, () => page);
    }
  }
  return { length, sources, stored: namedBy(index) };
}

/** Something at a place in a file's content, in bytes: a page or an extent. */
interface Placed {
  readonly offset: number;
}

/** A place where two lists differ: `remove` items from index `at` of one, in the place of which the other has `insert`. */
interface Run<T> {
  readonly at: number;
  remove: number;
  readonly insert: T[];
}

/**
 * Finds where `after` differs from `before`, both in order of offset. Two
 * items match if `same` says so and they're at the same offset, as what a
 * write in place leaves alone is. It holds no items but those it inserts.
 */
function* runsBetween<T extends Placed>(before: Iterable<T>, after: Iterable<T>, same: (a: T, b: T) => boolean): Generator<Run<T>> {
  const olds = before[Symbol.iterator]();
  const news = after[Symbol.iterator]();
  let a = nextOf(olds);
  let b = nextOf(news);
  let at = 0;
  let open: Run<T> | null = null;
  while (a !== undefined || b !== undefined) {
    if (a !== undefined && a.offset === b?.offset && same(a, b)) {
      if (open !== null) {
        yield open;
        open = null;
      }
      a = nextOf(olds);
      b = nextOf(news);
      at++;
      continue;
    }
    open ??= { at, remove: 0, insert: [] };
    // The one that starts first has no match, and with a tie neither has.
    const first = Math.min(a?.offset ?? Infinity, b?.offset ?? Infinity);
    if (a?.offset === first) {
      open.remove++;
      a = nextOf(olds);
      at++;
    }
    if (b?.offset === first) {
      open.insert.push(b);
      b = nextOf(news);
    }
  }
  if (open !== null) {
    yield open;
  }
}

/** The next item, or `undefined` after the last. */
function nextOf<T>(items: Iterator<T, unknown>): T | undefined {
  const next = items.next();
  return next.done === true ? undefined : next.value;
}

/**
 * Returns the splices that turn the extents of `before` into those of
 * `after`, or `null` if they'd be no smaller than the whole list, which is
 * so of an empty one. It reads only the pages that aren't in both, and makes
 * their extents one at a time: each list can have 400,000, and the Volume
 * object has 128 MB.
 */
export function splicesBetween(before: SpliceBase, after: SpliceBase): Splice[] | null {
  const oldPages = placedPages(before);
  const splices: Splice[] = [];
  // At least the splices' size, counted in extents, as one costs less than an extent.
  let cost = 0;
  for (const pages of runsBetween(oldPages, placedPages(after), (a, b) => a.hash !== null && a.hash === b.hash)) {
    const olds = placedExtents(oldPages.slice(pages.at, pages.at + pages.remove));
    const start = oldPages[pages.at]?.source.start ?? before.length;
    for (const { at, remove, insert } of runsBetween(olds, placedExtents(pages.insert), sameExtent)) {
      splices.push({ at: start + at, remove, insert });
      cost += 1 + insert.length;
      if (cost >= after.length) {
        return null;
      }
    }
  }
  return after.length === 0 ? null : splices;
}

/** A page, where its content starts, and its SHA-256 in hex, if an index names it. */
interface PlacedPage extends Placed {
  readonly source: SpliceBase["sources"][number];
  readonly hash: string | null;
}

function placedPages({ sources }: SpliceBase): PlacedPage[] {
  let offset = 0;
  return sources.map((source) => {
    const placed = { offset, source, hash: source.entry?.hash.toHex() ?? null };
    offset += source.entry === null ? bytesOf(source.read()) : source.entry.bytes;
    return placed;
  });
}

/** How many bytes of content `page`'s extents cover. */
function bytesOf(page: Page): number {
  let bytes = 0;
  for (let i = 0; i < countOf(page); i++) {
    bytes += extentAt(page, i).length;
  }
  return bytes;
}

/** An extent, and where it starts. */
interface PlacedExtent extends Placed, Extent {}

/** The extents of `pages`, which follow one another. */
function* placedExtents(pages: readonly PlacedPage[]): Generator<PlacedExtent> {
  let offset = pages[0]?.offset ?? 0;
  for (const { source } of pages) {
    const page = source.read();
    for (let i = 0; i < countOf(page); i++) {
      const { length, sha256 } = extentAt(page, i);
      yield { offset, length, sha256 };
      offset += length;
    }
  }
}

function sameExtent(a: PlacedExtent, b: PlacedExtent): boolean {
  return a.length === b.length && a.sha256.every((byte, i) => byte === b.sha256[i]);
}

/**
 * Applies `splices` to the extents of `base`, writing nothing. The splices
 * are in ascending order, don't overlap, and end within the base.
 *
 * It reads only the pages a splice touches and those
 * after them until a page ends where one of the base's did: from there, the
 * rest are the base's own ({@link cutPages}). So the list is cut as
 * {@link writeExtents} would cut it.
 */
export function spliceExtents({ length, sources, stored }: SpliceBase, splices: readonly Splice[]): SplicedList {
  const pages: SplicedPage[] = [];
  // The extents since the last page ended.
  let open: Extent[] = [];
  const close = (): void => {
    const { packed, bytes } = pack(open);
    pages.push({ kind: "new", packed, count: open.length, bytes });
    open = [];
  };
  const add = (extent: Extent): void => {
    open.push(extent);
    if (endsPage(open.length, extent)) {
      close();
    }
  };

  // Where in the base's list it has got to, and the page that's in.
  let at = 0;
  let p = 0;
  const copyTo = (to: number, final: boolean): void => {
    for (; at < to; p++) {
      const page = sources[p];
      if (page === undefined) {
        throw new Error("an extent list ended before its length");
      }
      if (page.end <= at) {
        continue; // Passed over: removed, or copied already.
      }
      const whole = at === page.start && page.end <= to;
      // The list's last page ends where the list does, rather than at a
      // boundary, so it's kept only if nothing follows it.
      if (page.entry !== null && open.length === 0 && whole && (final || page.end < length)) {
        pages.push({ kind: "kept", ...page.entry });
        at = page.end;
        continue;
      }
      const extents = page.read();
      for (; at < Math.min(to, page.end); at++) {
        add(extentAt(extents, at - page.start));
      }
      if (at < page.end) {
        break; // The next copy goes on in this page.
      }
    }
  };
  for (const { at: from, remove, insert } of splices) {
    copyTo(from, false);
    insert.forEach(add);
    at += remove;
  }
  copyTo(length, true);
  if (open.length > 0) {
    close();
  }
  return {
    count: pages.reduce((n, page) => n + page.count, 0),
    bytes: pages.reduce((n, page) => n + page.bytes, 0),
    pages,
    stored,
  };
}

/** Stores `list`, as {@link spliceExtents} made it, as file `ino`'s `generation`, as {@link writeExtents} does. */
export function writeSpliced(sql: SqlStorage, ino: number, generation: number, list: SplicedList): void {
  const [first] = list.pages;
  if (first === undefined) {
    return;
  }
  if (list.pages.length === 1) {
    const packed = first.kind === "new" ? first.packed : new Uint8Array(readPage(sql, first.hash).view.buffer);
    insertGeneration(sql, ino, generation, 0, packed);
    return;
  }
  const stored = new Set(list.stored);
  const entries = list.pages.map((page) =>
    page.kind === "kept" ? page : { hash: storePage(sql, page.packed, stored), count: page.count, bytes: page.bytes },
  );
  insertGeneration(sql, ino, generation, 1, packIndex(entries));
}

/** The extents of `list`, in order. */
export function splicedExtents(sql: SqlStorage, list: SplicedList): Extent[] {
  return splicedPages(sql, list).flatMap((page) => Array.from({ length: countOf(page) }, (_, i) => extentAt(page, i)));
}

function splicedPages(sql: SqlStorage, list: SplicedList): Page[] {
  return list.pages.map((page) => (page.kind === "kept" ? readPage(sql, page.hash) : pageOf(page.packed.buffer)));
}

/** Reads the chunks `list` names, as {@link readHeldChunks} does a stored Generation's. */
export function splicedChunks(sql: SqlStorage, list: SplicedList): HeldChunks {
  return new HeldChunks(splicedPages(sql, list));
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
