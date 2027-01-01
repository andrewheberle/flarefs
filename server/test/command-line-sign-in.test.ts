import { runInDurableObject } from "cloudflare:test";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { authenticateToken, oauthServer, userIdOf } from "../src/oauth";
import {
  Browser,
  DEVICE_A,
  DEVICE_B,
  IDP,
  IDP_CLIENT_ID,
  IDP_CLIENT_SECRET,
  OAUTH_VOLUMES,
  ORIGIN,
  authorize,
  authorizeUrl,
  cliClient,
  continueCli,
  decide,
  exchange,
  formFields,
  goBack,
  goOn,
  location,
  nextAddress,
  oauthEnv,
  refresh,
  registerMcpClient,
  returnFromProvider,
  signInCli,
  standInForProvider,
  unescaped,
  type ClientRequest,
  type Provider,
  type Tokens,
} from "./oidc";
import { TEST_ADMIN_TOKEN } from "./token";
import { send, signInWeb, webEnv } from "./web";

/** The page the command line's sign-in starts with, and when that sign-in replaces the Device's earlier Grant (ADR 0034). */

/** The config of {@link oauthEnv}'s OAuth server. */
const OAUTH_CONFIG = { origin: ORIGIN, provider: { issuer: IDP, clientId: IDP_CLIENT_ID, clientSecret: IDP_CLIENT_SECRET } };

let provider: Provider;

beforeEach(async () => {
  provider = await standInForProvider();
});

afterEach(() => {
  vi.restoreAllMocks();
});

/** Calls the admin routes' Grants. */
function grants(query: string, method = "GET", environment: Env = oauthEnv()): Promise<Response> {
  return send(new Request(`${ORIGIN}/v1/admin/grants?${query}`, { method, headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }), environment);
}

/** The IDs of `email`'s Grants. */
async function grantsOf(email: string): Promise<string[]> {
  return (await (await grants(`principal=${email}`)).json<{ grants: { id: string }[] }>()).grants.map((g) => g.id);
}

/** Opens a Session's WebSocket on the Volume for everyone with `token`, and returns the answer's status. */
async function session(token: string, environment: Env = oauthEnv()): Promise<number> {
  const response = await send(new Request(`${ORIGIN}/v1/volumes/open/session`, { headers: { Upgrade: "websocket", Authorization: `Bearer ${token}` } }), environment);
  response.webSocket?.accept();
  return response.status;
}

/** Signs `email` in on `device` as far as the code its client would exchange. */
async function codeFor(client: ClientRequest, email: string, environment: Env = oauthEnv()): Promise<URL> {
  const browser = new Browser(environment);
  const back = location(await returnFromProvider(browser, provider, await continueCli(browser, client), { email }));
  expect(back.searchParams.get("code")).not.toBeNull();
  return back;
}

/** The request {@link authorize} sends for `client`. */
async function requestOf(client: ClientRequest): Promise<Request> {
  return new Request(await authorizeUrl(client));
}

async function tokensFrom(response: Response): Promise<Tokens> {
  expect(response.status).toBe(200);
  return response.json<Tokens>();
}

/** The page's words, without its markup. */
function wordsOf(html: string): string {
  const main = /<main>([^]*)<\/main>/.exec(html)?.[1] ?? "";
  const text = [...main.matchAll(/(?:^|>)([^<]+)/g)].map(([, words = ""]) => words).join("");
  return unescaped(text).replace(/\s+/g, " ").trim();
}

