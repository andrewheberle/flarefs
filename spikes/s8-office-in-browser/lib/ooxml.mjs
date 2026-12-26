// What a Word or Excel file holds, feature by feature, so that a file before
// and after an editor's round trip can be compared without desktop Office.
//
// Each feature reduces to a plain value (a list of strings, or a number), and
// two files keep a feature when the values are equal. That is stricter than
// "looks the same in Word": a converter that rewrites a chart's XML without
// changing its type or series still passes, but one that changes which style
// a paragraph has or merges two tracked changes into one shows as changed, and the table says
// which.
import { createHash } from "node:crypto";
import { posix } from "node:path";
import { JSDOM } from "jsdom";
import { unzipSync } from "fflate";

const NS = {
  w: "http://schemas.openxmlformats.org/wordprocessingml/2006/main",
  s: "http://schemas.openxmlformats.org/spreadsheetml/2006/main",
  r: "http://schemas.openxmlformats.org/officeDocument/2006/relationships",
  rel: "http://schemas.openxmlformats.org/package/2006/relationships",
  a: "http://schemas.openxmlformats.org/drawingml/2006/main",
  c: "http://schemas.openxmlformats.org/drawingml/2006/chart",
  xdr: "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing",
  x14: "http://schemas.microsoft.com/office/spreadsheetml/2009/9/main",
  xm: "http://schemas.microsoft.com/office/excel/2006/main",
};

const { window } = new JSDOM("");
const parser = new window.DOMParser();
const dec = new TextDecoder();

