/** The longest name, in UTF-16 code units, as on NTFS. */
export const MAX_NAME_LENGTH = 255;

/** The longest path, in UTF-16 code units counting a separator per name, as Windows allows. */
export const MAX_PATH_LENGTH = 32_767;

/** Characters Windows refuses in a name: control characters and `< > : " / \ | ? *`. */
const FORBIDDEN = /[\u0000-\u001f<>:"/\\|?*]/;

/** Device names Windows reserves, with or without an extension. It takes the digits ¹, ² and ³ for 1, 2 and 3. */
const RESERVED = new Set([
  "CON",
  "PRN",
  "AUX",
  "NUL",
  "CONIN$",
  "CONOUT$",
  ...["1", "2", "3", "4", "5", "6", "7", "8", "9", "\u00b9", "\u00b2", "\u00b3"].flatMap((digit) => [`COM${digit}`, `LPT${digit}`]),
]);

/**
 * Says why Windows can't use `name`, or returns `null` if it can (ADR 0011).
 */
export function nameProblem(name: string): string | null {
  if (name.length === 0) {
    return "a name can't be empty";
  }
  if (name.length > MAX_NAME_LENGTH) {
    return `a name can't be longer than ${String(MAX_NAME_LENGTH)} UTF-16 code units`;
  }
  if (FORBIDDEN.test(name)) {
    return 'a name can\'t contain control characters or < > : " / \\ | ? *';
  }
  if (name.endsWith(".") || name.endsWith(" ")) {
    return "a name can't end with a dot or a space";
  }
  // Windows ignores an extension, and spaces before it, when it checks for
  // device names, so "CON.txt" and "CON .txt" are reserved too.
  const base = name.split(".", 1)[0]?.trimEnd().toUpperCase() ?? "";
  if (RESERVED.has(base)) {
    return `"${base}" is a name Windows reserves for a device`;
  }
  return null;
}

/**
 * The key two names in a folder are compared by (ADR 0011): the name in
 * Unicode NFC, then upper-cased one character at a time, keeping any
 * character whose upper case is longer than one character, as NTFS's upper
 * case table does. So "Straße" and "STRASSE" have different keys.
 */
export function nameKey(name: string): string {
  let key = "";
  for (const char of name.normalize("NFC")) {
    const upper = char.toUpperCase();
    key += upper.length === char.length ? upper : char;
  }
  return key;
}
