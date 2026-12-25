import { inflateRawSync } from "node:zlib";

/**
 * Reads ZIP archives, which Office documents are: the central directory,
 * from the bytes at the archive's end, and an entry's content, within a
 * budget of unzipped bytes. Only the names are read from the directory, and
 * an entry is inflated with the runtime's own `inflateRawSync`, whose
 * output limit stops a zip bomb at the budget rather than after it.
 */

/** An entry as the central directory lists it. */
export interface ZipEntryInfo {
  readonly name: string;
  readonly method: number;
  readonly encrypted: boolean;
  readonly compressedSize: number;
  /** What the archive claims; inflating it is what's checked. */
  readonly size: number;
  /** Where the entry's local header starts. */
  readonly offset: number;
}

/** Why an archive can't be read. */
export type ZipProblem = "damaged" | "encrypted" | "too-large-unzipped";

/** An archive that can't be read, and why. */
export class ZipError extends Error {
  override readonly name = "ZipError";

  constructor(readonly problem: ZipProblem) {
    super(`the archive is ${problem}`);
  }
}

const END = 0x06054b50;
const CENTRAL = 0x02014b50;
const LOCAL = 0x04034b50;

/** The most bytes an archive's end can take: its end record and the longest comment. */
export const ZIP_TAIL_BYTES = 22 + 0xffff;

/** The largest central directory read: far more than an Office document has. */
const MAX_DIRECTORY_BYTES = 4 * 1024 * 1024;

/** Where an archive's central directory is, from its end record. */
export interface ZipDirectoryPlace {
  readonly offset: number;
  readonly length: number;
}

/**
 * Finds the central directory of an archive of `size` bytes from `tail`,
 * its last up to {@link ZIP_TAIL_BYTES} bytes.
 *
 * @returns where it is, or `null` if there's no end record, so it isn't a
 * readable archive.
 */
export function findZipDirectory(tail: Uint8Array, size: number): ZipDirectoryPlace | null {
  const view = new DataView(tail.buffer, tail.byteOffset, tail.byteLength);
  for (let at = tail.length - 22; at >= 0; at--) {
    if (view.getUint32(at, true) !== END) {
      continue;
    }
    const length = view.getUint32(at + 12, true);
    const offset = view.getUint32(at + 16, true);
    // ZIP64 archives mark these as all ones; no Office document needs one.
    if (offset + length > size || length > MAX_DIRECTORY_BYTES) {
      return null;
    }
    return { offset, length };
  }
  return null;
}

/** Reads the entries in `directory`, an archive's central directory. */
export function readZipDirectory(directory: Uint8Array): ZipEntryInfo[] {
  const view = new DataView(directory.buffer, directory.byteOffset, directory.byteLength);
  const decoder = new TextDecoder();
  const entries: ZipEntryInfo[] = [];
  let at = 0;
  while (at + 46 <= directory.length) {
    if (view.getUint32(at, true) !== CENTRAL) {
      throw new ZipError("damaged");
    }
    const nameLength = view.getUint16(at + 28, true);
    const extraLength = view.getUint16(at + 30, true);
    const commentLength = view.getUint16(at + 32, true);
    if (at + 46 + nameLength > directory.length) {
      throw new ZipError("damaged");
    }
    entries.push({
      name: decoder.decode(directory.subarray(at + 46, at + 46 + nameLength)),
      method: view.getUint16(at + 10, true),
      encrypted: (view.getUint16(at + 8, true) & 1) !== 0,
      compressedSize: view.getUint32(at + 20, true),
      size: view.getUint32(at + 24, true),
      offset: view.getUint32(at + 42, true),
    });
    at += 46 + nameLength + extraLength + commentLength;
  }
  return entries;
}

/** A whole archive in memory, read within a budget of unzipped bytes. */
export class ZipArchive {
  readonly entries: ReadonlyMap<string, ZipEntryInfo>;
  #budget: number;

