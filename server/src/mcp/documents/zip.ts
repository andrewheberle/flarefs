import { inflateRawSync } from "node:zlib";

/**
 * Reads what telling documents apart needs of a ZIP archive, which Office
 * and OpenDocument files are: the central directory, from the bytes at the
 * archive's end, and one small entry's content. Nothing else is unzipped:
 * converting a document is left to Workers AI.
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

/** An archive that can't be read. */
export class ZipError extends Error {
  override readonly name = "ZipError";

  constructor() {
    super("the archive is damaged");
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
      throw new ZipError();
    }
    const nameLength = view.getUint16(at + 28, true);
    const extraLength = view.getUint16(at + 30, true);
    const commentLength = view.getUint16(at + 32, true);
    if (at + 46 + nameLength > directory.length) {
      throw new ZipError();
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

/**
 * Reads `entry` of an archive of `size` bytes through `read`, unzipping at
 * most `limit` bytes of it. The runtime's own `inflateRawSync` stops at the
 * limit, so a zip bomb is refused rather than unzipped.
 *
 * @throws {ZipError} if the entry is encrypted, damaged or over the limit.
 */
export async function readZipEntry(
  entry: ZipEntryInfo,
  size: number,
  limit: number,
  read: (start: number, end: number) => Promise<Uint8Array>,
): Promise<Uint8Array> {
  if (entry.encrypted || entry.compressedSize > limit || entry.offset + 30 > size) {
    throw new ZipError();
  }
  const header = await read(entry.offset, entry.offset + 30);
  const view = new DataView(header.buffer, header.byteOffset, header.byteLength);
  if (view.getUint32(0, true) !== LOCAL) {
    throw new ZipError();
  }
  const start = entry.offset + 30 + view.getUint16(26, true) + view.getUint16(28, true);
  const end = start + entry.compressedSize;
  if (end > size) {
    throw new ZipError();
  }
  const data = await read(start, end);
  switch (entry.method) {
    case 0:
      return data;
    case 8:
      try {
        return inflateRawSync(data, { maxOutputLength: limit });
      } catch {
        // Damaged, or over the limit: either way, not one to read.
        throw new ZipError();
      }
    default:
      throw new ZipError();
  }
}
