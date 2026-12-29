import { deflateRawSync } from "node:zlib";

/**
 * Builds small documents for the tests: ZIP archives, the Office and
 * OpenDocument files made of them, compound files and PDFs. Each is only
 * as much as telling its format apart needs, not as an application writes
 * it: Workers AI is faked in the tests.
 */

const encoder = new TextEncoder();

/** One file in a ZIP archive. */
export interface ZipEntry {
  readonly name: string;
  readonly data: Uint8Array | string;
  /** Stored rather than deflated. */
  readonly stored?: boolean;
  /** The uncompressed size the archive claims, if it isn't the real one, as a zip bomb's can be. */
  readonly claimedSize?: number;
  /** Marked as encrypted, as a password-protected ZIP's entries are. */
  readonly encrypted?: boolean;
}

const CRC_TABLE = Array.from({ length: 256 }, (_, n) => {
  let c = n;
  for (let k = 0; k < 8; k++) {
    c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  }
  return c >>> 0;
});

function crc32(bytes: Uint8Array): number {
  let c = 0xffffffff;
  for (const b of bytes) {
    c = (CRC_TABLE[(c ^ b) & 0xff] ?? 0) ^ (c >>> 8);
  }
  return (c ^ 0xffffffff) >>> 0;
}

function bytesOf(data: Uint8Array | string): Uint8Array {
  return typeof data === "string" ? encoder.encode(data) : data;
}

/** A ZIP archive of `entries`, in order. */
export function zip(entries: readonly ZipEntry[]): Uint8Array<ArrayBuffer> {
  const locals: Uint8Array[] = [];
  const centrals: Uint8Array[] = [];
  let offset = 0;
  for (const entry of entries) {
    const name = encoder.encode(entry.name);
    const raw = bytesOf(entry.data);
    const data = entry.stored === true ? raw : deflateRawSync(raw);
    const method = entry.stored === true ? 0 : 8;
    const flags = entry.encrypted === true ? 1 : 0;
    const size = entry.claimedSize ?? raw.length;
    const crc = crc32(raw);
    const local = new Uint8Array(30 + name.length);
    const l = new DataView(local.buffer);
    l.setUint32(0, 0x04034b50, true);
    l.setUint16(4, 20, true);
    l.setUint16(6, flags, true);
    l.setUint16(8, method, true);
    l.setUint32(14, crc, true);
    l.setUint32(18, data.length, true);
    l.setUint32(22, size, true);
    l.setUint16(26, name.length, true);
    local.set(name, 30);
    const central = new Uint8Array(46 + name.length);
    const c = new DataView(central.buffer);
    c.setUint32(0, 0x02014b50, true);
    c.setUint16(4, 20, true);
    c.setUint16(6, 20, true);
    c.setUint16(8, flags, true);
    c.setUint16(10, method, true);
    c.setUint32(16, crc, true);
    c.setUint32(20, data.length, true);
    c.setUint32(24, size, true);
    c.setUint16(28, name.length, true);
    c.setUint32(42, offset, true);
    central.set(name, 46);
    locals.push(local, data);
    centrals.push(central);
    offset += local.length + data.length;
  }
  const directorySize = centrals.reduce((n, c) => n + c.length, 0);
  const end = new Uint8Array(22);
  const e = new DataView(end.buffer);
  e.setUint32(0, 0x06054b50, true);
  e.setUint16(8, entries.length, true);
  e.setUint16(10, entries.length, true);
  e.setUint32(12, directorySize, true);
  e.setUint32(16, offset, true);
  return concat([...locals, ...centrals, end]);
}

function concat(parts: readonly Uint8Array[]): Uint8Array<ArrayBuffer> {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let at = 0;
  for (const part of parts) {
    out.set(part, at);
    at += part.length;
  }
  return out;
}

/** Escapes text for XML. */
export function xmlText(text: string): string {
  return text.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");
}

const W = 'xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"';
const R = 'xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"';

