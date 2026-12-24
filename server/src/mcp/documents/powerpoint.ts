import type { DocumentPart } from "./extract";
import { relationships } from "./package";
import { part } from "./parts";
import { isOn, scanXml } from "./xml";
import type { ZipArchive } from "./zip";

/**
 * The text of a PowerPoint presentation: each slide in the presentation's
 * order, a paragraph a line, then its speaker notes, if it has any.
 */
export function extractPowerPoint(archive: ZipArchive, main: string): DocumentPart[] {
  const related = relationships(archive, main);
  const order: string[] = [];
  for (const event of scanXml(archive.text(main) ?? "")) {
    if (event.type === "open" && event.name === "sldId") {
      // The relationship is the prefixed id; the unprefixed one is the slide's own.
      const rel = [...event.attributes].find(([name]) => name.endsWith(":id"))?.[1];
      if (rel !== undefined) {
        order.push(rel);
      }
    }
  }
  const parts: DocumentPart[] = [];
  order.forEach((rel, i) => {
    const path = related.find((r) => r.id === rel && r.type === "slide")?.target;
    const xml = path === undefined ? "" : (archive.text(path) ?? "");
    const slide = slideText(xml);
    parts.push(part("slide", slide.text, { number: i + 1, hidden: slide.hidden }));
    if (path !== undefined) {
      const notes = relationships(archive, path).find((r) => r.type === "notesSlide")?.target;
      const text = notes === undefined ? "" : slideText(archive.text(notes) ?? "").text;
      if (text.trim() !== "") {
        parts.push(part("notes", text, { number: i + 1 }));
      }
    }
  });
  return parts;
}

/** Placeholders whose text isn't the slide's: its number, date and the notes page's picture of the slide. */
const SKIPPED = new Set(["sldNum", "dt", "sldImg"]);

/** A slide's or notes page's text, and whether it's hidden. */
function slideText(xml: string): { text: string; hidden: boolean } {
  let hidden = false;
  let text = "";
  let shape = "";
  let skipShape = false;
  let shapes = 0;
  let inText = false;
  let fallback = 0;
  for (const event of scanXml(xml)) {
    if (fallback > 0) {
      if (event.type === "open" && !event.empty && event.name === "Fallback") {
        fallback++;
      } else if (event.type === "close" && event.name === "Fallback") {
        fallback--;
      }
      continue;
    }
    if (event.type === "open") {
      switch (event.name) {
        case "sld":
          hidden = !isOn(event.attributes.get("show"));
          break;
        case "Fallback":
          fallback = event.empty ? 0 : 1;
          break;
        case "sp":
        case "graphicFrame":
          if (shapes === 0) {
            shape = "";
            skipShape = false;
          }
          shapes++;
          break;
        case "ph":
          if (SKIPPED.has(event.attributes.get("type") ?? "")) {
            skipShape = true;
          }
          break;
        case "t":
          inText = !event.empty;
          break;
        case "br":
          shape += "\n";
          break;
      }
    } else if (event.type === "close") {
      switch (event.name) {
        case "t":
          inText = false;
          break;
        case "p":
          shape += "\n";
          break;
        case "tc":
          shape = shape.replace(/\n$/, "") + "\t";
          break;
        case "tr":
          shape = shape.replace(/\t$/, "") + "\n";
          break;
        case "sp":
        case "graphicFrame":
          shapes = Math.max(0, shapes - 1);
          if (shapes === 0 && !skipShape) {
            text += shape;
          }
          break;
      }
    } else if (inText) {
      shape += event.text;
    }
  }
  return { text, hidden };
}
