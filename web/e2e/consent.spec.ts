import { createHash, randomBytes } from "node:crypto";
import { expect, test, type Page } from "@playwright/test";

/** The native hostname, which is also the Worker's OAuth server. */
const NATIVE = "http://127.0.0.1:8788";

/** The stand-in identity provider (e2e/provider.ts), on another origin than the Worker. */
const PROVIDER = "http://127.0.0.1:8790";

/** Where the MCP client takes its answer. Nothing listens there: the tests watch the browser ask for it. */
const CLIENT_REDIRECT = "https://agent.example/callback";

/** Registers an MCP client, as claude.ai does, and returns its client ID. */
async function registerClient(): Promise<string> {
  const response = await fetch(`${NATIVE}/oauth/register`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      client_name: "An agent",
      redirect_uris: [CLIENT_REDIRECT],
      token_endpoint_auth_method: "none",
      grant_types: ["authorization_code", "refresh_token"],
      response_types: ["code"],
    }),
  });
  expect(response.status).toBe(201);
  const body: unknown = await response.json();
  const id: unknown = typeof body === "object" && body !== null ? Reflect.get(body, "client_id") : undefined;
  expect(typeof id).toBe("string");
  return String(id);
}

/** Opens a new MCP client's consent page in `page`. */
async function openConsent(page: Page): Promise<void> {
  const url = new URL(`${NATIVE}/authorize`);
  url.searchParams.set("response_type", "code");
  url.searchParams.set("client_id", await registerClient());
  url.searchParams.set("redirect_uri", CLIENT_REDIRECT);
  url.searchParams.set("state", "client-state");
  url.searchParams.set("code_challenge", createHash("sha256").update(randomBytes(32).toString("base64url")).digest("base64url"));
  url.searchParams.set("code_challenge_method", "S256");
  url.searchParams.set("resource", `${NATIVE}/mcp`);
  await page.goto(url.toString());
  await expect(page.getByRole("heading", { name: "Allow An agent to read your files?" })).toBeVisible();
}

/**
 * Clicks `button` on the consent page and returns the client's redirect URI
 * as the browser asked for it. A browser holds the redirects after a form's
 * post to the page's form-action, so this fails if the policy stops them.
 */
async function answer(page: Page, button: string): Promise<URL> {
  const back = page.waitForRequest((r) => r.url().startsWith(CLIENT_REDIRECT), { timeout: 10_000 });
  await page.getByRole("button", { name: button }).click();
  return new URL((await back).url());
}

test("allowing an MCP client goes on to the provider and back to the client with a code", async ({ page }) => {
  await fetch(`${PROVIDER}/as?email=${encodeURIComponent("alice@example.com")}`);
  await openConsent(page);
  const back = await answer(page, "Allow");
  expect(back.searchParams.get("code")).not.toBeNull();
  expect(back.searchParams.get("state")).toBe("client-state");
});

test("denying an MCP client sends the browser back to the client with access_denied", async ({ page }) => {
  await openConsent(page);
  const back = await answer(page, "Deny");
  expect(back.searchParams.get("error")).toBe("access_denied");
  expect(back.searchParams.get("state")).toBe("client-state");
});
