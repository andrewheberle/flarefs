// Stage 2: one browser, headless.
//
// For each editor, the harness's page (one origin) frames the editor (a
// second origin) and hands it each test file by message. The run types a
// marker into the document, saves, and compares the saved file with the
// original as stage 1 does. It also measures what a first open downloads and
// how long it takes, and again with the editor in the browser's cache, and
// records what the editor origin's Content Security Policy blocked.
//
//   node stage2.mjs                       print the tables
//   node stage2.mjs --expect FINDINGS.md  also fail if a fidelity row differs
//                                         from the one FINDINGS.md records
//   node stage2.mjs --only euro           one editor
//   node stage2.mjs --files a.docx,b.xlsx --no-sizes
//                                         some files, without measuring
import { spawn } from "node:child_process";
import { mkdir, mkdtemp, readdir, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { chromium } from "playwright";
import { compare, FEATURES, inventory } from "./lib/ooxml.mjs";

const here = import.meta.dirname;
const MARKER = "S8EDIT";
const PORT = 8611;
const page = `http://127.0.0.1:${PORT}`;
const kind = (ext) => (/^doc/.test(ext) ? "word" : "excel");
const arg = (name) => (process.argv.includes(name) ? process.argv[process.argv.indexOf(name) + 1] : null);
const only = arg("--only");
const filesArg = arg("--files")?.split(",");

const server = spawn(process.execPath, [join(here, "server.mjs")], {
  env: { ...process.env, S8_PAGE_PORT: String(PORT), S8_CSP: process.env.S8_CSP ?? "enforce" },
  stdio: ["ignore", "pipe", "inherit"],
});
// Stop the server however this script ends.
process.on("exit", () => server.kill());
await new Promise((ok, fail) => {
  server.stdout.on("data", (d) => String(d).includes("editor:") && ok());
  server.on("exit", (c) => fail(new Error(`server exited with ${c}`)));
});

const sent = async () => (await fetch(`${page}/api/sent`, { method: "POST" })).json();

// Clicks at a point in the editor's frame, by the page's coordinates: the
// editors draw on canvases under overlays, which refuse Playwright's checks.
async function clickInFrame(p, x, y) {
  const box = await p.locator("#frame").boundingBox();
  await p.mouse.click(box.x + x, box.y + y);
}

const EDITORS = {
  euro: {
    title: "Euro-Office",
    handles: () => true,
    async edit(p, ext) {
      if (kind(ext) === "word") {
        await clickInFrame(p, 600, 400);
        await p.keyboard.press("Control+Home");
        await p.keyboard.type(`${MARKER} `, { delay: 30 });
      } else {
        // The Name Box takes the cell to go to: one far from the file's own.
        const oo = p.frames().find((f) => f.name() === "frameEditor");
        await oo.locator("#ce-cell-name input, #ce-cell-name").first().click({ force: true });
        await p.keyboard.press("Control+A");
        await p.keyboard.type("AZ200", { delay: 30 });
        await p.keyboard.press("Enter");
        await p.waitForTimeout(800);
        await p.keyboard.type(MARKER, { delay: 30 });
        await p.keyboard.press("Enter");
      }
      // The editor sends its change in the background; let it settle.
      await p.waitForTimeout(1500);
    },
  },
  superdoc: {
    title: "SuperDoc",
    handles: (ext) => kind(ext) === "word",
    async edit(p) {
      // A click can land on a picture or a chart, which takes the focus
      // away from the text; focus the text itself.
      // It also lays the document out after it says it's ready.
      await p.waitForTimeout(1000);
      const sd = p.frames().find((f) => f.url().includes("/superdoc.html"));
      await sd.evaluate(() => document.querySelector(".ProseMirror[contenteditable=true], .ProseMirror")?.focus());
      await p.keyboard.press("Control+Home");
      await p.keyboard.type(`${MARKER} `, { delay: 30 });
      await p.waitForTimeout(800);
      // On some machines the keys don't reach the document's text (on
      // GitHub's runner, testComment.docx, where they go to a comment). Then
      // make the same edit through the document's own editor, so every run
      // edits the file.
      const main = () => window.s8superdoc.superdocStore.documents[0].getEditor();
      const landed = await sd.evaluate(`(${main})().state.doc.textContent.includes(${JSON.stringify(MARKER)})`);
      if (!landed) {
        await sd.evaluate(`(${main})().doc.insert({ value: ${JSON.stringify(`${MARKER} `)} })`);
        await p.waitForTimeout(500);
      }
    },
  },
};

const browser = await chromium.launch();
const violations = new Map();

async function openIn(ctx, editor, file) {
  const p = await ctx.newPage({ viewport: { width: 1280, height: 800 } });
  p.on("console", (m) => {
    const t = m.text();
    if (/Content Security Policy/.test(t)) {
      const key = `${editor}: ${t.replace(/https?:\/\/[^\s'"]+/g, "<url>").slice(0, 240)}`;
      violations.set(key, (violations.get(key) ?? 0) + 1);
    }
  });
  const t0 = Date.now();
  await p.goto(`${page}/?editor=${editor}&file=${encodeURIComponent(file)}&autoopen=1`);
  await p.waitForFunction(() => ["open", "error"].includes(window.s8.state), null, { timeout: 120000 });
  const s = await p.evaluate(() => window.s8);
  return { p, s, wall: Date.now() - t0 };
}

const fixtures = (await readdir(join(here, "fixtures")))
  .filter((f) => /\.(docx|docm|xlsx|xlsm)$/.test(f) && (!filesArg || filesArg.includes(f)))
  .sort();
const rows = { word: [], excel: [] };
const details = [];
const sizes = [];

for (const [editor, ed] of Object.entries(EDITORS)) {
  if (only && editor !== only) continue;

  // Download and open time: a first open in an empty browser cache, then the
  // same file again with the editor cached.
  for (const file of process.argv.includes("--no-sizes") ? [] : ["sample.docx", "WithChart.xlsx"]) {
    if (!ed.handles(file.split(".").pop())) continue;
    // A profile on disk, so the browser keeps the editor in its disk cache as
    // an ordinary browser would (a fresh context's cache is in memory only).
    const profile = await mkdtemp(join(tmpdir(), "s8-profile-"));
    const ctx = await chromium.launchPersistentContext(profile);
    await sent();
    const cold = await openIn(ctx, editor, file);
    const coldBytes = await sent();
    await cold.p.close();
    const warm = await openIn(ctx, editor, file);
    const warmBytes = await sent();
    await warm.p.close();
    await ctx.close();
    await rm(profile, { recursive: true, force: true });
    sizes.push({ editor: ed.title, file, coldBytes: coldBytes.editor, coldMs: cold.s.openMs, warmBytes: warmBytes.editor, warmMs: warm.s.openMs, state: cold.s.state });
  }

  const ctx = await browser.newContext();
  for (const file of fixtures) {
    const ext = file.split(".").pop();
    if (!ed.handles(ext)) continue;
    const row = { file, editor: ed.title, cells: {} };
    rows[kind(ext)].push(row);
    let p;
    try {
      const o = await openIn(ctx, editor, file);
      p = o.p;
      if (o.s.state !== "open") throw new Error(o.s.error ?? "didn't open");
      row.ms = o.s.openMs;
      await ed.edit(p, ext);
      await p.evaluate(() => document.getElementById("save").click());
      await p.waitForFunction(() => window.s8.stored || window.s8.state === "error", null, { timeout: 60000 });
      const s = await p.evaluate(() => window.s8);
      if (!s.stored) throw new Error(s.error ?? "didn't save");
      const after = inventory(new Uint8Array(await readFile(join(here, "out", "stage2", s.stored))), ext);
      const before = inventory(new Uint8Array(await readFile(join(here, "fixtures", file))), ext);
      if (kind(ext) === "word") {
        const n = after.text.split(MARKER).length - 1;
        row.edit = n === 1 ? "yes" : `marker found ${n} times`;
        after.text = after.text.replace(MARKER, "").replace(/\s+/g, " ").trim();
        // Typed at the start, it can land inside a tracked change too. In a
        // file with Track Changes on, the edit is rightly a tracked change of
        // the harness's own user, Tester, which the original didn't have.
        after["tracked changes"] = after["tracked changes"].map((t) =>
          t.replace(`${MARKER} `, "").replace(MARKER, "").replace(/^(authors: .*?)\bTester(, )?/, "$1").replace(/, $/, ""),
        );
      } else {
        const n = after.text.filter((t) => t.endsWith(`=${MARKER}`)).length;
        row.edit = n === 1 ? "yes" : `marker found ${n} times`;
        after.text = after.text.filter((t) => !t.endsWith(`=${MARKER}`));
        after.styles = after.styles.filter((t) => !/!AZ200:/.test(t));
      }
      for (const f of FEATURES[kind(ext)]) {
        const c = compare(before[f], after[f]);
        row.cells[f] = c.result;
        if (c.detail) details.push(`- ${ed.title}, ${file}, ${f}: ${c.detail.replaceAll("|", "\\|")}`);
      }
    } catch (e) {
      row.error = String(e?.message ?? e).split("\n")[0].slice(0, 120);
      if (p) await p.screenshot({ path: join(here, "out", "stage2", `failed-${editor}-${file}.png`) }).catch(() => {});
    } finally {
      await p?.close();
    }
  }
  await ctx.close();
}

await browser.close();
server.kill();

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

const mb = (n) => `${(n / 1e6).toFixed(1)} MB`;
const sizeTable = [
  "| Editor | File | First open downloads | First open takes | Cached open downloads | Cached open takes |",
  "| --- | --- | --- | --- | --- | --- |",
  ...sizes.map((s) => `| ${s.editor} | ${s.file} | ${mb(s.coldBytes)} | ${s.coldMs} ms | ${mb(s.warmBytes)} | ${s.warmMs} ms |`),
].join("\n");

const word = table("word");
const excel = table("excel");
console.log(`<!-- s8:stage2-word -->\n${word}\n\n<!-- s8:stage2-excel -->\n${excel}\n`);
console.log(`Downloads and open times (headless Chromium, this machine, loopback):\n\n${sizeTable}\n`);
console.log("Differences:\n");
console.log(details.join("\n") || "none");
console.log("\nContent Security Policy reports:\n");
console.log([...violations].map(([k, n]) => `- ${k} (${n})`).join("\n") || "none");
await mkdir(join(here, "out", "stage2"), { recursive: true });
await writeFile(join(here, "out", "stage2", "differences.md"), details.join("\n") + "\n");
await writeFile(join(here, "out", "stage2", "open-times.md"), rows.word.concat(rows.excel).map((r) => `${r.editor} ${r.file}: ${r.ms ?? "-"} ms`).join("\n") + "\n");

const i = process.argv.indexOf("--expect");
if (i > 0) {
  const findings = await readFile(process.argv[i + 1], "utf8");
  let failed = false;
  for (const [marker, got] of [["s8:stage2-word", word], ["s8:stage2-excel", excel]]) {
    const at = findings.indexOf(`<!-- ${marker} -->`);
    const want = at < 0 ? "" : findings.slice(at).split("\n").slice(1).join("\n").split("\n\n")[0].trim();
    if (want !== got.trim()) {
      failed = true;
      console.error(`\n${marker} differs from ${process.argv[i + 1]}.\nWant:\n${want}\nGot:\n${got}`);
    }
  }
  if (violations.size) {
    failed = true;
    console.error("\nThe editors reported Content Security Policy violations; FINDINGS.md records none.");
  }
  process.exit(failed ? 1 : 0);
}
