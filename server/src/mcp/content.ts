/**
 * What an MCP tool call returns of a file's content (ADR 0035): UTF-8 text,
 * or UTF-16 text with a byte order mark, a window at a time, PNG, JPEG, GIF and WebP whole as images, and nothing
 * else.
 */

/** The most text one call returns: 256 KiB. */
export const MAX_TEXT_BYTES = 256 * 1024;

/** The largest image a call returns: 5 MiB. */
export const MAX_IMAGE_BYTES = 5 * 1024 * 1024;

/** The image types a call returns as images, by their MIME type. */
export type ImageType = "image/png" | "image/jpeg" | "image/gif" | "image/webp";

/**
 * The encodings text is read in. UTF-16 is read only with a byte order mark,
 * which says which of its two byte orders a file uses; without one, a file
 * is read as UTF-8.
 */
export type TextEncoding = "utf-8" | "utf-16le" | "utf-16be";

/** What a file's first bytes say it is. */
export type Sniffed =
  | { readonly kind: "image"; readonly type: ImageType }
  | { readonly kind: "binary"; readonly type: string }
  | { readonly kind: "maybe-text"; readonly encoding: TextEncoding };

/**
 * Signatures of types a call refuses, so the refusal can name them. Each is
 * long enough, or holds bytes text doesn't, that no text starts with it.
 * Executables have no such signature (a DOS header starts with "MZ"), but
 * hold NULs within their first bytes, so decoding refuses them as binary.
 */
const BINARY: readonly { readonly magic: readonly number[]; readonly type: string }[] = [
  { magic: [0x25, 0x50, 0x44, 0x46, 0x2d], type: "application/pdf" },
  // Office documents (docx, xlsx, pptx) are ZIP archives too.
  { magic: [0x50, 0x4b, 0x03, 0x04], type: "application/zip" },
  { magic: [0x50, 0x4b, 0x05, 0x06], type: "application/zip" },
  // Older Office documents (doc, xls, ppt).
  { magic: [0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1], type: "application/x-ole-storage" },
  { magic: [0x1f, 0x8b], type: "application/gzip" },
  { magic: [0x37, 0x7a, 0xbc, 0xaf, 0x27, 0x1c], type: "application/x-7z-compressed" },
  { magic: [0x52, 0x61, 0x72, 0x21, 0x1a, 0x07], type: "application/vnd.rar" },
  { magic: [0x7f, 0x45, 0x4c, 0x46], type: "application/x-elf" },
];

/** Reports whether `bytes` starts with `magic`, at `at`. */
function startsWith(bytes: Uint8Array, magic: readonly number[], at = 0): boolean {
  return bytes.length >= at + magic.length && magic.every((b, i) => bytes[at + i] === b);
}

/**
 * Says what a file is from its first bytes: one of the image types a call
 * returns, a type it refuses, or possibly text, which only decoding tells.
 */
export function sniff(head: Uint8Array): Sniffed {
  if (startsWith(head, [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])) {
    return { kind: "image", type: "image/png" };
  }
  if (startsWith(head, [0xff, 0xd8, 0xff])) {
    return { kind: "image", type: "image/jpeg" };
  }
  if (startsWith(head, [0x47, 0x49, 0x46, 0x38, 0x37, 0x61]) || startsWith(head, [0x47, 0x49, 0x46, 0x38, 0x39, 0x61])) {
    return { kind: "image", type: "image/gif" };
  }
  if (startsWith(head, [0x52, 0x49, 0x46, 0x46]) && startsWith(head, [0x57, 0x45, 0x42, 0x50], 8)) {
    return { kind: "image", type: "image/webp" };
  }
  const binary = BINARY.find((b) => startsWith(head, b.magic));
  if (binary !== undefined) {
    return { kind: "binary", type: binary.type };
  }
  // Windows writes UTF-16 with a byte order mark: regedit's exports, and
  // Windows PowerShell's redirections and Out-File. UTF-32's little-endian
  // mark starts with UTF-16's, but its next unit is a NUL, which decoding
  // refuses.
  if (startsWith(head, [0xff, 0xfe])) {
    return { kind: "maybe-text", encoding: "utf-16le" };
  }
  if (startsWith(head, [0xfe, 0xff])) {
    return { kind: "maybe-text", encoding: "utf-16be" };
  }
  return { kind: "maybe-text", encoding: "utf-8" };
}

/** A window of a file's text. */
export interface TextWindow {
  readonly text: string;
  /** Where the window starts, in bytes: the offset asked for, moved on past a character it fell inside. */
  readonly start: number;
  /** Where it ends, in bytes, exclusive: where the next window starts. */
  readonly end: number;
}

/** Reports whether `b` is a UTF-8 continuation byte. */
function continuation(b: number | undefined): boolean {
  return b !== undefined && (b & 0xc0) === 0x80;
}

/**
 * Decodes `bytes`, the file's bytes from offset `at`, as text in
 * `encoding`, which {@link sniff} gives.
 *
 * @returns the text, or `null` if the bytes aren't valid text in that
 * encoding, or hold a NUL, which text doesn't.
 */
export function decodeText(
  bytes: Uint8Array,
  at: number,
  last: boolean,
  before: Uint8Array = new Uint8Array(0),
  encoding: TextEncoding = "utf-8",
): TextWindow | null {
  switch (encoding) {
    case "utf-8":
      return decodeUtf8(bytes, at, last, before);
    case "utf-16le":
    case "utf-16be":
      return decodeUtf16(bytes, at, last, before, encoding);
    default: {
      const unhandled: never = encoding;
      throw new Error(`unhandled encoding ${JSON.stringify(unhandled)}`);
    }
  }
}