describe("the page a command line sign-in starts with", () => {
  it("asks to continue, before going to the provider", async () => {
    const page = await authorize(new Browser(), await cliClient());
    expect(page.status).toBe(200);
    expect(page.headers.get("Location")).toBeNull();
    expect(page.headers.get("Content-Type")).toContain("text/html");
    const html = await page.text();
    expect(html).toContain("<title>Sign in to the FlareFS command line? · FlareFS</title>");
    expect(html).toContain("<h1>Sign in to the FlareFS command line?</h1>");
    expect(wordsOf(html)).toBe(
      "Sign in to the FlareFS command line? " +
        "The flarefs command line is asking to sign in as you, and will be able to use your files. " +
        "Continue only if you've just run flarefs login yourself, on this computer or another. " +
        "If you're asked to paste an address, paste it only into that command. " +
        "Continue Cancel",
    );
    expect(html).not.toContain("<script");
  });

  it("has the consent page's headers, and lets its form go only to this origin and back to the client", async () => {
    const page = await authorize(new Browser(), await cliClient());
    const consent = await authorize(new Browser(), await registerMcpClient());
    const policy = (response: Response): string => (response.headers.get("Content-Security-Policy") ?? "").replace(/nonce-[^']+/, "nonce-").replace(/form-action [^;]+/, "form-action");
    expect(policy(page)).toBe(policy(consent));
    expect(policy(page)).toContain("frame-ancestors 'none'");
    expect(page.headers.get("Content-Security-Policy")).toContain(`form-action 'self' http://127.0.0.1:49152;`);
    for (const header of ["X-Frame-Options", "X-Content-Type-Options", "Referrer-Policy", "Cache-Control"]) {
      expect(page.headers.get(header), header).toBe(consent.headers.get(header));
      expect(page.headers.get(header), header).not.toBeNull();
    }
  });

  it("goes on to the provider with Continue, and signs in on the Device that asked", async () => {
    const email = "ada.page@example.com";
    const client = await cliClient(DEVICE_B);
    const browser = new Browser();
    const upstream = await continueCli(browser, client);
    expect(upstream.origin).toBe(IDP);
    expect(await grantsOf(email)).toEqual([]);
    const tokens = await tokensFrom(await exchange(client, location(await returnFromProvider(browser, provider, upstream, { email }))));
    expect(await session(tokens.access_token)).toBe(101);
    const listed = await (await grants(`device=${DEVICE_B}`)).json<{ grants: { principal: string }[] }>();
    expect(listed.grants.map((g) => g.principal)).toContain(email);
  });

  it("sends the client back with access_denied with Cancel", async () => {
    const browser = new Browser();
    const fields = formFields(await (await authorize(browser, await cliClient())).text());
    const back = location(await decide(browser, fields, "deny"));
    expect(back.origin + back.pathname).toBe("http://127.0.0.1:49152/callback");
    expect(back.searchParams.get("error")).toBe("access_denied");
    expect(back.searchParams.get("state")).toBe("client-state");
    expect((await decide(browser, fields)).status).toBe(400);
  });

  it("is shown again at the next sign-in in the same browser", async () => {
    const browser = new Browser();
    const client = await cliClient();
    await returnFromProvider(browser, provider, await continueCli(browser, client));
    expect(browser.cookie("__Host-oauth-approvals")).toBeUndefined();
    const again = await authorize(browser, client);
    expect(again.status).toBe(200);
    expect(await again.text()).toContain("Sign in to the FlareFS command line?");
  });

  it("refuses a form without its Device ID, and is shown again", async () => {
    const browser = new Browser();
    const client = await cliClient();
    const { handle = "" } = formFields(await (await authorize(browser, client)).text());
    const refused = await decide(browser, { handle });
    expect(refused.status).toBe(400);
    expect(refused.headers.getSetCookie().filter((c) => c.startsWith("__Host-oauth-approvals="))).toEqual([]);
    expect((await authorize(browser, client)).status).toBe(200);
  });

  it("is shown in a browser with a remembered approval for the command line too", async () => {
    const client = await cliClient();
    const oauth = oauthServer(OAUTH_CONFIG).getOAuthApi(oauthEnv());
    // An approval as the consent page's are kept, which the Worker never makes for the command line.
    const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(`flarefs-consent:${IDP_CLIENT_SECRET}`)));
    const remember = { secret: Array.from(digest, (b) => b.toString(16).padStart(2, "0")).join("") };
    const asked = await oauth.parseAuthRequest(await requestOf(client));
    const consent = await oauth.beginConsent(asked);
    const cookies = (headers: Headers): string => headers.getSetCookie().map((c) => c.split(";")[0] ?? "").join("; ");
    const { headers } = await oauth.approveConsent(new Request(`${ORIGIN}/authorize`, { headers: { Cookie: cookies(consent.headers) } }), consent.handle, { remember });
    const request = new Request(await requestOf(client), { headers: { Cookie: cookies(headers) } });
    expect(await oauth.isConsentRemembered(request, asked, remember)).toBe(true);
    const page = await send(request, oauthEnv());
    expect(page.status).toBe(200);
    expect(await page.text()).toContain("Sign in to the FlareFS command line?");
  });

  it("answers only the browser it was shown in, and only once", async () => {
    const browser = new Browser();
    const fields = formFields(await (await authorize(browser, await cliClient())).text());
    const elsewhere = await decide(new Browser(), fields);
    expect(elsewhere.status).toBe(400);
    expect(await elsewhere.text()).toContain("Start the sign-in again from the command line.");
    expect((await goOn(browser, await decide(browser, fields))).origin).toBe(IDP);
    const again = await decide(browser, fields);
    expect(again.status).toBe(400);
    expect(await again.text()).toContain("Start the sign-in again from the command line.");
  });

  it.each([
    { name: "a malformed Device ID", device: "nope" },
    { name: "an empty Device ID", device: "" },
  ])("refuses a form with $name", async ({ device }) => {
    const browser = new Browser();
    const fields = formFields(await (await authorize(browser, await cliClient())).text());
    const response = await decide(browser, { ...fields, device_id: device });
    expect(response.status).toBe(400);
    expect(await response.text()).toContain("Start the sign-in again from the command line.");
  });

  it("isn't what an MCP client gets, whose consent form takes no Device ID", async () => {
    const browser = new Browser();
    const html = await (await authorize(browser, await registerMcpClient(), { device_id: DEVICE_A })).text();
    expect(html).toContain("to read your files?");
    const fields = formFields(html);
    expect(Object.keys(fields)).toEqual(["handle"]);
    expect((await decide(browser, { ...fields, device_id: DEVICE_A })).status).toBe(400);
  });

  it("sends the client back with access_denied when the provider can't be reached", async () => {
    // A provider this isolate hasn't asked yet, so its discovery fails.
    const environment = oauthEnv({ FLAREFS_OIDC: { origin: ORIGIN, provider: { issuer: "https://down.test", clientId: "flarefs-worker" } } });
    vi.mocked(globalThis.fetch).mockRejectedValue(new Error("no network"));
    const back = location(await authorize(new Browser(environment), await cliClient(DEVICE_A, environment)));
    expect(back.origin).toBe("http://127.0.0.1:49152");
    expect(back.searchParams.get("error")).toBe("access_denied");
  });
});

