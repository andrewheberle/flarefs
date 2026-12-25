import { describe, expect, it } from "vitest";
import { formatNumber } from "../src/mcp/documents/excel";
import sandbox from "../src/mcp/documents/sandbox";
import { wordText } from "../src/mcp/documents/word";
import { ZipArchive, ZipError } from "../src/mcp/documents/zip";
import { EXTRACTION_VERSION, MAX_DOCUMENT_BYTES, MAX_EXTRACTED_CHARS, MAX_UNZIPPED_BYTES, extractDocument, type Extraction } from "../src/mcp/documents/extract";
import { part } from "../src/mcp/documents/parts";
import { compoundFile, docx, pdf, pptx, wordParagraph, xlsx, zip } from "./documents";

/** The entries of the archive `bytes`, each read whole. */
function entriesOf(bytes: Uint8Array): { name: string; data: Uint8Array }[] {
  const archive = new ZipArchive(bytes, MAX_UNZIPPED_BYTES);
  return [...archive.entries.keys()].map((name) => ({ name, data: archive.read(name) ?? new Uint8Array() }));
}

/** The extraction, which must be a document's. */
function documentOf(extraction: Extraction): Extract<Extraction, { kind: "document" }> {
  if (extraction.kind !== "document") {
    throw new Error(`expected a document, got ${JSON.stringify(extraction)}`);
  }
  return extraction;
}

describe("taking the text out of a Word document", () => {
  it("gives its body's paragraphs, a line each, with the extraction's version", async () => {
    const got = documentOf(await extractDocument(docx({ body: wordParagraph("Hello, ", "FlareFS.") + wordParagraph("Second line.") })));
    expect(got.version).toBe(EXTRACTION_VERSION);
    expect(got.format).toBe("docx");
    expect(got.parts).toEqual([{ kind: "body", number: null, name: null, text: "Hello, FlareFS.\nSecond line.", hidden: false, empty: null }]);
  });

  it("gives its headers, footers, footnotes and comments as parts of their own, after the body", async () => {
    const got = documentOf(
      await extractDocument(
        docx({
          body: wordParagraph("Body."),
          headers: ["First header"],
          footers: ["Page footer"],
          footnotes: ["A footnote."],
          comments: [{ author: "Alice", text: "Check this." }],
        }),
      ),
    );
    expect(got.parts.map((p) => [p.kind, p.number, p.text])).toEqual([
      ["body", null, "Body."],
      ["header", 1, "First header"],
      ["footer", 1, "Page footer"],
      ["footnotes", null, "[1] A footnote."],
      ["comments", null, "Comment by Alice: Check this."],
    ]);
  });

  it("labels text the file marks hidden, and tracked deletions", async () => {
    const body =
      '<w:p><w:r><w:t>Shown </w:t></w:r><w:r><w:rPr><w:vanish/></w:rPr><w:t>secret</w:t></w:r>' +
      '<w:r><w:rPr><w:vanish w:val="0"/></w:rPr><w:t> also shown</w:t></w:r>' +
      '<w:del w:author="Bob"><w:r><w:delText> gone</w:delText></w:r></w:del></w:p>';
    const got = documentOf(await extractDocument(docx({ body })));
    expect(got.parts[0]?.text).toBe("Shown [hidden text: secret] also shown[deleted:  gone]");
  });

  it("gives a table's rows a line each, with tabs between cells", async () => {
    const cell = (text: string): string => `<w:tc>${wordParagraph(text)}</w:tc>`;
    const body = `<w:tbl><w:tr>${cell("Name")}${cell("Age")}</w:tr><w:tr>${cell("Alice")}${cell("42")}</w:tr></w:tbl>${wordParagraph("After.")}`;
    const got = documentOf(await extractDocument(docx({ body })));
    expect(got.parts[0]?.text).toBe("Name\tAge\nAlice\t42\nAfter.");
  });

  it("leaves out what an alternative's fallback repeats, and tab stops", async () => {
    const body =
      '<w:p><w:pPr><w:tabs><w:tab w:val="left" w:pos="720"/></w:tabs></w:pPr><w:r><w:t>Before</w:t></w:r></w:p>' +
      '<mc:AlternateContent><mc:Choice><w:p><w:r><w:t>In a text box</w:t></w:r></w:p></mc:Choice><mc:Fallback><w:p><w:r><w:t>In a text box</w:t></w:r></w:p></mc:Fallback></mc:AlternateContent>';
    const got = documentOf(await extractDocument(docx({ body })));
    expect(got.parts[0]?.text).toBe("Before\nIn a text box");
  });

  it("tells a macro-enabled document, without reading its macros", async () => {
    const got = documentOf(await extractDocument(docx({ body: wordParagraph("Macros."), macros: true })));
    expect(got.format).toBe("docm");
    expect(got.parts[0]?.text).toBe("Macros.");
  });

  it("says a document with no text has none", async () => {
    const got = documentOf(await extractDocument(docx({ body: "<w:p/>" })));
    expect(got.parts).toEqual([{ kind: "body", number: null, name: null, text: "", hidden: false, empty: "no-text" }]);
  });
});

