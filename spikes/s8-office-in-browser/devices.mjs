// Opens a Word and an Excel test file in each editor on an emulated phone
// and tablet (Chromium, with touch), taps into the document and types, and
// keeps a screenshot of each in out/devices/. Not Safari, and not a real
// device: stage 3 is for those.
//
//   node devices.mjs
import { spawn } from "node:child_process";
import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import { chromium, devices } from "playwright";

const here = import.meta.dirname;
const PORT = 8631;
const out = join(here, "out", "devices");
await mkdir(out, { recursive: true });

const server = spawn(process.execPath, [join(here, "server.mjs")], {
  env: { ...process.env, S8_PAGE_PORT: String(PORT) },
  stdio: ["ignore", "pipe", "inherit"],
});
await new Promise((ok, fail) => {
  server.stdout.on("data", (d) => String(d).includes("editor:") && ok());
  server.on("exit", (c) => fail(new Error(`server exited with ${c}`)));
});
process.on("exit", () => server.kill());

const browser = await chromium.launch();
console.log("| Device | Editor | File | Opened | Open takes |");
console.log("| --- | --- | --- | --- | --- |");
for (const device of ["iPhone 13", "iPad (gen 7)"]) {
  for (const [editor, file] of [["euro", "sample.docx"], ["euro", "WithChart.xlsx"], ["superdoc", "sample.docx"]]) {
    const ctx = await browser.newContext({ ...devices[device] });
    const p = await ctx.newPage();
    await p.goto(`http://127.0.0.1:${PORT}/?editor=${editor}&file=${file}&autoopen=1`);
    await p.waitForFunction(() => ["open", "error"].includes(window.s8.state), null, { timeout: 120000 });
    const s = await p.evaluate(() => ({ state: window.s8.state, ms: window.s8.openMs, error: window.s8.error }));
    await p.waitForTimeout(1500);
    const box = await p.locator("#frame").boundingBox();
    await p.touchscreen.tap(box.x + box.width / 2, box.y + box.height / 2);
    await p.keyboard.type("TAPTYPE", { delay: 30 });
    await p.waitForTimeout(800);
    await p.screenshot({ path: join(out, `${device.replace(/\W+/g, "")}-${editor}-${file}.png`) });
    console.log(`| ${device} | ${editor} | ${file} | ${s.state === "open" ? "yes" : `no: ${s.error}`} | ${s.ms ?? "-"} ms |`);
    await ctx.close();
  }
}
await browser.close();
process.exit(0);
