import type { DocumentPart, EmptyReason, PartKind } from "./extract";

/**
 * A part of a document, its text tidied: spaces at the ends of lines and
 * blank lines at its ends taken off, and runs of blank lines made one.
 */
export function part(kind: PartKind, text: string, options: { number?: number; name?: string; hidden?: boolean; empty?: EmptyReason } = {}): DocumentPart {
  const tidy = text
    .replace(/[ \t]+\n/g, "\n")
    .replace(/\n{3,}/g, "\n\n")
    .replace(/^\n+|\s+$/g, "");
  return {
    kind,
    number: options.number ?? null,
    name: options.name ?? null,
    text: tidy,
    hidden: options.hidden ?? false,
    empty: options.empty ?? (tidy.trim() === "" ? "no-text" : null),
  };
}