describe("the page between a form and the provider", () => {
  /** Answers a sign-in's form with yes, and returns the browser and the address of the page that follows. */
  async function answered(client: ClientRequest): Promise<{ readonly browser: Browser; readonly next: string }> {
    const browser = new Browser();
    const answer = await decide(browser, formFields(await (await authorize(browser, client)).text()));
    expect(answer.status).toBe(303);
    expect(answer.headers.get("Cache-Control")).toBe("no-store");
    return { browser, next: new URL(answer.headers.get("Location") ?? "", ORIGIN).toString() };
  }

  it.each([
    { name: "the command line's Continue", client: () => cliClient() },
    { name: "the consent page's Allow", client: () => registerMcpClient() },
  ])("says where it's going, and goes there after 2 seconds, for $name", async ({ client }) => {
    const { browser, next } = await answered(await client());
    const page = await browser.fetch(next);
    const html = await page.text();
    expect(html).toContain("<title>Taking you to sign in… · FlareFS</title>");
    expect(wordsOf(html)).toBe("Taking you to sign in… Go to sign-in");
    expect(html).toContain(`<meta http-equiv="refresh" content="2;url=${IDP}/authorize?`);
    expect(html).not.toContain("<script");
    expect(next).not.toContain(IDP);
    expect(page.headers.get("Content-Security-Policy")).toMatch(/^default-src 'none'; style-src 'nonce-[^']+'; img-src data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'$/);
    for (const [header, value] of [["X-Frame-Options", "DENY"], ["X-Content-Type-Options", "nosniff"], ["Referrer-Policy", "no-referrer"], ["Cache-Control", "no-store"]] as const) {
      expect(page.headers.get(header), header).toBe(value);
    }
  });

  it("is the same when it's opened again", async () => {
    const { browser, next } = await answered(await cliClient());
    const link = async (): Promise<string | undefined> => /<a href="([^"]+)">/.exec(await (await browser.fetch(next)).text())?.[1];
    const first = await link();
    expect(first).toBeDefined();
    expect(await link()).toBe(first);
  });

  it("has ended once the provider has sent the browser back", async () => {
    const { browser, next } = await answered(await cliClient());
    const link = /<a href="([^"]+)">/.exec(await (await browser.fetch(next)).text())?.[1] ?? "";
    await returnFromProvider(browser, provider, new URL(unescaped(link)));
    expect(browser.cookie(`__Host-flarefs-sign-in-${new URL(next).searchParams.get("sign_in") ?? ""}`)).toBe("");
    expect((await browser.fetch(next)).status).toBe(400);
  });

  it("says to reload it while the provider can't be reached", async () => {
    const browser = new Browser(oauthEnv({ FLAREFS_OIDC: { origin: ORIGIN, provider: { issuer: "https://down-later.test", clientId: "flarefs-worker" } } }));
    vi.mocked(globalThis.fetch).mockRejectedValue(new Error("no network"));
    browser.setCookie("__Host-flarefs-sign-in-0123456789abcdef", encodeURIComponent("https://down-later.test/authorize"));
    const response = await browser.fetch(`${ORIGIN}/oauth/continue?sign_in=0123456789abcdef`);
    expect(response.status).toBe(503);
    expect(await response.text()).toContain("Wait a moment, then reload this page.");
  });

  it("answers the form itself when the provider's address is too long for a cookie", async () => {
    const issuer = "https://long.test";
    const endpoint = `${issuer}/${"a".repeat(4000)}`;
    vi.mocked(globalThis.fetch).mockImplementation(() =>
      Promise.resolve(Response.json({ issuer, authorization_endpoint: endpoint, token_endpoint: `${issuer}/token`, jwks_uri: `${issuer}/jwks` })),
    );
    const environment = oauthEnv({ FLAREFS_OIDC: { origin: ORIGIN, provider: { issuer, clientId: "flarefs-worker" } } });
    const browser = new Browser(environment);
    const answer = await decide(browser, formFields(await (await authorize(browser, await cliClient(DEVICE_A, environment))).text()));
    expect(answer.status).toBe(200);
    expect(answer.headers.getSetCookie()).not.toEqual([]);
    const to = nextAddress(await answer.text(), "Go to sign-in");
    expect(to.origin + to.pathname).toBe(endpoint);
    expect(to.searchParams.get("state")).not.toBeNull();
  });

  it("is only for the browser that answered the form", async () => {
    const { browser, next } = await answered(await cliClient());
    for (const [from, address] of [
      [new Browser(), next],
      [browser, `${ORIGIN}/oauth/continue`],
      [browser, `${ORIGIN}/oauth/continue?sign_in=0123456789abcdef`],
    ] as const) {
      const response = await from.fetch(address);
      expect(response.status).toBe(400);
      expect(await response.text()).toContain("Start the sign-in again from the app or the command line.");
    }
  });

  it("goes only to the provider", async () => {
    const { browser, next } = await answered(await cliClient());
    const name = `__Host-flarefs-sign-in-${new URL(next).searchParams.get("sign_in") ?? ""}`;
    expect(browser.cookie(name)).toBeDefined();
    for (const value of ["https%3A%2F%2Felsewhere.test%2Fauthorize", "javascript%3Aalert(1)", "%"]) {
      browser.setCookie(name, value);
      expect((await browser.fetch(next)).status, value).toBe(400);
    }
  });
});