describe("taking the text out of an Excel workbook", () => {
  it("gives each sheet, by number and name, a row a line, starting with its number, with tabs between cells from column A", async () => {
    const got = documentOf(
      await extractDocument(
        xlsx([
          { name: "People", cells: [{ ref: "A1", string: "Name" }, { ref: "C1", string: "Age" }, { ref: "A2", inline: "Alice" }, { ref: "C2", number: 42 }] },
          { name: "Empty", cells: [] },
        ]),
      ),
    );
    expect(got.format).toBe("xlsx");
    expect(got.count).toBe(2);
    expect(got.parts).toEqual([
      { kind: "sheet", number: 1, name: "People", text: "1\tName\t\tAge\n2\tAlice\t\t42", hidden: false, empty: null },
      { kind: "sheet", number: 2, name: "Empty", text: "", hidden: false, empty: "no-text" },
    ]);
  });

  it("gives values as a person would see them, and the formula where no value was saved", async () => {
    const got = documentOf(
      await extractDocument(
        xlsx([
          {
            name: "Values",
            cells: [
              { ref: "A1", number: 45366, style: 1 },
              { ref: "B1", number: 3.14159, style: 2 },
              { ref: "C1", number: 0.125, style: 3 },
              { ref: "D1", number: 45366.5, style: 4 },
              { ref: "E1", number: 0.1 + 0.2 },
              { ref: "F1", bool: true },
              { ref: "G1", formula: "SUM(A2:A3)" },
              { ref: "H1", formula: "UPPER(\"a\")", value: "A" },
            ],
          },
        ]),
      ),
    );
    expect(got.parts[0]?.text).toBe("1\t2024-03-15\t3.14\t12.50%\t2024-03-15 12:00\t0.3\tTRUE\t=SUM(A2:A3)\tA");
  });

  it("counts dates from 1904 when the workbook says so", async () => {
    const got = documentOf(await extractDocument(xlsx([{ name: "S", cells: [{ ref: "A1", number: 0, style: 1 }] }], { date1904: true })));
    expect(got.parts[0]?.text).toBe("1\t1904-01-01");
  });

  it("marks the sheets and rows the file marks hidden", async () => {
    const got = documentOf(
      await extractDocument(
        xlsx(
          [
            { name: "Shown", cells: [{ ref: "A1", string: "a" }, { ref: "A2", string: "b" }], hiddenRows: [2] },
            { name: "Hidden", cells: [{ ref: "A1", string: "c" }], state: "hidden" },
            { name: "Very hidden", cells: [{ ref: "A1", string: "d" }], state: "veryHidden" },
          ],
          { macros: true },
        ),
      ),
    );
    expect(got.format).toBe("xlsm");
    expect(got.parts.map((p) => [p.name, p.hidden, p.text])).toEqual([
      ["Shown", false, "1\ta\n2 (hidden row)\tb"],
      ["Hidden", true, "1\tc"],
      ["Very hidden", true, "1\td"],
    ]);
  });
});

describe("formatting a number as Excel shows it", () => {
  it.each([
    { value: 1234.5, code: "General", want: "1234.5" },
    { value: 1234567.891, code: "#,##0.00", want: "1,234,567.89" },
    { value: 1234.5, code: '"$"#,##0.00', want: "$1,234.50" },
    { value: 1234.5, code: "[$€-407] #,##0.00", want: "€ 1,234.50" },
    { value: -3, code: "0.0;(0.0)", want: "(3.0)" },
    { value: -3, code: "0.0", want: "-3.0" },
    { value: 0.5, code: "0%", want: "50%" },
    { value: 12345, code: "0.00E+00", want: "1.23E+04" },
    { value: 0.000123, code: "0.0E+00", want: "1.2E-04" },
    { value: 45366, code: "d mmm yyyy", want: "2024-03-15" },
    { value: 45366, code: "mmm-yy", want: "2024-03" },
    { value: 0.75, code: "h:mm AM/PM", want: "18:00" },
    { value: 0.5 / 24, code: "mm:ss", want: "30:00" },
    { value: 1.5, code: "[h]:mm:ss", want: "36:00:00" },
    { value: 7, code: '0 "days"', want: "7 days" },
    { value: 42, code: "[Red]0", want: "42" },
    { value: 12, code: '0"%"', want: "12%" },
    { value: 12, code: "0\\%", want: "12%" },
    { value: 12, code: "00000", want: "00012" },
    { value: 1234, code: "#,##0000", want: "1,234" },
    { value: 0.5, code: "#.00", want: ".50" },
    { value: 0.05, code: "00.0%", want: "05.0%" },
  ])("formats $value as $code", ({ value, code, want }) => {
    expect(formatNumber(value, code, false)).toBe(want);
  });
});

