import type { DocumentPart, EmptyReason, PartKind } from "./extract";

/**
 * A part of a document, its text tidied: spaces at the ends of lines and
 * blank lines at its ends taken off, and runs of blank lines made one.
 */
export function part(kind: PartKind, text: string, options: { number?: number; name?: string; hidden?: boolean; empty?: EmptyReason } = {}): DocumentPart {
  const lines: string[] = [];
  for (const line of text.split("\n")) {
    const trimmed = trimEnd(line, " \t");
    // One blank line at most between lines, and none at the start.
    if (trimmed !== "" || (lines.length > 0 && lines.at(-1) !== "")) {
      lines.push(trimmed);
    }
  }
  const tidy = lines.join("\n").trimEnd();
  return {
    kind,
    number: options.number ?? null,
    name: options.name ?? null,
    text: tidy,
    hidden: options.hidden ?? false,
    empty: options.empty ?? (tidy.trim() === "" ? "no-text" : null),
  };
}

/**
 * `text` without the characters of `chars` at its end. A loop, not a
 * regular expression, as one like / +$/ takes time in the square of a
 * long run of spaces that something other than the end follows.
 */
export function trimEnd(text: string, chars: string): string {
  let end = text.length;
  while (end > 0 && chars.includes(text.charAt(end - 1))) {
    end--;
  }
  return text.slice(0, end);
}

/** `text` with the characters of `chars` taken off the ends of the pieces between each `separator`. */
export function trimBefore(text: string, separator: string, chars: string): string {
  return text
    .split(separator)
    .map((piece, i, pieces) => (i < pieces.length - 1 ? trimEnd(piece, chars) : piece))
    .join(separator);
}
