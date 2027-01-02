import { readFile } from "node:fs/promises";
import { expect, request, test, type Locator, type Page, type Route } from "@playwright/test";
import { announcements } from "./announced";
import { droppable, slowReplies, stayDown, troubleListing, troubleReading, unanswered } from "./connection";
import { expectHeadingFocused, pressOn } from "./keyboard";
import { Code } from "../src/gen/flarefs/v1/flarefs_pb";
import { Writer, writerKey } from "./writer";

/** The native hostname, where the writer uploads chunks with a service account's key. */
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

test("_headers gives the app's files the headers the Worker does", async ({ request: client }) => {
  const sent = (await client.get("/")).headers();
  const file = await readFile("public/_headers", "utf8");
  const listed = [...file.matchAll(/^ {2}([\w-]+): (.+)$/gm)].map(([, name = "", value = ""]): [string, string] => [name.toLowerCase(), value]);
  expect(listed.map(([name]) => name)).toEqual(["content-security-policy", "x-content-type-options", "referrer-policy"]);
  for (const [name, value] of listed) {
    // A static file can't name the WebSocket's origin, which 'self' covers.
    expect(sent[name]?.replace(" ws://localhost:8788", ""), name).toBe(value);
  }
});

test("browses a Volume, follows another Session's changes, and downloads a file", async ({ context, page }) => {
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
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
  expect(file.headers()["content-security-policy"]).toBe("sandbox; frame-ancestors 'none'");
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
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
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

/** An email of 60 characters with nowhere to break. */
const LONG_EMAIL = `${"w".repeat(48)}@example.com`;

for (const width of [320, 390, 700, 1280]) {
  test(`a long email leaves Sign out beside the start page's heading, ${String(width)} px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await signIn(page, LONG_EMAIL);
    const heading = page.getByRole("heading", { name: "Your Volumes" });
    const signOut = page.getByRole("button", { name: "Sign out" });
    const expectBeside = async (): Promise<void> => {
      await expect(signOut).toBeInViewport({ ratio: 1 });
      const headingBox = await heading.boundingBox();
      const buttonBox = await signOut.boundingBox();
      if (headingBox === null || buttonBox === null) {
        throw new Error("the heading or Sign out isn't shown");
      }
      expect(buttonBox.x).toBeGreaterThanOrEqual(headingBox.x + headingBox.width);
      // On its line: the button's middle is within the heading's height.
      expect(buttonBox.y + buttonBox.height / 2).toBeGreaterThan(headingBox.y);
      expect(buttonBox.y + buttonBox.height / 2).toBeLessThan(headingBox.y + headingBox.height);
      // No wider than the window, so nothing scrolls sideways.
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    };
    await expect(page.getByRole("link", { name: "FlareFS dev" })).toBeVisible();
    await expectBeside();

    // With no Volumes, the page gives the email a second time.
    await page.route(/\/api\/volumes$/, (route) => route.fulfill({ json: { email: LONG_EMAIL, volumes: [] } }));
    await page.goto("/");
    await expect(page.getByText("No Volumes are on the web for")).toBeVisible();
    await expectBeside();
  });
}

for (const width of [320, 390, 1280]) {
  test(`a long name with no spaces wraps in the heading and the folders above, ${String(width)} px wide`, async ({ context, page }) => {
    await page.setViewportSize({ width, height: 844 });
    await signIn(page);
    const expectFits = async (name: string): Promise<void> => {
      const shown = page.getByRole("navigation", { name: "Folders" }).getByText(name, { exact: true });
      await expect(shown).toBeInViewport({ ratio: 1 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    };
    const writerPage = await context.newPage();
    await writerPage.goto("/");
    const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
    const folder = `${String(width)}${"m".repeat(197)}`;
    const { id, parent } = await writer.mkdir([folder]);
    await writer.mkdir([folder, "Inner"]);
    await page.goto(`/v/dev/${folder}/`);
    await expect(page.getByRole("link", { name: "Inner", exact: true })).toBeVisible();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(folder);
    await expectFits(folder);
    await page.goto(`/v/dev/${folder}/Inner/`);
    await expect(page.getByText("This folder is empty.")).toBeVisible();
    await expectFits(folder);
    // Gone again, as another test tabs past every folder at the top of the Volume.
    await writer.rmdir(id, "Inner");
    await writer.rmdir(parent, folder);
  });

  test(`a Volume's label of 32 wide letters wraps, ${String(width)} px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await signIn(page);
    const label = "W".repeat(32);
    await page.route(/\/api\/volumes$/, (route) => route.fulfill({ json: { email: "alice@example.com", volumes: [{ id: "dev", label }] } }));
    for (const [path, role] of [
      ["/", "link"],
      ["/v/dev/", "heading"],
    ] as const) {
      await page.goto(path);
      if (role === "heading") {
        await expect(page.getByRole("toolbar")).toBeVisible();
      }
      await expect(page.getByRole(role, { name: label })).toBeInViewport({ ratio: 1 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth), path).toBeLessThanOrEqual(width);
    }
  });
}

/** The contrast of two opaque colours, as the browser computed them, rounded down to two decimal places. */
function contrast(a: string, b: string): number {
  const luminance = (colour: string): number => {
    const [r = 0, g = 0, blue = 0] = (colour.match(/[\d.]+/g) ?? []).map((v) => {
      const c = Number(v) / 255;
      return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * blue;
  };
  const [dark = 0, light = 0] = [luminance(a), luminance(b)].sort((x, y) => x - y);
  return Math.floor(((light + 0.05) / (dark + 0.05)) * 100) / 100;
}

for (const colorScheme of ["light", "dark"] as const) {
  test(`a text field has an edge that can be seen, in a ${colorScheme} browser`, async ({ page }, info) => {
    await page.emulateMedia({ colorScheme });
    await signIn(page);
    await page.goto("/v/dev/");
    await page.getByRole("button", { name: "New folder" }).click();
    const dialog = page.getByRole("dialog");
    const field = dialog.getByLabel("Name");
    await expect(field).toHaveCSS("border-style", "solid");
    await expect(field).toHaveCSS("border-width", "1px");
    const edge = await field.evaluate((e) => getComputedStyle(e).borderTopColor);
    // With what's inside it, and with the dialog around it.
    const ratios = [];
    for (const part of [field, dialog]) {
      ratios.push(contrast(edge, await part.evaluate((e) => getComputedStyle(e).backgroundColor)));
    }
    info.annotations.push({ type: "contrast", description: ratios.join(", ") });
    expect(Math.min(...ratios)).toBeGreaterThanOrEqual(3);
  });
}

test("hidden files are left out until the user asks for them", async ({ context, page }) => {
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  const folder = await writer.mkdir(["Tidy"]);
  await writer.mkdir(["Tidy", ".Trash-1000"]);
  const stored = await writer.mkdir(["Tidy", "System"]);
  await writer.setAttributes(stored.id, 0x2);

  const rows = page.locator("tbody tr");
  const toggle = page.getByRole("checkbox", { name: "Show hidden files" });
  await page.goto("/v/dev/Tidy/");
  await expect(toggle).not.toBeChecked();
  await expect(rows).toHaveText(["This folder has only hidden items."]);

  // Another Session's changes follow the same rule: a new dotfile, then one
  // renamed to an ordinary name and back, and an attribute set and cleared.
  const notes = await writer.mkdir(["Tidy", "Notes"]);
  await expect(rows).toHaveCount(1);
  await expect(rows.nth(0)).toContainText("Notes");
  await writer.rename(folder.id, ".Trash-1000", "Trash");
  await expect(rows).toHaveCount(2);
  await writer.rename(folder.id, "Trash", ".Trash-1000");
  await expect(rows).toHaveCount(1);
  await writer.setAttributes(notes.id, 0x2);
  await expect(rows).toHaveText(["This folder has only hidden items."]);
  await writer.setAttributes(notes.id, 0);
  await expect(rows).toHaveCount(1);
  await expect(rows.nth(0)).toContainText("Notes");

  // The choice survives a reload, and holds in other folders.
  await toggle.check();
  await expect(rows).toHaveCount(3);
  await page.reload();
  await expect(toggle).toBeChecked();
  await expect(rows).toHaveCount(3);
  await page.getByRole("link", { name: ".Trash-1000" }).click();
  await expect(page).toHaveURL("/v/dev/Tidy/.Trash-1000/");
  await expect(toggle).toBeChecked();
  await expect(rows).toHaveText(["This folder is empty."]);

  // A link to a hidden folder opens with hidden files left out too.
  await toggle.uncheck();
  await page.reload();
  await expect(toggle).not.toBeChecked();
  await expect(rows).toHaveText(["This folder is empty."]);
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

test("a dropped connection keeps the listing and the selection, and brings both up to date once it's back", async ({ context, page }) => {
  const drop = await droppable(page);
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  const folder = await writer.mkdir(["Blip"]);
  await writer.mkdir(["Blip", "Inner"]);
  for (const name of ["a.txt", "b.txt", "c.txt"]) {
    await writer.writeFile(["Blip", name], name);
  }
  const rows = page.locator("tbody tr");
  const box = (name: string): Locator => page.getByRole("checkbox", { name: `Select ${name}`, exact: true });
  const notice = page.getByText("You can't make changes until it's back, and this list may be out of date.");
  await page.goto("/v/dev/Blip/");
  await box("a.txt").check();
  await box("b.txt").check();
  const reconnect = await stayDown(page);
  await drop();
  await expect(notice).toBeVisible();
  await expect(rows).toHaveCount(4);
  await expect(page.getByText("2 selected")).toBeVisible();

  // Selecting, sorting and downloading still work.
  await box("c.txt").check();
  await expect(page.getByText("3 selected")).toBeVisible();
  await page.getByRole("button", { name: /Name/ }).click();
  await expect(rows.nth(0)).toContainText("Inner");
  await expect(rows.nth(1)).toContainText("c.txt");
  const [download] = await Promise.all([page.waitForEvent("download"), page.getByRole("link", { name: "Download c.txt" }).click()]);
  expect(await download.failure()).toBeNull();

  await writer.unlink(folder.id, "a.txt");
  await writer.writeFile(["Blip", "d.txt"], "d");
  await expect(rows).toHaveCount(4);
  await reconnect();
  await expect(page.getByRole("link", { name: "d.txt", exact: true })).toBeVisible();
  await expect(notice).toHaveCount(0);
  await expect(page.getByRole("link", { name: "a.txt", exact: true })).toHaveCount(0);
  await expect(page.getByText("2 selected")).toBeVisible();
  await expect(box("b.txt")).toBeChecked();
  await expect(box("c.txt")).toBeChecked();
  await expect(box("d.txt")).not.toBeChecked();

  // A folder opened while it's down is listed once it's back.
  const again = await stayDown(page);
  await drop();
  await expect(notice).toBeVisible();
  await page.getByRole("link", { name: "Inner" }).click();
  await expect(page).toHaveURL("/v/dev/Blip/Inner/");
  await expect(rows).toHaveCount(0);
  await expect(page.getByText("The connection dropped. Reconnecting…")).toBeVisible();
  await again();
  await expect(rows).toHaveText(["This folder is empty."]);
});

test("an item moved away while the connection was down isn't selected if it comes back", async ({ context, page }) => {
  const drop = await droppable(page);
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  const folder = await writer.mkdir(["Returns"]);
  const away = await writer.mkdir(["Away"]);
  await writer.writeFile(["Returns", "a.txt"], "a");
  await writer.writeFile(["Returns", "b.txt"], "b");
  await page.goto("/v/dev/Returns/");
  await page.getByRole("checkbox", { name: "Select a.txt" }).check();
  await page.getByRole("checkbox", { name: "Select b.txt" }).check();
  const reconnect = await stayDown(page);
  await drop();
  await expect(page.getByText("Reconnecting…")).toBeVisible();
  await writer.move(folder.id, "a.txt", away.id);
  await reconnect();
  await expect(page.getByText("1 selected")).toBeVisible();
  await writer.move(away.id, "a.txt", folder.id);
  await expect(page.getByRole("checkbox", { name: "Select a.txt" })).not.toBeChecked();
  await expect(page.getByRole("checkbox", { name: "Select b.txt" })).toBeChecked();
});

test("the Volume's ID never shows in place of its label", async ({ page }) => {
  const drop = await droppable(page);
  await signIn(page);
  const crumbs = page.getByRole("navigation", { name: "Folders" });
  let answer = (): void => undefined;
  const asked = new Promise<void>((resolve) => {
    answer = resolve;
  });
  await page.route(
    /\/api\/volumes$/,
    async (route) => {
      await asked;
      await route.continue();
    },
    { times: 1 },
  );
  await page.goto("/v/dev/");
  await expect(page.getByText("Connecting…")).toBeVisible();
  await expect(crumbs).toHaveText(/^Volumes\s*›\s*Volume$/);
  await expect(page).toHaveTitle("FlareFS");
  answer();
  await expect(crumbs).toHaveText(/Volumes\s*›\s*FlareFS dev/);
  await expect(page).toHaveTitle("FlareFS dev · FlareFS");
  await expect(page.getByRole("toolbar")).toBeVisible();
  const reconnect = await stayDown(page);
  await drop();
  await expect(page.getByText("Reconnecting…")).toBeVisible();
  await expect(crumbs).toHaveText(/Volumes\s*›\s*FlareFS dev/);
  await expect(page).toHaveTitle("FlareFS dev · FlareFS");
  await reconnect();
  await expect(page.getByText("Reconnecting…")).toHaveCount(0);

  // One the user can't open has no label to show.
  await page.goto("/v/hidden/");
  await expect(page.getByRole("alert")).toBeVisible();
  await expect(crumbs).toHaveText(/^Volumes\s*›\s*Volume$/);
  await expect(page).toHaveTitle("FlareFS");
});

test("moving to another page by keyboard puts the focus on its heading, and the first load leaves it alone", async ({ context, page }) => {
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Keys"]);
  await writer.mkdir(["Keys", "Inner"]);
  const heading = page.locator("h1");
  await page.goto("/");
  await expect(page.getByRole("link", { name: "FlareFS dev" })).toBeVisible();
  await expect(heading).toHaveText("Your Volumes");
  await expect(page.locator("body")).toBeFocused();

  // By a link: a Volume, a folder, one in it, and one above.
  await pressOn(page, page.getByRole("link", { name: "FlareFS dev" }));
  await expectHeadingFocused(page, "FlareFS dev");
  await pressOn(page, page.getByRole("link", { name: "Keys", exact: true }));
  await expectHeadingFocused(page, "Keys");
  await pressOn(page, page.getByRole("link", { name: "Inner", exact: true }));
  await expectHeadingFocused(page, "Inner");
  await page.keyboard.press("Shift+Tab");
  await expect(page.getByRole("link", { name: "Keys", exact: true })).toBeFocused();
  await page.keyboard.press("Enter");
  await expectHeadingFocused(page, "Keys");

  // A heading isn't a Tab stop: Tab goes on from it, and Shift+Tab passes over it.
  const newFolder = page.getByRole("button", { name: "New folder" });
  await expect(newFolder).toBeVisible();
  await page.keyboard.press("Tab");
  await expect(newFolder).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(page.getByRole("link", { name: "FlareFS dev" })).toBeFocused();

  // By Back and Forward, as far as the start page. Headless Chromium has none
  // of the browser's own shortcuts for them.
  await page.goBack();
  await expectHeadingFocused(page, "Inner");
  await page.goBack();
  await expectHeadingFocused(page, "Keys");
  await page.goBack();
  await expectHeadingFocused(page, "FlareFS dev");
  await page.goBack();
  await expectHeadingFocused(page, "Your Volumes");
  await page.goForward();
  await expectHeadingFocused(page, "FlareFS dev");

  // A folder loaded afresh leaves the focus alone too.
  await page.goto("/v/dev/Keys/");
  await expect(page.getByRole("link", { name: "Inner", exact: true })).toBeVisible();
  await expect(heading).toHaveText("Keys");
  await expect(page.locator("body")).toBeFocused();
});

test("going back with a dialog open closes it, and puts the focus on the heading", async ({ context, page }) => {
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Leaving"]);
  await page.goto("/v/dev/");
  await pressOn(page, page.getByRole("link", { name: "Leaving", exact: true }));
  await expectHeadingFocused(page, "Leaving");
  await pressOn(page, page.getByRole("button", { name: "New folder" }));
  await expect(page.getByRole("dialog").getByLabel("Name")).toBeFocused();
  await page.goBack();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Leaving", exact: true })).toBeVisible();
  await expectHeadingFocused(page, "FlareFS dev");
});

test("every page has one level-one heading, while it loads and when it can't", async ({ page }) => {
  await signIn(page);
  const heading = page.locator("h1");
  let answer = (): void => undefined;
  const asked = new Promise<void>((resolve) => {
    answer = resolve;
  });
  await page.route(/\/api\/volumes$/, async (route) => {
    await asked;
    await route.abort();
  });
  await page.goto("/");
  await expect(page.getByText("Loading…")).toBeVisible();
  await expect(heading).toHaveText("Your Volumes");
  answer();
  await expect(page.getByRole("alert")).toContainText("Your Volumes couldn't be loaded");
  await expect(heading).toHaveText("Your Volumes");
  // A Volume whose label isn't known yet.
  await page.goto("/v/dev/");
  await expect(page.getByText("Reconnecting…")).toBeVisible();
  await expect(heading).toHaveText("Volume");
  await page.unroute(/\/api\/volumes$/);
  await expect(heading).toHaveText("FlareFS dev");

  const others = [
    ["/v/hidden/", "Volume"],
    ["/v/dev/Nowhere/", "Nowhere"],
    ["/nothing/here", "There's nothing here"],
  ] as const;
  for (const [path, name] of others) {
    await page.goto(path);
    await expect(heading, path).toHaveText(name);
  }
});

test("the last folder's listing goes as soon as another is opened, before a key can reach it", async ({ context, page }) => {
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Gone"]);
  await writer.mkdir(["Gone", "Next"]);
  await page.goto("/v/dev/Gone/");
  const left = await page.getByRole("link", { name: "Next", exact: true }).evaluate(async (next: HTMLElement) => {
    next.click();
    // The next task, which is as soon as the browser could handle a key.
    await new Promise((resolve) => {
      const { port1, port2 } = new MessageChannel();
      port1.onmessage = resolve;
      port2.postMessage(null);
    });
    return { heading: document.querySelector("h1")?.textContent, toolbars: document.querySelectorAll(".toolbar").length };
  });
  expect(left).toEqual({ heading: "Next", toolbars: 0 });
  await expect(page.locator("tbody tr")).toHaveText(["This folder is empty."]);
});

/** The page's status message that says `text`. */
const status = (page: Page, text: string): Locator => page.getByRole("status").filter({ hasText: text });

/** Holds back the answers to which Volumes there are, until the returned function is called. */
async function slowVolumes(page: Page): Promise<() => void> {
  let answer = (): void => undefined;
  const asked = new Promise<void>((resolve) => {
    answer = resolve;
  });
  await page.route(/\/api\/volumes$/, async (route) => {
    await asked;
    await route.continue();
  });
  return () => {
    answer();
  };
}

test("loading is a status message only once it has lasted, and moving between folders that load at once says nothing", async ({ context, page }) => {
  const announced = await announcements(page);
  const replies = await slowReplies(page);
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Quiet"]);
  await writer.mkdir(["Quiet", "Inner"]);

  // The Volumes.
  const answer = await slowVolumes(page);
  await page.goto("/");
  await expect(page.getByText("Loading…")).toBeVisible();
  expect(await announced()).toEqual([]);
  await expect(status(page, "Loading…")).toBeVisible();
  await expect(page.getByText("Loading…")).toHaveCount(1);
  answer();
  await expect(page.getByRole("link", { name: "FlareFS dev" })).toBeVisible();
  await expect(page.getByRole("status")).toHaveText("");
  expect(await announced()).toEqual(["Loading…"]);

  // Folders that load at once.
  await page.goto("/v/dev/");
  await page.getByRole("link", { name: "Quiet", exact: true }).click();
  await page.getByRole("link", { name: "Inner", exact: true }).click();
  await expect(page.locator("tbody tr")).toHaveText(["This folder is empty."]);
  expect(await announced()).toEqual([]);

  // One that doesn't.
  replies.hold();
  await page.getByRole("link", { name: "Quiet", exact: true }).click();
  await expect(page.getByText("Loading…")).toBeVisible();
  await expect(status(page, "Loading…")).toBeVisible();
  await replies.release();
  await expect(page.getByRole("link", { name: "Inner", exact: true })).toBeVisible();
  await expect(page.getByText("Loading…")).toHaveCount(0);
  expect(await announced()).toEqual(["Loading…"]);
});

test("connecting, reconnecting before a folder has shown, and being connected are status messages, once each", async ({ page }) => {
  const announced = await announcements(page);
  await signIn(page);
  const answer = await slowVolumes(page);
  await page.goto("/v/dev/Nowhere/Else/");
  await expect(page.getByText("Connecting…")).toBeVisible();
  await expect(status(page, "Connecting…")).toBeVisible();
  await expect(page.getByText("Connecting…")).toHaveCount(1);
  expect(await announced()).toEqual(["Connecting…"]);
  // Opening another folder meanwhile is still the same wait. Long enough for
  // it to be said again, if it were.
  await page.getByRole("link", { name: "Nowhere", exact: true }).click();
  await expectHeadingFocused(page, "Nowhere");
  await page.waitForTimeout(1_500);
  expect(await announced()).toEqual(["Connecting…"]);
  answer();
  await expect(page.getByRole("alert")).toHaveText(/doesn't exist/);
  await expect(page.getByRole("status").filter({ hasText: /\S/ })).toHaveCount(0);
  expect(await announced()).toEqual(["Connecting…", "This folder doesn't exist, or has been moved or deleted."]);

  // More than one attempt fails.
  let attempts = 0;
  await page.unroute(/\/api\/volumes$/);
  await page.route(/\/api\/volumes$/, (route) => {
    attempts++;
    return route.abort();
  });
  await page.goto("/v/dev/");
  await expect(status(page, "Reconnecting…")).toBeVisible();
  await expect.poll(() => attempts).toBeGreaterThan(1);
  await page.unroute(/\/api\/volumes$/);
  await expect(status(page, "Connected.")).toHaveCount(1);
  await expect(page.getByRole("toolbar")).toBeVisible();
  expect(await announced()).toEqual([expect.stringMatching(/ Reconnecting…$/), "Connected."]);
});

test("a dropped connection and its return are status messages, once each, whatever is opened meanwhile", async ({ context, page }) => {
  const announced = await announcements(page);
  const drop = await droppable(page);
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Heard"]);
  await writer.mkdir(["Heard", "Inner"]);
  await page.goto("/v/dev/Heard/");
  await expect(page.getByRole("link", { name: "Inner", exact: true })).toBeVisible();
  const notice = "The connection dropped. Reconnecting… You can't make changes until it's back, and this list may be out of date.";
  for (const opens of [false, true]) {
    const before = (await announced()).length;
    const reconnect = await stayDown(page);
    await drop();
    await expect(status(page, "Reconnecting…")).toHaveText(notice);
    if (opens) {
      await page.getByRole("link", { name: "Inner", exact: true }).click();
      await expect(status(page, "Reconnecting…")).toHaveText("The connection dropped. Reconnecting…");
    }
    await reconnect();
    await expect(status(page, "Connected.")).toHaveCount(1);
    await expect(page.getByText("Reconnecting…")).toHaveCount(0);
    expect((await announced()).slice(before)).toEqual([notice, "Connected."]);
  }
});

test("being connected again isn't said a second time once a folder that was slow to load is there", async ({ context, page }) => {
  const announced = await announcements(page);
  const trouble = await troubleReading(page, "Sluggish", "held");
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Sluggish"]);
  await page.goto("/v/dev/");
  await expect(page.getByRole("link", { name: "Sluggish", exact: true })).toBeVisible();
  const reconnect = await stayDown(page);
  await trouble.drop();
  await expect(status(page, "Reconnecting…")).toBeVisible();
  await page.getByRole("link", { name: "Sluggish", exact: true }).click();
  await reconnect();
  await expect(status(page, "Loading…")).toBeVisible();
  await trouble.release();
  await expect(page.locator("tbody tr")).toHaveText(["This folder is empty."]);
  expect(await announced()).toEqual([expect.stringMatching(/^The connection dropped/), "Connected.", "Loading…"]);
});

test("the number selected is said again when a folder that couldn't be read comes back with its selection", async ({ context, page }) => {
  const announced = await announcements(page);
  const trouble = await troubleReading(page, "Recovers", "refused");
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Recovers"]);
  await writer.mkdir(["Recovers", "Inner"]);
  await page.goto("/v/dev/Recovers/");
  await page.getByRole("checkbox", { name: "Select Inner" }).check();
  await expect(status(page, "1 selected")).toBeVisible();
  await trouble.drop();
  await expect(page.getByRole("alert")).toContainText("This folder couldn't be listed");
  await expect(status(page, "1 selected")).toHaveCount(0);
  const before = (await announced()).length;
  await trouble.drop();
  await expect(status(page, "1 selected")).toBeVisible();
  expect((await announced()).slice(before)).toContain("1 selected");
});

test("a Volume that's no longer the user's once the connection drops isn't said to be reconnecting", async ({ page }) => {
  const drop = await droppable(page);
  await signIn(page);
  await page.goto("/v/dev/");
  await expect(page.getByRole("toolbar")).toBeVisible();
  await page.route(/\/api\/volumes$/, (route) => route.fulfill({ json: { email: "alice@example.com", volumes: [] } }));
  await drop();
  await expect(page.getByRole("alert")).toHaveText(/isn't on the web for you/);
  await expect(page.getByRole("status")).toHaveText("");
  await expect(page.getByText("Reconnecting…")).toHaveCount(0);
});

test("the number selected is a status message, said once when everything is selected", async ({ context, page }) => {
  const announced = await announcements(page);
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Many"]);
  for (const name of ["One", "Two", "Three"]) {
    await writer.mkdir(["Many", name]);
  }
  await page.goto("/v/dev/Many/");
  const newFolder = page.getByRole("button", { name: "New folder" });
  const before = await newFolder.boundingBox();
  const all = page.getByRole("checkbox", { name: "Select all" });
  await all.check();
  await expect(status(page, "3 selected")).toBeVisible();
  expect(await announced()).toEqual(["3 selected"]);
  await page.getByRole("checkbox", { name: "Select Two" }).uncheck();
  await expect(status(page, "2 selected")).toBeVisible();
  await all.check();
  await all.uncheck();
  await expect(page.getByText("selected")).toHaveCount(0);
  expect(await announced()).toEqual(["3 selected", "2 selected", "3 selected"]);
  // The empty message takes no room.
  const toolbar = await page.getByRole("toolbar").boundingBox();
  expect(await newFolder.boundingBox()).toEqual(before);
  expect(before?.x).toBe(toolbar?.x);
});

/** The ways a request to the Worker fails, and what the page then says of it. */
const FAILURES: readonly { readonly name: string; readonly fail: (route: Route) => Promise<void>; readonly reason: string }[] = [
  { name: "a 500", fail: (route) => route.fulfill({ status: 500, body: "secret detail" }), reason: "Error 500" },
  { name: "no answer", fail: (route) => route.abort(), reason: "No answer" },
];

/** Notes on the page that it's this load of it, and returns what says whether it still is. */
async function sameLoad(page: Page): Promise<() => Promise<boolean>> {
  await page.evaluate(() => Reflect.set(window, "sameLoad", true));
  return () => page.evaluate(() => Reflect.get(window, "sameLoad") === true);
}

for (const { name, fail, reason } of FAILURES) {
  test(`after ${name}, the start page says so in plain words, and Try again loads the Volumes`, async ({ page }) => {
    const announced = await announcements(page);
    await signIn(page);
    await page.route(/\/api\/volumes$/, fail, { times: 2 });
    await page.goto("/");
    const message = "Your Volumes couldn't be loaded. Try again in a minute.";
    await expect(page.getByRole("alert")).toHaveText(message);
    await expect(page.locator("main")).toHaveText(`Your Volumes${message}Try again${reason}, loading the Volumes`);
    const stillHere = await sameLoad(page);

    // Failing again says it again, and leaves the focus on the button.
    const again = page.getByRole("button", { name: "Try again" });
    await pressOn(page, again);
    await expect.poll(announced).toEqual([message, message]);
    await expect(again).toBeFocused();

    // It says that it's loading meanwhile, and asks only once however often it's pressed.
    const answer = await slowVolumes(page);
    let asked = 0;
    page.on("request", (request) => {
      asked += request.url().endsWith("/api/volumes") ? 1 : 0;
    });
    await page.keyboard.press("Enter");
    await expect(page.getByText("Loading…")).toBeVisible();
    await expect(page.getByRole("alert")).toHaveCount(0);
    await expect(page.getByText(reason)).toHaveCount(0);
    await expect(again).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(status(page, "Loading…")).toBeVisible();
    answer();
    await expect(page.getByRole("link", { name: "FlareFS dev" })).toBeVisible();
    await expect(again).toHaveCount(0);
    await expectHeadingFocused(page, "Your Volumes");
    expect(asked).toBe(1);
    expect(await announced()).toEqual([message, message, "Loading…"]);
    expect(await stillHere()).toBe(true);
  });

  test(`after ${name}, a folder says so in plain words, and Try again lists it`, async ({ context, page }) => {
    const announced = await announcements(page);
    // A listing goes over the Session, and asks the Worker only to renew the
    // sign-in, which these make it do.
    const release = await troubleListing(page, "Fails", [Code.SIGN_IN_EXPIRED, Code.SIGN_IN_EXPIRED, "held"]);
    await page.route(/\/session\/renew$/, fail, { times: 2 });
    await signIn(page);
    const writerPage = await context.newPage();
    await writerPage.goto("/");
    const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
    await writer.mkdir([`Try ${reason}`]);
    await writer.mkdir([`Try ${reason}`, "Fails"]);
    await writer.mkdir([`Try ${reason}`, "Fails", "Inner"]);
    await page.goto(`/v/dev/Try ${reason}/Fails/`);
    const message = "This folder couldn't be listed. Try again in a minute.";
    await expect(page.getByRole("alert")).toHaveText(message);
    await expect(page.locator(".trouble")).toHaveText(`${message}Try again${reason}, listing a folder`);
    const stillHere = await sameLoad(page);

    const again = page.getByRole("button", { name: "Try again" });
    await pressOn(page, again);
    await expect.poll(announced).toEqual([message, message]);
    await expect(again).toBeFocused();

    await page.keyboard.press("Enter");
    await expect(page.getByText("Loading…")).toBeVisible();
    await expect(page.getByRole("alert")).toHaveCount(0);
    await expect(again).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(status(page, "Loading…")).toBeVisible();
    await release();
    await expect(page.getByRole("link", { name: "Inner", exact: true })).toBeVisible();
    await expect(again).toHaveCount(0);
    await expectHeadingFocused(page, "Fails");
    expect(await announced()).toEqual([message, message, "Loading…"]);
    expect(await stillHere()).toBe(true);
  });

  test(`after ${name}, a Volume that can't be opened says so in plain words, and opens by itself`, async ({ page }) => {
    await signIn(page);
    await page.route(/\/api\/volumes$/, fail, { times: 1 });
    await page.goto("/v/dev/");
    await expect(status(page, "Reconnecting…")).toHaveText("This Volume couldn't be opened. Reconnecting…");
    await expect(page.getByText(`${reason}, connecting to a Volume`, { exact: true })).toBeVisible();
    await expect(page.getByRole("toolbar")).toBeVisible();
    await expect(page.getByText("connecting to a Volume")).toHaveCount(0);
  });
}

test("a folder that couldn't be listed can't be tried again while the connection is down, and is once it's back", async ({ context, page }) => {
  const trouble = await troubleReading(page, "Recovers too", "refused");
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Recovers too"]);
  await page.goto("/v/dev/Recovers too/");
  await expect(page.getByRole("toolbar")).toBeVisible();
  await trouble.drop();
  await expect(page.locator(".trouble")).toContainText("Refused (ACCESS_DENIED), listing a folder");
  await expect(page.getByText("refused by the test")).toHaveCount(0);
  const again = page.getByRole("button", { name: "Try again" });
  const reconnect = await stayDown(page);
  await trouble.drop();
  await expect(again).toHaveAttribute("aria-disabled", "true");
  await pressOn(page, again);
  await expect(page.getByRole("alert")).toHaveText("This folder couldn't be listed. Try again in a minute.");
  await reconnect();
  await expect(page.locator("tbody tr")).toHaveText(["This folder is empty."]);
  await expectHeadingFocused(page, "Recovers too");
});

test("a start page that gets no answer says so after 30 seconds, and so does its Try again", async ({ page }) => {
  await signIn(page);
  await page.clock.install();
  let asked = 0;
  await page.route(/\/api\/volumes$/, () => {
    asked++;
  });
  await page.goto("/");
  const again = page.getByRole("button", { name: "Try again" });
  for (const n of [1, 2]) {
    await expect.poll(() => asked).toBe(n);
    await expect(page.getByText("Loading…")).toBeVisible();
    await page.clock.fastForward(30_000);
    await expect(page.getByRole("alert")).toHaveText("Your Volumes couldn't be loaded. Try again in a minute.");
    await expect(page.getByText("No answer, loading the Volumes", { exact: true })).toBeVisible();
    if (n === 2) {
      await page.unroute(/\/api\/volumes$/);
    }
    await again.click();
  }
  await expect(page.getByRole("link", { name: "FlareFS dev" })).toBeVisible();
});

test("a folder that's never answered is asked for on two connections, then offers Try again, and the page stays connected", async ({ context, page }) => {
  const trouble = await unanswered(page, (call) => call.case === "lookup" && call.value.path.at(-1) === "Silent");
  await signIn(page);
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Silent"]);
  await writer.mkdir(["Silent", "Inner"]);
  await page.goto("/v/dev/Silent/");
  await trouble.waitOut(1);
  await expect(status(page, "Reconnecting…")).toHaveText("The connection dropped. Reconnecting…");
  await trouble.waitOut(2);
  await expect(page.locator(".trouble")).toHaveText("This folder couldn't be listed. Try again in a minute.Try againNo answer, listing a folder");
  const again = page.getByRole("button", { name: "Try again" });
  await expect(again).toBeEnabled();
  expect(trouble.connections()).toBe(3);

  // With no call waiting, nothing runs out.
  await page.clock.fastForward(120_000);
  await page.waitForTimeout(1_500);
  expect(trouble.connections()).toBe(3);
  expect(trouble.left()).toBe(2);

  trouble.answer();
  await again.click();
  await expect(page.getByRole("link", { name: "Inner", exact: true })).toBeVisible();
  expect(trouble.connections()).toBe(3);
});

test("a Session that isn't opened within 30 seconds, and a sign-in check before a reconnect, are each tried again", async ({ page }) => {
  const trouble = await unanswered(page, (call) => call.case === "hello");
  await signIn(page);
  await page.goto("/v/dev/");
  await expect.poll(trouble.left).toBe(1);
  let asked = 0;
  await page.route(/\/api\/volumes$/, () => {
    asked++;
  });
  await trouble.waitOut(1);
  await expect(status(page, "Reconnecting…")).toHaveText("This Volume couldn't be opened. Reconnecting…");
  await expect(page.getByText("No answer, connecting to a Volume", { exact: true })).toBeVisible();

  await expect.poll(() => asked).toBe(1);
  await page.unroute(/\/api\/volumes$/);
  trouble.answer();
  await page.clock.fastForward(30_000);
  await expect(page.getByRole("toolbar")).toBeVisible();
  expect(trouble.connections()).toBe(2);
});
