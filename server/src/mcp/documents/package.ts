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

/** The content types `[Content_Types].xml` gives the parts of a package. */
export interface ContentTypes {
  /** The parts it names one for, by path without the leading "/", with their types. */
  readonly overrides: ReadonlyMap<string, string>;
  /** The type of the part at `path`: its own, or else its extension's. */
  of(path: string): string | undefined;
}

/** The content types of the parts of `archive`, from its `[Content_Types].xml`. */
export function contentTypes(archive: ZipArchive): ContentTypes {
  const overrides = new Map<string, string>();
  const defaults = new Map<string, string>();
  const xml = archive.text("[Content_Types].xml");
  for (const event of xml === null ? [] : scanXml(xml)) {
    if (event.type !== "open") {
      continue;
    }
    const type = event.attributes.get("ContentType");
    if (type === undefined) {
      continue;
    }
    const part = event.attributes.get("PartName");
    const extension = event.attributes.get("Extension");
    if (event.name === "Override" && part !== undefined) {
      overrides.set(part.replace(/^\//, ""), type);
    } else if (event.name === "Default" && extension !== undefined) {
      // Extensions match whatever their case, as the conventions say.
      defaults.set(extension.toLowerCase(), type);
    }
  }
  return {
    overrides,
    of: (path) => {
      const dot = path.lastIndexOf(".");
      return overrides.get(path) ?? (dot < 0 || dot < path.lastIndexOf("/") ? undefined : defaults.get(path.slice(dot + 1).toLowerCase()));
    },
  };
}

/**
 * The parts that may be a package's main part, with their types: first the
 * one its own relationships name as the office document, then those
 * `[Content_Types].xml` names a type for.
 */
export function mainCandidates(archive: ZipArchive): { path: string; type: string }[] {
  const types = contentTypes(archive);
  const candidates: { path: string; type: string }[] = [];
  const named = relationships(archive, "").find((r) => r.type === "officeDocument")?.target;
  const namedType = named === undefined ? undefined : types.of(named);
  if (named !== undefined && namedType !== undefined) {
    candidates.push({ path: named, type: namedType });
  }
  for (const [path, type] of types.overrides) {
    candidates.push({ path, type });
  }
  return candidates;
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
