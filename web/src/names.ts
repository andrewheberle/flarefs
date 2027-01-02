/** The longest name, in UTF-16 code units (ADR 0011). */
export const MAX_NAME = 255;

/** Characters that Windows refuses in a name: control characters and `< > : " / \ | ? *`. */
const FORBIDDEN = /[\u0000-\u001f<>:"/\\|?*]/;

/** Names Windows reserves for devices, with or without an extension. It takes the digits ¹, ² and ³ for 1, 2 and 3. */
const RESERVED = /^(CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|(COM|LPT)[1-9\u00b9\u00b2\u00b3])$/i;

/**
 * Says why `name` isn't allowed, for the end of a sentence, or returns `null`
 * if nothing seems wrong with it. The server decides, by its own
 * `nameProblem` (ADR 0011), and this only words what it refused.
 */
export function nameProblem(name: string): string | null {
  if (name.length > MAX_NAME) {
    return `a name can't be longer than ${String(MAX_NAME)} characters`;
  }
  if (FORBIDDEN.test(name)) {
    return 'a name can\'t contain control characters or any of < > : " / \\ | ? *';
  }
  if (/[. ]$/.test(name)) {
    return "a name can't end with a dot or a space";
  }
  // Windows ignores an extension, and spaces before it.
  const base = name.split(".", 1)[0]?.trimEnd() ?? "";
  return RESERVED.test(base) ? `"${base}" is a name Windows reserves` : null;
}