describe("the page that goes back to the app", () => {
  const AGENT = "https://agent.example/callback";

  /** Opens the consent page for a new MCP client, and returns the browser and the form's fields. */
  async function asked(extra: Record<string, string> = {}): Promise<{ readonly browser: Browser; readonly fields: Record<string, string> }> {
    const browser = new Browser();
    return { browser, fields: formFields(await (await authorize(browser, await registerMcpClient(), extra)).text()) };
  }

  /** Denies a new MCP client, and returns the browser and the address of the page that follows. */
  async function denied(): Promise<{ readonly browser: Browser; readonly back: string; readonly cookie: string }> {
    const { browser, fields } = await asked();
    const answer = await decide(browser, fields, "deny");
    expect(answer.status).toBe(303);
    expect(answer.headers.get("Cache-Control")).toBe("no-store");
    const back = new URL(answer.headers.get("Location") ?? "", ORIGIN);
    return { browser, back: back.toString(), cookie: `__Host-flarefs-back-${back.searchParams.get("to") ?? ""}` };
  }

  it("says where it's going, and goes there after 2 seconds, with access_denied", async () => {
    const { browser, back } = await denied();
    const page = await browser.fetch(back);
    const html = await page.text();
    expect(html).toContain("<title>Taking you back… · FlareFS</title>");
    expect(wordsOf(html)).toBe("Taking you back… Go back to the app");
    expect(html).not.toContain("<script");
    expect(back).not.toContain("agent.example");
    expect(page.headers.get("Content-Security-Policy")).toMatch(/^default-src 'none'; style-src 'nonce-[^']+'; img-src data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'$/);
    for (const [header, value] of [["X-Frame-Options", "DENY"], ["X-Content-Type-Options", "nosniff"], ["Referrer-Policy", "no-referrer"], ["Cache-Control", "no-store"]] as const) {
      expect(page.headers.get(header), header).toBe(value);
    }
    const to = nextAddress(html, "Go back to the app");
    expect(to.origin + to.pathname).toBe(AGENT);
    expect(Object.fromEntries(to.searchParams)).toEqual({ error: "access_denied", state: "client-state", iss: ORIGIN });
    // The same when it's opened again.
    expect(nextAddress(await (await browser.fetch(back)).text(), "Go back to the app").toString()).toBe(to.toString());
  });

  it("ends the form it answers, and approves nothing", async () => {
    const { browser, fields } = await asked();
    expect((await decide(browser, fields, "deny")).status).toBe(303);
    expect((await decide(browser, fields, "allow")).status).toBe(400);
  });

  it("follows Allow too when the sign-in can't start", async () => {
    const { browser, fields } = await asked();
    // A provider this isolate hasn't asked yet, so its discovery fails.
    browser.use(oauthEnv({ FLAREFS_OIDC: { origin: ORIGIN, provider: { issuer: "https://down-after.test", clientId: "flarefs-worker" } } }));
    vi.mocked(globalThis.fetch).mockRejectedValue(new Error("no network"));
    const to = await goBack(browser, await decide(browser, fields));
    expect(to.origin + to.pathname).toBe(AGENT);
    expect(to.searchParams.get("error")).toBe("access_denied");
    expect(to.searchParams.get("state")).toBe("client-state");
    expect(to.searchParams.get("code")).toBeNull();
  });

  it("answers the form itself when the app's address is too long for a cookie", async () => {
    const state = `'${"s".repeat(5000)}`;
    const { browser, fields } = await asked({ state });
    const answer = await decide(browser, fields, "deny");
    expect(answer.status).toBe(200);
    expect(answer.headers.get("Location")).toBeNull();
    const to = nextAddress(await answer.text(), "Go back to the app");
    expect(to.origin + to.pathname).toBe(AGENT);
    expect(to.searchParams.get("state")).toBe(state);
  });

  it("is only for the browser that answered the form", async () => {
    const { browser, back } = await denied();
    for (const [from, address] of [
      [new Browser(), back],
      [browser, `${ORIGIN}/oauth/back`],
      [browser, `${ORIGIN}/oauth/back?to=0123456789abcdef`],
    ] as const) {
      const response = await from.fetch(address);
      expect(response.status).toBe(400);
      expect(await response.text()).toContain("Start the sign-in again from the app.");
    }
  });

  it("goes only to the address the Worker kept for it", async () => {
    const { browser, back, cookie } = await denied();
    const kept = browser.cookie(cookie) ?? "";
    const tag = kept.slice(0, 64);
    expect(tag).toMatch(/^[0-9a-f]{64}$/);
    const elsewhere = encodeURIComponent("https://elsewhere.test/");
    for (const value of [`${tag}.${elsewhere}`, `${"0".repeat(64)}.${elsewhere}`, `.${elsewhere}`, elsewhere, `${kept}x`, tag, "%", ""]) {
      browser.setCookie(cookie, value);
      expect((await browser.fetch(back)).status, value).toBe(400);
    }
    // Nor does the address of one page do for another.
    browser.setCookie("__Host-flarefs-back-0123456789abcdef", kept);
    expect((await browser.fetch(`${ORIGIN}/oauth/back?to=0123456789abcdef`)).status).toBe(400);
    browser.setCookie(cookie, kept);
    expect((await browser.fetch(back)).status).toBe(200);
  });
});

