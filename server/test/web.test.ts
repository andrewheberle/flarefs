import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ClientMessageSchema, ServerMessageSchema, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { Browser, ORIGIN, location, signInCli, standInForProvider, type Provider } from "./oidc";
import { devAuth } from "./key";
import { ACCESS_COOKIE, CLIENT_COOKIE, REFRESH_COOKIE, SIGN_IN_COOKIE, WEB_ORIGIN, send, setCookie, signInWeb, webEnv } from "./web";

let provider: Provider;

beforeEach(async () => {
  provider = await standInForProvider();
});

afterEach(() => {
  vi.restoreAllMocks();
});

const UPGRADE = { Upgrade: "websocket", Origin: WEB_ORIGIN };

/** Sends a Hello over a web Session's WebSocket, and returns its Reply. */
async function helloOver(ws: WebSocket): Promise<Reply> {
  ws.accept();
  const reply = new Promise<Reply>((resolve) => {
    ws.addEventListener("message", (event) => {
      const data: unknown = event.data;
      // Binary messages arrive here as Blobs.
      if (data instanceof Blob) {
        void data.arrayBuffer().then((bytes) => {
          const message = fromBinary(ServerMessageSchema, new Uint8Array(bytes));
          if (message.kind.case === "reply") {
            resolve(message.kind.value);
          }
        });
      }
    });
  });
  ws.send(
    toBinary(
      ClientMessageSchema,
      create(ClientMessageSchema, { id: 1n, call: { case: "hello", value: { protocolVersion: 1, machine: "Firefox on Linux" } } }),
    ),
  );
  return reply;
}

/** A signed-in browser's request to `path` on the web hostname. */
function web(browser: Browser, path: string, init: RequestInit = {}): Promise<Response> {
  return browser.fetch(`${WEB_ORIGIN}${path}`, init);
}

/** Every attribute ADR 0034 asks of the cookies, as the Worker writes them. */
const ATTRIBUTES = "; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=";

describe("signing in on the web hostname", () => {
  it("sends /login to the OAuth server as the web app's client, for the web hostname", async () => {
    const response = await send(new Request(`${WEB_ORIGIN}/login?next=/v/dev/Docs/`));
    const to = location(response);
    expect(to.origin + to.pathname).toBe(`${ORIGIN}/authorize`);
    expect(Object.fromEntries(to.searchParams)).toMatchObject({
      response_type: "code",
      redirect_uri: `${WEB_ORIGIN}/login/callback`,
      resource: WEB_ORIGIN,
      code_challenge_method: "S256",
    });
    expect(setCookie(response, SIGN_IN_COOKIE)).toContain(`${ATTRIBUTES}600`);
  });

  it("signs in through the provider, with no consent page, and keeps the tokens in __Host- cookies", async () => {
    const { response } = await signInWeb(provider, undefined, "/v/dev/Docs/");
    expect(response.status).toBe(302);
    expect(response.headers.get("Location")).toBe("/v/dev/Docs/");
    const access = setCookie(response, ACCESS_COOKIE);
    const refresh = setCookie(response, REFRESH_COOKIE);
    // Each holds its token, then exactly these attributes: an hour, and 30 days.
    expect(access.slice(access.indexOf(";"))).toBe(`${ATTRIBUTES}3600`);
    expect(refresh.slice(refresh.indexOf(";"))).toBe(`${ATTRIBUTES}2592000`);
    expect(access.length).toBeGreaterThan(`${ACCESS_COOKIE}=${ATTRIBUTES}3600`.length);
    expect(setCookie(response, SIGN_IN_COOKIE)).toContain("Max-Age=0");
    expect(response.headers.getSetCookie().join("\n")).not.toMatch(/Domain=/i);
  });

  it("names the user by the provider's email", async () => {
    const { browser } = await signInWeb(provider, { email: "Alice@Example.com" });
    const response = await web(browser, "/api/volumes");
    expect(response.status).toBe(200);
    expect(response.headers.get("Cache-Control")).toBe("no-store");
    expect(await response.json()).toMatchObject({ email: "alice@example.com" });
  });

  it("keeps a sign-in in another browser, as each is a Grant of its own", async () => {
    const first = await signInWeb(provider);
    const second = await signInWeb(provider);
    expect((await web(second.browser, "/api/volumes")).status).toBe(200);
    // The first browser's refresh token still renews its sign-in.
    first.browser.setCookie(ACCESS_COOKIE);
    expect((await web(first.browser, "/api/volumes")).status).toBe(200);
  });

  it("keeps the sign-in's next stop on the web hostname", async () => {
    const { response } = await signInWeb(provider, undefined, "//evil.example/");
    expect(response.headers.get("Location")).toBe("/");
  });

  it("refuses a callback that didn't start in this browser", async () => {
    const victim = new Browser(webEnv());
    const toAuthorize = location(await victim.fetch(`${WEB_ORIGIN}/login`));
    const upstream = location(await victim.fetch(toAuthorize.toString()));
    const code = provider.issue(upstream);
    const back = location(
      await victim.fetch(`${ORIGIN}/oauth/callback?code=${code}&state=${encodeURIComponent(upstream.searchParams.get("state") ?? "")}`),
    );
    // Another browser, without the sign-in's cookie, follows the link.
    const response = await new Browser(webEnv()).fetch(back.toString());
    expect(response.status).toBe(400);
    expect(response.headers.getSetCookie().some((c) => c.startsWith(ACCESS_COOKIE))).toBe(false);
  });

  it("refuses a callback whose state isn't the sign-in's", async () => {
    const browser = new Browser(webEnv());
    await browser.fetch(`${WEB_ORIGIN}/login`);
    const response = await browser.fetch(`${WEB_ORIGIN}/login/callback?code=x&state=not-this-one`);
    expect(response.status).toBe(400);
  });

  it("shows a refused sign-in without echoing the URL's text", async () => {
    const browser = new Browser(webEnv());
    await browser.fetch(`${WEB_ORIGIN}/login`);
    const response = await browser.fetch(`${WEB_ORIGIN}/login/callback?error=access_denied&error_description=Call+0400+000+000`);
    expect(response.status).toBe(403);
    expect(await response.text()).not.toContain("0400");
  });
});

