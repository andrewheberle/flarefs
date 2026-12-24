import type { DocumentPart, PartKind } from "./extract";
import { relationships } from "./package";
import { part } from "./parts";
import { isOn, scanXml } from "./xml";
import type { ZipArchive } from "./zip";

/**
 * The text of a Word document: its body, then its headers, footers,
 * footnotes, endnotes and comments. A paragraph is a line, and a table row
 * a line of cells separated by tabs. Text the file marks hidden, and
 * tracked deletions, are labelled where they are.
 */
export function extractWord(archive: ZipArchive, main: string): DocumentPart[] {
  const parts: DocumentPart[] = [part("body", wordText(archive.text(main) ?? ""))];
  const related = relationships(archive, main);
  const numbered = (type: "header" | "footer"): void => {
    related
      .filter((r) => r.type === type)
      .map((r) => r.target)
      .sort(byNumber)
      .forEach((target, i) => {
        const text = wordText(archive.text(target) ?? "");
        if (text.trim() !== "") {
          parts.push(part(type, text, { number: i + 1 }));
        }
      });
  };
  numbered("header");
  numbered("footer");
  for (const kind of ["footnotes", "endnotes", "comments"] as const satisfies readonly PartKind[]) {
    const target = related.find((r) => r.type === kind)?.target;
    const text = target === undefined ? "" : wordText(archive.text(target) ?? "");
    if (text.trim() !== "") {
      parts.push(part(kind, text));
    }
  }
  return parts;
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

/** The text of a WordprocessingML part. */
export function wordText(xml: string): string {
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
  let runHidden = false;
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
    const mark = (): Mark => (deleted > 0 ? "deleted" : runHidden ? "hidden" : "plain");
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
          case "r":
            run++;
            runHidden = false;
            break;
          case "pPr":
            paragraphProperties++;
            break;
          case "vanish":
            if (run > 0 && paragraphProperties === 0 && isOn(event.attributes.get("val"))) {
              runHidden = true;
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
            runHidden = false;
            break;
          case "pPr":
            paragraphProperties = Math.max(0, paragraphProperties - 1);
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
  return out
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
    .join("")
    .replace(/ +\t/g, "\t")
    .replace(/\t+\n/g, "\n");
}
