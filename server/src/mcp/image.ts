import type { ImageType } from "./content";

/**
 * Reads an image's size from its header, so that the tools return as an
 * image only what is one, and none that would be huge once decoded. Only
 * the header is read: whether the pixels decode is left to whatever shows
 * the image.
 */

/**
 * The most pixels wide, and high, an image a call returns can be. Claude's
 * documentation gives 8000x8000 px as the maximum for an image
 * (https://platform.claude.com/docs/en/build-with-claude/vision).
 */
export const MAX_IMAGE_SIDE = 8000;

/** An image's size, in pixels. */
export interface ImageSize {
  readonly width: number;
  readonly height: number;
}

/**
 * Reads the size of the image `bytes`, a whole file whose first bytes are
 * those of `type`.
 *
 * @returns the size, or `null` if its header doesn't parse.
 */
export function imageSize(bytes: Uint8Array, type: ImageType): ImageSize | null {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  let size: ImageSize | null;
  try {
    size = headerSize(view, type);
  } catch (err) {
    // A read past the end: the file stops before its header does.
    if (err instanceof RangeError) {
      return null;
    }
    throw err;
  }
  return size !== null && size.width > 0 && size.height > 0 ? size : null;
}

function headerSize(view: DataView, type: ImageType): ImageSize | null {
  switch (type) {
    case "image/png":
      return pngSize(view);
    case "image/jpeg":
      return jpegSize(view);
    case "image/gif":
      return gifSize(view);
    case "image/webp":
      return webpSize(view);
    default: {
      const unhandled: never = type;
      throw new Error(`unhandled image type ${JSON.stringify(unhandled)}`);
    }
  }
}

/** The bit depths PNG allows, by colour type. */
const PNG_DEPTHS: ReadonlyMap<number, readonly number[]> = new Map([
  [0, [1, 2, 4, 8, 16]],
  [2, [8, 16]],
  [3, [1, 2, 4, 8]],
  [4, [8, 16]],
  [6, [8, 16]],
]);

/** A PNG's first chunk is its IHDR, of 13 bytes: the size, the bit depth and colour type, and how it's packed. */
function pngSize(view: DataView): ImageSize | null {
  const valid =
    view.byteLength >= 33 && // The chunk's end, after its checksum.
    view.getUint32(8) === 13 &&
    view.getUint32(12) === 0x49484452 && // IHDR
    PNG_DEPTHS.get(view.getUint8(25))?.includes(view.getUint8(24)) === true &&
    view.getUint8(26) === 0 &&
    view.getUint8(27) === 0 &&
    view.getUint8(28) <= 1;
  return valid ? { width: view.getUint32(16), height: view.getUint32(20) } : null;
}

/**
 * A JPEG gives its size in its frame header, a segment that can follow
 * others of any length, such as a camera's details and a thumbnail.
 */
function jpegSize(view: DataView): ImageSize | null {
  let at = 2;
  for (;;) {
    // Stray bytes before a marker are skipped, as decoders do, and so are
    // the 0xff bytes that can fill the space before one.
    while (view.getUint8(at) !== 0xff) {
      at++;
    }
    while (view.getUint8(at) === 0xff) {
      at++;
    }
    const marker = view.getUint8(at);
    at++;
    if (marker === 0x00 || marker === 0x01 || (marker >= 0xd0 && marker <= 0xd7)) {
      // Not a segment: a stuffed byte, or a marker that stands alone.
      continue;
    }
    if (marker >= 0xd8 && marker <= 0xda) {
      // Another image's start, this one's end, or its pixels, with no frame header before.
      return null;
    }
    const length = view.getUint16(at);
    // 0xc0 to 0xcf are frame headers, but for three that hold tables or are reserved.
    if (marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc) {
      const components = view.getUint8(at + 7);
      return components >= 1 && components <= 4 && length === 8 + 3 * components && at + length <= view.byteLength
        ? { width: view.getUint16(at + 5), height: view.getUint16(at + 3) }
        : null;
    }
    if (length < 2) {
      return null;
    }
    at += length;
  }
}

/**
 * A GIF gives the size of its screen, then holds blocks, each image's among
 * them. An image can reach past the screen, so the size is what holds the
 * screen and every image. Only the first image must parse: a file cut short
 * after it still shows.
 */
function gifSize(view: DataView): ImageSize | null {
  let width = view.getUint16(6, true);
  let height = view.getUint16(8, true);
  let images = 0;
  let at = 13 + paletteBytes(view.getUint8(10));
  try {
    for (;;) {
      const block = view.getUint8(at);
      if (block === 0x21) {
        // An extension: its label, then its data.
        at = afterBlocks(view, at + 2);
        continue;
      }
      if (block !== 0x2c) {
        break;
      }
      const w = view.getUint16(at + 5, true);
      const h = view.getUint16(at + 7, true);
      const data = at + 10 + paletteBytes(view.getUint8(at + 9));
      // Counted before its data is read, which may be cut short.
      width = Math.max(width, view.getUint16(at + 1, true) + w);
      height = Math.max(height, view.getUint16(at + 3, true) + h);
      // The data starts with its code size: how many bits a colour takes.
      const codeSize = view.getUint8(data);
      if (w === 0 || h === 0 || codeSize < 2 || codeSize > 8) {
        break;
      }
      images++;
      at = afterBlocks(view, data + 1);
    }
  } catch (err) {
    // The file's end, before the block that marks it.
    if (!(err instanceof RangeError)) {
      throw err;
    }
  }
  return images > 0 ? { width, height } : null;
}

/** The bytes of the palette that a GIF's `flags`, its screen's or an image's, say follows. */
function paletteBytes(flags: number): number {
  return (flags & 0x80) === 0 ? 0 : 3 * 2 ** ((flags & 0x07) + 1);
}

/** Where a GIF's data from `at` ends: blocks that each give their length, up to an empty one. */
function afterBlocks(view: DataView, at: number): number {
  for (let length = view.getUint8(at); length !== 0; length = view.getUint8(at)) {
    at += 1 + length;
  }
  return at + 1;
}

/** A WebP's first chunk is a lossy image, a lossless one, or the header of the extended format. */
function webpSize(view: DataView): ImageSize | null {
  switch (view.getUint32(12)) {
    case 0x56503820: // "VP8 ": a key frame's tag and start code, then 14 bits for each side, and 2 for scaling.
      return (view.getUint8(20) & 1) === 0 && view.getUint8(23) === 0x9d && view.getUint16(24) === 0x012a
        ? { width: view.getUint16(26, true) & 0x3fff, height: view.getUint16(28, true) & 0x3fff }
        : null;
    case 0x5650384c: {
      // "VP8L": a signature, then 14 bits for each side, less one, 1 for transparency and 3 for the version, 0.
      const bits = view.getUint32(21, true);
      return view.getUint8(20) === 0x2f && bits >>> 29 === 0 ? { width: (bits & 0x3fff) + 1, height: ((bits >>> 14) & 0x3fff) + 1 } : null;
    }
    case 0x56503858: // "VP8X": 10 bytes, of which the last 6 are the sides, less one.
      return view.getUint32(16, true) === 10
        ? { width: (view.getUint32(23, true) >>> 8) + 1, height: (view.getUint32(26, true) >>> 8) + 1 }
        : null;
    default:
      return null;
  }
}