describe("replacing a Device's earlier Grant", () => {
  // KV outlives each test, so each signs in someone of its own.
  it("waits for the new sign-in's code to be exchanged", async () => {
    const email = "bea.page@example.com";
    const client = await cliClient();
    let earlier = await signInCli(provider, DEVICE_A, { email });
    const keeps = async (): Promise<void> => {
      earlier = await tokensFrom(await refresh(client.clientId, earlier.refresh_token));
    };
    const browser = new Browser();
    const fields = formFields(await (await authorize(browser, client)).text());
    await keeps();
    const upstream = await goOn(browser, await decide(browser, fields));
    await keeps();
    const back = location(await returnFromProvider(browser, provider, upstream, { email }));
    await keeps();
    const later = await tokensFrom(await exchange(client, back));
    expect((await refresh(client.clientId, earlier.refresh_token)).status).toBe(400);
    expect((await refresh(client.clientId, later.refresh_token)).status).toBe(200);
    expect(await grantsOf(email)).toHaveLength(1);
  });

  it("isn't done by an exchange the token endpoint refuses", async () => {
    const email = "cat.page@example.com";
    const client = await cliClient();
    const earlier = await signInCli(provider, DEVICE_A, { email });
    const back = await codeFor(client, email);
    const wrongCode = new URL(back);
    wrongCode.searchParams.set("code", `${back.searchParams.get("code") ?? ""}x`);
    expect((await exchange(client, wrongCode)).status).toBe(400);
    const wrongVerifier = await exchange(client, back, oauthEnv(), undefined, "another-verifier-that-is-long-enough-for-pkce-0123456789");
    expect(wrongVerifier.status).toBe(400);
    expect((await refresh(client.clientId, earlier.refresh_token)).status).toBe(200);
  });

  it("isn't done by a sign-in revoked before its exchange", async () => {
    const email = "dee.page@example.com";
    const client = await cliClient();
    const earlier = await signInCli(provider, DEVICE_A, { email });
    const back = await codeFor(client, email);
    const [userId = "", grantId = ""] = (back.searchParams.get("code") ?? "").split(":");
    await oauthEnv().OAUTH_KV.put(`flarefs:revoked:${userId}:${grantId}`, "1");
    expect((await exchange(client, back)).status).toBe(400);
    expect((await refresh(client.clientId, earlier.refresh_token)).status).toBe(200);
  });

  it.each([
    { name: "first", order: [0, 1] },
    { name: "last", order: [1, 0] },
  ])("keeps the later of two sign-ins whose earlier code is exchanged $name", async ({ name, order }) => {
    const email = `eve.page-${name}@example.com`;
    const client = await cliClient();
    // The sign-ins are ordered by the millisecond.
    const codes = [await codeFor(client, email)];
    await new Promise((resolve) => setTimeout(resolve, 5));
    codes.push(await codeFor(client, email));
    const answers: Response[] = [];
    for (const i of order) {
      const back = codes[i];
      if (back !== undefined) {
        answers[i] = await exchange(client, back);
      }
    }
    expect(answers[1]?.status).toBe(200);
    expect(answers[0]?.status).toBe(name === "first" ? 200 : 400);
    const later = await answers[1]?.json<Tokens>();
    expect((await refresh(client.clientId, later?.refresh_token ?? "")).status).toBe(200);
    if (name === "first") {
      const earlier = await answers[0]?.json<Tokens>();
      expect((await refresh(client.clientId, earlier?.refresh_token ?? "")).status).toBe(400);
    }
    expect(await grantsOf(email)).toHaveLength(1);
  });

  it("leaves another Device's Grant", async () => {
    const email = "fay.page@example.com";
    const other = await signInCli(provider, DEVICE_B, { email });
    await signInCli(provider, DEVICE_A, { email });
    await signInCli(provider, DEVICE_A, { email });
    const { clientId } = await cliClient();
    expect((await refresh(clientId, other.refresh_token)).status).toBe(200);
    expect(await grantsOf(email)).toHaveLength(2);
  });

  it("puts nothing about the sign-in's order in its access token", async () => {
    const email = "gia.page@example.com";
    const tokens = await signInCli(provider, DEVICE_A, { email });
    const principal = await authenticateToken(tokens.access_token, oauthEnv(), OAUTH_CONFIG, true);
    expect(principal).toMatchObject({ name: email, device: DEVICE_A });
    const props: unknown = (await oauthServer(OAUTH_CONFIG).validateToken<unknown>(`${ORIGIN}/v1`, tokens.access_token, oauthEnv()))?.props;
    expect(Object.keys(props ?? {}).sort()).toEqual(["device", "email", "key"]);
  });

  it("exchanges a code issued before sign-ins kept their order in the Grant", async () => {
    const email = "hal.page@example.com";
    const environment = oauthEnv();
    const client = await cliClient(DEVICE_A, environment);
    const props = { email, device: DEVICE_A, key: crypto.randomUUID() };
    const oauth = oauthServer(OAUTH_CONFIG).getOAuthApi(environment);
    const request = await oauth.parseAuthRequest(await requestOf(client));
    const { redirectTo } = await oauth.completeAuthorization({
      request,
      userId: userIdOf(email),
      metadata: { ...props, subject: "hal", signIn: "0" },
      scope: request.scope,
      props: { ...props, upstream: null },
      revokeExistingGrants: false,
    });
    const tokens = await tokensFrom(await exchange(client, new URL(redirectTo), environment));
    expect((await refresh(client.clientId, tokens.refresh_token)).status).toBe(200);
  });
});

