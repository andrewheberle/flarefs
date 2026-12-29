import { compoundStreams } from "./compound";
import { ZIP_TAIL_BYTES, ZipError, findZipDirectory, readZipDirectory, readZipEntry, type ZipEntryInfo } from "./zip";

/**
 * Tells, in the Worker, whether a file is a document Workers AI converts
 * for the tools, from its first bytes and, for a ZIP archive, the names in
 * its directory at its end and its content types. It goes by content,
 * never by name, and nothing it refuses is sent to Workers AI.
 */

/** The documents whose text the tools return. */
export type DocumentFormat = "pdf" | "docx" | "xlsx" | "xlsm" | "odt";

/** How each format is named, and what Workers AI is told it is. */
export const FORMATS: Readonly<Record<DocumentFormat, { readonly what: string; readonly extension: string; readonly mimeType: string }>> = {
  pdf: { what: "a PDF", extension: "pdf", mimeType: "application/pdf" },
  docx: {
    what: "a Word document (.docx)",
    extension: "docx",
    mimeType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  },
  xlsx: {
    what: "an Excel workbook (.xlsx)",
    extension: "xlsx",
    mimeType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  },
  xlsm: { what: "a macro-enabled Excel workbook (.xlsm)", extension: "xlsm", mimeType: "application/vnd.ms-excel.sheet.macroenabled.12" },
  odt: { what: "an OpenDocument text document (.odt)", extension: "odt", mimeType: "application/vnd.oasis.opendocument.text" },
};

/** What a file the tools would refuse as binary turns out to be. */
export type Identified =
  | { readonly kind: "document"; readonly format: DocumentFormat }
  /** A document the tools don't read: `what` names it, and `saveAs`, where there's one, the format to save it in. */
  | { readonly kind: "unread"; readonly what: string; readonly saveAs: string | null }
  /** A document protected by a password: `what` names it, as far as that shows. */
  | { readonly kind: "encrypted"; readonly what: string }
  /** Anything else, by its type, as in "application/zip". */
  | { readonly kind: "other"; readonly type: string };

/** The types {@link sniff} gives that may be documents, and how they're named before more of the file is read. */
export const DOCUMENT_TYPES: ReadonlyMap<string, string> = new Map([
  ["application/pdf", "a PDF"],
  ["application/zip", "a ZIP archive (application/zip), such as an Office document"],
  ["application/x-ole-storage", "a compound file (application/x-ole-storage), such as an older Office document"],
]);

/** The most of a compound file read to name it, and of a package's content types. */
const MAX_IDENTIFY_BYTES = 5 * 1024 * 1024;