describe("renewing a web sign-in", () => {
  it("renews the tokens with the refresh cookie once the access token has gone", async () => {
    const { browser } = await signInWeb(provider);
    const before = provider.refreshRequests();
    const oldRefresh = browser.cookie(REFRESH_COOKIE);
    browser.setCookie(ACCESS_COOKIE);
    const response = await web(browser, "/api/volumes");
    expect(response.status).toBe(200);
    expect(setCookie(response, ACCESS_COOKIE)).toContain(`${ATTRIBUTES}3600`);
    expect(setCookie(response, REFRESH_COOKIE)).toContain(`${ATTRIBUTES}2592000`);
    expect(browser.cookie(REFRESH_COOKIE)).not.toBe(oldRefresh);
    expect(provider.refreshRequests() - before).toBe(1);
  });

  it("renews an access token that no longer checks out", async () => {
    const { browser } = await signInWeb(provider);
    browser.setCookie(ACCESS_COOKIE, "alice%40example.com:no-such-grant:secret");
    const response = await web(browser, "/api/volumes");
    expect(response.status).toBe(200);
  });

  it("signs the browser out when the provider refuses to renew", async () => {
    const { browser } = await signInWeb(provider, { email: "carol@example.com" });
    provider.disable("carol@example.com");
    browser.setCookie(ACCESS_COOKIE);
    const response = await web(browser, "/api/volumes");
    expect(response.status).toBe(401);
    expect(setCookie(response, REFRESH_COOKIE)).toContain("Max-Age=0");
  });

  it("shares one refresh between requests that bring the same refresh token", async () => {
    const { browser } = await signInWeb(provider);
    const cookies = `${REFRESH_COOKIE}=${browser.cookie(REFRESH_COOKIE) ?? ""}; ${CLIENT_COOKIE}=${browser.cookie(CLIENT_COOKIE) ?? ""}`;
    const before = provider.refreshRequests();
    const [a, b] = await Promise.all(
      [1, 2].map(() => send(new Request(`${WEB_ORIGIN}/api/volumes`, { headers: { Cookie: cookies } }))),
    );
    expect([a?.status, b?.status]).toEqual([200, 200]);
    // Both set the same refresh token, so whichever the browser keeps works.
    expect(setCookie(a ?? new Response(), REFRESH_COOKIE)).toBe(setCookie(b ?? new Response(), REFRESH_COOKIE));
    expect(provider.refreshRequests() - before).toBe(1);
  });

  it("keeps using the client it signed in with after the web app's client is made again", async () => {
    const environment = webEnv();
    const browser = new Browser(environment);
    const toAuthorize = location(await browser.fetch(`${WEB_ORIGIN}/login`));
    // Another isolate makes the client at the same time, and KV names its ID instead.
    await environment.OAUTH_KV.delete("flarefs:client:web");
    const upstream = location(await browser.fetch(toAuthorize.toString()));
    const code = provider.issue(upstream);
    const back = location(
      await browser.fetch(`${ORIGIN}/oauth/callback?code=${code}&state=${encodeURIComponent(upstream.searchParams.get("state") ?? "")}`),
    );
    await environment.OAUTH_KV.delete("flarefs:client:web");
    const signedIn = await browser.fetch(back.toString());
    expect(signedIn.status).toBe(302);
    expect(browser.cookie(CLIENT_COOKIE)).toBe(encodeURIComponent(toAuthorize.searchParams.get("client_id") ?? ""));

    // Renewing names the same client, wherever KV's pointer has moved.
    await environment.OAUTH_KV.delete("flarefs:client:web");
    browser.setCookie(ACCESS_COOKIE);
    expect((await web(browser, "/api/volumes")).status).toBe(200);
  });

  it("keeps the cookies while the token store is throttled", async () => {
    const { browser } = await signInWeb(provider);
    let throttled = false;
    const kv = env.OAUTH_KV;
    const environment = webEnv({
      OAUTH_KV: {
        get: kv.get.bind(kv),
        list: kv.list.bind(kv),
        delete: kv.delete.bind(kv),
        getWithMetadata: kv.getWithMetadata.bind(kv),
        put: (...args: Parameters<KVNamespace["put"]>) =>
          throttled ? Promise.reject(new Error("KV PUT failed: 429 Too Many Requests")) : kv.put(...args),
      },
    });
    const throttledBrowser = new Browser(environment);
    throttledBrowser.setCookie(REFRESH_COOKIE, browser.cookie(REFRESH_COOKIE));
    throttledBrowser.setCookie(CLIENT_COOKIE, browser.cookie(CLIENT_COOKIE));
    throttled = true;
    const response = await throttledBrowser.fetch(`${WEB_ORIGIN}/api/volumes`);
    expect(response.status).toBe(503);
    expect(response.headers.getSetCookie()).toEqual([]);
  });

  it("answers 503 while the provider can't be reached, keeping the cookies", async () => {
    const { browser } = await signInWeb(provider);
    provider.setDown(true);
    browser.setCookie(ACCESS_COOKIE);
    const response = await web(browser, "/api/volumes");
    expect(response.status).toBe(503);
    expect(response.headers.getSetCookie()).toEqual([]);
  });

  it("doesn't renew on a WebSocket upgrade, which the app precedes with a request that does", async () => {
    const { browser } = await signInWeb(provider);
    browser.setCookie(ACCESS_COOKIE);
    const before = provider.refreshRequests();
    const response = await web(browser, "/v1/volumes/dev/session", { headers: UPGRADE });
    expect(response.status).toBe(401);
    expect(provider.refreshRequests()).toBe(before);
  });
});

