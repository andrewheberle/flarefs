// Serves the harness on two origins, as FlareFS would need them:
//
//   - the page, http://HOST:8601, standing in for FlareFS's web app. It holds
//     the file, and sends it to the editor and takes it back by messages.
//   - the editor, http://HOST:8602, a separate origin that holds the editor's
//     code and nothing of the page's. Its Content Security Policy is the one
//     FINDINGS.md records.
//
// Neither editor's own server runs: the editor origin serves static files,
// and a relay for stage 4 (two browsers on one document).
//
//   node server.mjs                 on 127.0.0.1
//   node server.mjs --lan           on every interface, for a tablet or phone
//   S8_CSP=report node server.mjs   report the editor's CSP violations rather
//                                   than enforce them
import { createReadStream, existsSync, readFileSync, statSync } from "node:fs";
import { mkdir, readdir, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { networkInterfaces } from "node:os";
import { extname, join, normalize, resolve, sep } from "node:path";
import { brotliCompressSync, constants } from "node:zlib";

const here = import.meta.dirname;
const lan = process.argv.includes("--lan");
const bind = lan ? "0.0.0.0" : "127.0.0.1";
const PAGE_PORT = Number(process.env.S8_PAGE_PORT ?? 8601);
const EDITOR_PORT = PAGE_PORT + 1;
const cspMode = process.env.S8_CSP ?? "enforce";

const TYPES = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json",
  ".wasm": "application/wasm",
  ".png": "image/png",
  ".svg": "image/svg+xml",
  ".gif": "image/gif",
  ".jpg": "image/jpeg",
  ".ttf": "font/ttf",
  ".otf": "font/otf",
  ".woff": "font/woff",
  ".woff2": "font/woff2",
  ".bin": "application/octet-stream",
  ".dic": "text/plain",
  ".aff": "text/plain",
};

// What the editor origin's pages need, found by running both editors with
// S8_CSP=report and adding what they reported (FINDINGS.md, "Isolation").
// The page's origin is filled in per request, as it differs with --lan.
export function editorCsp(pageOrigin) {
  return [
    "default-src 'self'",
    // Euro-Office's pages have inline scripts and inline event handlers, and
    // its code calls eval and new Function. Both editors compile WebAssembly.
    "script-src 'self' 'unsafe-inline' 'unsafe-eval' 'wasm-unsafe-eval'",
    // Both set style attributes and inject <style> elements.
    "style-src 'self' 'unsafe-inline'",
    // Images and fonts are handed to the editor as blob: and data: URLs.
    "img-src 'self' blob: data:",
    "font-src 'self' blob: data:",
    // The editor fetches the converted document from a blob: URL.
    "connect-src 'self' blob: data:",
    "worker-src 'self' blob:",
    // Euro-Office's wrapper puts its editor in a frame of the same origin.
    "frame-src 'self' blob:",
    // Only the page may frame the editor.
    `frame-ancestors 'self' ${pageOrigin}`,
    "base-uri 'none'",
    "form-action 'none'",
    "object-src 'none'",
  ].join("; ");
}

function pageCsp(editorOrigin) {
  return [
    "default-src 'self'",
    "script-src 'self'",
    "style-src 'self'",
    "img-src 'self' data:",
    "connect-src 'self'",
    `frame-src ${editorOrigin}`,
    "frame-ancestors 'none'",
    "base-uri 'none'",
    "object-src 'none'",
  ].join("; ");
}

