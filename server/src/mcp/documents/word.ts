import type { DocumentPart, PartKind } from "./extract";
import { relationships } from "./package";
import { part, trimBefore } from "./parts";
import { isOn, scanXml } from "./xml";
import type { ZipArchive } from "./zip";

/**
 * The text of a Word document: its body, then its headers, footers,
 * footnotes, endnotes and comments. A paragraph is a line, and a table row
 * a line of cells separated by tabs. Text the file marks hidden, and
 * tracked deletions, are labelled where they are.
 */
export function extractWord(archive: ZipArchive, main: string): DocumentPart[] {
  const related = relationships(archive, main);
  const stylesPath = related.find((r) => r.type === "styles")?.target;
  const styles = stylesPath === undefined ? NO_STYLES : wordStyles(archive.required(stylesPath));
  const parts: DocumentPart[] = [part("body", wordText(archive.required(main), styles))];
  const numbered = (type: "header" | "footer"): void => {
    related
      .filter((r) => r.type === type)
      .map((r) => r.target)
      .sort(byNumber)
      .forEach((target, i) => {
        const text = wordText(archive.required(target), styles);
        if (text.trim() !== "") {
          parts.push(part(type, text, { number: i + 1 }));
        }
      });
  };
  numbered("header");
  numbered("footer");
  for (const kind of ["footnotes", "endnotes", "comments"] as const satisfies readonly PartKind[]) {
    const target = related.find((r) => r.type === kind)?.target;
    const text = target === undefined ? "" : wordText(archive.required(target), styles);
    if (text.trim() !== "") {
      parts.push(part(kind, text));
    }
  }
  return parts;
}

/** Whether the styles of a document hide the runs they're given to. */
export interface WordStyles {
  /** Whether the document's defaults hide text. */
  readonly hidden: boolean;
  /** Whether paragraph style `id`, or the default one for `null`, hides its text, or `null` if it doesn't say. */
  paragraph(id: string | null): boolean | null;
  /** Whether character style `id` hides its text, or `null` if it doesn't say. */
  character(id: string): boolean | null;
}

/** A document without styles, which hide nothing. */
export const NO_STYLES: WordStyles = { hidden: false, paragraph: () => null, character: () => null };

/**
 * Whether a run is hidden by its styles, given what its paragraph's style
 * and its character style say, as Word combines them ([MS-OI29500] 17.7.3).
 * When the document's defaults hide text, a style that doesn't say hides
 * it too, and the text is hidden unless an odd number of the two say it
 * isn't. Otherwise the two toggle: hidden on hidden shows the text.
 */
export function hiddenByStyles(styles: WordStyles, paragraph: boolean | null, character: boolean | null): boolean {
  if (styles.hidden) {
    return [paragraph ?? true, character ?? true].filter((v) => !v).length % 2 === 0;
  }
  return (paragraph ?? false) !== (character ?? false);
}

/**
 * The styles of a styles part, as far as they hide text. A style that
 * doesn't say takes what the style it's based on says.
 */
export function wordStyles(xml: string): WordStyles {
  const found = new Map<string, { basedOn: string | null; vanish: boolean | null }>();
  let defaultParagraph: string | null = null;
  let defaults = false;
  let style: { key: string; basedOn: string | null; vanish: boolean | null } | null = null;
  let inDefaults = false;
  let runProperties = 0;
  // Table styles' conditional formatting, which applies to parts of a table only.
  let conditional = 0;
  for (const event of scanXml(xml)) {
    if (event.type === "open") {
      switch (event.name) {
        case "style": {
          const type = event.attributes.get("type") ?? "paragraph";
          const id = event.attributes.get("styleId") ?? "";
          style = { key: `${type}:${id}`, basedOn: null, vanish: null };
          if (type === "paragraph" && isOn(event.attributes.get("default") ?? "0")) {
            defaultParagraph = id;
          }
          if (event.empty) {
            found.set(style.key, style);
            style = null;
          }
          break;
        }
        case "rPrDefault":
          inDefaults = !event.empty;
          break;
        case "basedOn":
          if (style !== null) {
            style.basedOn = event.attributes.get("val") ?? null;
          }
          break;
        case "tblStylePr":
          conditional += event.empty ? 0 : 1;
          break;
        case "rPr":
          runProperties += event.empty ? 0 : 1;
          break;
        case "vanish":
          if (runProperties > 0 && conditional === 0) {
            if (style !== null) {
              style.vanish = isOn(event.attributes.get("val"));
            } else if (inDefaults) {
              defaults = isOn(event.attributes.get("val"));
            }
          }
          break;
      }
    } else if (event.type === "close") {
      switch (event.name) {
        case "style":
          if (style !== null) {
            found.set(style.key, style);
          }
          style = null;
          break;
        case "rPrDefault":
          inDefaults = false;
          break;
        case "tblStylePr":
          conditional = Math.max(0, conditional - 1);
          break;
        case "rPr":
          runProperties = Math.max(0, runProperties - 1);
          break;
      }
    }
  }
  const resolve = (type: string, id: string): boolean | null => {
    const seen = new Set<string>();
    for (let at: string | null = id; at !== null && !seen.has(at); ) {
      seen.add(at);
      const s = found.get(`${type}:${at}`);
      if (s === undefined) {
        break;
      }
      if (s.vanish !== null) {
        return s.vanish;
      }
      at = s.basedOn;
    }
    return null;
  };
  return {
    hidden: defaults,
    paragraph: (id) => {
      const key = id ?? defaultParagraph;
      return key === null ? null : resolve("paragraph", key);
    },
    character: (id) => resolve("character", id),
  };
}

/** Orders part names by the number in them, so header10 comes after header2. */
function byNumber(a: string, b: string): number {
  const n = (s: string): number => Number(/(\d+)\.xml$/.exec(s)?.[1] ?? 0);
  return n(a) - n(b) || a.localeCompare(b);
}