describe("signing out", () => {
  it("revokes the Grant and clears the cookies", async () => {
    const { browser } = await signInWeb(provider);
    const access = browser.cookie(ACCESS_COOKIE) ?? "";
    const refresh = browser.cookie(REFRESH_COOKIE) ?? "";
    const response = await web(browser, "/logout", { method: "POST", headers: { Origin: WEB_ORIGIN } });
    expect(response.status).toBe(200);
    expect(await response.text()).toContain("signed out");
    expect(setCookie(response, ACCESS_COOKIE)).toContain("Max-Age=0");
    expect(setCookie(response, REFRESH_COOKIE)).toContain("Max-Age=0");

    // Neither token works any more: the access token can't open a Session,
    // which is checked afresh, and the refresh token renews nothing.
    const again = new Browser(webEnv());
    again.setCookie(ACCESS_COOKIE, access);
    const session = await web(again, "/v1/volumes/dev/session", { headers: UPGRADE });
    expect(session.status).toBe(401);
    again.setCookie(ACCESS_COOKIE);
    again.setCookie(REFRESH_COOKIE, refresh);
    expect((await web(again, "/api/volumes")).status).toBe(401);
  });

  it("marks the Grant revoked, so a refresh in flight can't bring it back", async () => {
    const { browser } = await signInWeb(provider);
    const [userId = "", grantId = ""] = (browser.cookie(REFRESH_COOKIE) ?? "").split(":");
    await web(browser, "/logout", { method: "POST", headers: { Origin: WEB_ORIGIN } });
    expect(await webEnv().OAUTH_KV.get(`flarefs:revoked:${userId}:${grantId}`)).not.toBeNull();
  });

  it("closes the Sessions the Grant opened", async () => {
    const { browser } = await signInWeb(provider);
    const opened = await web(browser, "/v1/volumes/dev/session", { headers: UPGRADE });
    const ws = opened.webSocket;
    if (ws === null) {
      throw new Error("no WebSocket");
    }
    await helloOver(ws);
    const closed = new Promise<number>((resolve) => {
      ws.addEventListener("close", (event) => {
        resolve(event.code);
      });
    });
    await web(browser, "/logout", { method: "POST", headers: { Origin: WEB_ORIGIN } });
    expect(await closed).toBeGreaterThan(0);
  });

  it.each([
    { name: "a GET", init: {}, status: 405 },
    { name: "a POST from another site", init: { method: "POST", headers: { Origin: "https://evil.example" } }, status: 403 },
  ])("refuses $name", async ({ init, status }) => {
    const { browser } = await signInWeb(provider);
    const response = await web(browser, "/logout", init);
    expect(response.status).toBe(status);
    expect(response.headers.getSetCookie()).toEqual([]);
  });
});

