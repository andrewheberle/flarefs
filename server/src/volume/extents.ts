/**
 * A file's extent list, stored in packed pages rather than a row per chunk
 * (ADR 0012). Only the current Generation's pages are kept.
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

/** Reads file `ino`'s extents for `generation`, in order. */
export function readExtents(sql: SqlStorage, ino: number, generation: number): Extent[] {
  const extents: Extent[] = [];
  const rows = sql.exec(
    "SELECT extents FROM extent_pages WHERE ino = ? AND generation = ? ORDER BY page",
    ino,
    generation,
  );
  for (const { extents: blob } of rows) {
    if (!(blob instanceof ArrayBuffer) || blob.byteLength % PACKED_LENGTH !== 0) {
      throw new Error(`malformed extent page of ${String(ino)}`);
    }
    const view = new DataView(blob);
    for (let at = 0; at < blob.byteLength; at += PACKED_LENGTH) {
      // A view onto the page rather than a copy: a file can have hundreds of
      // thousands of extents, and the Volume object has 128 MB.
      extents.push({ length: view.getUint32(at + 8, true), sha256: new Uint8Array(blob, at + 12, 32) });
    }
  }
  return extents;
}

/** Removes all of file `ino`'s pages, whatever their Generation. */
export function dropExtents(sql: SqlStorage, ino: number): void {
  sql.exec("DELETE FROM extent_pages WHERE ino = ?", ino);
}