/**
 * Decodes `bytes`, the file's bytes from offset `at`, as UTF-8 text. A
 * character cut by the window's start is skipped, if `before`, the up to 3
 * bytes before the window, show it's a whole character. One cut by the
 * window's end is left for the next window, unless the window ends at the
 * file's end (`last`).
 *
 * @returns the text, or `null` if the bytes aren't valid UTF-8, or hold a
 * NUL, which text doesn't.
 */
function decodeUtf8(bytes: Uint8Array, at: number, last: boolean, before: Uint8Array): TextWindow | null {
  let from = 0;
  // No character starts before the file's first byte, so a continuation
  // byte there is invalid, and the decoder refuses it.
  while (at > 0 && from < bytes.length && from < 3 && continuation(bytes[from])) {
    from++;
  }
  if (from > 0 && !cutCharacter(before, bytes.subarray(0, from))) {
    return null;
  }
  let to = bytes.length;
  if (!last) {
    // Step back over a character the window's end cut, if any: a lead byte
    // and fewer continuation bytes than it calls for.
    let back = to;
    while (back > from && to - back < 3 && continuation(bytes[back - 1])) {
      back--;
    }
    const lead = bytes[back - 1];
    if (back > from && lead !== undefined && lead >= 0xc0) {
      const needs = lead >= 0xf0 ? 4 : lead >= 0xe0 ? 3 : 2;
      if (to - (back - 1) < needs) {
        to = back - 1;
      }
    }
  }
  const window = bytes.subarray(from, to);
  if (window.includes(0)) {
    return null;
  }
  try {
    return { text: new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(window), start: at + from, end: at + to };
  } catch {
    return null;
  }
}

/** Reports whether `unit` is the first half of a UTF-16 surrogate pair. */
function highSurrogate(unit: number | undefined): boolean {
  return unit !== undefined && unit >= 0xd800 && unit <= 0xdbff;
}

/** Reports whether `unit` is the second half of a UTF-16 surrogate pair. */
function lowSurrogate(unit: number | undefined): boolean {
  return unit !== undefined && unit >= 0xdc00 && unit <= 0xdfff;
}

/**
 * Decodes `bytes`, the file's bytes from offset `at`, as UTF-16 text after
 * a byte order mark at the file's start, which the text leaves out. Code
 * units start at even offsets, so a window starting at an odd one starts a
 * byte on. A surrogate pair the window's start cuts is skipped, if `before`,
 * the up to 3 bytes before the window, show the high surrogate it starts
 * with. One its end cuts, or a byte of a unit, is left for the next window,
 * unless the window ends at the file's end (`last`).
 *
 * @returns the text, or `null` if the bytes aren't valid UTF-16, or hold a
 * NUL, which text doesn't.
 */
function decodeUtf16(
  bytes: Uint8Array,
  at: number,
  last: boolean,
  before: Uint8Array,
  encoding: "utf-16le" | "utf-16be",
): TextWindow | null {
  // The byte at `i` in the window, or before it in `before` if `i` is negative.
  const byteAt = (i: number): number | undefined => (i < 0 ? before[before.length + i] : bytes[i]);
  const unitAt = (i: number): number | undefined => {
    const a = byteAt(i);
    const b = byteAt(i + 1);
    if (a === undefined || b === undefined) {
      return undefined;
    }
    return encoding === "utf-16le" ? a | (b << 8) : (a << 8) | b;
  };
  // Past the byte order mark, or onto the next unit's start.
  let from = at === 0 ? 2 : at % 2;
  if (from > bytes.length) {
    return null;
  }
  // A low surrogate the window starts with, after a high one, is the second
  // half of a pair the window's start cut, so it's skipped. A lone one isn't
  // valid, so it's left for the decoder to refuse.
  if (at > 0 && lowSurrogate(unitAt(from)) && highSurrogate(unitAt(from - 2))) {
    from += 2;
  }
  let to = bytes.length;
  if (!last) {
    to -= (to - from) % 2;
    if (to - from >= 2 && highSurrogate(unitAt(to - 2))) {
      to -= 2;
    }
  }
  const window = bytes.subarray(from, Math.max(from, to));
  for (let i = 0; i + 1 < window.length; i += 2) {
    if (window[i] === 0 && window[i + 1] === 0) {
      return null;
    }
  }
  try {
    return { text: new TextDecoder(encoding, { fatal: true, ignoreBOM: true }).decode(window), start: at + from, end: at + Math.max(from, to) };
  } catch {
    return null;
  }
}

/**
 * Reports whether `head`, the continuation bytes a window starts with, end
 * a valid character whose start is in `before`, the bytes before the window.
 */
function cutCharacter(before: Uint8Array, head: Uint8Array): boolean {
  let lead = before.length - 1;
  while (lead >= 0 && continuation(before[lead])) {
    lead--;
  }
  if (lead < 0) {
    return false;
  }
  const character = new Uint8Array([...before.subarray(lead), ...head]);
  try {
    const text = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(character);
    const point = text.codePointAt(0);
    // One code point, which is what one UTF-8 sequence decodes to.
    return point !== undefined && String.fromCodePoint(point).length === text.length;
  } catch {
    return false;
  }
}

/** Formats `bytes` for people, as in "1.2 MiB". */
export function formatSize(bytes: number): string {
  const units = ["bytes", "KiB", "MiB", "GiB", "TiB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return unit === 0 ? `${String(bytes)} bytes` : `${value.toFixed(1)} ${units[unit] ?? ""}`;
}
