import { createHash } from "node:crypto";
import type { Extent } from "../src/volume/extents";

/** Extent lists for tests whose hashes are as random as real ones, as where a page ends depends on them (ADR 0039). */

/** A chunk named by the SHA-256 of `n`. */
export function extentOf(n: number): Extent {
  return { sha256: new Uint8Array(createHash("sha256").update(String(n)).digest()), length: (n % 1000) + 1 };
}

/** The extents of chunks `from` to `to` (exclusive). */
export function listOf(from: number, to: number): Extent[] {
  return Array.from({ length: to - from }, (_, i) => extentOf(from + i));
}

/** The extents as plain values, since storage hands back views. */
export function plain(extents: readonly Extent[]): string[] {
  return extents.map((e) => `${e.sha256.toHex()} ${String(e.length)}`);
}

/** Stores `extents` as a Generation from before ADR 0039: pages of up to 1,024, each extent with its offset. */
export function writeOldExtents(sql: SqlStorage, ino: number, generation: number, extents: readonly Extent[]): void {
  let offset = 0;
  for (let page = 0; page * 1024 < extents.length; page++) {
    const slice = extents.slice(page * 1024, (page + 1) * 1024);
    const packed = new Uint8Array(slice.length * 44);
    const view = new DataView(packed.buffer);
    for (const [i, { sha256, length }] of slice.entries()) {
      view.setBigUint64(i * 44, BigInt(offset), true);
      view.setUint32(i * 44 + 8, length, true);
      packed.set(sha256, i * 44 + 12);
      offset += length;
    }
    sql.exec("INSERT INTO extent_pages (ino, generation, page, extents) VALUES (?, ?, ?, ?)", ino, generation, page, packed.buffer);
  }
}

/** A repeatable source of whole numbers below `n` (mulberry32). */
export function randomFrom(seed: number): (n: number) => number {
  let state = seed;
  return (n) => {
    state = (state + 0x6d2b79f5) | 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return Math.floor((((t ^ (t >>> 14)) >>> 0) / 2 ** 32) * n);
  };
}
