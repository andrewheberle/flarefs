import { useLayoutEffect } from "preact/hooks";

/**
 * Puts the focus on the page's heading, for when what had it is gone. Every
 * page has exactly one level-one heading, which takes the focus without being
 * a Tab stop.
 */
export function focusHeading(): void {
  document.querySelector("h1")?.focus();
}

/**
 * Calls `lost` when a render of the component takes the focus from what had it
 * inside `within`, a selector, by removing it or turning it off. `had` is that
 * element, still with the parts of the document that were removed with it. One
 * that's only moved keeps the focus, in browsers without `moveBefore` too.
 */
export function useFocusLost(within: string, lost: (had: HTMLElement) => void): void {
  // Read as it renders, as once it has, the focus is already gone.
  const active = document.activeElement;
  const had = active instanceof HTMLElement && active.closest(within) !== null ? active : null;
  useLayoutEffect(() => {
    if (had === null) {
      return;
    }
    if (!had.isConnected || had.matches(":disabled")) {
      lost(had);
    } else if (document.activeElement === document.body) {
      had.focus({ preventScroll: true });
    }
  });
}

/**
 * The one of `left` nearest to where the last of `gone` is in `order`: itself
 * if it's left after all, or the first that follows it, or else the last
 * before it. `null` if there's none.
 */
export function nearest(order: readonly bigint[], gone: readonly bigint[], left: ReadonlySet<bigint>): bigint | null {
  const at = order.findLastIndex((id) => gone.includes(id));
  if (at === -1) {
    return null;
  }
  return order.slice(at).find((id) => left.has(id)) ?? order.slice(0, at).findLast((id) => left.has(id)) ?? null;
}