/** How a stretch of text is shown. */
type Mark = "plain" | "hidden" | "deleted";

/** Footnotes and endnotes that only draw the line above the notes. */
const SEPARATORS = new Set(["separator", "continuationSeparator", "continuationNotice"]);

/**
 * The text of a WordprocessingML part. A run is hidden as Word shows it:
 * by its own properties if they say, and otherwise by its styles, as
 * {@link hiddenByStyles} combines them.
 */
export function wordText(xml: string, styles: WordStyles = NO_STYLES): string {
  const out: { text: string; mark: Mark }[] = [];
  const add = (text: string, mark: Mark = "plain"): void => {
    const last = out.at(-1);
    if (last?.mark === mark) {
      last.text += text;
    } else {
      out.push({ text, mark });
    }
  };
  let run = 0;
  let paragraphProperties = 0;
  // The properties a tracked formatting change says a run or paragraph had before.
  let earlier = 0;
  // Each open paragraph's style's say, the innermost last, as a text box's paragraphs sit in another's.
  const paragraphHidden: (boolean | null)[] = [];
  let runDirect: boolean | null = null;
  let runStyled: boolean | null = null;
  let deleted = 0;
  let inText = false;
  let skip = 0;
  let cell = 0;
  for (const event of scanXml(xml)) {
    if (skip > 0) {
      // Inside an alternative's fallback, which repeats its content, or a
      // separator note.
      if (event.type === "open" && !event.empty && (event.name === "Fallback" || event.name === "footnote" || event.name === "endnote")) {
        skip++;
      } else if (event.type === "close" && (event.name === "Fallback" || event.name === "footnote" || event.name === "endnote")) {
        skip--;
      }
      continue;
    }
    const hidden = (): boolean => runDirect ?? hiddenByStyles(styles, paragraphHidden.length > 0 ? (paragraphHidden.at(-1) ?? null) : styles.paragraph(null), runStyled);
    const mark = (): Mark => (deleted > 0 ? "deleted" : hidden() ? "hidden" : "plain");
    switch (event.type) {
      case "open":
        switch (event.name) {
          case "Fallback":
            skip = 1;
            break;
          case "footnote":
          case "endnote":
            if (SEPARATORS.has(event.attributes.get("type") ?? "")) {
              skip = 1;
            } else {
              add(`[${event.attributes.get("id") ?? ""}] `);
            }
            break;
          case "comment": {
            const author = event.attributes.get("author");
            add(author === undefined ? "Comment: " : `Comment by ${author}: `);
            break;
          }
          case "p":
            // An empty one's close, which follows, takes it off again.
            paragraphHidden.push(styles.paragraph(null));
            break;
          case "r":
            run++;
            runDirect = null;
            runStyled = null;
            break;
          case "pPr":
            paragraphProperties++;
            break;
          case "rPrChange":
          case "pPrChange":
            earlier += event.empty ? 0 : 1;
            break;
          case "pStyle":
            if (paragraphProperties > 0 && earlier === 0 && paragraphHidden.length > 0) {
              paragraphHidden[paragraphHidden.length - 1] = styles.paragraph(event.attributes.get("val") ?? null);
            }
            break;
          case "rStyle":
            if (run > 0 && paragraphProperties === 0 && earlier === 0) {
              runStyled = styles.character(event.attributes.get("val") ?? "");
            }
            break;
          case "vanish":
            // Not the paragraph mark's, which hides no text.
            if (run > 0 && paragraphProperties === 0 && earlier === 0) {
              runDirect = isOn(event.attributes.get("val"));
            }
            break;
          case "del":
          case "moveFrom":
            deleted++;
            break;
          case "t":
          case "delText":
            inText = !event.empty;
            break;
          case "tab":
            if (run > 0) {
              add("\t", mark());
            }
            break;
          case "br":
          case "cr":
            if (run > 0) {
              add("\n", mark());
            }
            break;
          case "noBreakHyphen":
            add("-", mark());
            break;
          case "tc":
            cell++;
            break;
        }
        break;
      case "close":
        switch (event.name) {
          case "r":
            run = Math.max(0, run - 1);
            runDirect = null;
            runStyled = null;
            break;
          case "pPr":
            paragraphProperties = Math.max(0, paragraphProperties - 1);
            break;
          case "rPrChange":
          case "pPrChange":
            earlier = Math.max(0, earlier - 1);
            break;
          case "del":
          case "moveFrom":
            deleted = Math.max(0, deleted - 1);
            break;
          case "t":
          case "delText":
            inText = false;
            break;
          case "p":
            paragraphHidden.pop();
            add(cell > 0 ? " " : "\n");
            break;
          case "tc":
            cell = Math.max(0, cell - 1);
            add("\t");
            break;
          case "tr":
            add("\n");
            break;
          case "footnote":
          case "endnote":
          case "comment":
            add("\n");
            break;
        }
        break;
      case "text":
        if (inText) {
          add(event.text, mark());
        }
        break;
      default: {
        const unhandled: never = event;
        throw new Error(`unhandled event ${JSON.stringify(unhandled)}`);
      }
    }
  }
  const text = out
    .map(({ text, mark }) => {
      switch (mark) {
        case "plain":
          return text;
        case "hidden":
          return text.trim() === "" ? text : `[hidden text: ${text}]`;
        case "deleted":
          return text.trim() === "" ? "" : `[deleted: ${text}]`;
        default: {
          const unhandled: never = mark;
          throw new Error(`unhandled mark ${JSON.stringify(unhandled)}`);
        }
      }
    })
    .join("");
  return trimBefore(trimBefore(text, "\t", " "), "\n", "\t");
}
