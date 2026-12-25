// Fetches what pins.json names, checks each against its recorded hash, and
// unpacks it under vendor/ and fixtures/. Nothing fetched is committed.
//
//   node fetch.mjs            x2t and the test files (stage 1)
//   node fetch.mjs --editor   the editor's release as well (stage 2, ~600 MB)
import { createHash } from "node:crypto";
import { existsSync } from "node:fs";
import { mkdir, readFile, writeFile, rm } from "node:fs/promises";
import { dirname, join, sep } from "node:path";
import { unzipSync } from "fflate";

const here = import.meta.dirname;
const pins = JSON.parse(await readFile(join(here, "pins.json"), "utf8"));
const cache = join(here, "vendor", ".cache");

async function download(url, algo, want, name) {
  const path = join(cache, name);
  if (existsSync(path)) {
    const have = createHash(algo).update(await readFile(path)).digest("hex");
    if (have === want) return path;
  }
  await mkdir(cache, { recursive: true });
  const res = await fetch(url);
  if (!res.ok) throw new Error(`${url}: ${res.status}`);
  const buf = Buffer.from(await res.arrayBuffer());
  const have = createHash(algo).update(buf).digest("hex");
  if (have !== want) throw new Error(`${url}: ${algo} is ${have}, pinned ${want}`);
  await writeFile(path, buf);
  return path;
}

async function unpack(zipPath, dest, keep = () => true) {
  await rm(dest, { recursive: true, force: true });
  const files = unzipSync(await readFile(zipPath), { filter: (f) => keep(f.name) });
  for (const [name, data] of Object.entries(files)) {
    if (name.endsWith("/")) continue;
    const out = join(dest, name);
    if (!out.startsWith(dest + sep)) throw new Error(`zip entry outside ${dest}: ${name}`);
    await mkdir(dirname(out), { recursive: true });
    await writeFile(out, data);
  }
  return Object.keys(files).length;
}

const x2t = await download(pins.x2t.url, "sha512", pins.x2t.sha512, "x2t.zip");
console.log(`x2t: ${await unpack(x2t, join(here, "vendor", "x2t"))} files`);

const fx = join(here, "fixtures");
await mkdir(fx, { recursive: true });
for (const [rel, sha] of Object.entries(pins.fixtures.files)) {
  const p = await download(pins.fixtures.base + rel, "sha256", sha, rel.replaceAll("/", "_"));
  await writeFile(join(fx, rel.split("/").pop()), await readFile(p));
}
console.log(`fixtures: ${Object.keys(pins.fixtures.files).length} files`);

if (process.argv.includes("--editor")) {
  const z = await download(pins.editor.url, "sha512", pins.editor.sha512, "onlyoffice-editor.zip");
  // Help pages are a third of the release, and the harness doesn't need them.
  // The Arial and Calibri files carry Monotype's and Microsoft's terms, so
  // they're left out too; Arimo and Carlito stand in for them.
  const skip = (n) => /\/help\//.test(n) || /\/(arial|calibri)[^/]*\.ttf$/i.test(n);
  console.log(`editor: ${await unpack(z, join(here, "vendor", "editor"), (n) => !skip(n))} files`);
}
