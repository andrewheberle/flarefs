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

/** Whether all of `element` is in the window, with neither bar over any of it, nor any of it scrolled out of the bar it's in. */
function inSight(element: Element, bars: readonly (Element | null)[]): boolean {
  const { top, bottom } = element.getBoundingClientRect();
  return (
    top >= 0 &&
    bottom <= innerHeight &&
    bars.every((bar) => {
      if (bar === null) {
        return true;
      }
      const at = bar.getBoundingClientRect();
      return bar.contains(element) ? top >= at.top && bottom <= at.bottom : bottom <= at.top || top >= at.bottom;
    })
  );
}

/**
 * Keeps what has the focus in `page` clear of the toolbar and the upload list,
 * which stay in view as the page scrolls. Their heights go in CSS variables,
 * from which the stylesheet has the browser scroll clear of them whatever gets
 * the focus. If what has it is in sight, and then isn't as something has
 * changed size, this scrolls it back. If the user scrolled it out of sight, it
 * stays there.
 */
export function useFocusClear(page: RefObject<HTMLElement | null>): void {
  useLayoutEffect(() => {
    const element = page.current;
    if (element === null) {
      return;
    }
    const root = document.documentElement;
    let heights = "";
    // What had the focus when last looked at, and where it was in the window,
    // if it was in sight.
    let seen: { readonly element: Element; readonly top: number } | null = null;
    const look = (resized: boolean): void => {
      const toolbar = element.querySelector(".toolbar");
      const uploads = element.querySelector(".uploads");
      // Nothing scrolls under an upload list that's too big to stay in view.
      const [top, foot] = [toolbar, uploads].map((bar) =>
        bar !== null && getComputedStyle(bar).position === "sticky" ? `${String(bar.getBoundingClientRect().height)}px` : "0px",
      );
      const now = `${String(top)} ${String(foot)}`;
      const changed = now !== heights;
      if (changed) {
        heights = now;
        root.style.setProperty("--toolbar-height", top ?? null);
        root.style.setProperty("--uploads-height", foot ?? null);
      }
      const active = document.activeElement;
      // What's in a dialog is in front of the bars.
      if (active === null || !element.contains(active) || active.closest("dialog") !== null) {
        seen = null;
        return;
      }
      const bars = [toolbar, uploads];
      if (active === seen?.element && !inSight(active, bars)) {
        // A browser can scroll by itself to make up for a bar's new height, and
        // may say so before the observer does. That leaves what has the focus
        // where it was in the window, and the user's scrolling moves it.
        const kept = Math.abs(active.getBoundingClientRect().top - seen.top) < 1;
        if (resized || (changed && kept)) {
          active.scrollIntoView({ block: "nearest" });
        }
      }
      seen = inSight(active, bars) ? { element: active, top: active.getBoundingClientRect().top } : null;
    };
    const onResize = (): void => {
      look(true);
    };
    const onMove = (): void => {
      look(false);
    };
    look(false);
    // Each bar is part of the page's height.
    const observer = new ResizeObserver(onResize);
    observer.observe(element);
    addEventListener("resize", onResize);
    // Capturing, to hear of the upload list's own scrolling too.
    addEventListener("scroll", onMove, { capture: true, passive: true });
    element.addEventListener("focusin", onMove);
    return () => {
      observer.disconnect();
      removeEventListener("resize", onResize);
      removeEventListener("scroll", onMove, { capture: true });
      element.removeEventListener("focusin", onMove);
      root.style.removeProperty("--toolbar-height");
      root.style.removeProperty("--uploads-height");
    };
  }, []);
}