describe("taking the text out of a PowerPoint presentation", () => {
  it("gives each slide in the presentation's order, then its notes, without slide numbers", async () => {
    const got = documentOf(
      await extractDocument(
        pptx([{ paragraphs: ["Title", "First point"], notes: "Say hello." }, { paragraphs: [] }, { paragraphs: ["Secret plan"], hidden: true }]),
      ),
    );
    expect(got.format).toBe("pptx");
    expect(got.count).toBe(3);
    expect(got.parts).toEqual([
      { kind: "slide", number: 1, name: null, text: "Title\nFirst point", hidden: false, empty: null },
      { kind: "notes", number: 1, name: null, text: "Say hello.", hidden: false, empty: null },
      { kind: "slide", number: 2, name: null, text: "", hidden: false, empty: "no-text" },
      { kind: "slide", number: 3, name: null, text: "Secret plan", hidden: true, empty: null },
    ]);
  });

  it("tells a macro-enabled presentation", async () => {
    const got = documentOf(await extractDocument(pptx([{ paragraphs: ["Hi"] }], { macros: true })));
    expect(got.format).toBe("pptm");
  });
});

describe("taking the text out of a PDF", () => {
  it("gives each page, a line a line, and says which have no text", async () => {
    const got = documentOf(await extractDocument(pdf([["First page", "second line"], [], ["Third page"]])));
    expect(got.format).toBe("pdf");
    expect(got.count).toBe(3);
    expect(got.parts).toEqual([
      { kind: "page", number: 1, name: null, text: "First page\nsecond line", hidden: false, empty: null },
      { kind: "page", number: 2, name: null, text: "", hidden: false, empty: "no-text" },
      { kind: "page", number: 3, name: null, text: "Third page", hidden: false, empty: null },
    ]);
  });

  it("starts at the page asked for, and stops after the page that takes it past the characters asked for", async () => {
    const pages = Array.from({ length: 10 }, (_, i) => [`Page ${String(i + 1)} `.padEnd(40, "x")]);
    const got = documentOf(await extractDocument(pdf(pages), { fromPage: 4, maxChars: 100 }));
    expect(got.count).toBe(10);
    expect(got.parts.map((p) => p.number)).toEqual([4, 5, 6]);
  });

  it.each([
    { name: "protected by a password", bytes: (): Uint8Array => pdf([["Secret"]], { encrypted: true }), reason: "encrypted" },
    { name: "cut off", bytes: (): Uint8Array => pdf([["Hello"]]).subarray(0, 60), reason: "damaged" },
    { name: "random bytes after its header", bytes: (): Uint8Array => new Uint8Array([...new TextEncoder().encode("%PDF-1.7\n"), ...crypto.getRandomValues(new Uint8Array(2000))]), reason: "damaged" },
  ])("refuses a PDF $name", async ({ bytes, reason }) => {
    expect(await extractDocument(bytes())).toMatchObject({ kind: "refused", reason });
  });
});