function contentTypes(main: { readonly part: string; readonly type: string }, others: readonly { part: string; type: string }[] = []): string {
  return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Override PartName="/${main.part}" ContentType="${main.type}"/>${others.map((o) => `<Override PartName="/${o.part}" ContentType="${o.type}"/>`).join("")}</Types>`;
}

function rels(relationships: readonly { id: string; type: string; target: string }[]): string {
  return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">${relationships
    .map((r) => `<Relationship Id="${r.id}" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/${r.type}" Target="${r.target}"/>`)
    .join("")}</Relationships>`;
}

/** Core properties, which the logs must never show. */
function core(title: string, author: string): string {
  return `<?xml version="1.0" encoding="UTF-8"?><cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>${xmlText(title)}</dc:title><dc:creator>${xmlText(author)}</dc:creator></cp:coreProperties>`;
}

/** What a Word document holds. Body paragraphs are WordprocessingML, as {@link wordParagraph} makes them. */
export interface WordContent {
  readonly body: string;
  readonly headers?: readonly string[];
  readonly footers?: readonly string[];
  readonly footnotes?: readonly string[];
  readonly endnotes?: readonly string[];
  readonly comments?: readonly { readonly author: string; readonly text: string }[];
  readonly macros?: boolean;
  readonly title?: string;
  readonly author?: string;
  /** The styles part's styles, as WordprocessingML. */
  readonly styles?: string;
  /** Anything else to add to the archive. */
  readonly extra?: readonly ZipEntry[];
}

/** A paragraph of plain runs, as WordprocessingML. */
export function wordParagraph(...runs: readonly string[]): string {
  return `<w:p>${runs.map((r) => `<w:r><w:t xml:space="preserve">${xmlText(r)}</w:t></w:r>`).join("")}</w:p>`;
}

/** A Word document (.docx, or .docm with `macros`). */
export function docx(content: WordContent): Uint8Array<ArrayBuffer> {
  const mainType =
    content.macros === true
      ? "application/vnd.ms-word.document.macroEnabled.main+xml"
      : "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml";
  const part = (root: string, inner: string): string => `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:${root} ${W} ${R}>${inner}</w:${root}>`;
  const entries: ZipEntry[] = [
    { name: "[Content_Types].xml", data: contentTypes({ part: "word/document.xml", type: mainType }) },
    { name: "_rels/.rels", data: rels([{ id: "rId1", type: "officeDocument", target: "word/document.xml" }]) },
    { name: "docProps/core.xml", data: core(content.title ?? "", content.author ?? "") },
    { name: "word/document.xml", data: part("document", `<w:body>${content.body}<w:sectPr/></w:body>`) },
  ];
  (content.headers ?? []).forEach((h, i) => entries.push({ name: `word/header${String(i + 1)}.xml`, data: part("hdr", wordParagraph(h)) }));
  (content.footers ?? []).forEach((f, i) => entries.push({ name: `word/footer${String(i + 1)}.xml`, data: part("ftr", wordParagraph(f)) }));
  if (content.footnotes !== undefined) {
    const notes = content.footnotes.map((n, i) => `<w:footnote w:id="${String(i + 1)}">${wordParagraph(n)}</w:footnote>`).join("");
    entries.push({
      name: "word/footnotes.xml",
      data: part("footnotes", `<w:footnote w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:footnote>${notes}`),
    });
  }
  if (content.endnotes !== undefined) {
    const notes = content.endnotes.map((n, i) => `<w:endnote w:id="${String(i + 1)}">${wordParagraph(n)}</w:endnote>`).join("");
    entries.push({ name: "word/endnotes.xml", data: part("endnotes", notes) });
  }
  if (content.comments !== undefined) {
    const comments = content.comments.map((c, i) => `<w:comment w:id="${String(i)}" w:author="${xmlText(c.author)}">${wordParagraph(c.text)}</w:comment>`).join("");
    entries.push({ name: "word/comments.xml", data: part("comments", comments) });
  }
  if (content.styles !== undefined) {
    entries.push({ name: "word/styles.xml", data: part("styles", content.styles) });
  }
  const related = entries
    .map((e) => /^word\/(header|footer|footnotes|endnotes|comments|styles)\d*\.xml$/.exec(e.name))
    .filter((m) => m !== null)
    .map((m, i) => ({ id: `rId${String(i + 1)}`, type: m[1] ?? "", target: m[0].slice("word/".length) }));
  entries.push({ name: "word/_rels/document.xml.rels", data: rels(related) });
  if (content.macros === true) {
    entries.push({ name: "word/vbaProject.bin", data: new Uint8Array([0xd0, 0xcf, 0x11, 0xe0, 1, 2, 3]) });
  }
  return zip([...entries, ...(content.extra ?? [])]);
}

/** A cell, as an Excel sheet holds it. */
export type Cell =
  | { readonly ref: string; readonly string: string }
  | { readonly ref: string; readonly number: number; readonly style?: number }
  | { readonly ref: string; readonly formula: string; readonly value?: string }
  | { readonly ref: string; readonly bool: boolean }
  | { readonly ref: string; readonly inline: string };

/** A sheet of an Excel workbook. */
export interface Sheet {
  readonly name: string;
  readonly cells: readonly Cell[];
  readonly state?: "hidden" | "veryHidden";
  readonly hiddenRows?: readonly number[];
}

/**
 * An Excel workbook (.xlsx, or .xlsm with `macros`). Its styles are: 0
 * General, 1 a date (format 14), 2 two decimals (format 2), 3 a percentage
 * with two decimals (format 10), 4 a custom date and time format.
 */
export function xlsx(sheets: readonly Sheet[], options: { readonly macros?: boolean; readonly date1904?: boolean } = {}): Uint8Array<ArrayBuffer> {
  const strings: string[] = [];
  const indexOf = (s: string): number => {
    const at = strings.indexOf(s);
    if (at >= 0) {
      return at;
    }
    strings.push(s);
    return strings.length - 1;
  };
  const NS = 'xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"';
  const sheetXml = sheets.map((sheet) => {
    const rows = new Map<number, Cell[]>();
    for (const cell of sheet.cells) {
      const row = Number(/\d+$/.exec(cell.ref)?.[0]);
      rows.set(row, [...(rows.get(row) ?? []), cell]);
    }
    const body = [...rows.entries()]
      .sort(([a], [b]) => a - b)
      .map(([n, cells]) => {
        const xml = cells
          .map((c) => {
            if ("string" in c) {
              return `<c r="${c.ref}" t="s"><v>${String(indexOf(c.string))}</v></c>`;
            }
            if ("number" in c) {
              return `<c r="${c.ref}"${c.style === undefined ? "" : ` s="${String(c.style)}"`}><v>${String(c.number)}</v></c>`;
            }
            if ("formula" in c) {
              return `<c r="${c.ref}"${c.value === undefined ? "" : ' t="str"'}><f>${xmlText(c.formula)}</f>${c.value === undefined ? "" : `<v>${xmlText(c.value)}</v>`}</c>`;
            }
            if ("bool" in c) {
              return `<c r="${c.ref}" t="b"><v>${c.bool ? "1" : "0"}</v></c>`;
            }
            return `<c r="${c.ref}" t="inlineStr"><is><t>${xmlText(c.inline)}</t></is></c>`;
          })
          .join("");
        return `<row r="${String(n)}"${sheet.hiddenRows?.includes(n) === true ? ' hidden="1"' : ""}>${xml}</row>`;
      })
      .join("");
    return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet ${NS}><sheetData>${body}</sheetData></worksheet>`;
  });
  const mainType =
    options.macros === true ? "application/vnd.ms-excel.sheet.macroEnabled.main+xml" : "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml";
  const workbook = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><workbook ${NS} ${R}>${options.date1904 === true ? '<workbookPr date1904="1"/>' : ""}<sheets>${sheets
    .map((s, i) => `<sheet name="${xmlText(s.name)}" sheetId="${String(i + 1)}"${s.state === undefined ? "" : ` state="${s.state}"`} r:id="rId${String(i + 1)}"/>`)
    .join("")}</sheets></workbook>`;
  const styles = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><styleSheet ${NS}><numFmts count="1"><numFmt numFmtId="164" formatCode="yyyy\\-mm\\-dd\\ hh:mm"/></numFmts><cellStyleXfs count="1"><xf numFmtId="0"/></cellStyleXfs><cellXfs count="5"><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="2"/><xf numFmtId="10"/><xf numFmtId="164"/></cellXfs></styleSheet>`;
  const shared = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><sst ${NS}>${strings.map((s) => `<si><t xml:space="preserve">${xmlText(s)}</t></si>`).join("")}</sst>`;
  return zip([
    { name: "[Content_Types].xml", data: contentTypes({ part: "xl/workbook.xml", type: mainType }) },
    { name: "_rels/.rels", data: rels([{ id: "rId1", type: "officeDocument", target: "xl/workbook.xml" }]) },
    { name: "xl/workbook.xml", data: workbook },
    {
      name: "xl/_rels/workbook.xml.rels",
      data: rels([
        ...sheets.map((_, i) => ({ id: `rId${String(i + 1)}`, type: "worksheet", target: `worksheets/sheet${String(i + 1)}.xml` })),
        { id: "rIdS", type: "sharedStrings", target: "sharedStrings.xml" },
        { id: "rIdT", type: "styles", target: "styles.xml" },
      ]),
    },
    ...sheetXml.map((data, i) => ({ name: `xl/worksheets/sheet${String(i + 1)}.xml`, data })),
    { name: "xl/sharedStrings.xml", data: shared },
    { name: "xl/styles.xml", data: styles },
  ]);
}

/** A slide of a PowerPoint presentation: its shapes' paragraphs, and its notes. */
export interface Slide {
  readonly paragraphs: readonly string[];
  readonly notes?: string;
  readonly hidden?: boolean;
}

/** A PowerPoint presentation (.pptx, or .pptm with `macros`). */
export function pptx(slides: readonly Slide[], options: { readonly macros?: boolean } = {}): Uint8Array<ArrayBuffer> {
  const NS =
    'xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" ' + R;
  const shape = (paragraphs: readonly string[], placeholder?: string): string =>
    `<p:sp><p:nvSpPr><p:cNvPr id="2" name="Text"/><p:cNvSpPr/><p:nvPr>${placeholder === undefined ? "" : `<p:ph type="${placeholder}"/>`}</p:nvPr></p:nvSpPr><p:txBody>${paragraphs
      .map((p) => `<a:p><a:r><a:t>${xmlText(p)}</a:t></a:r></a:p>`)
      .join("")}</p:txBody></p:sp>`;
  const entries: ZipEntry[] = [];
  slides.forEach((slide, i) => {
    const n = String(i + 1);
    entries.push({
      name: `ppt/slides/slide${n}.xml`,
      data: `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><p:sld ${NS}${slide.hidden === true ? ' show="0"' : ""}><p:cSld><p:spTree>${shape(slide.paragraphs)}${shape([n], "sldNum")}</p:spTree></p:cSld></p:sld>`,
    });
    if (slide.notes !== undefined) {
      entries.push(
        {
          name: `ppt/slides/_rels/slide${n}.xml.rels`,
          data: rels([{ id: "rId2", type: "notesSlide", target: `../notesSlides/notesSlide${n}.xml` }]),
        },
        {
          name: `ppt/notesSlides/notesSlide${n}.xml`,
          data: `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><p:notes ${NS}><p:cSld><p:spTree>${shape([], "sldImg")}${shape([slide.notes], "body")}${shape([n], "sldNum")}</p:spTree></p:cSld></p:notes>`,
        },
      );
    }
  });
  const mainType =
    options.macros === true
      ? "application/vnd.ms-powerpoint.presentation.macroEnabled.main+xml"
      : "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml";
  // Listed in reverse in the archive, so the order must come from the presentation.
  return zip([
    { name: "[Content_Types].xml", data: contentTypes({ part: "ppt/presentation.xml", type: mainType }) },
    { name: "_rels/.rels", data: rels([{ id: "rId1", type: "officeDocument", target: "ppt/presentation.xml" }]) },
    {
      name: "ppt/presentation.xml",
      data: `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><p:presentation ${NS}><p:sldIdLst>${slides
        .map((_, i) => `<p:sldId r:id="rId${String(i + 1)}" id="${String(256 + i)}"/>`)
        .join("")}</p:sldIdLst></p:presentation>`,
    },
    {
      name: "ppt/_rels/presentation.xml.rels",
      data: rels(slides.map((_, i) => ({ id: `rId${String(i + 1)}`, type: "slide", target: `slides/slide${String(i + 1)}.xml` }))),
    },
    ...entries.reverse(),
  ]);
}

/** A page of a PDF: lines of text, or none, as a scanned page has. */
export type PdfPage = readonly string[];

/** Escapes text for a PDF string. */
function pdfString(text: string): string {
  return `(${text.replaceAll("\\", "\\\\").replaceAll("(", "\\(").replaceAll(")", "\\)")})`;
}

/**
 * A PDF of `pages`, in Helvetica, with `title` and `author` in its
 * information dictionary. With `encrypted`, it claims to be protected by a
 * password, which no password opens. With `contents`, a page's content
 * stream is that, deflated, as a hostile page's can be.
 */
export function pdf(
  pages: readonly PdfPage[],
  options: { readonly title?: string; readonly author?: string; readonly encrypted?: boolean; readonly contents?: Uint8Array } = {},
): Uint8Array<ArrayBuffer> {
  const objects: (string | Uint8Array)[] = [];
  const add = (body: string | Uint8Array): number => {
    objects.push(body);
    return objects.length;
  };
  const catalog = add("");
  const tree = add("");
  const font = add("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>");
  const kids: number[] = [];
  for (const lines of pages) {
    // Every line on the page, which PDF.js leaves out text beyond.
    const spacing = Math.min(16, 700 / Math.max(1, lines.length));
    const ops = lines.map((line, i) => `BT /F1 12 Tf 72 ${(740 - i * spacing).toFixed(2)} Td ${pdfString(line)} Tj ET`).join("\n");
    const stream =
      options.contents === undefined
        ? `<< /Length ${String(ops.length)} >>\nstream\n${ops}\nendstream`
        : concat([
            encoder.encode(`<< /Length ${String(deflateSync(options.contents).length)} /Filter /FlateDecode >>\nstream\n`),
            deflateSync(options.contents),
            encoder.encode("\nendstream"),
          ]);
    const content = add(stream);
    kids.push(add(`<< /Type /Page /Parent ${String(tree)} 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 ${String(font)} 0 R >> >> /Contents ${String(content)} 0 R >>`));
  }
  objects[catalog - 1] = `<< /Type /Catalog /Pages ${String(tree)} 0 R >>`;
  objects[tree - 1] = `<< /Type /Pages /Kids [${kids.map((k) => `${String(k)} 0 R`).join(" ")}] /Count ${String(kids.length)} >>`;
  const info = add(`<< /Title ${pdfString(options.title ?? "")} /Author ${pdfString(options.author ?? "")} >>`);
  const encrypt =
    options.encrypted === true
      ? add(`<< /Filter /Standard /V 1 /R 2 /Length 40 /P -4 /O <${"ab".repeat(32)}> /U <${"cd".repeat(32)}> >>`)
      : null;
  const parts: Uint8Array[] = [encoder.encode("%PDF-1.4\n")];
  const offsets: number[] = [];
  let at = parts[0]?.length ?? 0;
  objects.forEach((body, i) => {
    offsets.push(at);
    const bytes = concat([encoder.encode(`${String(i + 1)} 0 obj\n`), bytesOf(body), encoder.encode("\nendobj\n")]);
    parts.push(bytes);
    at += bytes.length;
  });
  const xref = `xref\n0 ${String(objects.length + 1)}\n0000000000 65535 f \n${offsets.map((o) => `${String(o).padStart(10, "0")} 00000 n \n`).join("")}`;
  const trailer = `trailer\n<< /Size ${String(objects.length + 1)} /Root ${String(catalog)} 0 R /Info ${String(info)} 0 R${
    encrypt === null ? "" : ` /Encrypt ${String(encrypt)} 0 R /ID [<${"01".repeat(16)}> <${"01".repeat(16)}>]`
  } >>\nstartxref\n${String(at)}\n%%EOF\n`;
  parts.push(encoder.encode(xref + trailer));
  return concat(parts);
}

function deflateSync(bytes: Uint8Array): Uint8Array {
  // A zlib stream, which /FlateDecode is: a header, the raw deflate, and an Adler-32.
  const raw = deflateRawSync(bytes);
  let a = 1;
  let b = 0;
  for (const byte of bytes) {
    a = (a + byte) % 65521;
    b = (b + a) % 65521;
  }
  const out = new Uint8Array(raw.length + 6);
  out.set([0x78, 0x9c]);
  out.set(raw, 2);
  new DataView(out.buffer).setUint32(raw.length + 2, ((b << 16) | a) >>> 0);
  return out;
}

/**
 * An old-format Office file, or a password-protected new one, as a compound
 * file of 512-byte sectors holding one stream named `stream`, such as
 * "WordDocument", "Workbook", "PowerPoint Document" or "EncryptedPackage".
 * With `embedded`, a storage beside it holds a stream of that name, as a
 * document embedded in the file is held.
 */
export function compoundFile(stream: string, embedded?: string): Uint8Array<ArrayBuffer> {
  const sector = 512;
  // The header, then sector 0, the FAT; sector 1, the directory; and
  // sector 2, the stream's data.
  const out = new Uint8Array(sector * 4);
  const v = new DataView(out.buffer);
  out.set([0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1]);
  v.setUint16(0x18, 0x3e, true);
  v.setUint16(0x1a, 3, true);
  v.setUint16(0x1c, 0xfffe, true);
  v.setUint16(0x1e, 9, true);
  v.setUint16(0x20, 6, true);
  v.setUint32(0x2c, 1, true);
  v.setUint32(0x30, 1, true);
  v.setUint32(0x38, 4096, true);
  v.setUint32(0x3c, 0xfffffffe, true);
  v.setUint32(0x44, 0xfffffffe, true);
  for (let i = 0; i < 109; i++) {
    v.setUint32(0x4c + i * 4, i === 0 ? 0 : 0xffffffff, true);
  }
  const fat = sector;
  for (let i = 0; i < 128; i++) {
    v.setUint32(fat + i * 4, 0xffffffff, true);
  }
  v.setUint32(fat, 0xfffffffd, true);
  v.setUint32(fat + 4, 0xfffffffe, true);
  v.setUint32(fat + 8, 0xfffffffe, true);
  const entry = (index: number, name: string, type: number, child: number, start: number, size: number): void => {
    const at = sector * 2 + index * 128;
    for (let i = 0; i < name.length; i++) {
      v.setUint16(at + i * 2, name.charCodeAt(i), true);
    }
    v.setUint16(at + 0x40, (name.length + 1) * 2, true);
    out[at + 0x42] = type;
    v.setUint32(at + 0x44, 0xffffffff, true);
    v.setUint32(at + 0x48, 0xffffffff, true);
    v.setUint32(at + 0x4c, child, true);
    v.setUint32(at + 0x74, start, true);
    v.setUint32(at + 0x78, size, true);
  };
  entry(0, "Root Entry", 5, 1, 0xfffffffe, 0);
  entry(1, stream, 2, 0xffffffff, 2, sector);
  if (embedded !== undefined) {
    // The root's child is the storage, and the stream is its right sibling.
    entry(0, "Root Entry", 5, 2, 0xfffffffe, 0);
    entry(2, "MBD0001", 1, 3, 0, 0);
    v.setUint32(sector * 2 + 2 * 128 + 0x48, 1, true);
    entry(3, embedded, 2, 0xffffffff, 2, sector);
  }
  return out;
}

/** An OpenDocument file of type `mimetype`, such as "application/vnd.oasis.opendocument.text", with `text` in its content. */
export function openDocument(mimetype: string, text: string): Uint8Array<ArrayBuffer> {
  return zip([
    { name: "mimetype", data: mimetype, stored: true },
    {
      name: "content.xml",
      data: `<?xml version="1.0" encoding="UTF-8"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:text><text:p>${xmlText(text)}</text:p></office:text></office:body></office:document-content>`,
    },
    { name: "META-INF/manifest.xml", data: '<?xml version="1.0" encoding="UTF-8"?><manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"/>' },
  ]);
}
