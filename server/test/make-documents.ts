import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { compoundFile, docx, pdf, pptx, wordParagraph, xlsx, zip } from "./documents.ts";

/**
 * Writes documents for the maintainer's check of documents over MCP on a
 * deployed Worker (ADR 0035), whose CPU and memory limits the local
 * runtime doesn't enforce: one of each format, and the hostile ones the
 * limits must refuse. Run from server/, with Node:
 *
 *     node test/make-documents.ts <folder>
 */

const folder = process.argv[2];
if (folder === undefined) {
  console.error("usage: node test/make-documents.ts <folder>");
  process.exit(2);
}
mkdirSync(folder, { recursive: true });
const MiB = 1024 * 1024;
const files: Record<string, () => Uint8Array> = {
  "report.pdf": () => pdf([["A small report"], [], ["Its third page; the second has no text"]]),
  "long.pdf": () => pdf(Array.from({ length: 1000 }, (_, i) => Array.from({ length: 30 }, () => `Page ${String(i + 1)} of a long PDF`))),
  "letter.docx": () =>
    docx({
      body: wordParagraph("Dear Alice,") + '<w:p><w:r><w:rPr><w:vanish/></w:rPr><w:t>Hidden text</w:t></w:r></w:p>',
      headers: ["A header"],
      footnotes: ["A footnote"],
      comments: [{ author: "Bob", text: "A comment" }],
    }),
  "budget.xlsx": () =>
    xlsx([
      { name: "Budget", cells: Array.from({ length: 20_000 }, (_, i) => ({ ref: `A${String(i + 1)}`, number: 45366 + i, style: 1 })) },
      { name: "Hidden", cells: [{ ref: "A1", string: "a hidden sheet" }], state: "hidden" },
    ]),
  "pitch.pptx": () => pptx(Array.from({ length: 60 }, (_, i) => ({ paragraphs: [`Slide ${String(i + 1)}`], notes: `Notes ${String(i + 1)}` }))),
  "old.doc": () => compoundFile("WordDocument"),
  "locked.docx": () => compoundFile("EncryptedPackage"),
  "locked.pdf": () => pdf([["x"]], { encrypted: true }),
  // A PDF whose one page unzips to 400 MB of drawing: the CPU limit must refuse it.
  "hostile.pdf": () => pdf([[]], { contents: new TextEncoder().encode("BT /F1 12 Tf 72 720 Td (x) Tj ET\n".repeat(Math.ceil((400 * MiB) / 33))) }),
  // A Word document whose body claims 1 KB and unzips to 1 GiB: the unzipped limit must refuse it at once.
  "bomb.docx": () =>
    zip([
      {
        name: "[Content_Types].xml",
        data: '<Types><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>',
      },
      { name: "word/document.xml", data: new Uint8Array(1024 * MiB).fill(0x20), claimedSize: 1000 },
    ]),
};
for (const [name, make] of Object.entries(files)) {
  const bytes = make();
  writeFileSync(join(folder, name), bytes);
  console.log(`${name}: ${String(bytes.length)} bytes`);
}
