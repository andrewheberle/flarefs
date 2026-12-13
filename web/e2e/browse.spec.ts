import { expect, request, test, type Page } from "@playwright/test";
import { E2E_TOKEN } from "../playwright.config";
import { Writer } from "./writer";

/** The native hostname, where the writer uploads chunks with the bearer token. */
const NATIVE = "http://127.0.0.1:8788";

const HELLO = "Hello from FlareFS\n";

/** The stand-in identity provider (e2e/provider.ts). */
const PROVIDER = "http://127.0.0.1:8790";

/**
 * Signs `page`'s browser in as `email`: the provider is told who signs in
 * next, and `/login` goes through the Worker's OAuth server and the provider
 * and back, leaving the sign-in's cookies on the web hostname.
 */
async function signIn(page: Page, email = "alice@example.com"): Promise<void> {
  await fetch(`${PROVIDER}/as?email=${encodeURIComponent(email)}`);
  await page.goto("/login?next=/");
  await expect(page).toHaveURL("/");
  await expect(page.getByRole("heading", { name: "Your Volumes" })).toBeVisible();
}

test("without signing in, the app sends the browser to sign in, and back", async ({ page }) => {
  await fetch(`${PROVIDER}/as?email=${encodeURIComponent("bob@example.com")}`);
  await page.goto("/v/dev/");
  await expect(page).toHaveURL("/v/dev/");
  await expect(page.getByRole("navigation", { name: "Folders" })).toContainText("FlareFS dev");
  await page.goto("/");
  await expect(page.getByText("bob@example.com")).toBeVisible();
});

test("signing out revokes the sign-in", async ({ page }) => {
  await signIn(page);
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "You've signed out" })).toBeVisible();
  const cookies = await page.context().cookies();
  expect(cookies.filter((c) => c.name.startsWith("__Host-flarefs"))).toEqual([]);
  expect((await page.request.get("/api/volumes")).status()).toBe(401);
});

test("the sign-in's cookies are the Worker's alone", async ({ page }) => {
  await signIn(page);
  const cookies = (await page.context().cookies()).filter((c) => c.name.startsWith("__Host-flarefs"));
  expect(cookies.map((c) => c.name).sort()).toEqual(["__Host-flarefs-access", "__Host-flarefs-client", "__Host-flarefs-refresh"]);
  for (const c of cookies) {
    expect(c, c.name).toMatchObject({ domain: "localhost", path: "/", httpOnly: true, secure: true, sameSite: "Lax" });
  }
});

test("the app links its icons and manifest, and the Worker serves them without a sign-in", async ({ page }) => {
  await signIn(page);
  // A browser fetches the manifest without cookies, so the files are fetched
  // here by a client that has none.
  const anonymous = await request.newContext({ baseURL: page.url() });
  const icons: [string, string][] = [
    ['link[rel="icon"][href="/favicon.ico"]', "image/"],
    ['link[rel="icon"][href="/favicon.svg"]', "image/svg+xml"],
    ['link[rel="apple-touch-icon"][href="/apple-touch-icon.png"]', "image/png"],
    ['link[rel="manifest"][href="/site.webmanifest"]', "manifest+json"],
  ];
  for (const [selector, type] of icons) {
    await expect(page.locator(selector)).toHaveCount(1);
    const href = await page.locator(selector).getAttribute("href");
    const response = await anonymous.get(href ?? "");
    expect(response.status(), href ?? "").toBe(200);
    expect(response.headers()["content-type"], href ?? "").toContain(type);
  }
  const manifest: unknown = await (await anonymous.get("/site.webmanifest")).json();
  const listed: unknown = typeof manifest === "object" && manifest !== null ? Reflect.get(manifest, "icons") : null;
  const sources = Array.isArray(listed) ? listed.map((i: unknown) => (typeof i === "object" && i !== null ? String(Reflect.get(i, "src")) : "")) : [];
  expect(sources.length).toBeGreaterThan(0);
  for (const src of sources) {
    expect((await anonymous.get(src)).status(), src).toBe(200);
  }
  await anonymous.dispose();
});