describe("refusing what isn't a document it can read", () => {
  it.each([
    { name: "a Word 97-2003 document", stream: "WordDocument", reason: "older-format", format: "a Word 97-2003 document (.doc)", newer: ".docx" },
    { name: "an Excel 97-2003 workbook", stream: "Workbook", reason: "older-format", format: "an Excel 97-2003 workbook (.xls)", newer: ".xlsx" },
    { name: "a PowerPoint 97-2003 presentation", stream: "PowerPoint Document", reason: "older-format", format: "a PowerPoint 97-2003 presentation (.ppt)", newer: ".pptx" },
    { name: "an Office document protected by a password", stream: "EncryptedPackage", reason: "encrypted", format: "an Office document", newer: null },
    { name: "another compound file", stream: "__substg1.0_0037001F", reason: "not-a-document", format: "a compound file (application/x-ole-storage)", newer: null },
  ])("tells $name by its streams", async ({ stream, reason, format, newer }) => {
    expect(await extractDocument(compoundFile(stream))).toEqual({ kind: "refused", reason, format, newer });
  });

  it("refuses a damaged compound file", async () => {
    const bytes = compoundFile("WordDocument");
    // Point the directory past the file's end.
    new DataView(bytes.buffer).setUint32(0x30, 999, true);
    expect(await extractDocument(bytes)).toMatchObject({ kind: "refused", reason: "damaged" });
  });

  it.each([
    { name: "a ZIP archive", entries: [{ name: "notes.txt", data: "hello" }] },
    {
      name: "an OpenDocument text",
      entries: [
        { name: "mimetype", data: "application/vnd.oasis.opendocument.text", stored: true },
        { name: "content.xml", data: "<office:document-content/>" },
      ],
    },
  ])("refuses $name as not a document", async ({ entries }) => {
    expect(await extractDocument(zip(entries))).toMatchObject({ kind: "refused", reason: "not-a-document" });
  });

  it("refuses a ZIP archive whose entries are encrypted", async () => {
    const encrypted = zip([
      { name: "[Content_Types].xml", data: '<Types><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>', encrypted: true },
    ]);
    expect(await extractDocument(encrypted)).toMatchObject({ kind: "refused", reason: "encrypted" });
  });

  it.each([
    { name: "cut off", bytes: (): Uint8Array => docx({ body: wordParagraph("x") }).subarray(0, 200) },
    { name: "with a part that isn't XML", bytes: (): Uint8Array => docx({ body: '<w:p><w:r><w:t a="unclosed>' }) },
  ])("refuses an Office document $name as damaged", async ({ bytes }) => {
    expect(await extractDocument(bytes())).toMatchObject({ kind: "refused", reason: "damaged" });
  });

  it("refuses a file over 5 MiB", async () => {
    const bytes = new Uint8Array(MAX_DOCUMENT_BYTES + 1);
    bytes.set(new TextEncoder().encode("%PDF-1.7"));
    expect(await extractDocument(bytes)).toMatchObject({ kind: "refused", reason: "too-large" });
  });

  it("refuses parts over 16 MiB unzipped by the sizes they claim, without inflating them", async () => {
    const body = wordParagraph("x".repeat(1000));
    const big = docx({ body: body.repeat(Math.ceil((MAX_UNZIPPED_BYTES + 1) / body.length)) });
    expect(big.length).toBeLessThan(MAX_DOCUMENT_BYTES);
    expect(await extractDocument(big)).toMatchObject({ kind: "refused", reason: "too-large-unzipped" });
  });

  it("refuses a zip bomb, whose parts claim to be small, within a second", async () => {
    const bomb = new Uint8Array(64 * 1024 * 1024).fill(0x61);
    const bytes = zip([
      {
        name: "[Content_Types].xml",
        data: '<Types><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>',
      },
      { name: "word/document.xml", data: bomb, claimedSize: 100 },
    ]);
    expect(bytes.length).toBeLessThan(MAX_DOCUMENT_BYTES);
    const began = performance.now();
    expect(await extractDocument(bytes)).toMatchObject({ kind: "refused", reason: "too-large-unzipped" });
    expect(performance.now() - began).toBeLessThan(1000);
  });

  it("refuses what isn't a PDF, an Office document or a compound file", async () => {
    expect(await extractDocument(new TextEncoder().encode("plain text"))).toMatchObject({ kind: "refused", reason: "not-a-document" });
  });
});

describe("reading a ZIP archive within a budget", () => {
  it("refuses a stored entry larger than what's left of the budget, whatever size it claims", () => {
    const archive = new ZipArchive(zip([{ name: "a", data: "x".repeat(100), stored: true, claimedSize: 1 }]), 50);
    expect(() => archive.read("a")).toThrow(new ZipError("too-large-unzipped"));
  });
});

describe("the Dynamic Worker's entry point", () => {
  it.each([
    { name: "a page that isn't a number", query: "?fromPage=abc&maxChars=10" },
    { name: "a page of 0", query: "?fromPage=0" },
  ])("starts at the first page for $name", async ({ query }) => {
    const response = await sandbox.fetch(new Request(`https://documents.flarefs.invalid/extract${query}`, { method: "POST", body: pdf([["One"], ["Two"]]) }));
    const got = documentOf(await response.json<Extraction>());
    expect(got.parts[0]?.number).toBe(1);
  });
});