/** Opens a zip and gives typed access to its parts and relationships. */
function pkg(bytes) {
  const files = unzipSync(bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes));
  // Part names are case-insensitive in OPC; keep a lower-case index.
  const byLower = new Map(Object.keys(files).map((k) => [k.toLowerCase(), k]));
  const raw = (name) => {
    const k = byLower.get(name.replace(/^\//, "").toLowerCase());
    return k === undefined ? undefined : files[k];
  };
  const xml = (name) => {
    const b = raw(name);
    return b ? parser.parseFromString(dec.decode(b), "application/xml") : undefined;
  };
  const rels = (name) => {
    const dir = posix.dirname(name.replace(/^\//, ""));
    const relsName = posix.join(dir, "_rels", posix.basename(name) + ".rels");
    const doc = xml(relsName);
    const out = new Map();
    if (!doc) return out;
    for (const r of doc.getElementsByTagNameNS(NS.rel, "Relationship")) {
      const target = r.getAttribute("Target") ?? "";
      const external = r.getAttribute("TargetMode") === "External";
      const path = external
        ? target
        : target.startsWith("/")
          ? target.slice(1)
          : posix.normalize(posix.join(dir, target));
      out.set(r.getAttribute("Id"), { type: (r.getAttribute("Type") ?? "").split("/").pop(), path, external });
    }
    return out;
  };
  return { files, raw, xml, rels, names: Object.keys(files) };
}

const els = (node, ns, name) => (node ? [...node.getElementsByTagNameNS(NS[ns], name)] : []);
// What Word shows is an mc:AlternateContent's Choice. Its Fallback, often a
// picture of a newer chart, is for older readers and is left out.
const MC = "http://schemas.openxmlformats.org/markup-compatibility/2006";
const shown = (e) => {
  for (let n = e.parentElement; n; n = n.parentElement) if (n.namespaceURI === MC && n.localName === "Fallback") return false;
  return true;
};
const attr = (el, ns, name) => el.getAttributeNS(NS[ns], name) ?? el.getAttribute(`${ns}:${name}`);
// `<u val="single"/>` is what `<u/>` means.
const attrVal = (c) => {
  const v = c.getAttribute("val");
  return !v || (c.localName === "u" && v === "single") ? "" : `=${num(v)}`;
};
const num = (v) => (v !== "" && !Number.isNaN(Number(v)) ? String(Number(v)) : v);
// Indexed colour 64 is the system's text colour, which Excel shows as black.
const colour = (c) =>
  c.getAttribute("rgb")
    ? `#${c.getAttribute("rgb")}`
    : c.getAttribute("indexed") === "64"
      ? "#FF000000"
      : c.getAttribute("indexed")
        ? `[${c.getAttribute("indexed")}]`
        : c.getAttribute("theme")
          ? `@${c.getAttribute("theme")}`
          : "";
// Spaces in a formula outside its strings don't change what it means.
const formula = (f) => f.split('"').map((part, i) => (i % 2 ? part : part.replace(/\s+/g, ""))).join('"');
const norm = (s) => s.replace(/\s+/g, " ").trim();
const sha = (b) => createHash("sha256").update(b).digest("hex").slice(0, 12);
const sorted = (a) => [...a].sort();

function chartSummary(p, path) {
  const doc = p.xml(path);
  if (!doc) return `${path}: missing`;
  const plot = els(doc, "c", "plotArea")[0];
  const types = plot
    ? [...plot.children].map((e) => e.localName).filter((n) => n.endsWith("Chart"))
    : [];
  const series = els(doc, "c", "ser").length;
  return `${types.join("+") || "none"}/${series} series`;
}

function word(p) {
  const main = "word/document.xml";
  const doc = p.xml(main);
  if (!doc) throw new Error("no word/document.xml");
  const rels = p.rels(main);
  const body = els(doc, "w", "body")[0];
  const text = (node) =>
    norm(
      els(node, "w", "p")
        .map((para) => els(para, "w", "t").map((t) => t.textContent).join(""))
        .join("\n"),
    );

  const styles = p.xml("word/styles.xml");
  // Styles by name, not id: an editor may renumber the ids (Euro-Office
  // does), and Word matches built-in names whatever their case.
  const names = new Map(
    els(styles, "w", "style").map((s) => {
      const name = els(s, "w", "name")[0];
      return [attr(s, "w", "styleId"), name ? attr(name, "w", "val")?.toLowerCase() : undefined];
    }),
  );
  const ids = ["pStyle", "rStyle", "tblStyle"].flatMap((n) => els(body, "w", n).map((e) => attr(e, "w", "val")));
  const used = ids.map((id) => names.get(id) ?? id);
  const undefinedIds = ids.filter((id) => !names.has(id));
  const rPr = els(body, "w", "rPr");
  // Each kind of direct formatting, by the values it takes in the body. Not
  // by run: typing splits and merges runs without changing what they look
  // like.
  const direct = ["b", "i", "u", "color", "sz", "highlight", "rFonts"].map((n) => {
    const values = new Set(
      rPr.flatMap((r) => els(r, "w", n).filter((e) => e.parentNode === r)).map((e) =>
        [...e.attributes].map((a) => `${a.localName}=${n === "color" ? a.value.toLowerCase() : a.value}`).sort().join(",") || "on",
      ),
    );
    return `${n}: ${sorted(values).join(" ")}`;
  });

  const hf = [];
  for (const kind of ["header", "footer"]) {
    for (const ref of els(body, "w", `${kind}Reference`)) {
      const target = rels.get(attr(ref, "r", "id"));
      const part = target && p.xml(target.path);
      hf.push(`${kind}/${attr(ref, "w", "type") ?? "default"}: ${part ? text(part) || "(empty)" : "missing"}`);
    }
  }

  // The body and its headers and footers, each with its own relationships.
  const parts = [
    { doc, rels },
    ...[...rels.values()]
      .filter((r) => /^(header|footer)$/.test(r.type))
      .map((r) => ({ doc: p.xml(r.path), rels: p.rels(r.path) })),
  ];
  const ins = parts.flatMap((x) => els(x.doc, "w", "ins"));
  const del = parts.flatMap((x) => els(x.doc, "w", "del"));
  const tracked = [
    `ins: ${norm(ins.map((e) => els(e, "w", "t").map((t) => t.textContent).join("")).join(""))}`,
    `del: ${norm(del.map((e) => els(e, "w", "delText").map((t) => t.textContent).join("")).join(""))}`,
    `authors: ${sorted(new Set([...ins, ...del].map((e) => attr(e, "w", "author")))).join(", ")}`,
  ];

  const commentsRel = [...rels.values()].find((r) => r.type === "comments");
  const commentsDoc = commentsRel && p.xml(commentsRel.path);
  const comments = sorted(els(commentsDoc, "w", "comment").map((c) => `${attr(c, "w", "author")}: ${text(c)}`));
  const anchors = els(doc, "w", "commentRangeStart").length;

  // Images are compared by their bytes, which a round trip should keep.
  const images = sorted(
    parts.flatMap((x) =>
      els(x.doc, "a", "blip").filter(shown).map((b) => {
        const t = x.rels.get(attr(b, "r", "embed"));
        const bytes = t && !t.external && p.raw(t.path);
        return bytes ? sha(bytes) : "missing";
      }),
    ),
  );

  const charts = sorted(
    els(doc, "c", "chart").filter(shown).map((c) => {
      const t = rels.get(attr(c, "r", "id"));
      return t ? chartSummary(p, t.path) : "missing";
    }),
  );

  const fnRel = [...rels.values()].find((r) => r.type === "footnotes");
  const fnDoc = fnRel && p.xml(fnRel.path);
  const footnotes = els(fnDoc, "w", "footnote")
    .filter((f) => !attr(f, "w", "type"))
    .map((f) => text(f));

  const vba = p.raw("word/vbaProject.bin");

  // File, Options, Trust Center: "Remove personal information from file
  // properties on save", which also takes the names off comments and
  // tracked changes, and the date and time off them.
  const settings = p.xml("word/settings.xml");
  const privacy = ["removePersonalInformation", "removeDateAndTime"].filter((n) =>
    els(settings, "w", n).some((e) => !/^(false|0|off)$/.test(attr(e, "w", "val") ?? "true")),
  );

  return {
    text: text(body),
    styles: [`used: ${sorted(used).join(", ")}`, `undefined: ${undefinedIds.join(", ")}`],
    "direct formatting": direct,
    "headers and footers": sorted(hf),
    "tracked changes": ins.length + del.length ? tracked : [],
    comments: comments.length ? [...comments, `anchors: ${anchors}`] : [],
    images,
    charts,
    footnotes,
    macros: vba ? [`vbaProject.bin ${sha(vba)}`] : [],
    "privacy settings": privacy,
  };
}

function cellRefs(sqref) {
  return (sqref ?? "").split(/\s+/).filter(Boolean).sort().join(" ");
}

function excel(p) {
  const wbName = "xl/workbook.xml";
  const wb = p.xml(wbName);
  if (!wb) throw new Error("no xl/workbook.xml");
  const wbRels = p.rels(wbName);
  const sst = p.xml("xl/sharedStrings.xml");
  const shared = els(sst, "s", "si").map((si) => els(si, "s", "t").map((t) => t.textContent).join(""));
  const st = p.xml("xl/styles.xml");
  const numFmts = new Map(els(st, "s", "numFmt").map((n) => [n.getAttribute("numFmtId"), n.getAttribute("formatCode")]));
  const fonts = els(els(st, "s", "fonts")[0], "s", "font");
  const fills = els(els(st, "s", "fills")[0], "s", "fill");
  const borders = els(els(st, "s", "borders")[0], "s", "border");
  const xfs = els(els(st, "s", "cellXfs")[0], "s", "xf");
  const fontSig = (f) =>
    f
      ? [...f.children]
          .filter((c) => c.localName !== "family" && c.localName !== "scheme" && c.localName !== "charset")
          .map((c) => `${c.localName}${attrVal(c)}${colour(c)}`)
          .sort()
          .join(",")
      : "";
  const fillSig = (f) => {
    const pf = f && els(f, "s", "patternFill")[0];
    if (!pf) return f && els(f, "s", "gradientFill").length ? "gradient" : "";
    const fg = els(pf, "s", "fgColor")[0];
    const type = pf.getAttribute("patternType") ?? "none";
    return type === "none" ? "" : `${type}${fg ? ":" + colour(fg) : ""}`;
  };
  const borderSig = (b) =>
    b
      ? ["left", "right", "top", "bottom"]
          .map((side) => {
            const st = els(b, "s", side)[0]?.getAttribute("style") ?? "";
            return st === "none" ? "" : st;
          })
          .join("/")
          .replace(/^\/\/\/$/, "")
      : "";
  const styleOf = (s) => {
    const xf = xfs[Number(s ?? 0)];
    if (!xf) return "";
    const id = xf.getAttribute("numFmtId") ?? "0";
    const align = els(xf, "s", "alignment")[0];
    return [
      fontSig(fonts[Number(xf.getAttribute("fontId") ?? 0)]),
      fillSig(fills[Number(xf.getAttribute("fillId") ?? 0)]),
      borderSig(borders[Number(xf.getAttribute("borderId") ?? 0)]),
      id === "0" ? "" : `fmt=${numFmts.get(id) ?? id}`,
      // vertical="bottom" is the default, written or not.
      align
        ? [...align.attributes]
            .filter((a) => !(a.name === "vertical" && a.value === "bottom"))
            .map((a) => `${a.name}=${a.value}`)
            .sort()
            .join(",")
        : "",
    ].join("|");
  };
  const base = fontSig(fonts[0]);

  const out = {
    sheets: [],
    text: [],
    formulas: [],
    styles: [],
    "headers and footers": [],
    comments: [],
    images: [],
    charts: [],
    "named ranges": [],
    "conditional formatting": [],
    "data validation": [],
    "pivot tables": [],
    macros: [],
    "privacy settings": [],
  };

  let misplaced = 0;
  for (const s of els(wb, "s", "sheet")) {
    const name = s.getAttribute("name");
    out.sheets.push(name);
    const target = wbRels.get(attr(s, "r", "id"));
    if (!target) continue;
    const sheet = p.xml(target.path);
    if (!sheet) continue;
    const rels = p.rels(target.path);
    if (target.type === "chartsheet") {
      for (const d of els(sheet, "s", "drawing")) {
        const dt = rels.get(attr(d, "r", "id"));
        const drel = dt ? p.rels(dt.path) : new Map();
        for (const c of els(dt && p.xml(dt.path), "c", "chart")) {
          const ct = drel.get(attr(c, "r", "id"));
          out.charts.push(`${name}: ${ct ? chartSummary(p, ct.path) : "missing"}`);
        }
      }
      continue;
    }

    for (const c of els(sheet, "s", "c")) {
      // A cell is keyed by its row element's number and its own column, and
      // a cell whose reference names another row is counted on its own.
      const own = c.getAttribute("r") ?? "";
      const rowNum = c.parentElement?.getAttribute("r");
      const ref = own.replace(/\d+$/, "") + (rowNum ?? own.replace(/^[A-Z]+/, ""));
      if (rowNum && own !== ref) misplaced++;
      const t = c.getAttribute("t");
      const v = els(c, "s", "v")[0]?.textContent;
      const f = els(c, "s", "f")[0];
      let value;
      if (t === "s") value = shared[Number(v)];
      else if (t === "inlineStr") value = els(c, "s", "t").map((e) => e.textContent).join("");
      else if (t === "b") value = v === "1" ? "TRUE" : "FALSE";
      else if (v !== undefined && v !== "" && !Number.isNaN(Number(v))) value = String(Number(Number(v).toPrecision(12)));
      else value = v;
      if (value !== undefined && value !== "") out.text.push(`${name}!${ref}=${value}`);
      if (f && f.textContent) out.formulas.push(`${name}!${ref}=${formula(f.textContent)}`);
      const sig = styleOf(c.getAttribute("s"));
      if (sig.replace(/\|/g, "") !== "" && sig !== `${base}||||`) out.styles.push(`${name}!${ref}: ${sig}`);
    }

    const hf = els(sheet, "s", "headerFooter")[0];
    if (hf) for (const e of hf.children) if (e.textContent) out["headers and footers"].push(`${name}/${e.localName}: ${e.textContent}`);

    // Excel's old notes, or its threaded comments, which keep a note of
    // each as well for older versions.
    const kinds = new Set([...rels.values()].map((r) => r.type));
    if (kinds.has("threadedComment")) out.comments.push(`${name}: threaded comments`);
    else if (kinds.has("comments")) out.comments.push(`${name}: notes`);
    for (const [, r] of rels) {
      if (r.type === "comments") {
        for (const c of els(p.xml(r.path), "s", "comment")) {
          out.comments.push(`${name}!${c.getAttribute("ref")}: ${norm(els(c, "s", "t").map((e) => e.textContent).join(""))}`);
        }
      }
      if (r.type === "drawing") {
        const d = p.xml(r.path);
        const drel = p.rels(r.path);
        for (const pic of els(d, "xdr", "pic")) {
          const b = els(pic, "a", "blip")[0];
          const bt = b && drel.get(attr(b, "r", "embed"));
          const bytes = bt && p.raw(bt.path);
          out.images.push(`${name}: ${bytes ? sha(bytes) : "missing"}`);
        }
        for (const c of els(d, "c", "chart")) {
          const ct = drel.get(attr(c, "r", "id"));
          out.charts.push(`${name}: ${ct ? chartSummary(p, ct.path) : "missing"}`);
        }
      }
      if (r.type === "pivotTable") out["pivot tables"].push(`${name}: ${p.raw(r.path) ? "present" : "missing"}`);
    }

    for (const cf of els(sheet, "s", "conditionalFormatting")) {
      for (const rule of els(cf, "s", "cfRule")) {
        const fs = els(rule, "s", "formula").map((e) => e.textContent).join(";");
        out["conditional formatting"].push(
          `${name}!${cellRefs(cf.getAttribute("sqref"))}: ${rule.getAttribute("type")} ${rule.getAttribute("operator") ?? ""} ${fs}`.trim(),
        );
      }
    }
    // Excel 2010's form, in the sheet's extLst, holds the same rules; Excel
    // since 2010 reads either, and Euro-Office writes this one.
    for (const cf of els(sheet, "x14", "conditionalFormatting")) {
      for (const rule of els(cf, "x14", "cfRule")) {
        const fs = [...rule.children].filter((e) => e.namespaceURI === NS.xm && e.localName === "f").map((e) => e.textContent).join(";");
        out["conditional formatting"].push(
          `${name}!${cellRefs(els(cf, "xm", "sqref")[0]?.textContent)}: ${rule.getAttribute("type")} ${rule.getAttribute("operator") ?? ""} ${fs}`.trim(),
        );
      }
    }
    for (const dv of els(sheet, "x14", "dataValidation")) {
      const f = (n) => els(els(dv, "x14", n)[0], "xm", "f")[0]?.textContent ?? "";
      out["data validation"].push(
        `${name}!${cellRefs(els(dv, "xm", "sqref")[0]?.textContent)}: ${dv.getAttribute("type") ?? "any"} ${dv.getAttribute("operator") ?? "between"} ${f("formula1")} ${f("formula2")}`.replace(/\s+/g, " ").trim(),
      );
    }
    for (const dv of els(sheet, "s", "dataValidation")) {
      const f1 = els(dv, "s", "formula1")[0]?.textContent ?? "";
      const f2 = els(dv, "s", "formula2")[0]?.textContent ?? "";
      out["data validation"].push(
        `${name}!${cellRefs(dv.getAttribute("sqref"))}: ${dv.getAttribute("type") ?? "any"} ${dv.getAttribute("operator") ?? "between"} ${f1} ${f2}`.replace(/\s+/g, " ").trim(),
      );
    }
  }

  for (const d of els(wb, "s", "definedName")) {
    const n = d.getAttribute("name");
    if (n.startsWith("_xlnm._FilterDatabase")) continue;
    const scope = d.getAttribute("localSheetId");
    out["named ranges"].push(`${scope === null ? "" : `[${scope}]`}${n}=${formula(d.textContent)}`);
  }
  // Excel's own "Remove personal information from file properties on save".
  if (els(wb, "s", "workbookPr").some((e) => /^(1|true)$/.test(e.getAttribute("filterPrivacy") ?? ""))) out["privacy settings"].push("filterPrivacy");
  out["cells in their rows"] = misplaced ? [`${misplaced} cells name another row`] : ["all"];
  const vba = p.raw("xl/vbaProject.bin");
  if (vba) out.macros.push(`vbaProject.bin ${sha(vba)}`);
  for (const k of Object.keys(out)) if (k !== "sheets") out[k] = sorted(out[k]);
  return out;
}

/** The features of a .docx, .docm, .xlsx or .xlsm file, from its bytes. */
export function inventory(bytes, ext) {
  const p = pkg(bytes);
  return /^doc/.test(ext) ? word(p) : excel(p);
}

/** The order of the features in the fidelity table, by kind of file. */
export const FEATURES = {
  word: ["text", "styles", "direct formatting", "headers and footers", "tracked changes", "comments", "images", "charts", "footnotes", "macros", "privacy settings"],
  excel: ["cells in their rows", "text", "formulas", "styles", "headers and footers", "comments", "images", "charts", "named ranges", "conditional formatting", "data validation", "pivot tables", "macros", "privacy settings"],
};

const isEmpty = (v) => (Array.isArray(v) ? v.length === 0 : v === "" || v === 0);

/**
 * Compares a feature before and after. `kept` when equal, `lost` when it was
 * there and isn't, `added` when it wasn't and is, `changed` otherwise, and
 * `-` when neither has it.
 * `detail` names the first difference.
 */
export function compare(before, after) {
  if (isEmpty(before)) {
    if (isEmpty(after)) return { result: "-", detail: "" };
    const first = Array.isArray(after) ? after[0] : after;
    return { result: "added", detail: `+ ${first}` };
  }
  const a = JSON.stringify(before);
  const b = JSON.stringify(after);
  if (a === b) return { result: "kept", detail: "" };
  if (isEmpty(after)) return { result: "lost", detail: "" };
  if (Array.isArray(before) && Array.isArray(after)) {
    const gone = before.filter((x) => !after.includes(x));
    const added = after.filter((x) => !before.includes(x));
    return { result: "changed", detail: [gone[0] && `- ${gone[0]}`, added[0] && `+ ${added[0]}`].filter(Boolean).join(" ") };
  }
  return { result: "changed", detail: diffText(before, after) };
}

function diffText(a, b) {
  let i = 0;
  while (i < a.length && a[i] === b[i]) i++;
  return `at ${i}: "${a.slice(i, i + 30)}" -> "${b.slice(i, i + 30)}"`;
}
