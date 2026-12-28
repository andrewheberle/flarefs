import type { Page } from "@playwright/test";

/**
 * Notes what a screen reader would announce in `page` from its next load on,
 * and returns what reads it, in order. It goes by the strictest of them: a
 * status message counts only if its element was on the page before the text,
 * and one behind a modal dialog doesn't. Text that only loses a part isn't
 * announced again, and an alert is announced however it comes.
 */
export async function announcements(page: Page): Promise<() => Promise<readonly string[]>> {
  await page.addInitScript(() => {
    const said: string[] = [];
    Reflect.set(window, "announced", said);
    const known = new Set<Element>();
    const regions = (): Element[] => [...document.querySelectorAll('[role="status"], [role="alert"]')];
    new MutationObserver((records) => {
      const modal = document.querySelector("dialog:modal");
      for (const region of regions()) {
        const added = records.some(
          ({ type, target, addedNodes }) => region.contains(target) && (type === "characterData" || [...addedNodes].some((node) => node.textContent !== "")),
        );
        const heard = known.has(region) ? added : region.getAttribute("role") === "alert";
        const text = region.textContent.trim();
        if (heard && text !== "" && (modal === null || modal.contains(region))) {
          said.push(text);
        }
        known.add(region);
      }
    }).observe(document, { childList: true, characterData: true, subtree: true });
  });
  return () =>
    page.evaluate(() => {
      const said: unknown = Reflect.get(window, "announced");
      return Array.isArray(said) ? said.map(String) : [];
    });
}
