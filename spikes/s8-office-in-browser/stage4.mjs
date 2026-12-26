// Stage 4: two browsers on one document, through a simple relay.
//
// Two browser contexts (separate profiles, as two people would be) open the
// same test file in Euro-Office, in one room of the harness's relay. Each
// types its own marker; then each saves, and both saved files must hold both
// markers. A third joins late, after the edits, and saves at once: its file
// must hold them too, from the room's history alone. The relay's message log
// gives the number and size of messages, for the cost of a Durable Object
// doing the same job.
//
//   node stage4.mjs
import { spawn } from "node:child_process";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { chromium } from "playwright";
import { inventory } from "./lib/ooxml.mjs";

const here = import.meta.dirname;
const PORT = 8621;
const page = `http://127.0.0.1:${PORT}`;
const relayUrl = `http://127.0.0.1:${PORT + 1}/relay`;

const server = spawn(process.execPath, [join(here, "server.mjs")], {
  env: { ...process.env, S8_PAGE_PORT: String(PORT) },
  stdio: ["ignore", "pipe", "inherit"],
});
// Stop the server however this script ends.
process.on("exit", () => server.kill());
await new Promise((ok, fail) => {
  server.stdout.on("data", (d) => String(d).includes("editor:") && ok());
  server.on("exit", (c) => fail(new Error(`server exited with ${c}`)));
});

const browser = await chromium.launch();

async function join_(file, room, user) {
  const ctx = await browser.newContext();
  const p = await ctx.newPage({ viewport: { width: 1280, height: 800 } });
  await p.goto(`${page}/?editor=euro&file=${file}&autoopen=1&room=${room}&user=${user}`);
  await p.waitForFunction(() => ["open", "error"].includes(window.s8.state), null, { timeout: 120000 });
  const s = await p.evaluate(() => window.s8);
  if (s.state !== "open") throw new Error(`${user}: ${s.error}`);
  return { ctx, p, user };
}

async function clickInFrame(p, x, y) {
  const box = await p.locator("#frame").boundingBox();
  await p.mouse.click(box.x + x, box.y + y);
}

// While it applies someone else's changes, the editor takes no input, and
// it waits for any font those changes need. The first change in a Word
// document makes it fetch its CJK fallback font, WenQuan.ttf (9 MB, 4 MB
// with Brotli), so typing too soon after one is silently dropped. Wait for
// it, and say how long that took.
async function waitForInput(who) {
  const oo = who.p.frames().find((f) => f.name() === "frameEditor");
  const t = Date.now();
  await oo.waitForFunction(() => !window.AscCommon?.CollaborativeEditing?.Get_GlobalLock(), null, { timeout: 60000 });
  return Date.now() - t;
}

async function typeWord(who, where, text) {
  who.waited = (who.waited ?? 0) + (await waitForInput(who));
  await clickInFrame(who.p, 600, 400);
  await who.p.keyboard.press(where === "start" ? "Control+Home" : "Control+End");
  await who.p.keyboard.type(where === "start" ? `${text} ` : ` ${text}`, { delay: 30 });
}

async function typeCell(who, cell, text) {
  who.waited = (who.waited ?? 0) + (await waitForInput(who));
  const oo = who.p.frames().find((f) => f.name() === "frameEditor");
  await oo.locator("#ce-cell-name input, #ce-cell-name").first().click({ force: true });
  await who.p.keyboard.press("Control+A");
  await who.p.keyboard.type(cell, { delay: 30 });
  await who.p.keyboard.press("Enter");
  await who.p.waitForTimeout(800);
  await who.p.keyboard.type(text, { delay: 30 });
  await who.p.keyboard.press("Enter");
}

async function save(who, file) {
  await who.p.evaluate(() => {
    window.s8.stored = undefined;
    document.getElementById("save").click();
  });
  await who.p.waitForFunction(() => window.s8.stored || window.s8.state === "error", null, { timeout: 60000 });
  const s = await who.p.evaluate(() => window.s8);
  if (!s.stored) throw new Error(`${who.user} didn't save: ${s.error}`);
  const inv = inventory(new Uint8Array(await readFile(join(here, "out", "stage2", s.stored))), file.split(".").pop());
  return Array.isArray(inv.text) ? inv.text.join("\n") : inv.text;
}

async function relayLog(room) {
  const r = await (await fetch(`${relayUrl}?room=${room}&since=0`)).json();
  const kinds = {};
  let bytes = 0;
  for (const m of r.messages) {
    const k = JSON.parse(m).kind;
    kinds[k] = (kinds[k] ?? 0) + 1;
    bytes += m.length;
  }
  return { count: r.messages.length, bytes, kinds };
}

const results = [];
for (const [file, edit] of [
  ["sample.docx", async (a, b) => {
    await typeWord(a, "start", "ALPHA");
    await a.p.waitForTimeout(2500);
    await typeWord(b, "end", "BRAVO");
  }],
  ["WithChart.xlsx", async (a, b) => {
    await typeCell(a, "AZ200", "ALPHA");
    await a.p.waitForTimeout(2500);
    await typeCell(b, "AZ201", "BRAVO");
  }],
]) {
  const room = `s8-${Date.now()}`;
  const row = { file };
  try {
    const a = await join_(file, room, "Alice");
    const b = await join_(file, room, "Bob");
    await edit(a, b);
    await a.p.waitForTimeout(3000);
    const textA = await save(a, file);
    const textB = await save(b, file);
    const both = (t) => t.includes("ALPHA") && t.includes("BRAVO");
    row.alice = both(textA) ? "both" : `ALPHA ${textA.includes("ALPHA")}, BRAVO ${textA.includes("BRAVO")}`;
    row.bob = both(textB) ? "both" : `ALPHA ${textB.includes("ALPHA")}, BRAVO ${textB.includes("BRAVO")}`;
    row.log = await relayLog(room);
    row.waited = b.waited;
    const c = await join_(file, room, "Carol");
    const textC = await save(c, file);
    row.carol = both(textC) ? "both" : `ALPHA ${textC.includes("ALPHA")}, BRAVO ${textC.includes("BRAVO")}`;
    for (const w of [a, b, c]) await w.ctx.close();
  } catch (e) {
    row.error = String(e?.message ?? e).split("\n")[0];
  }
  results.push(row);
}

await browser.close();
server.kill();

console.log("| File | Alice's save | Bob's save | Carol's save (joined late) | Bob waited to type | Relay messages | Relay bytes |");
console.log("| --- | --- | --- | --- | --- | --- | --- |");
for (const r of results) {
  if (r.error) console.log(`| ${r.file} | failed: ${r.error} | | | | | |`);
  else console.log(`| ${r.file} | ${r.alice} | ${r.bob} | ${r.carol} | ${r.waited} ms | ${r.log.count} (${Object.entries(r.log.kinds).map(([k, n]) => `${k} ${n}`).join(", ")}) | ${r.log.bytes} |`);
}
process.exit(results.every((r) => !r.error && r.alice === "both" && r.bob === "both" && r.carol === "both") ? 0 : 1);
