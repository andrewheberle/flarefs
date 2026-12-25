import { ZIP_TAIL_BYTES, findZipDirectory, readZipDirectory, ZipError } from "./zip";

/**
 * Tells, in the Worker, whether a file is a document whose text can be
 * taken out, from its first bytes and, for a ZIP archive, the names in its
 * directory at the end. Nothing is unzipped here: that's left to the
 * Dynamic Worker.
 */

/** What a file the tools refuse as binary turns out to be. */
export type Identified =
  | {
      readonly kind: "document";
      /** For people, as in "a Word document". */
      readonly label: string;
    }
  | {
      readonly kind: "other";
      /** Its type, as in "application/zip". */
      readonly type: string;
    };

/** The types {@link sniff} gives that may be documents. */
export const DOCUMENT_TYPES: ReadonlySet<string> = new Set(["application/pdf", "application/zip", "application/x-ole-storage"]);

/** The Office formats, by the folder their parts are in. */
const OFFICE: readonly { readonly folder: string; readonly label: string }[] = [
  { folder: "word/", label: "a Word document" },
  { folder: "xl/", label: "an Excel workbook" },
  { folder: "ppt/", label: "a PowerPoint presentation" },
];

/**
 * Says what a file of `type`, as {@link sniff} gives it, and `size` bytes
 * is, reading its end through `read` if it's a ZIP archive.
 */
export async function identify(type: string, size: number, read: (start: number, end: number) => Promise<Uint8Array>): Promise<Identified> {
  switch (type) {
    case "application/pdf":
      return { kind: "document", label: "a PDF" };
    case "application/x-ole-storage":
      // Only its directory, which the Dynamic Worker reads, tells an older
      // Office format from a newer one protected by a password.
      return { kind: "document", label: "a compound file (application/x-ole-storage)" };
    case "application/zip":
      return identifyZip(size, read);
    default:
      return { kind: "other", type };
  }
}

async function identifyZip(size: number, read: (start: number, end: number) => Promise<Uint8Array>): Promise<Identified> {
  const zip: Identified = { kind: "other", type: "application/zip" };
  const tailStart = Math.max(0, size - ZIP_TAIL_BYTES);
  const tail = await read(tailStart, size);
  const place = findZipDirectory(tail, size);
  if (place === null) {
    return zip;
  }
  const directory =
    place.offset >= tailStart ? tail.subarray(place.offset - tailStart, place.offset - tailStart + place.length) : await read(place.offset, place.offset + place.length);
  let entries;
  try {
    entries = readZipDirectory(directory);
  } catch (err) {
    if (err instanceof ZipError) {
      return zip;
    }
    throw err;
  }
  const names = new Set(entries.map((e) => e.name));
  if (names.has("[Content_Types].xml")) {
    // Office keeps its parts in these folders, though the conventions its
    // files follow don't require it: another package is left for the
    // Dynamic Worker to tell by its content types.
    const office = OFFICE.find((o) => entries.some((e) => e.name.startsWith(o.folder)));
    return { kind: "document", label: office?.label ?? "an Open Packaging Conventions package (application/zip)" };
  }
  // OpenDocument files and EPUBs name their type in a first entry, stored.
  const first = entries[0];
  if (first?.name === "mimetype" && first.method === 0 && first.size > 0 && first.size <= 128 && first.offset < size) {
    const header = await read(first.offset, Math.min(size, first.offset + 512));
    const view = new DataView(header.buffer, header.byteOffset, header.byteLength);
    if (header.length >= 30) {
      const start = 30 + view.getUint16(26, true) + view.getUint16(28, true);
      const text = new TextDecoder().decode(header.subarray(start, start + first.size));
      if (start + first.size <= header.length && /^[a-z]+\/[a-z0-9.+-]+$/i.test(text)) {
        return { kind: "other", type: text };
      }
    }
  }
  return zip;
}
