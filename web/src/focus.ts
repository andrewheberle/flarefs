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
 * that's only moved keeps the focus, in browsers without `moveBefore` too. If
 * something else has taken the focus by then, such as a component inside, it
 * stays there.
 */
export function useFocusLost(within: string, lost: (had: HTMLElement) => void): void {
  // Read as it renders, as once it has, the focus is already gone.
  const active = document.activeElement;
  const had = active instanceof HTMLElement && active.closest(within) !== null ? active : null;
  useLayoutEffect(() => {
    const now = document.activeElement;
    if (had === null || (now !== document.body && now !== had)) {
      return;
    }
    if (!had.isConnected || had.matches(":disabled")) {
      lost(had);
    } else if (now !== had) {
      had.focus({ preventScroll: true });
    }
  });
}