describe("reading the XML of Office parts", () => {
  it("reads CDATA, character references and comments, and never expands a DTD's entities", async () => {
    const body =
      '<!-- a comment with <w:t>no text</w:t> -->' +
      "<w:p><w:r><w:t><![CDATA[a<b]]></w:t></w:r><w:r><w:t> &#x41;&#66;&amp;&lt;&bogus;</w:t></w:r></w:p>";
    const got = documentOf(await extractDocument(docx({ body: body + wordParagraph("&lol;") })));
    expect(got.parts[0]?.text).toBe("a<b AB&<&bogus;\n&lol;");
    // A DOCTYPE with an internal subset, ahead of the part's root, whose entity stays as it's written.
    const doctype = '<!DOCTYPE w:document [<!ENTITY lol "lololol">]>';
    expect(wordText(`<?xml version="1.0"?>${doctype}<w:document><w:body><w:p><w:r><w:t>&lol;</w:t></w:r></w:p></w:body></w:document>`)).toBe("&lol;\n");
  });

  it.each([
    { name: "an unclosed comment", body: "<!-- never closed" },
    { name: "an unclosed CDATA section", body: "<w:p><w:r><w:t><![CDATA[never closed</w:t></w:r></w:p>" },
  ])("refuses a part with $name as damaged", async ({ body }) => {
    expect(await extractDocument(docx({ body }))).toMatchObject({ kind: "refused", reason: "damaged" });
  });
});

describe("taking the rest of a Word document's text out", () => {
  it("gives line breaks, tabs, non-breaking hyphens and moved-away text as a reader sees them, and endnotes", async () => {
    const body =
      '<w:p><w:r><w:t>One</w:t><w:br/><w:t>Two</w:t><w:tab/><w:t>Three</w:t><w:noBreakHyphen/><w:t>four</w:t></w:r></w:p>' +
      '<w:p><w:moveFrom><w:r><w:t>Moved</w:t></w:r></w:moveFrom></w:p>';
    const got = documentOf(await extractDocument(docx({ body, endnotes: ["An endnote."] })));
    expect(got.parts.map((p) => [p.kind, p.text])).toEqual([
      ["body", "One\nTwo\tThree-four\n[deleted: Moved]"],
      ["endnotes", "[1] An endnote."],
    ]);
  });

  it("orders headers by their number, so header10 comes after header2", async () => {
    const headers = Array.from({ length: 10 }, (_, i) => `Header ${String(i + 1)}`);
    const got = documentOf(await extractDocument(docx({ body: wordParagraph("x"), headers })));
    expect(got.parts.filter((p) => p.kind === "header").map((p) => p.text)).toEqual(headers);
  });
});

describe("taking the rest of a presentation's text out", () => {
  it("gives a table a row a line, with tabs between cells, line breaks, and leaves out what a fallback repeats", async () => {
    const NS = 'xmlns:a="a" xmlns:p="p" xmlns:r="r" xmlns:mc="mc"';
    const cell = (text: string): string => `<a:tc><a:txBody><a:p><a:r><a:t>${text}</a:t></a:r></a:p></a:txBody></a:tc>`;
    const slide = `<p:sld ${NS}><p:cSld><p:spTree>
      <p:graphicFrame><a:graphic><a:graphicData><a:tbl><a:tr>${cell("Name")}${cell("Age")}</a:tr><a:tr>${cell("Alice")}${cell("42")}</a:tr></a:tbl></a:graphicData></a:graphic></p:graphicFrame>
      <p:sp><p:txBody><a:p><a:r><a:t>Line one</a:t></a:r><a:br/><a:r><a:t>line two</a:t></a:r></a:p></p:txBody></p:sp>
      <mc:AlternateContent><mc:Choice><p:sp><p:txBody><a:p><a:r><a:t>Once</a:t></a:r></a:p></p:txBody></p:sp></mc:Choice><mc:Fallback><p:sp><p:txBody><a:p><a:r><a:t>Once</a:t></a:r></a:p></p:txBody></p:sp></mc:Fallback></mc:AlternateContent>
    </p:spTree></p:cSld></p:sld>`;
    const bytes = pptx([{ paragraphs: [] }]);
    const replaced = zip(entriesOf(bytes).map((e) => (e.name === "ppt/slides/slide1.xml" ? { name: e.name, data: slide } : e)));
    const got = documentOf(await extractDocument(replaced));
    expect(got.parts[0]?.text).toBe("Name\tAge\nAlice\t42\nLine one\nline two\nOnce");
  });
});