// The release's Arial and Calibri files carry Monotype's and Microsoft's
// terms, so fetch.mjs leaves them out. The editor's font list (AllFonts.js)
// is rewritten so that "Arial" and "Calibri" use the files of Arimo and
// Carlito, free fonts with the same widths. Serving those files under the
// missing names doesn't work: the editor then draws Carlito's glyphs for the
// wrong characters.
const FONT_STANDINS = { Arial: "Arimo", Calibri: "Carlito" };
function patchAllFonts(js) {
  const infos = new Map([...js.matchAll(/\["([^"]+)",((?:-?\d+,){7}-?\d+)\]/g)].map((m) => [m[1], m[2]]));
  let out = js;
  for (const [missing, standin] of Object.entries(FONT_STANDINS)) {
    if (infos.has(missing) && infos.has(standin)) {
      out = out.replace(`["${missing}",${infos.get(missing)}]`, `["${missing}",${infos.get(standin)}]`);
    }
  }
  return out;
}

// Files are read once and kept, and compressed with Brotli when the releases
// don't ship a .br beside them, so both editors' downloads are measured the
// same way.
const cache = new Map();
function read(path) {
  if (!cache.has(path)) cache.set(path, readFileSync(path));
  return cache.get(path);
}
const brCache = new Map();
function brotli(path) {
  if (!brCache.has(path)) {
    brCache.set(path, brotliCompressSync(read(path), { params: { [constants.BROTLI_PARAM_QUALITY]: 9 } }));
  }
  return brCache.get(path);
}

// Bytes sent by each origin, for the download sizes in FINDINGS.md. What a
// browser takes from its cache isn't sent, so a second open counts only what
// the cache didn't hold.
const sent = { page: 0, editor: 0 };

function serveFile(req, res, root, rel, headers = {}) {
  const path = normalize(join(root, decodeURIComponent(rel)));
  if (!path.startsWith(resolve(root) + sep)) return notFound(res);
  if (!existsSync(path) || !statSync(path).isFile()) return notFound(res);
  const type = TYPES[extname(path)] ?? "application/octet-stream";
  const acceptsBr = /\bbr\b/.test(req.headers["accept-encoding"] ?? "");
  const base = {
    "content-type": type,
    "cache-control": "public, max-age=3600",
    "cross-origin-resource-policy": "same-origin",
    "x-content-type-options": "nosniff",
    ...headers,
  };
  const compressible = !/\.(png|jpe?g|gif|woff2?|br)$/.test(path);
  if (acceptsBr && compressible) {
    const pre = `${path}.br`;
    const body = existsSync(pre) ? read(pre) : brotli(path);
    res.writeHead(200, { ...base, "content-encoding": "br", "content-length": body.length, vary: "accept-encoding" });
    sent[req.socket.localPort === PAGE_PORT ? "page" : "editor"] += body.length;
    return res.end(body);
  }
  res.writeHead(200, { ...base, "content-length": statSync(path).size });
  sent[req.socket.localPort === PAGE_PORT ? "page" : "editor"] += statSync(path).size;
  createReadStream(path).pipe(res);
}

function notFound(res) {
  res.writeHead(404, { "content-type": "text/plain" });
  res.end("not found");
}

function host() {
  if (!lan) return "127.0.0.1";
  for (const list of Object.values(networkInterfaces())) {
    for (const a of list ?? []) if (a.family === "IPv4" && !a.internal) return a.address;
  }
  return "127.0.0.1";
}

// The page. It knows the editor's origin, and nothing else of the editor.
const page = createServer(async (req, res) => {
  const url = new URL(req.url, `http://${req.headers.host}`);
  const editorOrigin = `${url.protocol}//${url.hostname}:${EDITOR_PORT}`;
  const headers = { "content-security-policy": pageCsp(editorOrigin), "cache-control": "no-store" };
  if (url.pathname === "/") return serveFile(req, res, join(here, "page"), "host.html", headers);
  if (url.pathname === "/api/sent") {
    res.writeHead(200, { "content-type": "application/json", ...headers });
    res.end(JSON.stringify(sent));
    if (req.method === "POST") sent.page = sent.editor = 0;
    return;
  }
  if (url.pathname === "/api/fixtures") {
    const names = existsSync(join(here, "fixtures")) ? (await readdir(join(here, "fixtures"))).sort() : [];
    res.writeHead(200, { "content-type": "application/json", ...headers });
    return res.end(JSON.stringify(names));
  }
  if (url.pathname.startsWith("/fixtures/")) return serveFile(req, res, join(here, "fixtures"), url.pathname.slice(10), headers);
  if (url.pathname === "/api/saved" && req.method === "POST") {
    // Saved files go to out/stage2/, for stage1's comparison and for opening
    // in desktop Office.
    const name = (url.searchParams.get("name") ?? "file").replace(/[^\w.-]/g, "_");
    const chunks = [];
    for await (const c of req) chunks.push(c);
    const dir = join(here, "out", "stage2");
    await mkdir(dir, { recursive: true });
    await writeFile(join(dir, name), Buffer.concat(chunks));
    res.writeHead(204, headers);
    return res.end();
  }
  if (/^\/[\w-]+\.(js|css)$/.test(url.pathname)) return serveFile(req, res, join(here, "page"), url.pathname.slice(1), headers);
  notFound(res);
});

// Stage 4's relay: each room keeps its messages in order, and each client
// reads them with long polling. It knows nothing of the editor, so it stands
// in for a Durable Object that relays messages to everyone in a room.
const rooms = new Map();
function room(id) {
  if (!rooms.has(id)) rooms.set(id, { log: [], waiters: [] });
  return rooms.get(id);
}

const editor = createServer(async (req, res) => {
  const url = new URL(req.url, `http://${req.headers.host}`);
  const pageOrigin = `${url.protocol}//${url.hostname}:${PAGE_PORT}`;
  const policy = editorCsp(pageOrigin);
  const csp =
    cspMode === "report"
      ? { "content-security-policy-report-only": policy }
      : cspMode === "off"
        ? {}
        : { "content-security-policy": policy };
  const p = url.pathname;
  if (p === "/relay" && req.method === "POST") {
    const chunks = [];
    for await (const c of req) chunks.push(c);
    const r = room(url.searchParams.get("room") ?? "");
    r.log.push(Buffer.concat(chunks).toString());
    for (const w of r.waiters.splice(0)) w();
    res.writeHead(200, { "content-type": "application/json" });
    return res.end(JSON.stringify({ seq: r.log.length }));
  }
  if (p === "/relay" && req.method === "GET") {
    const r = room(url.searchParams.get("room") ?? "");
    const since = Number(url.searchParams.get("since") ?? 0);
    if (r.log.length <= since) {
      await new Promise((ok) => {
        r.waiters.push(ok);
        setTimeout(ok, 20000);
      });
    }
    res.writeHead(200, { "content-type": "application/json", "cache-control": "no-store" });
    return res.end(JSON.stringify({ seq: r.log.length, messages: r.log.slice(since) }));
  }
  if (p === "/euro.html" || p === "/superdoc.html" || /^\/[\w-]+\.(js|css)$/.test(p)) {
    return serveFile(req, res, join(here, "editor"), p.slice(1), { ...csp, "cache-control": "no-store" });
  }
  if (p.startsWith("/oo/")) {
    const rel = p.slice(4).replace(/\/\/+/g, "/");
    if (rel === "sdkjs/common/AllFonts.js") {
      const body = Buffer.from(patchAllFonts(read(join(here, "vendor", "editor", rel)).toString("utf8")));
      res.writeHead(200, { "content-type": TYPES[".js"], "cache-control": "public, max-age=3600", ...csp });
      sent.editor += body.length;
      return res.end(body);
    }
    return serveFile(req, res, join(here, "vendor", "editor"), rel, csp);
  }
  if (p.startsWith("/x2t/")) return serveFile(req, res, join(here, "vendor", "x2t"), p.slice(5), csp);
  if (p.startsWith("/superdoc/")) return serveFile(req, res, join(here, "node_modules", "superdoc", "dist"), p.slice(10), csp);
  notFound(res);
});

await new Promise((ok) => page.listen(PAGE_PORT, bind, ok));
await new Promise((ok) => editor.listen(EDITOR_PORT, bind, ok));
const h = host();
console.log(`page:   http://${h}:${PAGE_PORT}/`);
console.log(`editor: http://${h}:${EDITOR_PORT}/ (CSP ${cspMode})`);
