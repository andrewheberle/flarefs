import type { DocumentPart } from "./extract";
import { relationships } from "./package";
import { part } from "./parts";
import { isOn, scanXml } from "./xml";
import type { ZipArchive } from "./zip";

/**
 * The text of an Excel workbook: each sheet, in the workbook's order, a row
 * a line. A line starts with the row's number, then its cells from column
 * A, with tabs between them. Values are shown as a person would see them,
 * as far as their number formats go, and a formula where no value was
 * saved.
 */
export function extractExcel(archive: ZipArchive, main: string): DocumentPart[] {
  const workbook = readWorkbook(archive.text(main) ?? "");
  const related = relationships(archive, main);
  const sharedPath = related.find((r) => r.type === "sharedStrings")?.target;
  const stylesPath = related.find((r) => r.type === "styles")?.target;
  const shared = sharedPath === undefined ? [] : sharedStrings(archive.text(sharedPath) ?? "");
  const formats = stylesPath === undefined ? [] : cellFormats(archive.text(stylesPath) ?? "");
  return workbook.sheets.map((sheet, i) => {
    const target = related.find((r) => r.id === sheet.rel);
    const options = { number: i + 1, name: sheet.name, hidden: sheet.hidden };
    if (target?.type !== "worksheet") {
      // A chart sheet, or a dialog or macro sheet, which have no cells to read.
      return part("sheet", "", { ...options, empty: "not-cells" });
    }
    const xml = archive.text(target.target) ?? "";
    return part("sheet", sheetText(xml, { shared, formats, date1904: workbook.date1904 }), options);
  });
}

interface WorkbookSheet {
  readonly name: string;
  readonly rel: string;
  readonly hidden: boolean;
}

function readWorkbook(xml: string): { sheets: WorkbookSheet[]; date1904: boolean } {
  const sheets: WorkbookSheet[] = [];
  let date1904 = false;
  for (const event of scanXml(xml)) {
    if (event.type !== "open") {
      continue;
    }
    if (event.name === "workbookPr") {
      date1904 = event.attributes.has("date1904") && isOn(event.attributes.get("date1904"));
    } else if (event.name === "sheet") {
      const state = event.attributes.get("state");
      sheets.push({
        name: event.attributes.get("name") ?? "",
        rel: event.attributes.get("id") ?? "",
        hidden: state === "hidden" || state === "veryHidden",
      });
    }
  }
  return { sheets, date1904 };
}

/** The shared strings table: each string's text, its phonetic guides left out. */
function sharedStrings(xml: string): string[] {
  const strings: string[] = [];
  let current: string | null = null;
  let inText = false;
  let phonetic = 0;
  for (const event of scanXml(xml)) {
    if (event.type === "open") {
      if (event.name === "si") {
        current = "";
      } else if (event.name === "rPh") {
        phonetic++;
      } else if (event.name === "t") {
        inText = !event.empty;
      }
    } else if (event.type === "close") {
      if (event.name === "si") {
        strings.push(current ?? "");
        current = null;
      } else if (event.name === "rPh") {
        phonetic--;
      } else if (event.name === "t") {
        inText = false;
      }
    } else if (inText && phonetic === 0 && current !== null) {
      current += event.text;
    }
  }
  return strings;
}

/** The number format codes of the cell styles, by style index. */
function cellFormats(xml: string): string[] {
  const custom = new Map<string, string>();
  const formats: string[] = [];
  let inCellXfs = false;
  for (const event of scanXml(xml)) {
    if (event.type === "open") {
      if (event.name === "numFmt") {
        custom.set(event.attributes.get("numFmtId") ?? "", event.attributes.get("formatCode") ?? "General");
      } else if (event.name === "cellXfs") {
        inCellXfs = !event.empty;
      } else if (event.name === "xf" && inCellXfs) {
        const id = event.attributes.get("numFmtId") ?? "0";
        formats.push(custom.get(id) ?? BUILT_IN.get(Number(id)) ?? "General");
      }
    } else if (event.type === "close" && event.name === "cellXfs") {
      inCellXfs = false;
    }
  }
  return formats;
}