describe("taking the rest of a workbook's text out", () => {
  it("says a chart sheet has no cells", async () => {
    const bytes = xlsx([{ name: "Data", cells: [{ ref: "A1", string: "a" }] }]);
    const entries = entriesOf(bytes).map(({ name, data: raw }) => {
      let data = new TextDecoder().decode(raw);
      if (name === "xl/workbook.xml") {
        data = data.replace("</sheets>", '<sheet name="Chart1" sheetId="9" r:id="rIdC"/></sheets>');
      }
      if (name === "xl/_rels/workbook.xml.rels") {
        data = data.replace(
          "</Relationships>",
          '<Relationship Id="rIdC" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/chartsheet" Target="chartsheets/sheet1.xml"/></Relationships>',
        );
      }
      return { name, data };
    });
    const got = documentOf(await extractDocument(zip(entries)));
    expect(got.parts.at(-1)).toEqual({ kind: "sheet", number: 2, name: "Chart1", text: "", hidden: false, empty: "not-cells" });
  });
});

/** `bytes` with each entry's text changed by `change`, given the entry's name. */
function changed(bytes: Uint8Array, change: (name: string, text: string) => string | null): Uint8Array<ArrayBuffer> {
  return zip(
    entriesOf(bytes).flatMap(({ name, data }) => {
      const text = change(name, new TextDecoder().decode(data));
      return text === null ? [] : [{ name, data: text }];
    }),
  );
}

/** `text` as UTF-16 with a byte order mark, little-endian unless `big`. */
function utf16(text: string, big = false): Uint8Array {
  const out = new Uint8Array(2 + text.length * 2);
  const view = new DataView(out.buffer);
  view.setUint16(0, 0xfeff, !big);
  for (let i = 0; i < text.length; i++) {
    view.setUint16(2 + i * 2, text.charCodeAt(i), !big);
  }
  return out;
}

const WORD_TYPE = "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml";

describe("reading Office packages as the Open Packaging Conventions allow", () => {
  it("finds the main part through the package's relationships, by a default content type, wherever it is", async () => {
    const bytes = zip([
      {
        name: "[Content_Types].xml",
        data: `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="${WORD_TYPE}"/></Types>`,
      },
      {
        name: "_rels/.rels",
        data: '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="/document.xml"/></Relationships>',
      },
      { name: "document.xml", data: `<w:document xmlns:w="w"><w:body>${wordParagraph("At the root.")}</w:body></w:document>` },
    ]);
    expect(documentOf(await extractDocument(bytes)).parts[0]?.text).toBe("At the root.");
  });

  it.each([
    { name: "UTF-16 little-endian", big: false },
    { name: "UTF-16 big-endian", big: true },
  ])("reads parts in $name, by their byte order mark", async ({ big }) => {
    const bytes = docx({ body: wordParagraph("Café") });
    const entries = entriesOf(bytes).map(({ name, data }) =>
      name === "word/document.xml" || name === "[Content_Types].xml" ? { name, data: utf16(new TextDecoder().decode(data).replace('encoding="UTF-8"', 'encoding="UTF-16"'), big) } : { name, data },
    );
    expect(documentOf(await extractDocument(zip(entries))).parts[0]?.text).toBe("Café");
  });

  it.each([
    { name: "a main part the content types name", file: "word/document.xml" },
    { name: "a header its relationships name", file: "word/header1.xml" },
    { name: "a sheet the workbook names", file: "xl/worksheets/sheet1.xml" },
    { name: "a shared strings part", file: "xl/sharedStrings.xml" },
    { name: "a slide the presentation names", file: "ppt/slides/slide1.xml" },
  ])("refuses a document without $name as damaged", async ({ file }) => {
    const source = file.startsWith("word/")
      ? docx({ body: wordParagraph("x"), headers: ["Header"] })
      : file.startsWith("xl/")
        ? xlsx([{ name: "Data", cells: [{ ref: "A1", string: "a" }] }])
        : pptx([{ paragraphs: ["Slide"] }]);
    expect(await extractDocument(changed(source, (name, text) => (name === file ? null : text)))).toMatchObject({ kind: "refused", reason: "damaged" });
  });

  it("refuses a sheet whose relationship isn't there as damaged", async () => {
    const source = xlsx([{ name: "Data", cells: [{ ref: "A1", string: "a" }] }]);
    const bytes = changed(source, (name, text) => (name === "xl/workbook.xml" ? text.replace('r:id="rId1"', 'r:id="rId9"') : text));
    expect(await extractDocument(bytes)).toMatchObject({ kind: "refused", reason: "damaged" });
  });

  it("still reads parts that are there but empty", async () => {
    const got = documentOf(await extractDocument(docx({ body: "", headers: [""] })));
    expect(got.parts).toEqual([{ kind: "body", number: null, name: null, text: "", hidden: false, empty: "no-text" }]);
  });
});

