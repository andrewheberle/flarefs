// Runs CryptPad's x2t (WebAssembly) in Node, as CryptPad's own test script
// does, without a browser or a server.
import { readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { join } from "node:path";
import vm from "node:vm";

const defaultDir = join(import.meta.dirname, "..", "vendor", "x2t");

/** Loads x2t, from `dir`, and resolves to its Emscripten module. */
export async function loadX2t(dir = defaultDir) {
  const code = await readFile(join(dir, "x2t.js"), "utf8");
  return new Promise((resolve, reject) => {
    // x2t.js keeps a Module that's already declared in its scope, which is
    // how options reach it. `document` and `window` are hidden from it, as a
    // headless editor in the same process may have set them, and x2t would
    // then take itself for a page.
    const mod = {
      noInitialRun: true,
      noExitRuntime: true,
      locateFile: (p) => join(dir, p),
      print: (m) => process.env.X2T_DEBUG && console.log(m),
      printErr: (m) => process.env.X2T_DEBUG && console.error(m),
      onRuntimeInitialized: () => resolve(mod),
      onAbort: reject,
    };
    globalThis.Module = mod;
    const wrapped = vm.runInThisContext(
      `(function (require, __dirname, __filename, document, window) {var Module = globalThis.Module;${code}\n})`,
      { filename: join(dir, "x2t.js") },
    );
    wrapped(createRequire(join(dir, "x2t.js")), dir, join(dir, "x2t.js"));
  });
}

function rmr(FS, p) {
  if (!FS.analyzePath(p).exists) return;
  if (FS.isDir(FS.stat(p).mode)) {
    for (const e of FS.readdir(p)) if (e !== "." && e !== "..") rmr(FS, `${p}/${e}`);
    FS.rmdir(p);
  } else FS.unlink(p);
}

// AVS_OFFICESTUDIO_FILE_DOCUMENT_DOCM and _SPREADSHEET_XLSM, from x2t's
// Common/OfficeFileFormats.h.
const FORMAT_TO = { docm: 0x40 + 0x0b, xlsm: 0x100 + 0x05 };

/** Clears x2t's working folder, which also holds the media of an open file. */
export function reset(x2t) {
  const FS = x2t.FS;
  rmr(FS, "/working");
  for (const d of ["/working", "/working/media", "/working/fonts", "/working/themes"]) FS.mkdir(d);
}

/**
 * Converts `input` (bytes) named `from` into the format of `to`, by file
 * extension, as CryptPad does: OOXML to the editor's own format is
 * `in.docx -> Editor.bin`, and back is `Editor.bin -> out.docx`. Images go to
 * and come from `/working/media`, so the two directions of one file share a
 * working folder: call {@link reset} between files, not between directions.
 */
export function convert(x2t, input, from, to) {
  const FS = x2t.FS;
  if (!FS.analyzePath("/working").exists) reset(x2t);
  FS.writeFile(`/working/${from}`, input);
  FS.writeFile(
    "/working/params.xml",
    '<?xml version="1.0" encoding="utf-8"?>' +
      '<TaskQueueDataConvert xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema">' +
      "<m_sFontDir>/working/fonts/</m_sFontDir>" +
      "<m_sThemeDir>/working/themes</m_sThemeDir>" +
      `<m_sFileFrom>/working/${from}</m_sFileFrom>` +
      `<m_sFileTo>/working/${to}</m_sFileTo>` +
      // x2t keeps a file's macros only when told the target holds them.
      (FORMAT_TO[to.split(".").pop()] ? `<m_nFormatTo>${FORMAT_TO[to.split(".").pop()]}</m_nFormatTo>` : "") +
      "<m_bIsNoBase64>false</m_bIsNoBase64>" +
      "</TaskQueueDataConvert>",
  );
  const code = x2t.ccall("main1", "number", ["string"], ["/working/params.xml"]);
  if (code !== 0) throw new Error(`x2t ${from} -> ${to}: exit code ${code}`);
  const out = FS.readFile(`/working/${to}`);
  FS.unlink(`/working/${from}`);
  FS.unlink(`/working/${to}`);
  return out;
}
