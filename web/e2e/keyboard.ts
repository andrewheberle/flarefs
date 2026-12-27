import { expect, type Locator, type Page } from "@playwright/test";

/** Presses Tab, or Shift+Tab, until `target` has the focus, as someone without a mouse does. */
export async function tabTo(page: Page, target: Locator, key: "Tab" | "Shift+Tab" = "Tab"): Promise<void> {
  await expect(target).toBeVisible();
  for (let presses = 0; presses < 40; presses++) {
    if (await target.evaluate((element) => element === document.activeElement)) {
      return;
    }
    await page.keyboard.press(key);
  }
  await expect(target).toBeFocused();
}

/** Moves the focus to `target` with `by`, and presses `key` on it. */
export async function pressOn(page: Page, target: Locator, key: "Enter" | "Space" = "Enter", by: "Tab" | "Shift+Tab" = "Tab"): Promise<void> {
  await tabTo(page, target, by);
  await page.keyboard.press(key);
}

/** Expects the page's one level-one heading to be `name`, and to have the focus. */
export async function expectHeadingFocused(page: Page, name: string): Promise<void> {
  const heading = page.locator("h1");
  await expect(heading).toHaveText(name);
  await expect(heading).toBeFocused();
}