/** The Office Open XML formats, by their main part's content type, those the tools don't read with the format to save them in. */
const PACKAGES: readonly { readonly type: string; readonly is: Identified }[] = [
  { type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml", is: { kind: "document", format: "docx" } },
  { type: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml", is: { kind: "document", format: "xlsx" } },
  { type: "application/vnd.ms-excel.sheet.macroEnabled.main+xml", is: { kind: "document", format: "xlsm" } },
  {
    type: "application/vnd.ms-word.document.macroEnabled.main+xml",
    is: { kind: "unread", what: "a macro-enabled Word document (.docm)", saveAs: "a Word document (.docx)" },
  },
  {
    type: "application/vnd.openxmlformats-officedocument.wordprocessingml.template.main+xml",
    is: { kind: "unread", what: "a Word template (.dotx)", saveAs: "a Word document (.docx)" },
  },
  {
    type: "application/vnd.ms-word.template.macroEnabledTemplate.main+xml",
    is: { kind: "unread", what: "a macro-enabled Word template (.dotm)", saveAs: "a Word document (.docx)" },
  },
  {
    type: "application/vnd.ms-excel.sheet.binary.macroEnabled.main",
    is: { kind: "unread", what: "a binary Excel workbook (.xlsb)", saveAs: "an Excel workbook (.xlsx)" },
  },
  {
    type: "application/vnd.openxmlformats-officedocument.spreadsheetml.template.main+xml",
    is: { kind: "unread", what: "an Excel template (.xltx)", saveAs: "an Excel workbook (.xlsx)" },
  },
  {
    type: "application/vnd.ms-excel.template.macroEnabled.main+xml",
    is: { kind: "unread", what: "a macro-enabled Excel template (.xltm)", saveAs: "an Excel workbook (.xlsx)" },
  },
  {
    type: "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml",
    is: { kind: "unread", what: "a PowerPoint presentation (.pptx)", saveAs: "a PDF" },
  },
  {
    type: "application/vnd.ms-powerpoint.presentation.macroEnabled.main+xml",
    is: { kind: "unread", what: "a macro-enabled PowerPoint presentation (.pptm)", saveAs: "a PDF" },
  },
  {
    type: "application/vnd.openxmlformats-officedocument.presentationml.slideshow.main+xml",
    is: { kind: "unread", what: "a PowerPoint slide show (.ppsx)", saveAs: "a PDF" },
  },
  {
    type: "application/vnd.ms-powerpoint.slideshow.macroEnabled.main+xml",
    is: { kind: "unread", what: "a macro-enabled PowerPoint slide show (.ppsm)", saveAs: "a PDF" },
  },
  {
    type: "application/vnd.openxmlformats-officedocument.presentationml.template.main+xml",
    is: { kind: "unread", what: "a PowerPoint template (.potx)", saveAs: "a PDF" },
  },
];

/** The OpenDocument formats, by the type their first entry names. */
const OPEN_DOCUMENTS: ReadonlyMap<string, Identified> = new Map([
  ["application/vnd.oasis.opendocument.text", { kind: "document", format: "odt" }],
  [
    "application/vnd.oasis.opendocument.spreadsheet",
    { kind: "unread", what: "an OpenDocument spreadsheet (.ods)", saveAs: "an Excel workbook (.xlsx)" },
  ],
  ["application/vnd.oasis.opendocument.presentation", { kind: "unread", what: "an OpenDocument presentation (.odp)", saveAs: "a PDF" }],
]);

/** The older Office formats, by a top-level stream only they have. */
const COMPOUND: readonly { readonly stream: string; readonly is: Identified }[] = [
  // Protection hides an Office file's format, as its package is encrypted whole.
  { stream: "EncryptedPackage", is: { kind: "encrypted", what: "an Office document" } },
  { stream: "WordDocument", is: { kind: "unread", what: "an older Word document (.doc)", saveAs: "a Word document (.docx)" } },
  { stream: "Workbook", is: { kind: "unread", what: "an older Excel workbook (.xls)", saveAs: "an Excel workbook (.xlsx)" } },
  { stream: "Book", is: { kind: "unread", what: "an older Excel workbook (.xls)", saveAs: "an Excel workbook (.xlsx)" } },
  { stream: "PowerPoint Document", is: { kind: "unread", what: "an older PowerPoint presentation (.ppt)", saveAs: "a PDF" } },
];

/**
 * Says what a file of `type`, as {@link sniff} gives it, and `size` bytes
 * is, reading what it needs of it through `read`.
 */
export async function identify(type: string, size: number, read: (start: number, end: number) => Promise<Uint8Array>): Promise<Identified> {
  switch (type) {
    case "application/pdf":
      return { kind: "document", format: "pdf" };
    case "application/x-ole-storage":
      return identifyCompound(await read(0, Math.min(size, MAX_IDENTIFY_BYTES)));
    case "application/zip":
      return identifyZip(size, read);
    default:
      return { kind: "other", type };
  }
}

/** A compound file, by its top-level streams' names. One too large or damaged to read them is named as a compound file. */
function identifyCompound(bytes: Uint8Array): Identified {
  const streams = new Set(compoundStreams(bytes) ?? []);
  const found = COMPOUND.find((c) => streams.has(c.stream));
  return found?.is ?? { kind: "unread", what: "a compound file (application/x-ole-storage), such as an older Office document", saveAs: null };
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
    place.offset >= tailStart
      ? tail.subarray(place.offset - tailStart, place.offset - tailStart + place.length)
      : await read(place.offset, place.offset + place.length);
  let entries: ZipEntryInfo[];
  try {
    entries = readZipDirectory(directory);
  } catch (err) {
    if (err instanceof ZipError) {
      return zip;
    }
    throw err;
  }
  const [types, second] = entries.filter((e) => e.name === "[Content_Types].xml");
  if (second !== undefined) {
    // Which of the two counts depends on the reader.
    return zip;
  }
  if (types !== undefined) {
    return identifyPackage(types, size, read);
  }
  // OpenDocument files and EPUBs name their type in a first entry, stored.
  const first = entries[0];
  if (first?.name === "mimetype" && first.method === 0 && first.size > 0 && first.size <= 128) {
    try {
      const text = new TextDecoder().decode(await readZipEntry(first, size, 128, read));
      if (/^[a-z]+\/[a-z0-9.+-]+$/i.test(text)) {
        const known = OPEN_DOCUMENTS.get(text) ?? { kind: "other", type: text };
        return known.kind === "document" && (await openDocumentEncrypted(entries, size, read))
          ? { kind: "encrypted", what: FORMATS[known.format].what }
          : known;
      }
    } catch (err) {
      if (!(err instanceof ZipError)) {
        throw err;
      }
    }
  }
  return zip;
}

/**
 * Reports whether an OpenDocument file, of `entries`, is protected by a
 * password: its manifest then gives each encrypted entry's encryption data.
 * One whose manifest can't be read is left for Workers AI to refuse.
 */
async function openDocumentEncrypted(
  entries: readonly ZipEntryInfo[],
  size: number,
  read: (start: number, end: number) => Promise<Uint8Array>,
): Promise<boolean> {
  const manifest = entries.find((e) => e.name === "META-INF/manifest.xml");
  if (manifest === undefined) {
    return false;
  }
  try {
    return new TextDecoder().decode(await readZipEntry(manifest, size, MAX_IDENTIFY_BYTES, read)).includes("encryption-data");
  } catch (err) {
    if (err instanceof ZipError) {
      return false;
    }
    throw err;
  }
}

/** An Office Open XML package, by the content types its `[Content_Types].xml` entry, `types`, lists. */
async function identifyPackage(
  types: ZipEntryInfo,
  size: number,
  read: (start: number, end: number) => Promise<Uint8Array>,
): Promise<Identified> {
  const unknown: Identified = { kind: "other", type: "application/zip" };
  let xml: string;
  try {
    xml = new TextDecoder().decode(await readZipEntry(types, size, MAX_IDENTIFY_BYTES, read));
  } catch (err) {
    if (err instanceof ZipError) {
      return unknown;
    }
    throw err;
  }
  // Exactly one main type: a package that names two could be read as either.
  const listed = contentTypes(xml);
  const main = PACKAGES.filter((p) => listed?.has(p.type.toLowerCase()) === true);
  return main.length === 1 ? (main[0]?.is ?? unknown) : unknown;
}

/** A start tag, up to the end of its name. */
const START_TAG = /<([^\s<>/=!?"']+)/y;
/** An end tag, whole. */
const END_TAG = /<\/([^\s<>]+)\s*>/y;
/** An attribute, with its value in either kind of quote. */
const ATTRIBUTE = /\s+([^\s<>/="']+)\s*=\s*(?:"([^"<]*)"|'([^'<]*)')/y;
/** The end of a start tag, or of an empty element's. */
const TAG_CLOSE = /\s*\/?>/y;

/** What `pattern`, a sticky one, matches of `text` at `at`. */
function matchAt(pattern: RegExp, text: string, at: number): RegExpExecArray | null {
  pattern.lastIndex = at;
  return pattern.exec(text);
}

/**
 * Reads the content types that `xml`, a package's `[Content_Types].xml`,
 * gives its parts, in lower case: the `ContentType` of each `Default` and
 * `Override` element, leaving out comments, CDATA sections and processing
 * instructions. It goes through the text once, whatever it holds.
 *
 * @returns the types, or `null` if it isn't XML a package can have, which
 * includes any with a document type.
 */
function contentTypes(xml: string): ReadonlySet<string> | null {
  const types = new Set<string>();
  // The names of the elements that haven't ended yet.
  const open: string[] = [];
  let roots = 0;
  // Where the last tag, comment or the like ended.
  let at = 0;
  for (;;) {
    const next = xml.indexOf("<", at);
    const text = xml.slice(at, next < 0 ? xml.length : next);
    // Only white space can be outside the root element.
    if (open.length === 0 ? /[^ \t\r\n]/.test(text) : unescapeXml(text) === null) {
      return null;
    }
    if (next < 0) {
      return roots === 1 && open.length === 0 ? types : null;
    }
    at = next;
    const skipped = SKIPPED.find((s) => xml.startsWith(s.start, at));
    if (skipped !== undefined) {
      const body = at + skipped.start.length;
      const end = xml.indexOf(skipped.end, body);
      if (end < 0 || (skipped.start === COMMENT && xml.indexOf("--", body) !== end) || (skipped.start === CDATA && open.length === 0)) {
        return null;
      }
      at = end + skipped.end.length;
      continue;
    }
    const endTag = matchAt(END_TAG, xml, at);
    if (endTag !== null) {
      if (open.pop() !== endTag[1]) {
        return null;
      }
      at += endTag[0].length;
      continue;
    }
    const tag = matchAt(START_TAG, xml, at);
    if (tag === null) {
      return null;
    }
    at += tag[0].length;
    if (open.length === 0) {
      roots++;
    }
    // Without its namespace's prefix, if it has one.
    const fullName = tag[1] ?? "";
    const name = fullName.split(":").at(-1);
    const attributes = new Map<string, string>();
    for (let attribute = matchAt(ATTRIBUTE, xml, at); attribute !== null; attribute = matchAt(ATTRIBUTE, xml, at)) {
      at += attribute[0].length;
      const key = attribute[1] ?? "";
      const value = unescapeXml(attribute[2] ?? attribute[3] ?? "");
      if (value === null || attributes.has(key)) {
        return null;
      }
      attributes.set(key, value);
    }
    const type = attributes.get("ContentType");
    if (type !== undefined && (name === "Default" || name === "Override")) {
      types.add(type.trim().toLowerCase());
    }
    const close = matchAt(TAG_CLOSE, xml, at);
    if (close === null) {
      return null;
    }
    if (!close[0].endsWith("/>")) {
      open.push(fullName);
    }
    at += close[0].length;
  }
}

/** What starts a comment, whose text can't hold two hyphens together. */
const COMMENT = "<!--";
/** What starts a CDATA section, which is text, so can only be in an element. */
const CDATA = "<![CDATA[";

/** The parts of XML that hold no elements, by how each starts and ends. */
const SKIPPED: readonly { readonly start: string; readonly end: string }[] = [
  { start: COMMENT, end: "-->" },
  { start: CDATA, end: "]]>" },
  { start: "<?", end: "?>" },
];

const XML_ENTITIES: ReadonlyMap<string, string> = new Map([
  ["amp", "&"],
  ["lt", "<"],
  ["gt", ">"],
  ["quot", '"'],
  ["apos", "'"],
]);

/** The characters XML allows, which a reference must name one of. */
const XML_CHARACTER = /^[\t\n\r\u{20}-\u{d7ff}\u{e000}-\u{fffd}\u{10000}-\u{10ffff}]$/u;

/**
 * Replaces the character references and the five entities XML defines in
 * `text` by what they stand for.
 *
 * @returns the text, or `null` if an `&` in it starts neither.
 */
function unescapeXml(text: string): string | null {
  const invalid: string[] = [];
  const plain = text.replace(/&(?:#x([0-9a-fA-F]+);|#([0-9]+);|([a-z]+);)?/g, (whole, hex?: string, decimal?: string, name?: string) => {
    const point = hex !== undefined ? Number.parseInt(hex, 16) : Number(decimal);
    const character = name !== undefined ? XML_ENTITIES.get(name) : point <= 0x10ffff ? String.fromCodePoint(point) : undefined;
    if (character === undefined || !XML_CHARACTER.test(character)) {
      invalid.push(whole);
      return "";
    }
    return character;
  });
  return invalid.length === 0 ? plain : null;
}