describe("a sign-in that's still to be exchanged", () => {
  it("is listed, and revoked with its Device", async () => {
    const email = "ida.page@example.com";
    const device = "1".repeat(32);
    const client = await cliClient(device);
    const back = await codeFor(client, email);
    expect(await grantsOf(email)).toHaveLength(1);
    expect(await (await grants(`device=${device}`, "DELETE")).json()).toMatchObject({ revoked: 1 });
    expect((await exchange(client, back)).status).toBe(400);
  });

  it.each([{ by: "the command line's logout" }, { by: "an operator" }])("ends when $by revokes the Device's Grant, and the next sign-in works", async ({ by }) => {
    const email = by === "an operator" ? "jan.page@example.com" : "kit.page@example.com";
    const client = await cliClient();
    const first = await signInCli(provider, DEVICE_A, { email });
    const [firstGrant = ""] = await grantsOf(email);
    const back = await codeFor(client, email);
    if (by === "an operator") {
      expect((await grants(`principal=${email}&grant=${firstGrant}`, "DELETE")).status).toBe(200);
    } else {
      const revoked = await send(
        new Request(`${ORIGIN}/oauth/token`, {
          method: "POST",
          headers: { "Content-Type": "application/x-www-form-urlencoded" },
          body: new URLSearchParams({ token: first.refresh_token, token_type_hint: "refresh_token", client_id: client.clientId }),
        }),
        oauthEnv(),
      );
      expect(revoked.status).toBe(200);
    }
    expect(await grantsOf(email)).toEqual([]);
    const refused = await exchange(client, back);
    expect(refused.status).toBe(400);
    expect(await refused.json()).toMatchObject({ error: "invalid_grant" });
    const next = await signInCli(provider, DEVICE_A, { email });
    expect(await session(next.access_token)).toBe(101);
  });
});

