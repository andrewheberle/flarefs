// Stage 1: files only, no browser.
//
// Each test file goes through each editor's own load and save, in Node:
//
//   - Euro-Office: x2t converts the file to the editor's own format (DOCY or
//     XLSY, which is what the editor loads) and back to OOXML, as CryptPad
//     does on open and save. There's no edit: the editor itself isn't in
//     Node, so stage 2 covers an edit and the editor's own save.
//   - SuperDoc (Word only): its editor opens the file headless, appends a
//     marker paragraph, and exports.
//
// The file before and after is compared feature by feature (lib/ooxml.mjs),
// and the result printed as Markdown tables.
//
//   node stage1.mjs                       print the tables
//   node stage1.mjs --expect FINDINGS.md  also fail if a row differs from the
//                                         one FINDINGS.md records
import { mkdir, readFile, readdir, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { JSDOM } from "jsdom";
import { compare, FEATURES, inventory } from "./lib/ooxml.mjs";
import { convert, loadX2t, reset } from "./lib/x2t.mjs";

const here = import.meta.dirname;
const fixtures = join(here, "fixtures");
const outDir = join(here, "out", "stage1");
const MARKER = "S8EDIT";

const kind = (ext) => (/^doc/.test(ext) ? "word" : "excel");

const editors = {
  "Euro-Office (x2t)": {
    handles: () => true,
    async roundTrip(bytes, ext) {
      // A fresh instance for each file, as a browser would load it for each
      // document: one that has hit an error isn't trusted with the next.
      const x2t = await loadX2t();
      reset(x2t);
      const own = convert(x2t, bytes, `in.${ext}`, "Editor.bin");
      return { bytes: convert(x2t, own, "Editor.bin", `out.${ext}`), edited: false };
    },
  },
  SuperDoc: {
    handles: (ext) => kind(ext) === "word",
    async roundTrip(bytes) {
      const { Editor } = await import("superdoc/super-editor");
      const { window } = new JSDOM("");
      const editor = await Editor.open(Buffer.from(bytes), {
        document: window.document,
        mockDocument: window.document,
        mockWindow: window,
        isCommentsEnabled: true,
        // On by default: it posts each open to ingest.superdoc.dev.
        telemetry: { enabled: false },
      });
      const r = editor.doc.insert({ value: MARKER });
      if (r && r.success === false) throw new Error(`insert: ${JSON.stringify(r).slice(0, 200)}`);
      const out = await editor.exportDocx({ commentsType: "external" });
      editor.destroy?.();
      return { bytes: new Uint8Array(out), edited: true };
    },
  },
};

const files = (await readdir(fixtures)).filter((f) => /\.(docx|docm|xlsx|xlsm)$/.test(f)).sort();
await mkdir(outDir, { recursive: true });

const rows = { word: [], excel: [] };
const details = [];
for (const file of files) {
  const ext = file.split(".").pop();
  const bytes = new Uint8Array(await readFile(join(fixtures, file)));
  const before = inventory(bytes, ext);
  for (const [name, ed] of Object.entries(editors)) {
    if (!ed.handles(ext)) continue;
    const row = { file, editor: name, cells: {} };
    try {
      const t = performance.now();
      const { bytes: after, edited } = await ed.roundTrip(bytes, ext);
      row.ms = Math.round(performance.now() - t);
      await writeFile(join(outDir, `${name.split(" ")[0]}-${file}`), after);
      const inv = inventory(after, ext);
      if (edited) {
        // The edit must be there once, and is then taken out of the text.
        const n = inv.text.split(MARKER).length - 1;
        row.edit = n === 1 ? "yes" : `marker found ${n} times`;
        inv.text = inv.text.replace(MARKER, "").replace(/\s+/g, " ").trim();
      } else row.edit = "-";
      for (const f of FEATURES[kind(ext)]) {
        const c = compare(before[f], inv[f]);
        row.cells[f] = c.result;
        if (c.detail) details.push(`- ${name}, ${file}, ${f}: ${c.detail.replaceAll("|", "\\|")}`);
      }
    } catch (e) {
      row.error = String(e?.message ?? e).split("\n")[0].slice(0, 120);
    }
    rows[kind(ext)].push(row);
  }
}

function table(k) {
  const cols = FEATURES[k];
  const head = `| File | Editor | Edit | ${cols.join(" | ")} |`;
  const sep = `|${" --- |".repeat(cols.length + 3)}`;
  const body = rows[k].map((r) =>
    r.error
      ? `| ${r.file} | ${r.editor} | failed: ${r.error.replaceAll("|", "\\|")} |${" |".repeat(cols.length)}`
      : `| ${r.file} | ${r.editor} | ${r.edit} | ${cols.map((c) => (r.cells[c] === "kept" || r.cells[c] === "-" ? r.cells[c] : `**${r.cells[c]}**`)).join(" | ")} |`,
  );
  return [head, sep, ...body].join("\n");
}

const word = table("word");
const excel = table("excel");
console.log(`<!-- s8:stage1-word -->\n${word}\n\n<!-- s8:stage1-excel -->\n${excel}\n`);
console.log("Differences:\n");
console.log(details.join("\n") || "none");
const timing = Object.values(rows).flat().filter((r) => r.ms).map((r) => `${r.editor} ${r.file}: ${r.ms} ms`);
await writeFile(join(outDir, "timing.txt"), timing.join("\n") + "\n");
await writeFile(join(outDir, "differences.md"), details.join("\n") + "\n");

const i = process.argv.indexOf("--expect");
if (i > 0) {
  const findings = await readFile(process.argv[i + 1], "utf8");
  let failed = false;
  for (const [marker, got] of [["s8:stage1-word", word], ["s8:stage1-excel", excel]]) {
    const at = findings.indexOf(`<!-- ${marker} -->`);
    const want = at < 0 ? "" : findings.slice(at).split("\n").slice(1).join("\n").split("\n\n")[0].trim();
    if (want !== got.trim()) {
      failed = true;
      console.error(`\n${marker} differs from ${process.argv[i + 1]}.\nWant:\n${want}\nGot:\n${got}`);
    }
  }
  process.exit(failed ? 1 : 0);
}