describe("what a web token reaches", () => {
  it("refuses a request without cookies", async () => {
    const response = await send(new Request(`${WEB_ORIGIN}/api/volumes`));
    expect(response.status).toBe(401);
  });

  it("sends a download without a sign-in to sign in, and back", async () => {
    const response = await send(new Request(`${WEB_ORIGIN}/v1/volumes/dev/files/7`));
    expect(response.headers.get("Location")).toBe(`/login?next=${encodeURIComponent("/v1/volumes/dev/files/7")}`);
  });

  it("refuses a command line token in the web's cookie", async () => {
    const tokens = await signInCli(provider, undefined, undefined, webEnv());
    const browser = new Browser(webEnv());
    browser.setCookie(ACCESS_COOKIE, tokens.access_token);
    expect((await web(browser, "/api/volumes")).status).toBe(401);
  });

  it("refuses a web token on the native hostname", async () => {
    const { browser } = await signInWeb(provider);
    const token = browser.cookie(ACCESS_COOKIE) ?? "";
    const response = await send(
      new Request(`${ORIGIN}/v1/volumes/dev/session`, { headers: { Upgrade: "websocket", Authorization: `Bearer ${token}` } }),
    );
    expect(response.status).toBe(401);
  });

  it("serves the app without a sign-in, as its manifest and icons are fetched without cookies", async () => {
    const assets = webEnv({ ASSETS: { fetch: () => new Response("the app", { headers: { "Content-Type": "text/html" } }) } });
    const response = await send(new Request(`${WEB_ORIGIN}/site.webmanifest`), assets);
    expect(await response.text()).toBe("the app");
    expect(Object.fromEntries(response.headers)).toMatchObject({
      "content-type": "text/html",
      "content-security-policy":
        "default-src 'self'; connect-src 'self' wss://web.flarefs.test; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
      "x-content-type-options": "nosniff",
      "referrer-policy": "same-origin",
    });
  });
});

describe("Strict-Transport-Security", () => {
  const HSTS = "max-age=31536000";

  it.each([
    { name: "the app", url: `${WEB_ORIGIN}/`, want: HSTS },
    { name: "a refusal on the web hostname", url: `${WEB_ORIGIN}/api/volumes`, want: HSTS },
    { name: "the OAuth server's page on the API's hostname", url: `${ORIGIN}/authorize`, want: HSTS },
    { name: "the app over plain HTTP", url: `${WEB_ORIGIN.replace("https:", "http:")}/`, want: null },
  ])("on $name is $want", async ({ url, want }) => {
    const assets = webEnv({ ASSETS: { fetch: () => new Response("the app") } });
    const response = await send(new Request(url), assets);
    expect(response.headers.get("Strict-Transport-Security")).toBe(want);
  });

  it("is on a signed-in user's answers too", async () => {
    const { browser } = await signInWeb(provider);
    const response = await web(browser, "/api/volumes");
    expect(response.status).toBe(200);
    expect(response.headers.get("Strict-Transport-Security")).toBe(HSTS);
  });
});