/** The built-in number formats that change how a value looks, by ID. */
const BUILT_IN: ReadonlyMap<number, string> = new Map([
  [1, "0"],
  [2, "0.00"],
  [3, "#,##0"],
  [4, "#,##0.00"],
  [9, "0%"],
  [10, "0.00%"],
  [11, "0.00E+00"],
  [14, "yyyy-mm-dd"],
  [15, "yyyy-mm-dd"],
  [16, "yyyy-mm-dd"],
  [17, "yyyy-mm"],
  [18, "hh:mm"],
  [19, "hh:mm:ss"],
  [20, "hh:mm"],
  [21, "hh:mm:ss"],
  [22, "yyyy-mm-dd hh:mm"],
  [37, "#,##0"],
  [38, "#,##0"],
  [39, "#,##0.00"],
  [40, "#,##0.00"],
  [45, "mm:ss"],
  [46, "[h]:mm:ss"],
  [47, "mm:ss"],
  [48, "0.0E+00"],
  [49, "@"],
  // East Asian dates and times, which vary with the locale.
  ...[27, 28, 29, 30, 31, 34, 35, 36, 50, 51, 52, 53, 54, 57, 58].map((id): [number, string] => [id, "yyyy-mm-dd"]),
  ...[32, 33, 55, 56].map((id): [number, string] => [id, "hh:mm:ss"]),
]);

interface SheetContext {
  readonly shared: readonly string[];
  readonly formats: readonly string[];
  readonly date1904: boolean;
}

/** A sheet's text, a row a line. */
function sheetText(xml: string, context: SheetContext): string {
  const lines: string[] = [];
  let row: { number: number; hidden: boolean; cells: string[] } | null = null;
  let cell: { column: number; type: string; style: number; value: string | null; formula: string | null; inline: string } | null = null;
  let field: "v" | "f" | "t" | null = null;
  let nextRow = 1;
  let nextColumn = 0;
  for (const event of scanXml(xml)) {
    if (event.type === "open") {
      switch (event.name) {
        case "row": {
          const number = Number(event.attributes.get("r") ?? nextRow);
          row = { number, hidden: isOn(event.attributes.get("hidden") ?? "0"), cells: [] };
          nextRow = number + 1;
          nextColumn = 0;
          break;
        }
        case "c": {
          const ref = event.attributes.get("r");
          const column = ref === undefined ? nextColumn : columnOf(ref);
          nextColumn = column + 1;
          cell = { column, type: event.attributes.get("t") ?? "n", style: Number(event.attributes.get("s") ?? 0), value: null, formula: null, inline: "" };
          break;
        }
        case "v":
        case "f":
        case "t":
          field = cell === null || event.empty ? null : event.name;
          break;
        case "rPh":
          field = null;
          break;
      }
    } else if (event.type === "close") {
      switch (event.name) {
        case "c":
          if (cell !== null && row !== null) {
            const shown = cellText(cell, context);
            if (shown !== "") {
              while (row.cells.length < cell.column) {
                row.cells.push("");
              }
              row.cells[cell.column] = shown;
            }
          }
          cell = null;
          break;
        case "row":
          if (row !== null && row.cells.length > 0) {
            lines.push(`${String(row.number)}${row.hidden ? " (hidden row)" : ""}\t${row.cells.join("\t")}`);
          }
          row = null;
          break;
        case "v":
        case "f":
        case "t":
          field = null;
          break;
      }
    } else if (cell !== null && field !== null) {
      if (field === "v") {
        cell.value = (cell.value ?? "") + event.text;
      } else if (field === "f") {
        cell.formula = (cell.formula ?? "") + event.text;
      } else {
        cell.inline += event.text;
      }
    }
  }
  return lines.join("\n");
}

/** A cell reference's column, from 0 for A. */
function columnOf(ref: string): number {
  let column = 0;
  for (const c of ref) {
    const code = c.charCodeAt(0);
    if (code < 65 || code > 90) {
      break;
    }
    column = column * 26 + code - 64;
  }
  return Math.max(0, column - 1);
}

/** What a cell shows. Tabs and line breaks in it become spaces, so a row stays a line. */
function cellText(
  cell: { readonly type: string; readonly style: number; readonly value: string | null; readonly formula: string | null; readonly inline: string },
  context: SheetContext,
): string {
  let text: string;
  if (cell.value === null && cell.type !== "inlineStr") {
    text = cell.formula === null ? "" : `=${cell.formula}`;
  } else {
    const value = cell.value ?? "";
    switch (cell.type) {
      case "s":
        text = context.shared[Number(value)] ?? "";
        break;
      case "inlineStr":
        text = cell.inline;
        break;
      case "b":
        text = value === "1" ? "TRUE" : "FALSE";
        break;
      case "str":
      case "e":
      case "d":
        text = value;
        break;
      default: {
        const number = Number(value);
        text = Number.isFinite(number) ? formatNumber(number, context.formats[cell.style] ?? "General", context.date1904) : value;
      }
    }
  }
  return text.replace(/[\t\r\n]+/g, " ");
}

/**
 * Formats `value` by an Excel number format's first section, as far as
 * dates, times, percentages, decimals, thousands and literal text go.
 */
