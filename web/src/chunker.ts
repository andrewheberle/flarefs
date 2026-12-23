/*!
 * The cut in this file is ported from github.com/PlakarKorp/go-cdc-chunkers.
 *
 * Copyright (c) 2021 Gilles Chehade <gilles@poolp.org>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
 * ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF
 * OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */
import { GEAR_HIGH, GEAR_LOW } from "./gear";

/** The smallest chunk FastCDC cuts, but for a file's last (ADR 0016). */
export const CHUNK_MIN = 64 * 1024;
/** The size chunks aim for: past it, a cut is easier to make. */
export const CHUNK_TARGET = 256 * 1024;
/** The largest chunk. */
export const CHUNK_MAX = 1024 * 1024;

/** How much of a file is read at once: a few chunks, so little of it is read twice. */
const READ_SIZE = 4 * CHUNK_MAX;

/** One chunk of a file. */
export interface Piece {
  /** Its SHA-256. */
  readonly hash: Uint8Array<ArrayBuffer>;
  readonly offset: number;
  readonly length: number;
}

/** A 64-bit mask, in two halves. */
interface Mask {
  readonly high: number;
  readonly low: number;
}

/** A mask with `ones` bits set, spread from the top bit down, as the Go library spreads them. */
function spacedMask(ones: number): Mask {
  const step = Math.floor(64 / ones);
  let high = 0;
  let low = 0;
  for (let i = 0; i < ones; i++) {
    const bit = 63 - i * step;
    if (bit >= 32) {
      high |= 1 << (bit - 32);
    } else {
      low |= 1 << bit;
    }
  }
  return { high, low };
}

/** How far the masks are from the target's 18 bits, either way (FastCDC's normalization level). */
const LEVEL = 2;
const TARGET_BITS = Math.log2(CHUNK_TARGET);
/** Up to the target: more bits, so a cut is less likely. */
const MASK_SMALL = spacedMask(TARGET_BITS + LEVEL);
/** Past the target: fewer bits, so a cut is more likely. */
const MASK_LARGE = spacedMask(TARGET_BITS - LEVEL);

/**
 * Finds where the chunk that starts at `start` in `data` ends, exactly as the
 * Go client's chunker does (`fastcdc-v1.0.0`, unkeyed). `data` must hold
 * {@link CHUNK_MAX} bytes from `start`, or all that's left of the file.
 *
 * @returns The chunk's length.
 */
export function cut(data: Uint8Array, start: number): number {
  const length = Math.min(data.length - start, CHUNK_MAX);
  if (length <= CHUNK_MIN) {
    return length;
  }
  let maskHigh = MASK_SMALL.high;
  let maskLow = MASK_SMALL.low;
  // The 64-bit fingerprint, (fp << 1) + gear[byte], in two halves.
  let high = 0;
  let low = 0;
  for (let i = CHUNK_MIN; i < length; i++) {
    if (i === CHUNK_TARGET) {
      maskHigh = MASK_LARGE.high;
      maskLow = MASK_LARGE.low;
    }
    const byte = data[start + i] ?? 0;
    const sum = ((low << 1) >>> 0) + (GEAR_LOW[byte] ?? 0);
    const carry = sum > 0xffffffff ? 1 : 0;
    high = (((high << 1) | (low >>> 31)) + (GEAR_HIGH[byte] ?? 0) + carry) | 0;
    low = sum | 0;
    if ((high & maskHigh) === 0 && (low & maskLow) === 0) {
      return i;
    }
  }
  return length;
}

/**
 * Cuts `file` into chunks and hashes each one, in order, holding only a few
 * chunks of it in memory. It throws if the browser can't read the file, as
 * when it has changed since the user picked it.
 */
export async function* chunk(file: Blob): AsyncGenerator<Piece, void, undefined> {
  let data = new Uint8Array(0);
  /** Where `data` starts in the file. */
  let base = 0;
  let offset = 0;
  while (offset < file.size) {
    const end = base + data.length;
    if (end < file.size && end - offset < CHUNK_MAX) {
      base = offset;
      data = new Uint8Array(await file.slice(base, base + READ_SIZE).arrayBuffer());
    }
    const start = offset - base;
    const length = cut(data, start);
    const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", data.subarray(start, start + length)));
    yield { hash, offset, length };
    offset += length;
  }
}
