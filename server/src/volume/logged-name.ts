/**
 * Real extensions, in lower case and without their dot, that the first of
 * {@link loggedExtension}'s rules hides: those in mime-db 1.54.0 and
 * shared-mime-info 2.4, and VS Code's code-workspace. The client's
 * `namedExtensions`, in client/internal/tracing/tracing.go, is the same
 * list, so change both together.
 */
const NAMED_EXTENSIONS: ReadonlySet<string> = new Set([
  "appinstaller",
  "application",
  "atomdeleted",
  "c++",
  "code-workspace",
  "disposition-notification",
  "fe_launch",
  "flatpakrepo",
  "h++",
  "json-patch",
  "mp+",
  "n-gage",
  "raw-disk-image",
  "sfd-hdstx",
  "vbox-extpack",
  "webmanifest",
  "x_b",
  "x_t",
]);

/**
 * What may follow an extension that passes {@link loggedExtension}'s first
 * rule: SQLite's working files, editors' backups and LibreOffice's lock
 * file. The client's `extensionSuffixes` is the same list.
 */
const EXTENSION_SUFFIXES: readonly string[] = ["-wal", "-shm", "-journal", "~", "#"];

/** 1 to 10 ASCII lower-case letters and digits. */
const PLAIN_EXTENSION = /^[a-z0-9]{1,10}$/;

/**
 * What a log line gives of a file's name: its extension in lower case, as
 * "*.docx", or "*" for a name without one. Only an ending that's clearly an
 * extension counts, so that the rest of an ordinary name, as in "Dr. Smith
 * payroll", stays out of the logs. What follows the last dot, where that
 * isn't the name's first character, as in ".profile", is an extension if
 * it's all ASCII and, ignoring case:
 *
 * 1. 1 to 10 letters and digits, as "docx" or "gz"
 * 2. in {@link NAMED_EXTENSIONS}, as "webmanifest" or "c++"
 * 3. one that passes 1, then "-wal", "-shm" or "-journal", as "sqlite-wal"
 * 4. one that passes 1, then a single "~" or "#", as "docx~"
 *
 * A short part of a name, as in "payroll.smith", still passes. The client's
 * `ext`, in client/internal/tracing/tracing.go, keeps the same rule, so
 * change both together.
 */
export function loggedExtension(name: string): string {
  const dot = name.lastIndexOf(".");
  if (dot <= 0) {
    return "*";
  }
  const ending = name.slice(dot + 1);
  // Checked before lower-casing, which would turn the Kelvin sign into an
  // ASCII k.
  for (let i = 0; i < ending.length; i++) {
    if (ending.charCodeAt(i) > 0x7f) {
      return "*";
    }
  }
  const lower = ending.toLowerCase();
  return isExtension(lower) ? `*.${lower}` : "*";
}

/**
 * Whether `ending`, in ASCII lower case and without its dot, is an
 * extension by {@link loggedExtension}'s rules.
 */
function isExtension(ending: string): boolean {
  return (
    PLAIN_EXTENSION.test(ending) ||
    NAMED_EXTENSIONS.has(ending) ||
    EXTENSION_SUFFIXES.some((suffix) => ending.endsWith(suffix) && PLAIN_EXTENSION.test(ending.slice(0, -suffix.length)))
  );
}
