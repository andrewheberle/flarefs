import { compoundStreams } from "./compound";
import { extractExcel } from "./excel";
import { mainCandidates } from "./package";
import { extractPdf } from "./pdf";
import { extractPowerPoint } from "./powerpoint";
import { extractWord } from "./word";
import { XmlError } from "./xml";
import { ZipArchive, ZipError } from "./zip";

/**
 * Takes the text out of PDF, Word, Excel and PowerPoint files: bytes in,
 * and out come the document's parts, each with its text, where it came
 * from, whether the file marks it hidden, and why it has no text, if it has
 * none. Apart from the MCP tools, so other features can take text out too.
 * It runs in a Dynamic Worker of its own (ADR 0035), as a hostile file can
 * take a parser's CPU and memory.
 */

/**
 * The version of what extraction gives. It goes up whenever a document's
 * text could come out differently, so a stored copy can tell it's stale.
 */
export const EXTRACTION_VERSION = 1;

/** The largest document read: 5 MiB. */
export const MAX_DOCUMENT_BYTES = 5 * 1024 * 1024;

/** The most an Office document's parts that are read may total once unzipped: 16 MiB. */
export const MAX_UNZIPPED_BYTES = 16 * 1024 * 1024;

/**
 * The most characters an Office document's text may come to, all its parts
 * together: 8 million. A workbook can repeat one long shared string in many
 * cells, so its text can be far more than its parts, and the Worker that
 * reads it is the one serving everything else.
 */
export const MAX_EXTRACTED_CHARS = 8_000_000;

/** The formats text is taken out of, by their usual extension. */
export const DOCUMENT_FORMATS = ["pdf", "docx", "docm", "xlsx", "xlsm", "pptx", "pptm"] as const;

/** A format text is taken out of: one of {@link DOCUMENT_FORMATS}. */
export type DocumentFormat = (typeof DOCUMENT_FORMATS)[number];

/** Where in a document a part's text can come from. */
export const PART_KINDS = ["page", "slide", "notes", "sheet", "body", "header", "footer", "footnotes", "endnotes", "comments"] as const;

/** Where in a document a part's text comes from: one of {@link PART_KINDS}. */
export type PartKind = (typeof PART_KINDS)[number];

/** A part of a document, with its text. */
export interface DocumentPart {
  readonly kind: PartKind;
  /** The page, slide or sheet, counted from 1, or the header's or footer's; `null` for a part there's one of. */
  readonly number: number | null;
  /** The sheet's name, or `null`. */
  readonly name: string | null;
  readonly text: string;
  /** Whether the file marks the whole part hidden: a hidden sheet or slide. */
  readonly hidden: boolean;
  /** Why the part has no text, or `null` if it has some. */
  readonly empty: EmptyReason | null;
}

/** Why a part can have no text: none was found, as on a scanned page; or a sheet that holds a chart rather than cells. */
export const EMPTY_REASONS = ["no-text", "not-cells"] as const;

/** Why a part has no text: one of {@link EMPTY_REASONS}. */
export type EmptyReason = (typeof EMPTY_REASONS)[number];

/** Why a file's text can't be taken out. */
export const REFUSAL_REASONS = ["encrypted", "damaged", "too-large", "too-large-unzipped", "too-much-text", "older-format", "not-a-document"] as const;

/** Why a file's text can't be taken out: one of {@link REFUSAL_REASONS}. */
export type RefusalReason = (typeof REFUSAL_REASONS)[number];

/** What taking a file's text out gives. */
export type Extraction =
  | {
      readonly kind: "document";
      readonly version: number;
      readonly format: DocumentFormat;
      /** The parts, in the document's order: for a PDF, only the pages asked for. */
      readonly parts: readonly DocumentPart[];
      /** How many pages, slides or sheets the document has: 0 for a Word document. */
      readonly count: number;
    }
  | {
      readonly kind: "refused";
      readonly reason: RefusalReason;
      /** What the file is, for people, such as "a Word 97-2003 document (.doc)", where it's known. */
      readonly format: string | null;
      /** For an older format, the extension of the newer one to save it in, such as ".docx"; otherwise `null`. */
      readonly newer: string | null;
    };

/** Which of a PDF's pages to take out, as reading one from near its end needn't take out every page. */
export interface ExtractOptions {
  /** The first page, from 1. 1 if not given. */
  readonly fromPage?: number;
  /** Stop after the page that takes the text past this many characters. All the pages if not given. */
  readonly maxChars?: number;
}