describe("refusing XML that isn't whole", () => {
  it.each([
    { name: "ends with its elements open", xml: (body: string) => body.replace("</w:body></w:document>", "") },
    { name: "closes an element it didn't open", xml: (body: string) => body.replace("</w:body>", "</w:tbl></w:body>") },
  ])("refuses a part that $name as damaged", async ({ xml }) => {
    const bytes = changed(docx({ body: wordParagraph("Complete paragraph.") }), (name, text) => (name === "word/document.xml" ? xml(text) : text));
    expect(await extractDocument(bytes)).toMatchObject({ kind: "refused", reason: "damaged" });
  });
});

describe("tidying a part's text", () => {
  it("takes time in proportion to the text, however long its runs of spaces", () => {
    const spaces = " ".repeat(200_000);
    const began = performance.now();
    expect(part("body", `X${spaces}Y \n\n\n\nZ \t\n`).text).toBe(`X${spaces}Y\n\nZ`);
    expect(wordText(`<w:p><w:r><w:t xml:space="preserve">X${spaces}Y</w:t></w:r></w:p>`)).toBe(`X${spaces}Y\n`);
    expect(performance.now() - began).toBeLessThan(500);
  });
});

describe("reading a compound file's directory", () => {
  it("refuses one that is only a header as damaged", async () => {
    const header = compoundFile("WordDocument").slice(0, 512);
    const view = new DataView(header.buffer);
    view.setUint32(0x30, 0, true);
    expect(await extractDocument(header)).toMatchObject({ kind: "refused", reason: "damaged" });
  });
});

describe("taking hidden text out of Word as Word shows it", () => {
  const style = (type: string, id: string, inner: string, basedOn?: string): string =>
    `<w:style w:type="${type}" w:styleId="${id}">${basedOn === undefined ? "" : `<w:basedOn w:val="${basedOn}"/>`}${inner}</w:style>`;
  const run = (text: string, properties = ""): string => `<w:r>${properties === "" ? "" : `<w:rPr>${properties}</w:rPr>`}<w:t>${text}</w:t></w:r>`;
  const styles =
    style("paragraph", "Secret", "<w:rPr><w:vanish/></w:rPr>") +
    style("character", "Hid", "<w:rPr><w:vanish/></w:rPr>") +
    style("character", "HidToo", '<w:rPr><w:b/></w:rPr>', "Hid") +
    style("character", "Shown", '<w:rPr><w:vanish w:val="0"/></w:rPr>', "Hid");

  it("labels text hidden by its character style or paragraph style, through the styles they're based on", async () => {
    const body =
      `<w:p>${run("Plain.")}${run("By style.", '<w:rStyle w:val="Hid"/>')}${run("Inherited.", '<w:rStyle w:val="HidToo"/>')}${run("Undone.", '<w:rStyle w:val="Shown"/>')}</w:p>` +
      `<w:p><w:pPr><w:pStyle w:val="Secret"/></w:pPr>${run("Paragraph.")}${run("Shown again.", '<w:vanish w:val="0"/>')}</w:p>`;
    const got = documentOf(await extractDocument(docx({ body, styles })));
    expect(got.parts[0]?.text).toBe("Plain.[hidden text: By style.Inherited.]Undone.\n[hidden text: Paragraph.]Shown again.");
  });

  it("shows text whose paragraph style and character style both hide it, as the two toggle", async () => {
    const body = `<w:p><w:pPr><w:pStyle w:val="Secret"/></w:pPr>${run("Toggled.", '<w:rStyle w:val="Hid"/>')}</w:p>`;
    expect(documentOf(await extractDocument(docx({ body, styles }))).parts[0]?.text).toBe("Toggled.");
  });

  it("with text hidden by the document's defaults, shows it only where an odd number of style levels say it isn't hidden", async () => {
    const defaults = '<w:docDefaults><w:rPrDefault><w:rPr><w:vanish/></w:rPr></w:rPrDefault></w:docDefaults>';
    const all =
      defaults +
      styles +
      style("paragraph", "Unhidden", '<w:rPr><w:vanish w:val="0"/></w:rPr>') +
      style("character", "CharUnhidden", '<w:rPr><w:vanish w:val="0"/></w:rPr>');
    const body =
      `<w:p>${run("Default.")}</w:p>` +
      `<w:p><w:pPr><w:pStyle w:val="Secret"/></w:pPr>${run("Both hide.")}</w:p>` +
      `<w:p><w:pPr><w:pStyle w:val="Unhidden"/></w:pPr>${run("One says shown.")}</w:p>` +
      `<w:p><w:pPr><w:pStyle w:val="Unhidden"/></w:pPr>${run("Two say shown.", '<w:rStyle w:val="CharUnhidden"/>')}</w:p>`;
    expect(documentOf(await extractDocument(docx({ body, styles: all }))).parts[0]?.text).toBe(
      "[hidden text: Default.]\n[hidden text: Both hide.]\nOne says shown.\n[hidden text: Two say shown.]",
    );
  });

  it("ignores the properties a tracked formatting change says the run had before", async () => {
    const body =
      `<w:p>${run("Visible now.", '<w:rPrChange w:id="1" w:author="Bob"><w:rPr><w:vanish/><w:rStyle w:val="Hid"/></w:rPr></w:rPrChange>')}</w:p>` +
      `<w:p><w:pPr><w:pPrChange w:id="2" w:author="Bob"><w:pPr><w:pStyle w:val="Secret"/></w:pPr></w:pPrChange></w:pPr>${run("Also visible.")}</w:p>`;
    expect(documentOf(await extractDocument(docx({ body, styles }))).parts[0]?.text).toBe("Visible now.\nAlso visible.");
  });
});