  /**
   * @param bytes the whole archive
   * @param budget the most unzipped bytes all the entries read may total
   */
  constructor(
    private readonly bytes: Uint8Array,
    budget: number,
  ) {
    const place = findZipDirectory(bytes.subarray(Math.max(0, bytes.length - ZIP_TAIL_BYTES)), bytes.length);
    if (place === null) {
      throw new ZipError("damaged");
    }
    const entries = readZipDirectory(bytes.subarray(place.offset, place.offset + place.length));
    this.entries = new Map(entries.map((e) => [e.name, e]));
    this.#budget = budget;
  }

  /** Reports whether the archive has an entry named `name`. */
  has(name: string): boolean {
    return this.entries.has(name);
  }

  /**
   * Reads entry `name` as text, counting it against the budget: UTF-16 if
   * it starts with that's byte order mark, as XML allows, and otherwise UTF-8.
   *
   * @returns its text, or `null` if there's no such entry.
   */
  text(name: string): string | null {
    const bytes = this.read(name);
    return bytes === null ? null : decodeXml(bytes);
  }

  /** Reads entry `name` as {@link text} does, refusing the archive as damaged if it isn't there. */
  required(name: string): string {
    const text = this.text(name);
    if (text === null) {
      throw new ZipError("damaged");
    }
    return text;
  }

  /** Reads entry `name`, counting it against the budget, or `null` if there's no such entry. */
  read(name: string): Uint8Array | null {
    const entry = this.entries.get(name);
    if (entry === undefined) {
      return null;
    }
    if (entry.encrypted) {
      throw new ZipError("encrypted");
    }
    if (entry.size > this.#budget) {
      throw new ZipError("too-large-unzipped");
    }
    const view = new DataView(this.bytes.buffer, this.bytes.byteOffset, this.bytes.byteLength);
    if (entry.offset + 30 > this.bytes.length || view.getUint32(entry.offset, true) !== LOCAL) {
      throw new ZipError("damaged");
    }
    const start = entry.offset + 30 + view.getUint16(entry.offset + 26, true) + view.getUint16(entry.offset + 28, true);
    const end = start + entry.compressedSize;
    if (end > this.bytes.length) {
      throw new ZipError("damaged");
    }
    const data = this.bytes.subarray(start, end);
    let out: Uint8Array;
    switch (entry.method) {
      case 0:
        // Stored as it is, so its real size is known before it's counted.
        if (data.length > this.#budget) {
          throw new ZipError("too-large-unzipped");
        }
        out = data;
        break;
      case 8:
        out = inflate(data, this.#budget);
        break;
      default:
        throw new ZipError("damaged");
    }
    this.#budget -= out.length;
    return out;
  }
}

/** XML's bytes as text, by the byte order mark it starts with, UTF-8 without one. */
function decodeXml(bytes: Uint8Array): string {
  if (bytes[0] === 0xff && bytes[1] === 0xfe) {
    return new TextDecoder("utf-16le").decode(bytes);
  }
  if (bytes[0] === 0xfe && bytes[1] === 0xff) {
    // Swapped to little-endian, so as not to rely on a decoder for big-endian.
    const swapped = new Uint8Array(bytes.length - (bytes.length % 2));
    for (let i = 0; i + 1 < bytes.length; i += 2) {
      swapped[i] = bytes[i + 1] ?? 0;
      swapped[i + 1] = bytes[i] ?? 0;
    }
    return new TextDecoder("utf-16le").decode(swapped);
  }
  return new TextDecoder().decode(bytes);
}

/** Inflates `data` to at most `limit` bytes, refusing more. */
function inflate(data: Uint8Array, limit: number): Uint8Array {
  try {
    // A limit of 0 means none to zlib, so an empty budget is refused first.
    if (limit <= 0) {
      throw new ZipError("too-large-unzipped");
    }
    return inflateRawSync(data, { maxOutputLength: limit });
  } catch (err) {
    if (err instanceof ZipError) {
      throw err;
    }
    if (err instanceof RangeError) {
      throw new ZipError("too-large-unzipped");
    }
    throw new ZipError("damaged");
  }
}