describe("per-Volume users lists on the web", () => {
  it.each([
    { email: "alice@example.com", want: ["dev", "listed"] },
    { email: "bob@example.com", want: ["dev"] },
  ])("lists the Volumes $email may use", async ({ email, want }) => {
    const { browser } = await signInWeb(provider, { email });
    const body: unknown = await (await web(browser, "/api/volumes")).json();
    expect(body).toEqual({
      email,
      volumes: want.map((id) => ({ id, label: id === "dev" ? "FlareFS dev" : "Listed" })),
    });
  });

  it.each([
    { name: "a Volume without a list", email: "alice@example.com", volume: "native" },
    { name: "a Volume whose list leaves the user out", email: "bob@example.com", volume: "listed" },
    { name: "a Volume that doesn't exist", email: "alice@example.com", volume: "nope" },
  ])("answers 404 for $name", async ({ email, volume }) => {
    const { browser } = await signInWeb(provider, { email });
    const session = await web(browser, `/v1/volumes/${volume}/session`, { headers: UPGRADE });
    const file = await web(browser, `/v1/volumes/${volume}/files/1`);
    expect([session.status, file.status]).toEqual([404, 404]);
    expect(session.webSocket).toBeNull();
  });

  it("opens a Session on a listed Volume, with the email as its principal", async () => {
    const { browser } = await signInWeb(provider);
    const response = await web(browser, "/v1/volumes/listed/session", { headers: UPGRADE });
    expect(response.status).toBe(101);
    const ws = response.webSocket;
    if (ws === null) {
      throw new Error("no WebSocket");
    }
    const reply = await helloOver(ws);
    if (reply.result.case !== "hello") {
      throw new Error(`expected a HelloResult, got ${JSON.stringify(reply.result)}`);
    }
    const session = reply.result.value.session;
    const principal = await runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName("listed")), (_, state) =>
      state.storage.sql.exec<{ principal: string }>("SELECT principal FROM sessions WHERE session = ?", session).one(),
    );
    ws.close();
    expect(principal.principal).toBe("alice@example.com");
  });
});

describe("the web hostname's Origin check", () => {
  const cases: { name: string; init: RequestInit; status: number }[] = [
    { name: "a WebSocket upgrade without an Origin", init: { headers: { Upgrade: "websocket" } }, status: 403 },
    {
      name: "a WebSocket upgrade from another site",
      init: { headers: { Upgrade: "websocket", Origin: "https://evil.example" } },
      status: 403,
    },
    { name: "a WebSocket upgrade from the app", init: { headers: UPGRADE }, status: 101 },
    { name: "a POST without an Origin", init: { method: "POST" }, status: 403 },
    { name: "a POST from another site", init: { method: "POST", headers: { Origin: "https://evil.example" } }, status: 403 },
    { name: "a POST from the app", init: { method: "POST", headers: { Origin: WEB_ORIGIN } }, status: 404 },
    { name: "a GET without an Origin", init: {}, status: 404 },
  ];

  it.each(cases)("answers $status to $name", async ({ init, status }) => {
    const { browser } = await signInWeb(provider);
    const upgrade = new Headers(init.headers).has("Upgrade");
    const response = await web(browser, upgrade ? "/v1/volumes/dev/session" : "/v1/volumes/dev/nothing", init);
    expect(response.status).toBe(status);
    response.webSocket?.accept();
    response.webSocket?.close();
  });
});

describe("hostnames", () => {
  it("keeps the web routes off without FLAREFS_WEB", async () => {
    const response = await send(new Request(`${WEB_ORIGIN}/api/volumes`), webEnv({ FLAREFS_WEB: undefined }));
    expect(response.status).toBe(401);
  });

  it("refuses a bad FLAREFS_WEB", async () => {
    const response = await send(new Request(`${WEB_ORIGIN}/api/volumes`), webEnv({ FLAREFS_WEB: { hostname: "Not A Hostname" } }));
    expect(response.status).toBe(500);
  });

  it("refuses the web hostname, and only it, with FLAREFS_WEB but not FLAREFS_OIDC", async () => {
    const environment = webEnv({ FLAREFS_OIDC: undefined });
    const browser = await send(new Request(`${WEB_ORIGIN}/`), environment);
    const native = await send(new Request(`${ORIGIN}/v1/volumes/dev/chunks/${"0".repeat(64)}`, { headers: await devAuth() }), environment);
    expect(browser.status).toBe(500);
    expect(browser.headers.get("Strict-Transport-Security")).toBe("max-age=31536000");
    expect(native.status).toBe(404);
  });

  it("serves neither the app nor downloads to native clients", async () => {
    const auth = await devAuth();
    const assets = webEnv({ ASSETS: { fetch: () => new Response("the app") } });
    const app = await send(new Request(`${ORIGIN}/`, { headers: auth }), assets);
    const file = await send(new Request(`${ORIGIN}/v1/volumes/dev/files/1`, { headers: auth }), assets);
    expect([app.status, file.status]).toEqual([404, 404]);
  });

  it("takes no bearer token on the web hostname", async () => {
    const response = await send(new Request(`${WEB_ORIGIN}/api/volumes`, { headers: await devAuth() }));
    expect(response.status).toBe(401);
  });

  it("takes no web cookie on the native hostname", async () => {
    const { browser } = await signInWeb(provider);
    const response = await browser.fetch(`${ORIGIN}/v1/volumes/dev/files/1`);
    expect(response.status).toBe(401);
  });

  it("answers 404 for an unknown API path on the web hostname", async () => {
    const { browser } = await signInWeb(provider);
    const response = await web(browser, "/api/nothing");
    expect(response.status).toBe(404);
  });
});

