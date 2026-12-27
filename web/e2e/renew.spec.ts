import { expect, test, type Route } from "@playwright/test";
import { SHORT_TOKENS_PORT, SHORT_TOKEN_TTL_S } from "../playwright.config";
import { droppable } from "./connection";
import { Writer, writerKey } from "./writer";

/** The server whose access tokens last a minute: its web and native hostnames. */
const WEB = `http://localhost:${String(SHORT_TOKENS_PORT)}`;
const NATIVE = `http://127.0.0.1:${String(SHORT_TOKENS_PORT)}`;

/** The stand-in identity provider (e2e/provider.ts). */
const PROVIDER = "http://127.0.0.1:8790";

test.use({ baseURL: WEB });

test("a browsed folder keeps updating across its sign-in's expiry, with no reconnect", async ({ context, page }) => {
  // Two expiries, and the writes around them.
  test.setTimeout((3 * SHORT_TOKEN_TTL_S + 60) * 1000);
  const sessions: string[] = [];
  page.on("websocket", (ws) => sessions.push(ws.url()));
  let renewals = 0;
  page.on("response", (response) => {
    if (response.url().endsWith("/session/renew") && response.status() === 200) {
      renewals++;
    }
  });

  await fetch(`${PROVIDER}/as?email=${encodeURIComponent("alice@example.com")}`);
  await page.goto("/login?next=/v/dev/");
  await expect(page).toHaveURL("/v/dev/");
  await expect(page.getByRole("navigation", { name: "Folders" })).toContainText("FlareFS dev");

  // The writer's Session doesn't renew, so it's opened again for each
  // change, after a request that renews the browser's cookies, which a
  // WebSocket upgrade doesn't.
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const key = await writerKey(NATIVE);
  const write = async (name: string): Promise<void> => {
    expect((await writerPage.request.get("/api/volumes")).status()).toBe(200);
    const writer = await Writer.open(writerPage, "dev", NATIVE, key);
    await writer.writeFile([name], name);
  };
  const rows = page.locator("tbody tr");

  await write("before.txt");
  await expect(rows.filter({ hasText: "before.txt" })).toHaveCount(1);
  for (const name of ["after-one.txt", "after-two.txt"]) {
    // Past the sign-in's expiry, with no call from the app meanwhile.
    await page.waitForTimeout((SHORT_TOKEN_TTL_S + 5) * 1000);
    await write(name);
    await expect(rows.filter({ hasText: name })).toHaveCount(1, { timeout: 15_000 });
  }

  expect(sessions.filter((url) => url.endsWith("/v1/volumes/dev/session"))).toHaveLength(1);
  await expect(page.getByText("Reconnecting")).toHaveCount(0);
  expect(renewals).toBeGreaterThanOrEqual(2);
});

test("a change waiting for a renewal when the connection drops says so, and isn't made later", async ({ context, page }) => {
  const drop = await droppable(page);
  await fetch(`${PROVIDER}/as?email=${encodeURIComponent("alice@example.com")}`);
  await page.goto("/login?next=/");
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir(["Held"]);
  await writer.mkdir(["Held", "Target"]);
  await writer.writeFile(["Held", "a.txt"], "a");
  await page.goto("/v/dev/Held/");
  await page.getByRole("checkbox", { name: "Select a.txt" }).check();
  const dialog = page.getByRole("dialog");

  // The sign-in lasts less than the margin, so every call renews it first.
  const late: Route[] = [];
  let holding = false;
  await page.route(/\/session\/renew$/, async (route) => {
    if (holding) {
      late.push(route);
    } else {
      await route.continue();
    }
  });
  const changes = [
    { open: "Rename", ready: () => dialog.getByLabel("Name").fill("b.txt"), act: "Rename", done: "renamed" },
    { open: "Move", ready: () => dialog.getByRole("button", { name: "Target" }).click(), act: "Move here", done: "moved" },
    { open: "Delete", ready: () => Promise.resolve(), act: "Delete", done: "deleted" },
  ];
  for (const { open, ready, act, done } of changes) {
    await page.getByRole("toolbar").getByRole("button", { name: open }).click();
    await ready();
    const button = dialog.getByRole("button", { name: act });
    await expect(button).toBeEnabled();
    const before = late.length;
    holding = true;
    await button.click();
    await expect.poll(() => late.length).toBeGreaterThan(before);
    holding = false;
    await drop();
    // While the renewal is still unanswered, before and after it reconnects.
    const alert = dialog.getByRole("alert");
    await expect(alert).toContainText(`"a.txt" may not have been ${done}, as the connection dropped.`);
    await expect(page.getByText("Reconnecting…")).toHaveCount(0);
    await expect(alert).toBeVisible();
    if (open === "Rename") {
      await expect(button).toBeEnabled();
    }
    await dialog.getByRole("button", { name: open === "Rename" ? "Cancel" : "Close" }).click();
    await expect(dialog).toHaveCount(0);
  }
  for (const route of late) {
    // Its page may have given up on it.
    await route.continue().catch(() => undefined);
  }
  // Another Session's change takes as long to show as a late one would.
  await writer.mkdir(["Held", "After"]);
  await expect(page.getByRole("link", { name: "After" })).toBeVisible();
  expect((await writer.list(["Held"])).map((e) => e.name).sort()).toEqual(["After", "Target", "a.txt"]);
  expect(await writer.list(["Held", "Target"])).toEqual([]);
});
