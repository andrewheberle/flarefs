import { expect, test } from "@playwright/test";
import { SHORT_TOKENS_PORT, SHORT_TOKEN_TTL_S } from "../playwright.config";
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
