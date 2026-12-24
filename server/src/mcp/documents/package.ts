import { scanXml } from "./xml";
import type { ZipArchive } from "./zip";

/**
 * The Open Packaging Conventions Office documents are built on: which part
 * is the document, by its content type, and the relationships that lead
 * from one part to another.
 */

/** A part's relationship to another, with the target as a path in the archive. */
export interface Relationship {
  readonly id: string;
  /** The relationship type's last segment, such as "worksheet" or "notesSlide". */
  readonly type: string;
  readonly target: string;
}

/** The parts `[Content_Types].xml` names, by path without the leading "/", with their content types. */
export function contentTypes(archive: ZipArchive): Map<string, string> {
  const types = new Map<string, string>();
  const xml = archive.text("[Content_Types].xml");
  if (xml === null) {
    return types;
  }
  for (const event of scanXml(xml)) {
    if (event.type === "open" && event.name === "Override") {
      const part = event.attributes.get("PartName");
      const type = event.attributes.get("ContentType");
      if (part !== undefined && type !== undefined) {
        types.set(part.replace(/^\//, ""), type);
      }
    }
  }
  return types;
}

/** The relationships of the part at `path`, from its `_rels` part, in order. */
export function relationships(archive: ZipArchive, path: string): Relationship[] {
  const slash = path.lastIndexOf("/");
  const folder = slash < 0 ? "" : path.slice(0, slash + 1);
  const xml = archive.text(`${folder}_rels/${path.slice(slash + 1)}.rels`);
  if (xml === null) {
    return [];
  }
  const found: Relationship[] = [];
  for (const event of scanXml(xml)) {
    if (event.type === "open" && event.name === "Relationship" && event.attributes.get("TargetMode") !== "External") {
      const id = event.attributes.get("Id");
      const type = event.attributes.get("Type");
      const target = event.attributes.get("Target");
      if (id !== undefined && type !== undefined && target !== undefined) {
        found.push({ id, type: type.slice(type.lastIndexOf("/") + 1), target: resolve(folder, target) });
      }
    }
  }
  return found;
}

/** A relationship's target, relative to `folder` unless it starts with "/", as a path in the archive. */
function resolve(folder: string, target: string): string {
  const names = target.startsWith("/") ? [] : folder.split("/").filter((n) => n !== "");
  for (const name of target.split("/")) {
    if (name === "..") {
      names.pop();
    } else if (name !== "" && name !== ".") {
      names.push(name);
    }
  }
  return names.join("/");
}