describe("ending a Device's command line sign-ins together", () => {
  /** Does `act` with the next look at the user's Grants finding none, as one by a sign-in at the same time would. */
  async function missing<T>(environment: Env, act: () => Promise<T>): Promise<T> {
    const kv = environment.OAUTH_KV;
    const list = kv.list.bind(kv);
    let missed = false;
    const spy = vi.spyOn(kv, "list").mockImplementation((options?: KVNamespaceListOptions) => {
      if (!missed && options?.prefix?.startsWith("grant:") === true) {
        missed = true;
        return Promise.resolve({ keys: [], list_complete: true, cacheStatus: null });
      }
      return list(options);
    });
    const done = await act();
    spy.mockRestore();
    expect(missed).toBe(true);
    return done;
  }

  /** Ends a sign-in by `flarefs logout`, or by an operator revoking its Grant by its ID. */
  async function end(by: "logout" | "operator", client: ClientRequest, email: string, tokens: Tokens, environment: Env): Promise<void> {
    if (by === "operator") {
      const [, grant = ""] = tokens.refresh_token.split(":");
      expect((await grants(`principal=${email}&grant=${grant}`, "DELETE", environment)).status).toBe(200);
      return;
    }
    const form = new URLSearchParams({ token: tokens.refresh_token, token_type_hint: "refresh_token", client_id: client.clientId });
    const headers = { "Content-Type": "application/x-www-form-urlencoded" };
    expect((await send(new Request(`${ORIGIN}/oauth/token`, { method: "POST", headers, body: form }), environment)).status).toBe(200);
  }

  it.each(["logout", "operator"] as const)("ends those with other keys too, still to be exchanged or not, by %s", async (by) => {
    const email = `lea.${by}@example.com`;
    const environment = oauthEnv();
    const client = await cliClient(DEVICE_A, environment);
    const first = await signInCli(provider, DEVICE_A, { email }, environment);
    // Neither of these finds the first's Grant to take its key, and the second's exchange doesn't find it to replace.
    const back = await missing(environment, () => codeFor(client, email, environment));
    const second = await tokensFrom(await missing(environment, () => exchange(client, back, environment)));
    const pending = await missing(environment, () => codeFor(client, email, environment));
    expect(await session(second.access_token, environment)).toBe(101);
    expect(await grantsOf(email)).toHaveLength(3);
    const keys = new Set(
      (await oauthServer(OAUTH_CONFIG).getOAuthApi(environment).listUserGrants(userIdOf(email))).items.map((g) => String(Reflect.get(Object(g.metadata), "key"))),
    );
    expect(keys.size).toBe(3);

    await end(by, client, email, first, environment);
    expect(await grantsOf(email)).toEqual([]);
    expect((await exchange(client, pending, environment)).status).toBe(400);
    // Every Volume refuses their keys, whatever KV still shows of their tokens.
    for (const { id } of OAUTH_VOLUMES) {
      const recorded = await runInDurableObject(environment.VOLUMES.get(environment.VOLUMES.idFromName(id)), (_, state) =>
        state.storage.sql.exec<{ grant_key: string }>("SELECT grant_key FROM revoked_grants").toArray().map((row) => row.grant_key),
      );
      expect(recorded).toEqual(expect.arrayContaining([...keys]));
    }
  });

  it.each(["logout", "operator"] as const)("keeps other Devices', other users' and other clients' Grants, by %s", async (by) => {
    const email = `max.${by}@example.com`;
    const other = `nia.${by}@example.com`;
    const environment = webEnv();
    const client = await cliClient(DEVICE_A, environment);
    const mine = await signInCli(provider, DEVICE_A, { email }, environment);
    await signInCli(provider, DEVICE_B, { email }, environment);
    await signInCli(provider, DEVICE_A, { email: other }, environment);
    await signInWeb(provider, { email }, "/", environment);
    await signInMcp(email, environment);
    const before = await grantsOf(email);
    expect(before).toHaveLength(4);

    await end(by, client, email, mine, environment);
    const [, ended = ""] = mine.refresh_token.split(":");
    expect((await grantsOf(email)).sort()).toEqual(before.filter((id) => id !== ended).sort());
    expect(await grantsOf(other)).toHaveLength(1);
  });

  it("ends only the one Grant when it has no Device", async () => {
    const email = "oda.page@example.com";
    const environment = webEnv();
    await signInWeb(provider, { email }, "/", environment);
    const [web = ""] = await grantsOf(email);
    const { client, tokens } = await signInMcp(email, environment);
    await end("logout", client, email, tokens, environment);
    expect(await grantsOf(email)).toEqual([web]);

    const again = await signInMcp(email, environment);
    await end("operator", again.client, email, again.tokens, environment);
    expect(await grantsOf(email)).toEqual([web]);
  });

  /** Signs `email` in through a new MCP client. */
  async function signInMcp(email: string, environment: Env): Promise<{ readonly client: ClientRequest; readonly tokens: Tokens }> {
    const client = await registerMcpClient();
    const browser = new Browser(environment);
    const upstream = await goOn(browser, await decide(browser, formFields(await (await authorize(browser, client)).text())));
    const back = location(await returnFromProvider(browser, provider, upstream, { email }));
    return { client, tokens: await tokensFrom(await exchange(client, back, environment)) };
  }
});
