import { expect, test, type BrowserContext, type Locator, type Page } from "@playwright/test";
import { Writer, writerKey } from "./writer";

/** The native hostname, where the writer uploads chunks with a service account's key. */
const NATIVE = "http://127.0.0.1:8788";

/** The stand-in identity provider (e2e/provider.ts). */
const PROVIDER = "http://127.0.0.1:8790";

/** How many files are in a long folder, and how many of them are then uploaded again. */
const FILES = 40;
const UPLOADS = 12;

const SIZES = [
  { name: "a desktop", width: 1280, height: 800 },
  { name: "a phone", width: 390, height: 844 },
  // 1280 x 800 at 200% zoom.
  { name: "a desktop at 200% zoom", width: 640, height: 400 },
] as const;

const nameOf = (i: number): string => `file-${String(i).padStart(2, "0")}.txt`;
const button = (page: Page, name: string): Locator => page.getByRole("toolbar").getByRole("button", { name, exact: true });
const box = (page: Page, i: number): Locator => page.getByRole("checkbox", { name: `Select ${nameOf(i)}` });
const uploads = (page: Page): Locator => page.getByRole("region", { name: "Uploads" });

/** Signs `page` in, and opens `folder`, made with more files than any of the windows can show. */
async function openLong(context: BrowserContext, page: Page, folder: string): Promise<void> {
  await fetch(`${PROVIDER}/as?email=${encodeURIComponent("alice@example.com")}`);
  await page.goto("/login?next=/");
  await expect(page.getByRole("heading", { name: "Your Volumes" })).toBeVisible();
  const other = await context.newPage();
  await other.goto("/");
  const writer = await Writer.open(other, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir([folder]);
  for (let i = 0; i < FILES; i++) {
    await writer.writeFile([folder, nameOf(i)], "old");
  }
  await page.goto(`/v/dev/${encodeURIComponent(folder)}/`);
  await expect(box(page, FILES - 1)).toBeAttached();
}

/** Uploads files whose names are taken, so that each stays in the list, with buttons to choose from. */
async function uploadTaken(page: Page, count = UPLOADS): Promise<void> {
  const asking = uploads(page).getByRole("alert");
  const before = await asking.count();
  await page
    .getByLabel("Files to upload")
    .setInputFiles(Array.from({ length: count }, (_, i) => ({ name: nameOf(i), mimeType: "text/plain", buffer: Buffer.from("new") })));
  await expect(asking).toHaveCount(before + count);
}

/** What has the focus, by name, and what hides any of it. */
interface Stop {
  readonly name: string;
  readonly hiddenBy: string | null;
}

/** What has the focus, or `null` if nothing in the page does. */
function focused(page: Page): Promise<Stop | null> {
  return page.evaluate(() => {
    const element = document.activeElement;
    if (element === null || element === document.body) {
      return null;
    }
    const row = element.closest("tr, li")?.querySelector(".name")?.textContent ?? "";
    const name = `${row} ${element.getAttribute("aria-label") ?? element.textContent}`.trim();
    const { top, bottom } = element.getBoundingClientRect();
    if (top < 0 || bottom > innerHeight) {
      return { name, hiddenBy: "the window's edge" };
    }
    for (const selector of [".toolbar", ".uploads"]) {
      const bar = document.querySelector(selector);
      if (bar === null) {
        continue;
      }
      const at = bar.getBoundingClientRect();
      const inside = bar.contains(element);
      if (inside ? top < at.top || bottom > at.bottom : top < at.bottom && bottom > at.top) {
        return { name, hiddenBy: selector };
      }
    }
    return { name, hiddenBy: null };
  });
}

/** Presses `key` until the focus leaves the page, and returns each stop on the way. */
async function stops(page: Page, key: "Tab" | "Shift+Tab"): Promise<Stop[]> {
  const seen: Stop[] = [];
  for (let presses = 0; presses < 400; presses++) {
    await page.keyboard.press(key);
    const stop = await focused(page);
    if (stop === null) {
      return seen;
    }
    seen.push(stop);
  }
  throw new Error(`${key} never left the page`);
}

// 1280 x 1024 at 400% zoom too, where the uploads don't stay in view.
for (const { name, width, height } of [...SIZES, { name: "a desktop at 400% zoom", width: 320, height: 256 }]) {
  test(`nothing covers what has the focus in a long folder, on ${name}`, async ({ context, page }) => {
    test.setTimeout(90_000);
    await page.setViewportSize({ width, height });
    await openLong(context, page, `Focus ${String(width)}`);
    await uploadTaken(page);
    await box(page, 1).check();
    await box(page, FILES - 2).check();
    // On to the page's end, so that the next Tab starts at its top.
    await stops(page, "Tab");

    const forwards = await stops(page, "Tab");
    expect(forwards.filter(({ hiddenBy }) => hiddenBy !== null)).toEqual([]);
    // Each file has its tick box, its name and its download, and each upload three buttons.
    expect(forwards.length).toBeGreaterThan(3 * (FILES + UPLOADS));
    const backwards = await stops(page, "Shift+Tab");
    expect(backwards.filter(({ hiddenBy }) => hiddenBy !== null)).toEqual([]);
    expect(backwards.map((stop) => stop.name)).toEqual(forwards.map((stop) => stop.name).reverse());
  });
}

for (const { name, width, height } of SIZES) {
  test(`the last of a long folder's files can be deleted without scrolling, and the listing has most of the window, on ${name}`, async ({ context, page }) => {
    await page.setViewportSize({ width, height });
    await openLong(context, page, `Last ${String(width)}`);
    await uploadTaken(page);
    await box(page, FILES - 1).check();
    await expect(button(page, "Delete")).toBeInViewport({ ratio: 1 });
    const { toolbar, list } = await page.evaluate(() => ({
      toolbar: document.querySelector(".toolbar")?.getBoundingClientRect().height ?? NaN,
      list: document.querySelector(".uploads")?.getBoundingClientRect().height ?? NaN,
    }));
    expect((height - toolbar - list) / height).toBeGreaterThan(0.5);

    // With the mouse itself, as click() scrolls to what it presses.
    const before = await page.evaluate(() => scrollY);
    expect(before).toBeGreaterThan(0);
    const at = await button(page, "Delete").boundingBox();
    await page.mouse.click((at?.x ?? 0) + (at?.width ?? 0) / 2, (at?.y ?? 0) + (at?.height ?? 0) / 2);
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.keyboard.press("Escape");
    // Until the app has removed it: an Enter after it closes and before the
    // app hears of that opens nothing. By its element, as a closed dialog has
    // no role.
    await expect(page.locator("dialog")).toHaveCount(0);
    // The focus goes back to the button, which was in sight all along.
    await expect(button(page, "Delete")).toBeFocused();
    expect(await page.evaluate(() => scrollY)).toBe(before);

    await page.keyboard.press("Enter");
    await page.getByRole("dialog").getByRole("button", { name: "Delete" }).click();
    await expect(box(page, FILES - 1)).toHaveCount(0);
    await expect(box(page, FILES - 2)).toBeFocused();
    expect(await focused(page)).toMatchObject({ hiddenBy: null });
  });
}

test("an upload list that grows over what has the focus scrolls it clear, unless the user had scrolled it out of sight", async ({ context, page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await openLong(context, page, "Growing");
  const scrolled = (): Promise<number> => page.evaluate(() => scrollY);
  // The last row that's wholly in the window.
  const last = await page.evaluate(
    () => [...document.querySelectorAll("tbody input")].filter((input) => input.getBoundingClientRect().bottom < innerHeight).length - 1,
  );
  await box(page, last).focus();
  for (const count of [1, 2]) {
    const before = await scrolled();
    await uploadTaken(page, count);
    await expect(box(page, last)).toBeFocused();
    await expect.poll(() => focused(page)).toMatchObject({ hiddenBy: null });
    expect(await scrolled()).toBeGreaterThan(before);
  }

  await page.evaluate(() => {
    scrollTo(0, 0);
  });
  expect(await focused(page)).toMatchObject({ hiddenBy: ".uploads" });
  const tall = (await uploads(page).boundingBox())?.height ?? NaN;
  await uploadTaken(page, UPLOADS);
  await expect.poll(async () => (await uploads(page).boundingBox())?.height).toBeGreaterThan(tall);
  expect(await scrolled()).toBe(0);
});

test("a toolbar that grows as a file is ticked doesn't push it under the upload list", async ({ context, page }) => {
  await page.setViewportSize({ width: 412, height: 915 });
  await openLong(context, page, "Pushed");
  await uploadTaken(page, 1);
  // The last one above the upload list.
  const above = await page.evaluate(() => {
    const top = document.querySelector(".uploads")?.getBoundingClientRect().top ?? NaN;
    return [...document.querySelectorAll("tbody input")].filter((input) => input.getBoundingClientRect().bottom < top).length;
  });
  const toolbar = page.locator(".toolbar");
  const short = (await toolbar.boundingBox())?.height ?? NaN;
  // As near the upload list as it can be with nothing scrolled.
  await box(page, above - 1).evaluate((input) => {
    const top = document.querySelector(".uploads")?.getBoundingClientRect().top ?? NaN;
    const nav = document.querySelector<HTMLElement>("main > nav");
    if (nav !== null && input instanceof HTMLElement) {
      nav.style.paddingBottom = `${String(top - input.getBoundingClientRect().bottom - 10)}px`;
      input.focus();
    }
  });
  expect(await page.evaluate(() => scrollY)).toBe(0);
  expect(await focused(page)).toMatchObject({ hiddenBy: null });
  await page.keyboard.press("Space");
  await expect(box(page, above - 1)).toBeChecked();
  expect((await toolbar.boundingBox())?.height).toBeGreaterThan(short);
  await expect.poll(() => focused(page)).toMatchObject({ hiddenBy: null });
});

test("the upload list doesn't cover the toolbar's own buttons in a short window, or a row as the window gets shorter", async ({ context, page }) => {
  await page.setViewportSize({ width: 390, height: 700 });
  await openLong(context, page, "A long name ".repeat(18).trim());
  await uploadTaken(page);
  await box(page, 3).focus();
  await expect.poll(() => focused(page)).toMatchObject({ hiddenBy: null });
  await page.setViewportSize({ width: 390, height: 330 });
  await expect(box(page, 3)).toBeFocused();
  await expect.poll(() => focused(page)).toMatchObject({ hiddenBy: null });
  await page.evaluate(() => {
    scrollTo(0, 0);
  });
  await page.getByRole("navigation", { name: "Folders" }).getByRole("link").last().focus();
  for (let i = 0; i < 3; i++) {
    await page.keyboard.press("Tab");
    expect(await focused(page)).toMatchObject({ hiddenBy: null });
  }
});

test("an upload's button that the user scrolled out of sight stays there when the window changes size", async ({ context, page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await openLong(context, page, "Scrolled list");
  await uploadTaken(page);
  await uploads(page).getByRole("button", { name: "Cancel" }).first().focus();
  expect(await focused(page)).toMatchObject({ hiddenBy: null });
  await uploads(page).hover();
  await page.mouse.wheel(0, 2000);
  await expect.poll(() => focused(page)).toMatchObject({ hiddenBy: ".uploads" });
  const position = (): Promise<number> => uploads(page).evaluate((list) => list.scrollTop);
  const before = await position();
  expect(before).toBeGreaterThan(0);
  await page.setViewportSize({ width: 1200, height: 800 });
  // Past the frame in which the page hears of its new size.
  await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  expect(await position()).toBe(before);
});

test("a row that the user scrolls out of sight just as the upload list grows stays there", async ({ context, page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await openLong(context, page, "At once");
  await uploadTaken(page, 1);
  await box(page, 5).focus();
  expect(await focused(page)).toMatchObject({ hiddenBy: null });
  // Both before the page next paints, so that it hears of the scrolling first.
  const position = await page.evaluate(async () => {
    const list = document.querySelector<HTMLElement>(".uploads");
    if (list !== null) {
      list.style.paddingBottom = "60px";
    }
    scrollTo(0, 600);
    const position = scrollY;
    await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    return position;
  });
  expect(position).toBeGreaterThan(400);
  expect(await page.evaluate(() => scrollY)).toBe(position);
  expect(await focused(page)).toMatchObject({ hiddenBy: "the window's edge" });
});

test("a toolbar that grows over the row just under it as that's ticked scrolls the row clear", async ({ context, page }) => {
  await page.setViewportSize({ width: 412, height: 915 });
  await openLong(context, page, "Just under");
  const toolbar = page.locator(".toolbar");
  await box(page, 12).evaluate((input) => {
    input.scrollIntoView({ block: "start" });
    if (input instanceof HTMLElement) {
      input.focus();
    }
  });
  expect(await page.evaluate(() => scrollY)).toBeGreaterThan(0);
  expect(await focused(page)).toMatchObject({ hiddenBy: null });
  const short = (await toolbar.boundingBox())?.height ?? NaN;
  await page.keyboard.press("Space");
  await expect(box(page, 12)).toBeChecked();
  expect((await toolbar.boundingBox())?.height).toBeGreaterThan(short);
  await expect.poll(() => focused(page)).toMatchObject({ hiddenBy: null });
});
