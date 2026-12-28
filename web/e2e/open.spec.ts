import { readFile } from "node:fs/promises";
import { expect, test, type Page } from "@playwright/test";
import { Writer, writerKey } from "./writer";

/** The native hostname, where the writer uploads chunks with a service account's key. */
const NATIVE = "http://127.0.0.1:8788";

/** The stand-in identity provider (e2e/provider.ts). */
const PROVIDER = "http://127.0.0.1:8790";

// Playwright's usual headless browser has no PDF viewer, and downloads a PDF.
test.use({ channel: "chromium" });

/** A PDF of two blank pages. */
const PDF = `%PDF-1.4
1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj
2 0 obj<</Type/Pages/Kids[3 0 R 4 0 R]/Count 2>>endobj
3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 300 300]>>endobj
4 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 300 300]>>endobj
trailer<</Root 1 0 R>>
`;

/** Clicks the file `name` in the listing, and returns the tab it opens in. */
async function open(page: Page, name: string): Promise<Page> {
  const [tab] = await Promise.all([page.waitForEvent("popup"), page.getByRole("link", { name, exact: true }).click()]);
  return tab;
}

test("a PDF and an image open in the browser", async ({ context, page }) => {
  await fetch(`${PROVIDER}/as?email=${encodeURIComponent("alice@example.com")}`);
  await page.goto("/login?next=/");
  await expect(page.getByRole("heading", { name: "Your Volumes" })).toBeVisible();
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Open"]);
  await writer.writeFile(["Open", "pages.pdf"], PDF);
  await writer.writeFile(["Open", "icon.png"], new Uint8Array(await readFile("public/icon-192.png")));
  await page.goto("/v/dev/Open/");

  // The viewer's toolbar counts the pages once it has read the file.
  const pdf = await open(page, "pages.pdf");
  await expect
    .poll(async () => {
      const viewer = pdf.frames().find((f) => f.url().startsWith("chrome-extension://"));
      return viewer?.locator("#pagelength").textContent({ timeout: 1000 }).catch(() => undefined);
    })
    .toBe("2");

  const image = (await open(page, "icon.png")).locator("img");
  await expect.poll(() => image.evaluate((e) => (e instanceof HTMLImageElement ? e.naturalWidth : 0))).toBe(192);
});