describe("taking the rest of a workbook's values out", () => {
  /** A workbook whose first sheet's data is `rows`, as SpreadsheetML. */
  const workbook = (rows: string): Uint8Array<ArrayBuffer> =>
    changed(xlsx([{ name: "Data", cells: [{ ref: "A1", string: "a" }] }]), (name, text) =>
      name === "xl/worksheets/sheet1.xml" ? text.replace(/<sheetData>.*<\/sheetData>/, `<sheetData>${rows}</sheetData>`) : text,
    );

  it("gives a shared formula's copies, without saved values, their own references", async () => {
    const rows =
      '<row r="1"><c r="A1"><v>1</v></c><c r="B1"><f t="shared" si="0" ref="B1:C2">A1*2+$A$1+SUM(A1:A2)+LOG10(A1)+Other!A1+\'My Sheet\'!B$1&amp;"A1"+SUM(A:A)+SUM(1:1)+SUM(Table1[A1])+Table1[[#This Row],[B2]]</f></c><c r="C1"><f t="shared" si="0"/></c></row>' +
      '<row r="2"><c r="B2"><f t="shared" si="0"/></c><c r="C2"><f t="shared" si="0"/></c></row>';
    const got = documentOf(await extractDocument(workbook(rows)));
    expect(got.parts[0]?.text.split("\n")).toEqual([
      `1\t1\t=A1*2+$A$1+SUM(A1:A2)+LOG10(A1)+Other!A1+'My Sheet'!B$1&"A1"+SUM(A:A)+SUM(1:1)+SUM(Table1[A1])+Table1[[#This Row],[B2]]\t=B1*2+$A$1+SUM(B1:B2)+LOG10(B1)+Other!B1+'My Sheet'!C$1&"A1"+SUM(B:B)+SUM(1:1)+SUM(Table1[A1])+Table1[[#This Row],[B2]]`,
      `2\t\t=A2*2+$A$1+SUM(A2:A3)+LOG10(A2)+Other!A2+'My Sheet'!B$1&"A1"+SUM(A:A)+SUM(2:2)+SUM(Table1[A1])+Table1[[#This Row],[B2]]\t=B2*2+$A$1+SUM(B2:B3)+LOG10(B2)+Other!B2+'My Sheet'!C$1&"A1"+SUM(B:B)+SUM(2:2)+SUM(Table1[A1])+Table1[[#This Row],[B2]]`,
    ]);
  });

  it("leaves an inline string's phonetic guide out, as it does a shared string's", async () => {
    const rows = '<row r="1"><c r="A1" t="inlineStr"><is><t>漢字</t><rPh sb="0" eb="2"><t>かんじ</t></rPh></is></c></row>';
    expect(documentOf(await extractDocument(workbook(rows))).parts[0]?.text).toBe("1\t漢字");
  });

  it("refuses a workbook whose text, its shared strings repeated, is over the most that can be taken out", async () => {
    const long = "x".repeat(10_000);
    const cells = Array.from({ length: Math.ceil(MAX_EXTRACTED_CHARS / long.length) + 1 }, (_, i) => `<c r="A${String(i + 1)}" t="s"><v>0</v></c>`);
    const rows = cells.map((c, i) => `<row r="${String(i + 1)}">${c}</row>`).join("");
    const bytes = changed(workbook(rows), (name, text) => (name === "xl/sharedStrings.xml" ? text.replace(/<si>.*?<\/si>/, `<si><t>${long}</t></si>`) : text));
    expect(await extractDocument(bytes)).toMatchObject({ kind: "refused", reason: "too-much-text" });
  });
});