describe("uploading chunks on the web hostname", () => {
  /** A chunk no other test uploads, and its name. */
  async function chunkOf(text: string): Promise<{ readonly body: Uint8Array<ArrayBuffer>; readonly path: string }> {
    const body = new TextEncoder().encode(text);
    const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", body));
    const hash = Array.from(digest, (b) => b.toString(16).padStart(2, "0")).join("");
    return { body, path: `/v1/volumes/dev/chunks/${hash}` };
  }

  /** The upload's headers, as a browser sends them. */
  const headersFor = (body: Uint8Array, origin = WEB_ORIGIN): Record<string, string> => ({ Origin: origin, "Content-Length": String(body.byteLength) });

  it("stores a chunk that a native client then reads, and says when it was there already", async () => {
    const { browser } = await signInWeb(provider);
    const { body, path } = await chunkOf("from a browser");
    const put = (): Promise<Response> => web(browser, path, { method: "PUT", headers: headersFor(body), body });
    expect((await put()).status).toBe(201);
    expect((await put()).status).toBe(200);
    const read = await send(new Request(`${ORIGIN}${path}`, { headers: await devAuth() }));
    expect(read.status).toBe(200);
    expect(await read.text()).toBe("from a browser");
  });

  it("refuses one whose content isn't what its name says", async () => {
    const { browser } = await signInWeb(provider);
    const { path } = await chunkOf("one thing");
    const { body } = await chunkOf("another");
    expect((await web(browser, path, { method: "PUT", headers: headersFor(body), body })).status).toBe(400);
  });

  it.each([
    ["too short", (hash: string) => hash.slice(1)],
    ["in uppercase", (hash: string) => hash.toUpperCase()],
    ["not hex", (hash: string) => `g${hash.slice(1)}`],
  ])("refuses one whose name is %s", async (_, malform) => {
    const { browser } = await signInWeb(provider);
    const { body, path } = await chunkOf("badly named");
    const at = path.lastIndexOf("/") + 1;
    const response = await web(browser, path.slice(0, at) + malform(path.slice(at)), { method: "PUT", headers: headersFor(body), body });
    // The reason too, as content that doesn't match its name is also a 400.
    expect([response.status, await response.text()]).toEqual([400, expect.stringContaining("64 lowercase hex characters")]);
  });

  it("refuses one from another site, and one without a sign-in", async () => {
    const { browser } = await signInWeb(provider);
    const { body, path } = await chunkOf("not wanted");
    expect((await web(browser, path, { method: "PUT", headers: headersFor(body, "https://evil.example"), body })).status).toBe(403);
    expect((await send(new Request(`${WEB_ORIGIN}${path}`, { method: "PUT", headers: headersFor(body), body }))).status).toBe(401);
  });

  it("answers as if a Volume that isn't the user's didn't exist", async () => {
    const { browser } = await signInWeb(provider);
    const { body, path } = await chunkOf("elsewhere");
    expect((await web(browser, path.replace("/dev/", "/native/"), { method: "PUT", headers: headersFor(body), body })).status).toBe(404);
  });

  it("serves no chunks, as downloads go by file ID", async () => {
    const { browser } = await signInWeb(provider);
    const { path } = await chunkOf("unread");
    const response = await web(browser, path);
    expect([response.status, response.headers.get("Allow")]).toEqual([405, "PUT"]);
  });
});
