import type { Entry } from "./gen/flarefs/v1/flarefs_pb";

/** FILE_ATTRIBUTE_HIDDEN, as Windows clients store it. */
const HIDDEN = 0x2;

/** The key the choice to show hidden entries is stored under. */
const SHOW_HIDDEN = "flarefs.showHidden";

/**
 * Whether listings leave `entry` out unless the user asks for hidden files:
 * a dotfile, as on Linux, or one with Windows' hidden attribute. This is
 * tidiness, not access control: a link to a hidden folder still opens.
 */
export function isHidden(entry: Entry): boolean {
  return entry.name.startsWith(".") || (entry.attributes & HIDDEN) !== 0;
}

/**
 * Whether this browser was last asked to show hidden entries. `storage` is
 * called rather than passed, as reading `localStorage` throws where the
 * browser blocks it; the answer is then false.
 */
export function loadShowHidden(storage: () => Pick<Storage, "getItem">): boolean {
  try {
    return storage().getItem(SHOW_HIDDEN) === "true";
  } catch {
    return false;
  }
}

/** Remembers the choice in this browser, or does nothing where storage is blocked. */
export function saveShowHidden(storage: () => Pick<Storage, "setItem">, show: boolean): void {
  try {
    storage().setItem(SHOW_HIDDEN, String(show));
  } catch {
    // The choice still holds until the page is left.
  }
}