test("browses a Volume, follows another Session's changes, and downloads a file", async ({ context, page }) => {
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, E2E_TOKEN);
  const docs = await writer.mkdir(["Docs"]);
  await writer.writeFile(["Docs", "hello.txt"], HELLO);
  await writer.writeFile(["Docs", "zebra.txt"], "z".repeat(2048));

  // The start page lists only the Volumes on the web.
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Your Volumes" })).toBeVisible();
  await expect(page.getByText("alice@example.com")).toBeVisible();
  await expect(page.getByRole("link", { name: "FlareFS dev" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Hidden" })).toHaveCount(0);

  // Into the Volume, then the folder.
  await page.getByRole("link", { name: "FlareFS dev" }).click();
  await expect(page).toHaveURL("/v/dev/");
  await page.getByRole("link", { name: "Docs" }).click();
  await expect(page).toHaveURL("/v/dev/Docs/");
  const crumbs = page.getByRole("navigation", { name: "Folders" });
  await expect(crumbs).toHaveText(/Volumes\s*›\s*FlareFS dev\s*›\s*Docs/);
  const rows = page.locator("tbody tr");
  await expect(rows).toHaveCount(2);
  await expect(rows.nth(0)).toContainText("hello.txt");
  await expect(rows.nth(0)).toContainText("19 B");
  await expect(rows.nth(1)).toContainText("zebra.txt");

  // Sorting: by name descending, then by size descending.
  await page.getByRole("button", { name: "Name" }).click();
  await expect(rows.nth(0)).toContainText("zebra.txt");
  await page.getByRole("button", { name: "Size" }).click();
  await page.getByRole("button", { name: /Size/ }).click();
  await expect(rows.nth(0)).toContainText("zebra.txt");
  await page.getByRole("button", { name: /Name/ }).click();
  await expect(rows.nth(0)).toContainText("hello.txt");

  // Another Session's changes appear without a reload.
  await writer.mkdir(["Docs", "Later"]);
  await writer.writeFile(["Docs", "new.txt"], "new");
  await expect(rows).toHaveCount(4);
  await expect(rows.nth(0)).toContainText("Later");
  await expect(page.getByRole("link", { name: "new.txt", exact: true })).toBeVisible();
  await writer.unlink(docs.id, "new.txt");
  await expect(page.getByRole("link", { name: "new.txt", exact: true })).toHaveCount(0);
  await expect(rows).toHaveCount(3);

  // A download goes to the browser's download manager, under the file's name.
  const [download] = await Promise.all([
    page.waitForEvent("download"),
    page.getByRole("link", { name: "Download hello.txt" }).click(),
  ]);
  expect(download.suggestedFilename()).toBe("hello.txt");
  expect(await download.failure()).toBeNull();
  const href = await page.getByRole("link", { name: "Download hello.txt" }).getAttribute("href");
  const file = await context.request.get(href ?? "");
  expect(await file.text()).toBe(HELLO);
  expect(file.headers()["content-security-policy"]).toBe("sandbox");
  expect(file.headers()["content-type"]).toBe("text/plain; charset=utf-8");

  // Back up through the breadcrumbs.
  await crumbs.getByRole("link", { name: "FlareFS dev" }).click();
  await expect(page).toHaveURL("/v/dev/");
  await expect(page.getByRole("link", { name: "Docs" })).toBeVisible();
});

test("a phone shows the date and size under the name", async ({ context, page }) => {
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, E2E_TOKEN);
  await writer.mkdir(["Phone"]);
  await writer.writeFile(["Phone", "pocket.txt"], "x".repeat(2048));
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/v/dev/Phone/");
  const row = page.locator("tbody tr").first();
  await expect(row).toContainText("pocket.txt");
  await expect(row.locator(".details")).toContainText("2.0 KB");
  await expect(page.locator("td.date").first()).toBeHidden();
  await expect(row.locator(".details")).toBeVisible();
  await expect(page.getByRole("button", { name: "Size" })).toBeVisible();
});

test("a path that names nothing says so", async ({ page }) => {
  await signIn(page);
  await page.goto("/v/dev/Nowhere/");
  await expect(page.getByRole("alert")).toHaveText(/doesn't exist/);
});

test("a Volume off the web can't be opened", async ({ page }) => {
  await signIn(page);
  await page.goto("/v/hidden/");
  await expect(page.getByRole("alert")).toHaveText(/isn't on the web for you/);
});