/** Takes the text out of `bytes`, a whole file. */
export async function extractDocument(bytes: Uint8Array, options: ExtractOptions = {}): Promise<Extraction> {
  if (bytes.length > MAX_DOCUMENT_BYTES) {
    return refused("too-large");
  }
  if (startsWith(bytes, [0x25, 0x50, 0x44, 0x46, 0x2d])) {
    return extractPdf(bytes, options);
  }
  if (startsWith(bytes, [0x50, 0x4b])) {
    return extractOffice(bytes);
  }
  if (startsWith(bytes, [0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1])) {
    return compoundFile(bytes);
  }
  return refused("not-a-document");
}

/** A refusal, for `reason`. */
export function refused(reason: RefusalReason, format: string | null = null, newer: string | null = null): Extraction {
  return { kind: "refused", reason, format, newer };
}

function startsWith(bytes: Uint8Array, magic: readonly number[]): boolean {
  return bytes.length >= magic.length && magic.every((b, i) => bytes[i] === b);
}

/** The Office formats, by the content type of their main part. */
const OFFICE: readonly { readonly type: string; readonly format: DocumentFormat }[] = [
  { type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml", format: "docx" },
  { type: "application/vnd.ms-word.document.macroEnabled.main+xml", format: "docm" },
  { type: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml", format: "xlsx" },
  { type: "application/vnd.ms-excel.sheet.macroEnabled.main+xml", format: "xlsm" },
  { type: "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml", format: "pptx" },
  { type: "application/vnd.ms-powerpoint.presentation.macroEnabled.main+xml", format: "pptm" },
];

/**
 * Takes the text out of an Office document. Only its text parts are read:
 * never its macros, pictures or embedded files.
 */
function extractOffice(bytes: Uint8Array): Extraction {
  try {
    const archive = new ZipArchive(bytes, MAX_UNZIPPED_BYTES);
    let main: { path: string; format: DocumentFormat } | null = null;
    for (const { path, type } of mainCandidates(archive)) {
      const office = OFFICE.find((o) => o.type === type);
      if (office !== undefined) {
        main = { path, format: office.format };
        break;
      }
    }
    if (main === null) {
      return refused("not-a-document", "a ZIP archive (application/zip)");
    }
    const parts = officeParts(archive, main);
    if (parts.reduce((total, p) => total + p.text.length, 0) > MAX_EXTRACTED_CHARS) {
      return refused("too-much-text");
    }
    const counted = parts.filter((p) => p.kind === "slide" || p.kind === "sheet").length;
    return { kind: "document", version: EXTRACTION_VERSION, format: main.format, parts, count: counted };
  } catch (err) {
    if (err instanceof ZipError) {
      return refused(err.problem);
    }
    if (err instanceof XmlError) {
      return refused("damaged");
    }
    throw err;
  }
}

function officeParts(archive: ZipArchive, main: { path: string; format: DocumentFormat }): DocumentPart[] {
  switch (main.format) {
    case "docx":
    case "docm":
      return extractWord(archive, main.path);
    case "xlsx":
    case "xlsm":
      return extractExcel(archive, main.path);
    case "pptx":
    case "pptm":
      return extractPowerPoint(archive, main.path);
    case "pdf":
      throw new Error("a PDF isn't an Office document");
    default: {
      const unhandled: never = main.format;
      throw new Error(`unhandled format ${JSON.stringify(unhandled)}`);
    }
  }
}

/** The streams that tell what a compound file is, by name. */
const COMPOUND: readonly { readonly stream: string; readonly format: string; readonly newer: string }[] = [
  { stream: "WordDocument", format: "a Word 97-2003 document (.doc)", newer: ".docx" },
  { stream: "Workbook", format: "an Excel 97-2003 workbook (.xls)", newer: ".xlsx" },
  { stream: "Book", format: "an Excel 5.0 workbook (.xls)", newer: ".xlsx" },
  { stream: "PowerPoint Document", format: "a PowerPoint 97-2003 presentation (.ppt)", newer: ".pptx" },
];

/**
 * Tells what a compound file is: an Office document protected by a
 * password, which is kept in one, or an older Office format, or something
 * else, such as an Outlook message.
 */
function compoundFile(bytes: Uint8Array): Extraction {
  const streams = compoundStreams(bytes);
  if (streams === null) {
    return refused("damaged", "a compound file (application/x-ole-storage)");
  }
  if (streams.includes("EncryptedPackage")) {
    return refused("encrypted", "an Office document");
  }
  const older = COMPOUND.find((c) => streams.includes(c.stream));
  if (older !== undefined) {
    return refused("older-format", older.format, older.newer);
  }
  return refused("not-a-document", "a compound file (application/x-ole-storage)");
}