export function formatNumber(value: number, code: string, date1904: boolean): string {
  const section = splitSections(code)[value < 0 ? 1 : 0] ?? splitSections(code)[0] ?? "General";
  const negative = value < 0 && splitSections(code).length < 2;
  const plain = stripLiterals(section);
  if (/General/i.test(plain) || plain.trim() === "" || plain === "@") {
    return general(value);
  }
  if (/[yd]/i.test(plain) || /[hs]/i.test(plain) || /^\[?m+\]?$/i.test(plain.replace(/[^a-z[\]]/gi, ""))) {
    return formatDate(value, plain, date1904);
  }
  const absolute = negative || value < 0 ? Math.abs(value) : value;
  const literal = (s: string): string =>
    s
      .replace(/"([^"]*)"/g, "$1")
      .replace(/\\(.)/g, "$1")
      .replace(/\[\$([^-\]]*)[^\]]*\]/g, "$1")
      .replace(/\[[^\]]*\]/g, "")
      .replace(/_./g, " ")
      .replace(/\*./g, "");
  const placeholders = /[0#?][0#?,.]*(E[+-][0#?]+)?%?/i.exec(section.replace(/"[^"]*"|\[[^\]]*\]|\\./g, (m) => "\0".repeat(m.length)));
  if (placeholders === null) {
    return general(value);
  }
  const spec = placeholders[0];
  const decimals = (/\.([0#?]*)/.exec(spec)?.[1] ?? "").length;
  let number: string;
  if (/E[+-]/i.test(spec)) {
    const [mantissa = "", exponent = "0"] = absolute.toExponential(decimals).split("e");
    const power = Number(exponent);
    number = `${mantissa}E${power < 0 ? "-" : "+"}${String(Math.abs(power)).padStart(2, "0")}`;
  } else {
    const scaled = section.includes("%") ? absolute * 100 : absolute;
    number = scaled.toFixed(decimals);
    if (/[0#?],[0#?]/.test(spec)) {
      const [whole = "", fraction] = number.split(".");
      number = whole.replace(/\B(?=(\d{3})+(?!\d))/g, ",") + (fraction === undefined ? "" : `.${fraction}`);
    }
  }
  const start = placeholders.index;
  const before = literal(section.slice(0, start));
  const after = literal(section.slice(start + spec.length));
  return `${negative && value < 0 ? "-" : ""}${before}${number}${spec.endsWith("%") ? "%" : ""}${after}`.trim();
}

/** A number format's sections, split at semicolons outside quotes. */
function splitSections(code: string): string[] {
  return code.match(/(?:"[^"]*"|\\.|[^;])+/g) ?? [code];
}

/** A section without its quoted text, escaped characters and bracketed colours or conditions, but with elapsed-time brackets. */
function stripLiterals(section: string): string {
  return section
    .replace(/"[^"]*"/g, "")
    .replace(/\\./g, "")
    .replace(/\[(?![hms]+\])[^\]]*\]/gi, "")
    .replace(/_.|\*./g, "");
}

/** A number in Excel's General format: up to 15 significant digits. */
function general(value: number): string {
  return String(Number(value.toPrecision(15)));
}

const DAY_MS = 86_400_000;

/** A date and time serial, by the date and time parts the format shows, as ISO 8601. */
function formatDate(serial: number, plain: string, date1904: boolean): string {
  const hasDate = /[yd]/i.test(plain) || (/m/i.test(plain) && !/[hs]/i.test(plain));
  const hasTime = /[hs]/i.test(plain);
  const hasSeconds = /s/i.test(plain);
  let ms: number;
  if (date1904) {
    ms = Date.UTC(1904, 0, 1) + serial * DAY_MS;
  } else if (serial < 60) {
    ms = Date.UTC(1899, 11, 31) + serial * DAY_MS;
  } else if (serial < 61) {
    // Excel's 29 February 1900, which didn't happen.
    return hasTime ? "1900-02-29 00:00" : "1900-02-29";
  } else {
    ms = Date.UTC(1899, 11, 30) + serial * DAY_MS;
  }
  const iso = new Date(Math.round(ms / 1000) * 1000).toISOString();
  // A month and year without a day, as format 17 shows, or a whole date.
  const date = /y/i.test(plain) && !/d/i.test(plain) ? iso.slice(0, 7) : iso.slice(0, 10);
  // Minutes and seconds alone, as format 45 shows them, or hours and minutes, with seconds if shown.
  const time = /h/i.test(plain) ? iso.slice(11, hasSeconds ? 19 : 16) : iso.slice(14, 19);
  if (/\[h\]/i.test(plain)) {
    const hours = Math.floor(serial * 24);
    const rest = new Date(Math.round((serial * DAY_MS) / 1000) * 1000).toISOString().slice(13, hasSeconds ? 19 : 16);
    return `${String(hours)}${rest}`;
  }
  return hasDate && hasTime ? `${date} ${time}` : hasTime ? time : date;
}
