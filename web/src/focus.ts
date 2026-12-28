import type { RefObject } from "preact";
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
 * that's only moved keeps the focus, and stays in view, in browsers without
 * `moveBefore` too. If something else has taken the focus by then, such as a
 * component inside, it stays there.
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
      had.focus();
    }
  });
}

/**
 * Keeps the height of `bar`, which sticks to the window's top or foot, in the
 * CSS variable `name`, for the stylesheet to scroll what gets the focus clear
 * of it. When the bar grows over what has the focus already, it scrolls that
 * clear too. If the user had scrolled it out of sight, it stays there.
 */
export function useBarHeight(bar: RefObject<HTMLElement | null>, name: "--toolbar-height" | "--uploads-height"): void {
  useLayoutEffect(() => {
    const element = bar.current;
    if (element === null) {
      return;
    }
    const root = document.documentElement;
    let height = 0;
    const measure = (): void => {
      const now = element.getBoundingClientRect();
      const before = height;
      height = now.height;
      root.style.setProperty(name, `${String(height)}px`);
      const active = document.activeElement;
      if (height <= before || active === null || element.contains(active) || active.closest("main") === null || active.closest("dialog") !== null) {
        return;
      }
      const { top, bottom } = active.getBoundingClientRect();
      const covered = top < now.bottom && bottom > now.top;
      const coveredBefore = name === "--toolbar-height" ? top < now.top + before : bottom > now.bottom - before;
      if (covered && !coveredBefore) {
        active.scrollIntoView({ block: "nearest" });
      }
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element, { box: "border-box" });
    return () => {
      observer.disconnect();
      root.style.removeProperty(name);
    };
  }, []);
}
