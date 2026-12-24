import { describe, expect, it } from "vitest";
import { formatNumber } from "../src/mcp/documents/excel";
import sandbox from "../src/mcp/documents/sandbox";
import { ZipArchive, ZipError } from "../src/mcp/documents/zip";
import { EXTRACTION_VERSION, MAX_DOCUMENT_BYTES, MAX_UNZIPPED_BYTES, extractDocument, type Extraction } from "../src/mcp/documents/extract";
import { compoundFile, docx, pdf, pptx, wordParagraph, xlsx, zip } from "./documents";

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
