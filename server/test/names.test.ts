import { describe, expect, it } from "vitest";
import { MAX_NAME_LENGTH, nameKey, nameProblem } from "../src/volume/names";

const RESERVED = [
  "CON",
  "PRN",
  "AUX",
  "NUL",
  ...[1, 2, 3, 4, 5, 6, 7, 8, 9].flatMap((n) => [`COM${String(n)}`, `LPT${String(n)}`]),
  "COM\u00b9",
  "COM\u00b2",
  "COM\u00b3",
  "LPT\u00b9",
  "LPT\u00b2",
  "LPT\u00b3",
  "CONIN$",
  "CONOUT$",
];

describe("nameProblem", () => {
  it.each([
    { name: "plain", value: "report.txt" },
    { name: "the longest name", value: "a".repeat(MAX_NAME_LENGTH) },
    { name: "a leading dot", value: ".gitignore" },
    { name: "a leading space", value: " notes" },
    { name: "non-ASCII", value: "Straße 日本語" },
    { name: "a reserved name inside a longer one", value: "CONSOLE.txt" },
    { name: "a reserved name with a digit beyond 9", value: "COM10" },
    { name: "a reserved name with a superscript digit and more", value: "COM\u00b90" },
    { name: "COM0, which Windows doesn't list as reserved", value: "COM0" },
    { name: "LPT0, which Windows doesn't list as reserved", value: "LPT0" },
    { name: "CONIN without its $", value: "CONIN" },
    { name: "a direction control", value: "invoice\u202egpj.exe" },
    { name: "a C1 control", value: "Bob\u00e2\u0080\u0099s notes.txt" },
    { name: "a zero-width joiner", value: "\u{1f469}\u200d\u{1f4bb}.txt" },
  ])("accepts $name", ({ value }) => {
    expect(nameProblem(value)).toBeNull();
  });

  it.each([
    { name: "an empty name", value: "" },
    { name: "a name one too long", value: "a".repeat(MAX_NAME_LENGTH + 1) },
    ...["<", ">", ":", '"', "/", "\\", "|", "?", "*"].map((c) => ({ name: `"${c}"`, value: `a${c}b` })),
    { name: "a control character", value: "a\u0001b" },
    { name: "a NUL", value: "a\u0000b" },
    { name: "a trailing dot", value: "report." },
    { name: "a trailing space", value: "report " },
  ])("refuses $name", ({ value }) => {
    expect(nameProblem(value)).not.toBeNull();
  });

  it.each(RESERVED.flatMap((r) => [r, r.toLowerCase(), `${r}.txt`, `${r}.tar.gz`, `${r} .txt`]))(
    "refuses the reserved name %s",
    (value) => {
      expect(nameProblem(value)).toMatch(/reserves/);
    },
  );
});

describe("nameKey", () => {
  it.each([
    { name: "letters of either case", a: "Report.TXT", b: "report.txt" },
    { name: "NFC and NFD", a: "café", b: "café" },
    { name: "Greek, with a final sigma", a: "ΣΊΣΥΦΟΣ", b: "σίσυφος" },
  ])("matches $name", ({ a, b }) => {
    expect(nameKey(a)).toBe(nameKey(b));
  });

  it.each([
    // ß upper-cases to SS, two characters, so NTFS keeps it as it is.
    { name: "Straße and STRASSE", a: "Straße", b: "STRASSE" },
    { name: "different letters", a: "a", b: "b" },
  ])("tells apart $name", ({ a, b }) => {
    expect(nameKey(a)).not.toBe(nameKey(b));
  });
});
