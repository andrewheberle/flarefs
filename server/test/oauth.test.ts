import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { SignJWT, exportJWK, generateKeyPair } from "jose";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ClientMessageSchema, Code, ServerMessageSchema, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import {
  Browser,
  DEVICE_A,
  DEVICE_B,
  IDP,
  JWT_BEARER,
  ORIGIN,
  authorize,
  basicAuth,
  cliClient,
  continueCli,
  exchange,
  goBack,
  goOn,
  location,
  oauthEnv,
  refresh,
  registerMcpClient,
  returnFromProvider,
  signInCli,
  standInForProvider,
  type ClientRequest,
  type Provider,
  type Tokens,
} from "./oidc";
import { RETIRED_TOKEN, TEST_ADMIN_TOKEN } from "./token";
import { send } from "./web";

/** Devices only the revocation tests use. */
const DEVICE_C = "c".repeat(32);
const DEVICE_D = "d".repeat(32);

let provider: Provider;

beforeEach(async () => {
  provider = await standInForProvider();
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/** A Session's WebSocket, opened with `token` on `volume`. */
async function openSession(token: string, volume = "dev"): Promise<Response> {
  return send(
    new Request(`${ORIGIN}/v1/volumes/${volume}/session`, { headers: { Upgrade: "websocket", Authorization: `Bearer ${token}` } }),
    oauthEnv(),
  );
}

/** Sends a Hello naming `device` over `ws`, and returns its Reply, or the close code if the server closes first. */
async function helloOver(ws: WebSocket, device = ""): Promise<Reply> {
  ws.accept();
  const reply = new Promise<Reply>((resolve) => {
    ws.addEventListener("message", (event) => {
      const data: unknown = event.data;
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
      create(ClientMessageSchema, { id: 1n, call: { case: "hello", value: { protocolVersion: 1, machine: "laptop", deviceId: device } } }),
    ),
  );
  return reply;
}

/** The WebSocket a Session's upgrade answered with. */
function socket(response: Response): WebSocket {
  if (response.webSocket === null) {
    throw new Error(`no WebSocket: HTTP ${String(response.status)}`);
  }
  return response.webSocket;
}

/** Opens a Session on the open Volume with `token`, in `environment`. */
function sendWith(environment: Env, token: string): Promise<Response> {
  return send(new Request(`${ORIGIN}/v1/volumes/open/session`, { headers: { Upgrade: "websocket", Authorization: `Bearer ${token}` } }), environment);
}

/** The code `ws` closes with. */
function closeCode(ws: WebSocket): Promise<number> {
  return new Promise<number>((resolve) => {
    ws.addEventListener("close", (event) => {
      resolve(event.code);
    });
  });
}

/** Sends a call over `ws`, a Session's, and returns the code it closes with. */
function callAfterExpiry(ws: WebSocket, closed: Promise<number>): Promise<number> {
  ws.send(toBinary(ClientMessageSchema, create(ClientMessageSchema, { id: 2n, call: { case: "hello", value: { protocolVersion: 1, machine: "laptop" } } })));
  return closed;
}

/** Calls an admin route with the admin token. */
function admin(path: string, method = "GET"): Promise<Response> {
  return send(new Request(`${ORIGIN}/v1/admin/${path}`, { method, headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }), oauthEnv());
}

describe("discovery", () => {
  it("keeps every command line client two first logins made at once working", async () => {
    const environment = oauthEnv();
    await environment.OAUTH_KV.delete("flarefs:client:cli");
    const login = async (): Promise<string> => {
      const response = await send(new Request(`${ORIGIN}/v1/login`), environment);
      return (await response.json<{ client_id: string }>()).client_id;
    };
    const ids = await Promise.all([login(), login()]);
    // Each made a client of its own, and only one was stored last.
    expect(new Set(ids).size).toBe(2);
    for (const clientId of ids) {
      const client = { ...(await cliClient(DEVICE_A, environment)), clientId };
      const upstream = await continueCli(new Browser(), client);
      expect(upstream.searchParams.get("error")).toBeNull();
      expect(upstream.origin).toBe(IDP);
    }
  });

  it("answers a request without a token with a challenge naming the resource's metadata", async () => {
    const response = await openSession("not-a-token");
    expect(response.status).toBe(401);
    expect(response.headers.get("WWW-Authenticate")).toBe(
      `Bearer realm="flarefs", resource_metadata="${ORIGIN}/.well-known/oauth-protected-resource/v1"`,
    );
  });

  it("publishes each resource's metadata, naming the Worker as its issuer", async () => {
    for (const resource of ["v1", "mcp"]) {
      const response = await send(new Request(`${ORIGIN}/.well-known/oauth-protected-resource/${resource}`), oauthEnv());
      expect(await response.json()).toMatchObject({ resource: `${ORIGIN}/${resource}`, authorization_servers: [ORIGIN] });
    }
  });

  it("publishes the OAuth server's metadata, with registration and client ID metadata documents", async () => {
    const response = await send(new Request(`${ORIGIN}/.well-known/oauth-authorization-server`), oauthEnv());
    expect(await response.json()).toMatchObject({
      issuer: ORIGIN,
      authorization_endpoint: `${ORIGIN}/authorize`,
      registration_endpoint: `${ORIGIN}/oauth/register`,
      client_id_metadata_document_supported: true,
    });
  });

  it("gives the command line the same client ID each time", async () => {
    expect((await cliClient()).clientId).toBe((await cliClient()).clientId);
  });
});

describe("signing in from the command line", () => {
  it("gives tokens that last FLAREFS_ACCESS_TOKEN_TTL when it's set, for tests (ADR 0041)", async () => {
    const tokens = await signInCli(provider, DEVICE_A, undefined, oauthEnv({ FLAREFS_ACCESS_TOKEN_TTL: "60" }));
    expect(tokens.expires_in).toBe(60);
  });

  it("signs in end to end, and opens a Session on a Volume that lists the user", async () => {
    const tokens = await signInCli(provider);
    expect(tokens.expires_in).toBe(3600);
    expect(tokens.refresh_token).toBeTruthy();
    const response = await openSession(tokens.access_token);
    expect(response.status).toBe(101);
    const reply = await helloOver(socket(response), DEVICE_A);
    expect(reply.result.case).toBe("hello");
  });

  it("accepts an ID token that doesn't say whether the email is verified, and one that says it is", async () => {
    await signInCli(provider, DEVICE_A, {});
    await signInCli(provider, DEVICE_A, { emailVerified: true });
  });

  it("names the Principal by the email in lower case", async () => {
    const tokens = await signInCli(provider, DEVICE_A, { email: "Alice@Example.COM" });
    expect((await openSession(tokens.access_token)).status).toBe(101);
  });

  it("refuses a Hello from another Device than the one that signed in", async () => {
    const tokens = await signInCli(provider, DEVICE_A);
    for (const device of [DEVICE_B, ""]) {
      const reply = await helloOver(socket(await openSession(tokens.access_token)), device);
      expect(reply.result).toMatchObject({ case: "error", value: { code: Code.ACCESS_DENIED } });
    }
  });

  it("reaches only the Volumes that list the user, or everyone", async () => {
    const tokens = await signInCli(provider);
    expect((await openSession(tokens.access_token, "open")).status).toBe(101);
    expect((await openSession(tokens.access_token, "bobs")).status).toBe(404);
    const chunk = await send(
      new Request(`${ORIGIN}/v1/volumes/bobs/chunks/${"0".repeat(64)}`, { headers: { Authorization: `Bearer ${tokens.access_token}` } }),
      oauthEnv(),
    );
    expect(chunk.status).toBe(404);
  });

  it("refuses the clients' retired shared token, on every Volume (#338)", async () => {
    // Configured, as a deployment that hasn't deleted the secret is.
    const environment = oauthEnv({ FLAREFS_TOKEN: RETIRED_TOKEN });
    for (const volume of ["dev", "open", "bobs"]) {
      const response = await send(
        new Request(`${ORIGIN}/v1/volumes/${volume}/session`, { headers: { Upgrade: "websocket", Authorization: `Bearer ${RETIRED_TOKEN}` } }),
        environment,
      );
      expect(response.status).toBe(401);
    }
  });

  it("refuses the clients' retired shared token on a chunk route too (#338)", async () => {
    const response = await send(
      new Request(`${ORIGIN}/v1/volumes/dev/chunks/${"0".repeat(64)}`, { headers: { Authorization: `Bearer ${RETIRED_TOKEN}` } }),
      oauthEnv({ FLAREFS_TOKEN: RETIRED_TOKEN }),
    );
    expect(response.status).toBe(401);
  });

  it("takes the admin token on the admin routes only", async () => {
    const admin = { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` };
    const environment = oauthEnv();
    for (const request of [
      new Request(`${ORIGIN}/v1/volumes/dev/session`, { headers: { ...admin, Upgrade: "websocket" } }),
      new Request(`${ORIGIN}/v1/volumes/dev/chunks/${"0".repeat(64)}`, { headers: admin }),
    ]) {
      expect((await send(request, environment)).status, request.url).toBe(401);
    }
    const mcp = await send(
      new Request(`${ORIGIN}/mcp`, {
        method: "POST",
        headers: { ...admin, "Content-Type": "application/json", Accept: "application/json, text/event-stream" },
        body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/list" }),
      }),
      environment,
    );
    expect(mcp.status).toBe(401);
    // A GET of the master key report is refused for its method, so the token was taken.
    const report = await send(new Request(`${ORIGIN}/v1/admin/master-keys`, { headers: admin }), environment);
    expect(report.status).toBe(405);
  });

  it("refuses every request while the admin token is the clients' retired shared token (#338)", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const environment = oauthEnv({ FLAREFS_TOKEN: TEST_ADMIN_TOKEN });
    const response = await send(new Request(`${ORIGIN}/v1/admin/master-keys`, { method: "POST", headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }), environment);
    expect(response.status).toBe(500);
    expect(JSON.stringify(error.mock.calls)).toContain("FLAREFS_ADMIN_TOKEN must differ from FLAREFS_TOKEN");
  });

  it("warns, from a request's config, that the clients' shared token is still set (#338)", async () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
    // A value this isolate hasn't warned of yet.
    const token = crypto.randomUUID().repeat(2);
    await send(new Request(`${ORIGIN}/v1/volumes/dev/session`), oauthEnv({ FLAREFS_TOKEN: token }));
    expect(JSON.stringify(warn.mock.calls)).toContain("wrangler secret delete FLAREFS_TOKEN");
  });

  it("refreshes, and refuses the refresh token after a sign-in on the same Device replaces the Grant", async () => {
    const first = await signInCli(provider, DEVICE_A);
    const client = await cliClient();
    const again2 = (token: string): Promise<Response> => refresh(client.clientId, token);
    const refreshed = await again2(first.refresh_token);
    expect(refreshed.status).toBe(200);
    // The rotated token is the one to keep.
    const rotated = (await refreshed.json<Tokens>()).refresh_token;
    await signInCli(provider, DEVICE_B);
    expect((await again2(rotated)).status).toBe(200);
    const again = (await (await again2(rotated)).json<Partial<Tokens>>()).refresh_token;
    await signInCli(provider, DEVICE_A);
    expect((await again2(again ?? "")).status).toBe(400);
  });
});

describe("refusing a sign-in", () => {
  /** Starts a command line sign-in, and returns the provider's callback's answer for `claims`. */
  async function signInWith(claims: Parameters<typeof returnFromProvider>[3]): Promise<URL> {
    const browser = new Browser();
    const upstream = await continueCli(browser, await cliClient());
    return location(await returnFromProvider(browser, provider, upstream, claims));
  }

  it.each([
    { name: "an email the provider says is unverified", claims: { emailVerified: false } },
    { name: "an email the provider says is unverified, as text", claims: { emailVerified: "false" } },
    { name: "no email", claims: { email: null } },
    { name: "another issuer", claims: { issuer: "https://elsewhere.test" } },
    { name: "another audience", claims: { audience: "someone-else" } },
    { name: "another sign-in's nonce", claims: { nonce: "not-this-one" } },
  ])("sends the client back with access_denied for $name", async ({ claims }) => {
    const back = await signInWith(claims);
    expect(back.origin).toBe("http://127.0.0.1:49152");
    expect(back.searchParams.get("error")).toBe("access_denied");
    expect(back.searchParams.get("code")).toBeNull();
  });

  it("sends the client back with access_denied when the user cancels at the provider", async () => {
    const browser = new Browser();
    const upstream = await continueCli(browser, await cliClient());
    const state = upstream.searchParams.get("state") ?? "";
    const back = location(await browser.fetch(`${ORIGIN}/oauth/callback?error=access_denied&state=${encodeURIComponent(state)}`));
    expect(back.searchParams.get("error")).toBe("access_denied");
  });

  it("refuses the provider's callback a second time, and in another browser", async () => {
    const browser = new Browser();
    const upstream = await continueCli(browser, await cliClient());
    expect((await returnFromProvider(new Browser(), provider, upstream)).status).toBe(400);
    location(await returnFromProvider(browser, provider, upstream));
    const replay = await returnFromProvider(browser, provider, upstream);
    expect(replay.status).toBe(400);
    expect(replay.headers.get("Content-Type")).toContain("text/html");
  });

  it("refuses the command line without its Device ID, and for the MCP resource", async () => {
    const client = await cliClient();
    const noDevice = { clientId: client.clientId, redirectUri: client.redirectUri, resource: client.resource };
    expect(location(await authorize(new Browser(), noDevice)).searchParams.get("error")).toBe("invalid_request");
    const mcp = location(await authorize(new Browser(), { ...client, resource: `${ORIGIN}/mcp` }));
    expect(mcp.searchParams.get("error")).toBe("invalid_target");
  });
});

describe("signing in from an MCP client", () => {
  it("asks for consent on a branded page, then signs in for the MCP resource only", async () => {
    const client = await registerMcpClient("Agent <script>alert(1)</script>");
    const browser = new Browser();
    const page = await authorize(browser, client);
    expect(page.status).toBe(200);
    const html = await page.text();
    expect(html).toContain("Agent &#60;script&#62;");
    expect(html).not.toContain("<script>");
    expect(html).toContain('alt="FlareFS"');
    expect(html).toContain("agent.example");
    const csp = page.headers.get("Content-Security-Policy") ?? "";
    expect(csp).toContain("default-src 'none'");
    expect(csp).toContain("frame-ancestors 'none'");
    // Allow and Deny both lead to a page of this origin's.
    expect(csp).toContain("form-action 'self';");
    expect(page.headers.get("X-Frame-Options")).toBe("DENY");

    const handle = /name="handle" value="([^"]+)"/.exec(html)?.[1] ?? "";
    const allow = await browser.fetch(`${ORIGIN}/authorize`, {
      method: "POST",
      body: new URLSearchParams({ handle, decision: "allow" }),
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
    });
    const back = location(await returnFromProvider(browser, provider, await goOn(browser, allow)));
    expect(back.origin).toBe("https://agent.example");
    const response = await exchange(client, back);
    expect(response.status).toBe(200);
    const tokens = await response.json<Tokens>();
    // An MCP token can't open a Session (ADR 0034).
    expect((await openSession(tokens.access_token)).status).toBe(401);

    // This browser approved the client, so the next sign-in goes straight to the provider.
    expect(location(await authorize(browser, client)).origin).toBe(IDP);
  });

  it("sends the client back with access_denied when the user denies it", async () => {
    const client = await registerMcpClient();
    const browser = new Browser();
    const html = await (await authorize(browser, client)).text();
    const handle = /name="handle" value="([^"]+)"/.exec(html)?.[1] ?? "";
    const deny = await browser.fetch(`${ORIGIN}/authorize`, {
      method: "POST",
      body: new URLSearchParams({ handle, decision: "deny" }),
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
    });
    expect((await goBack(browser, deny)).searchParams.get("error")).toBe("access_denied");
  });

  it.each([
    { name: "without a body", init: { method: "POST" } },
    { name: "without a handle", init: { method: "POST", body: new URLSearchParams({ decision: "allow" }), headers: { "Content-Type": "application/x-www-form-urlencoded" } } },
  ])("refuses a consent form $name", async ({ init }) => {
    const response = await new Browser().fetch(`${ORIGIN}/authorize`, init);
    expect(response.status).toBe(400);
    expect(response.headers.get("Content-Type")).toContain("text/html");
  });

  it("refuses a consent form posted from another browser", async () => {
    const client = await registerMcpClient();
    const html = await (await authorize(new Browser(), client)).text();
    const handle = /name="handle" value="([^"]+)"/.exec(html)?.[1] ?? "";
    const forged = await new Browser().fetch(`${ORIGIN}/authorize`, {
      method: "POST",
      body: new URLSearchParams({ handle, decision: "allow" }),
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
    });
    expect(forged.status).toBe(400);
  });

  it("refuses an MCP client asking for native clients' resource", async () => {
    const client = await registerMcpClient();
    const back = location(await authorize(new Browser(), { ...client, resource: `${ORIGIN}/v1` }));
    expect(back.searchParams.get("error")).toBe("invalid_target");
  });
});

describe("checking tokens", () => {
  it("reads KV for a token once a minute, not on every request", async () => {
    const tokens = await signInCli(provider);
    const environment = oauthEnv();
    const reads = vi.spyOn(environment.OAUTH_KV, "get");
    const chunk = (): Promise<Response> =>
      send(
        new Request(`${ORIGIN}/v1/volumes/dev/chunks/${"0".repeat(64)}`, { headers: { Authorization: `Bearer ${tokens.access_token}` } }),
        environment,
      );
    await chunk();
    const first = reads.mock.calls.length;
    expect(first).toBeGreaterThan(0);
    await chunk();
    await chunk();
    expect(reads.mock.calls.length).toBe(first);
  });
});

describe("revoking Grants", () => {
  // KV outlives each test, so each signs in someone of its own, on the Volume for everyone.
  const as = (email: string) => ({ email });

  it("lists a Principal's Grants, with their Devices, and without their keys", async () => {
    await signInCli(provider, DEVICE_A, as("carol@example.com"));
    await signInCli(provider, DEVICE_B, as("carol@example.com"));
    const response = await admin("grants?principal=Carol@Example.com");
    const { grants } = await response.json<{ grants: Record<string, unknown>[] }>();
    expect(grants.map((g) => g.device).sort()).toEqual([DEVICE_A, DEVICE_B]);
    expect(grants.every((g) => g.principal === "carol@example.com" && !("key" in g))).toBe(true);
  });

  it("revokes a Device's Grants, closing its Sessions and refusing its tokens, and leaves the others", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const a = await signInCli(provider, DEVICE_C, as("dave@example.com"));
    const b = await signInCli(provider, DEVICE_D, as("dave@example.com"));
    const ws = socket(await openSession(a.access_token, "open"));
    expect((await helloOver(ws, DEVICE_C)).result.case).toBe("hello");
    const closed = new Promise<number>((resolve) => {
      ws.addEventListener("close", (event) => {
        resolve(event.code);
      });
    });

    const response = await admin(`grants?device=${DEVICE_C}`, "DELETE");
    expect(await response.json()).toEqual({ revoked: 1, sessionsClosed: 1 });
    expect(await closed).toBe(1008);

    // Past the minute a checked token is trusted for.
    vi.setSystemTime(Date.now() + 61_000);
    expect((await openSession(a.access_token, "open")).status).toBe(401);
    expect((await openSession(b.access_token, "open")).status).toBe(101);
    const left = await (await admin(`grants?device=${DEVICE_D}`)).json<{ grants: unknown[] }>();
    expect(left.grants).toHaveLength(1);
  });

  it("revokes one Grant, or all of a Principal's", async () => {
    await signInCli(provider, DEVICE_A, as("erin@example.com"));
    await signInCli(provider, DEVICE_B, as("erin@example.com"));
    const { grants } = await (await admin("grants?principal=erin@example.com")).json<{ grants: { id: string }[] }>();
    const one = await admin(`grants?principal=erin@example.com&grant=${grants[0]?.id ?? ""}`, "DELETE");
    expect(await one.json()).toMatchObject({ revoked: 1 });
    const rest = await admin("grants?principal=erin@example.com", "DELETE");
    expect(await rest.json()).toMatchObject({ revoked: 1 });
    expect((await (await admin("grants?principal=erin@example.com")).json<{ grants: unknown[] }>()).grants).toEqual([]);
  });

  it.each([
    { name: "neither a principal nor a device", query: "" },
    { name: "both", query: `?principal=a@example.com&device=${DEVICE_A}` },
    { name: "a malformed device", query: "?device=nope" },
    { name: "a grant with a device", query: `?device=${DEVICE_A}&grant=x` },
  ])("refuses $name", async ({ query }) => {
    expect((await admin(`grants${query}`)).status).toBe(400);
  });

  it("refuses a Session to a token checked before its Grant was revoked", async () => {
    const a = await signInCli(provider, DEVICE_C, as("kim@example.com"));
    // Checked, and so trusted for a minute for chunks.
    expect((await openSession(a.access_token, "open")).status).toBe(101);
    await admin("grants?principal=kim@example.com", "DELETE");
    expect((await openSession(a.access_token, "open")).status).toBe(401);
  });

  it("refuses a Session to a revoked token even while KV still shows it", async () => {
    const environment = oauthEnv();
    const a = await signInCli(provider, DEVICE_C, as("quinn@example.com"), environment);
    // Remember every record read before the revocation, and keep answering with them after.
    const seen = new Map<string, unknown>();
    const kv = environment.OAUTH_KV;
    const realGet = kv.get.bind(kv);
    const stale = async (key: string, options?: unknown): Promise<unknown> => {
      // KV.get's overloads can't be forwarded with one signature.
      const value: unknown = await Reflect.apply(realGet, kv, [key, options]);
      if (value !== null) {
        seen.set(key, value);
        return value;
      }
      return seen.get(key) ?? null;
    };
    vi.spyOn(kv, "get").mockImplementation(stale as typeof kv.get);
    expect((await sendWith(environment, a.access_token)).status).toBe(101);

    const revoked = await send(
      new Request(`${ORIGIN}/v1/admin/grants?principal=quinn@example.com`, { method: "DELETE", headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }),
      environment,
    );
    expect(await revoked.json()).toMatchObject({ revoked: 1 });
    // The Volume refuses it, as the Worker's check still passes on what KV shows.
    const refused = await sendWith(environment, a.access_token);
    expect(refused.status).toBe(401);
    expect(await refused.text()).toBe("The sign-in was revoked");
  });

  it("closes the Sessions of a Grant a sign-in at the same time replaced under another key", async () => {
    const environment = oauthEnv();
    const first = await signInCli(provider, DEVICE_D, as("rosa@example.com"), environment);
    const ws = socket(await sendWith(environment, first.access_token));
    expect((await helloOver(ws, DEVICE_D)).result.case).toBe("hello");
    const closed = closeCode(ws);
    // The second sign-in's first look at the Principal's Grants misses the first's, as a sign-in at the same time would.
    const kv = environment.OAUTH_KV;
    const realList = kv.list.bind(kv);
    let missed = false;
    vi.spyOn(kv, "list").mockImplementation((options?: KVNamespaceListOptions) => {
      if (!missed && options?.prefix?.startsWith("grant:") === true) {
        missed = true;
        return Promise.resolve({ keys: [], list_complete: true, cacheStatus: null });
      }
      return realList(options);
    });
    await signInCli(provider, DEVICE_D, as("rosa@example.com"), environment);
    expect(missed).toBe(true);
    expect(await closed).toBe(1008);
  });

  it("keeps a Grant replaced under another key until every Volume has closed its Sessions", async () => {
    const environment = oauthEnv();
    const device = "8".repeat(32);
    const first = await signInCli(provider, device, as("sam@example.com"), environment);
    const ws = socket(await sendWith(environment, first.access_token));
    expect((await helloOver(ws, device)).result.case).toBe("hello");
    const closed = closeCode(ws);
    const kv = environment.OAUTH_KV;
    const realList = kv.list.bind(kv);
    let listSpy = vi.spyOn(kv, "list");
    const missOnce = (): void => {
      let missed = false;
      listSpy = vi.spyOn(kv, "list");
      listSpy.mockImplementation((options?: KVNamespaceListOptions) => {
        if (!missed && options?.prefix?.startsWith("grant:") === true) {
          missed = true;
          return Promise.resolve({ keys: [], list_complete: true, cacheStatus: null });
        }
        return realList(options);
      });
    };
    // The first Volume call fails, as if a Volume couldn't be reached.
    const volumes = environment.VOLUMES;
    const realGet = volumes.get.bind(volumes);
    let fail = true;
    vi.spyOn(volumes, "get").mockImplementation((id: DurableObjectId, options?: DurableObjectNamespaceGetDurableObjectOptions) => {
      const stub = realGet(id, options);
      if (!fail) {
        return stub;
      }
      fail = false;
      return new Proxy(stub, {
        get: (target, name, receiver): unknown =>
          name === "closeSessions" ? () => Promise.reject(new Error("the Volume couldn't be reached")) : Reflect.get(target, name, receiver),
      });
    });

    missOnce();
    const browser = new Browser(environment);
    const client = await cliClient(device, environment);
    const back = location(await returnFromProvider(browser, provider, await continueCli(browser, client), as("sam@example.com")));
    const failed = await exchange(client, back, environment);
    expect(fail).toBe(false);
    expect(failed.status).toBe(503);
    expect(failed.headers.get("Retry-After")).toBe("30");
    expect(await failed.json()).toMatchObject({ error: "temporarily_unavailable" });
    // Nothing was revoked: the first Grant, whose Session is open, is still there beside the failed sign-in's.
    const { grants } = await (await admin(`grants?device=${device}`)).json<{ grants: unknown[] }>();
    expect(grants).toHaveLength(2);
    listSpy.mockRestore();

    missOnce();
    await signInCli(provider, device, as("sam@example.com"), environment);
    expect(await closed).toBe(1008);
  });

  it("closes the Sessions of a Grant a later sign-in on the Device replaced", async () => {
    const first = await signInCli(provider, DEVICE_D, as("liam@example.com"));
    const ws = socket(await openSession(first.access_token, "open"));
    expect((await helloOver(ws, DEVICE_D)).result.case).toBe("hello");
    const closed = closeCode(ws);
    await signInCli(provider, DEVICE_D, as("liam@example.com"));
    const response = await admin(`grants?principal=liam@example.com`, "DELETE");
    expect(await response.json()).toEqual({ revoked: 1, sessionsClosed: 1 });
    expect(await closed).toBe(1008);
  });

  it("finds everyone who signed in on a Device at once", async () => {
    const device = "f".repeat(32);
    await Promise.all([signInCli(provider, device, as("mia@example.com")), signInCli(provider, device, as("noah@example.com"))]);
    const { grants } = await (await admin(`grants?device=${device}`)).json<{ grants: { principal: string }[] }>();
    expect(grants.map((g) => g.principal).sort()).toEqual(["mia@example.com", "noah@example.com"]);
  });

  it("keeps the later of two sign-ins at once on the same Device", async () => {
    const device = "9".repeat(32);
    const client = await cliClient(device);
    const code = async (): Promise<URL> => {
      const browser = new Browser();
      return location(await returnFromProvider(browser, provider, await continueCli(browser, client), as("olga@example.com")));
    };
    // Both have their codes before either exchanges it.
    const answers = await Promise.all((await Promise.all([code(), code()])).map((back) => exchange(client, back)));
    const signedIn = await Promise.all(answers.filter((r) => r.status === 200).map((r) => r.json<Tokens>()));
    expect(signedIn.length).toBeGreaterThan(0);
    // The earlier one's exchange can be answered as the later one revokes it, and is then refused at its first refresh.
    const { clientId } = client;
    const refreshed = await Promise.all(signedIn.map((tokens) => refresh(clientId, tokens.refresh_token)));
    expect(refreshed.filter((r) => r.status === 200)).toHaveLength(1);
    const { grants } = await (await admin("grants?principal=olga@example.com")).json<{ grants: unknown[] }>();
    expect(grants).toHaveLength(1);
  });

  it("refuses methods other than GET and DELETE", async () => {
    expect((await admin("grants?principal=a@example.com", "POST")).status).toBe(405);
  });

  it("refuses clients' tokens", async () => {
    const { access_token } = await signInCli(provider);
    const response = await send(
      new Request(`${ORIGIN}/v1/admin/grants?principal=a@example.com`, { headers: { Authorization: `Bearer ${access_token}` } }),
      oauthEnv(),
    );
    expect(response.status).toBe(401);
  });
});

describe("asking the identity provider again at each refresh", () => {
  // KV outlives each test, so each signs in someone of its own, on the Volume for everyone.
  const DEVICE_E = "e".repeat(32);

  it("asks the provider at each refresh, using the refresh token it rotated", async () => {
    const tokens = await signInCli(provider, DEVICE_E, { email: "frank@example.com" });
    const { clientId } = await cliClient();
    const before = provider.refreshRequests();
    const first = await refresh(clientId, tokens.refresh_token);
    expect(first.status).toBe(200);
    const second = await refresh(clientId, (await first.json<Tokens>()).refresh_token);
    expect(second.status).toBe(200);
    expect(provider.refreshRequests()).toBe(before + 2);
  });

  it("keeps the Grant when the provider refuses, and ends its Sessions when their token expires", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const tokens = await signInCli(provider, DEVICE_E, { email: "grace@example.com" });
    const { clientId } = await cliClient();
    const ws = socket(await openSession(tokens.access_token, "open"));
    expect((await helloOver(ws, DEVICE_E)).result.case).toBe("hello");
    const closed = closeCode(ws);

    provider.disable("grace@example.com");
    const refused = await refresh(clientId, tokens.refresh_token);
    expect(refused.status).toBe(400);
    expect(await refused.json()).toMatchObject({ error: "access_denied" });
    // A refusal may be a race with another refresh, so the Grant stays.
    const left = await (await admin("grants?principal=grace@example.com")).json<{ grants: unknown[] }>();
    expect(left.grants).toHaveLength(1);

    // With no renewed token, the Session ends at its token's expiry.
    vi.setSystemTime(Date.now() + 3601_000);
    expect(await callAfterExpiry(ws, closed)).toBe(4401);
  });

  it("retries after a refusal with the provider's token another refresh rotated", async () => {
    const tokens = await signInCli(provider, DEVICE_E, { email: "judy@example.com" });
    const { clientId } = await cliClient();
    // Two refreshes with the same token, as two mounts on one Device may make.
    const [a, b] = await Promise.all([refresh(clientId, tokens.refresh_token), refresh(clientId, tokens.refresh_token)]);
    expect([a.status, b.status]).toContain(200);
    // Whichever lost still holds a refresh token the Grant accepts.
    const loser = a.status === 200 ? b : a;
    if (loser.status !== 200) {
      expect((await refresh(clientId, tokens.refresh_token)).status).toBe(200);
    }
    expect((await (await admin("grants?principal=judy@example.com")).json<{ grants: unknown[] }>()).grants).toHaveLength(1);
  });

  it("keeps the Grant while the provider can't answer, and refreshes once it can", async () => {
    const tokens = await signInCli(provider, DEVICE_E, { email: "heidi@example.com" });
    const { clientId } = await cliClient();
    provider.setDown(true);
    const failed = await refresh(clientId, tokens.refresh_token);
    expect(failed.status).toBe(503);
    expect(failed.headers.get("Retry-After")).toBe("30");
    provider.setDown(false);
    expect((await refresh(clientId, tokens.refresh_token)).status).toBe(200);
  });

  it("refreshes without asking a provider that gave no refresh token", async () => {
    const tokens = await signInCli(provider, DEVICE_E, { email: "ivan@example.com", noRefreshToken: true });
    const { clientId } = await cliClient();
    const before = provider.refreshRequests();
    expect((await refresh(clientId, tokens.refresh_token)).status).toBe(200);
    expect(provider.refreshRequests()).toBe(before);
  });

  it("asks the provider for offline access", async () => {
    const upstream = await continueCli(new Browser(), await cliClient());
    expect(upstream.searchParams.get("scope")).toBe("openid email offline_access");
  });
});

describe("revoking a Grant while it's being refreshed", () => {
  // KV outlives each test, so each signs in someone of its own.
  const DEVICE_F = "f".repeat(32);

  /** Revokes `token` at the token endpoint (RFC 7009), as `flarefs logout` does. */
  function revokeToken(clientId: string, token: string, hint = "refresh_token"): Promise<Response> {
    return send(
      new Request(`${ORIGIN}/oauth/token`, {
        method: "POST",
        headers: { "Content-Type": "application/x-www-form-urlencoded" },
        body: new URLSearchParams({ token, token_type_hint: hint, client_id: clientId }),
      }),
      oauthEnv(),
    );
  }

  /** The user and Grant IDs a token names. */
  function idsOf(token: string): { readonly userId: string; readonly grantId: string } {
    const [userId = "", grantId = ""] = token.split(":");
    return { userId, grantId };
  }

  /** Whether the Grant `token` names is marked revoked. */
  async function marked(token: string): Promise<boolean> {
    const { userId, grantId } = idsOf(token);
    return (await oauthEnv().OAUTH_KV.get(`flarefs:revoked:${userId}:${grantId}`)) !== null;
  }

  /** How many Grants `email` has. */
  async function grantsOf(email: string): Promise<number> {
    return (await (await admin(`grants?principal=${email}`)).json<{ grants: unknown[] }>()).grants.length;
  }

  it.each([
    { name: "the command line's logout", email: "olivia.inflight@example.com" },
    { name: "an operator", email: "pablo.inflight@example.com" },
  ])("doesn't let a refresh in flight bring back a Grant $name revoked", async ({ name, email }) => {
    const tokens = await signInCli(provider, DEVICE_F, { email });
    const { clientId } = await cliClient();
    const held = provider.holdNextRefresh();
    const inFlight = refresh(clientId, tokens.refresh_token);
    await held.reached;
    if (name === "an operator") {
      expect(await (await admin(`grants?principal=${email}`, "DELETE")).json()).toMatchObject({ revoked: 1 });
    } else {
      expect((await revokeToken(clientId, tokens.refresh_token)).status).toBe(200);
    }
    held.release();
    const answer = await inFlight;
    expect(answer.status).toBe(400);
    expect(await answer.json()).toMatchObject({ error: "invalid_grant" });
    expect(await grantsOf(email)).toBe(0);
  });

  it("refuses a refresh of a Grant marked revoked, and revokes the Grant again", async () => {
    // As a Grant a refresh brought back after the marker was checked.
    const tokens = await signInCli(provider, DEVICE_F, { email: "rosa.inflight@example.com" });
    const { clientId } = await cliClient();
    const { userId, grantId } = idsOf(tokens.refresh_token);
    await oauthEnv().OAUTH_KV.put(`flarefs:revoked:${userId}:${grantId}`, "1");
    const answer = await refresh(clientId, tokens.refresh_token);
    expect(answer.status).toBe(400);
    expect(await answer.json()).toMatchObject({ error: "invalid_grant" });
    expect(await grantsOf("rosa.inflight@example.com")).toBe(0);
  });

  it("marks a Grant the command line's logout revokes, with its rotated refresh token too", async () => {
    const tokens = await signInCli(provider, DEVICE_F, { email: "sam.inflight@example.com" });
    const { clientId } = await cliClient();
    const rotated = (await (await refresh(clientId, tokens.refresh_token)).json<Tokens>()).refresh_token;
    expect((await revokeToken(clientId, rotated)).status).toBe(200);
    expect(await marked(rotated)).toBe(true);
    expect(await grantsOf("sam.inflight@example.com")).toBe(0);
  });

  it("marks a Grant an operator revokes", async () => {
    const tokens = await signInCli(provider, DEVICE_F, { email: "tara.inflight@example.com" });
    await admin("grants?principal=tara.inflight@example.com", "DELETE");
    expect(await marked(tokens.refresh_token)).toBe(true);
  });

  it("marks a Grant a later sign-in on the same Device replaces", async () => {
    const first = await signInCli(provider, DEVICE_F, { email: "uma.inflight@example.com" });
    await signInCli(provider, DEVICE_F, { email: "uma.inflight@example.com" });
    expect(await marked(first.refresh_token)).toBe(true);
    expect(await grantsOf("uma.inflight@example.com")).toBe(1);
  });

  it("marks a Grant revoked with a form whose media type is in mixed case", async () => {
    const tokens = await signInCli(provider, DEVICE_F, { email: "xena.inflight@example.com" });
    const { clientId } = await cliClient();
    const response = await send(
      new Request(`${ORIGIN}/oauth/token`, {
        method: "POST",
        headers: { "Content-Type": "Application/X-WWW-Form-Urlencoded; charset=UTF-8" },
        body: new URLSearchParams({ token: tokens.refresh_token, token_type_hint: "refresh_token", client_id: clientId }),
      }),
      oauthEnv(),
    );
    expect(response.status).toBe(200);
    expect(await marked(tokens.refresh_token)).toBe(true);
    expect(await grantsOf("xena.inflight@example.com")).toBe(0);
  });

  /** Signs `email` in through a newly registered confidential MCP client, and returns its ID, secret and tokens. */
  async function signInConfidential(email: string): Promise<{ readonly clientId: string; readonly secret: string; readonly tokens: Tokens }> {
    const registered = await send(
      new Request(`${ORIGIN}/oauth/register`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          client_name: "A confidential agent",
          redirect_uris: ["https://agent.example/callback"],
          token_endpoint_auth_method: "client_secret_basic",
          grant_types: ["authorization_code", "refresh_token"],
          response_types: ["code"],
        }),
      }),
      oauthEnv(),
    );
    expect(registered.status).toBe(201);
    const { client_id: clientId, client_secret: secret } = await registered.json<{ client_id: string; client_secret: string }>();
    const client: ClientRequest = { clientId, redirectUri: "https://agent.example/callback", resource: `${ORIGIN}/mcp` };
    const browser = new Browser();
    const handle = /name="handle" value="([^"]+)"/.exec(await (await authorize(browser, client)).text())?.[1] ?? "";
    const allow = await browser.fetch(`${ORIGIN}/authorize`, {
      method: "POST",
      body: new URLSearchParams({ handle, decision: "allow" }),
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
    });
    const back = location(await returnFromProvider(browser, provider, await goOn(browser, allow), { email }));
    const exchanged = await exchange(client, back, oauthEnv(), { secret });
    expect(exchanged.status).toBe(200);
    return { clientId, secret, tokens: await exchanged.json<Tokens>() };
  }

  /** Sends a confidential client's form to the token endpoint, authenticated with `secret`. */
  function asConfidential(clientId: string, secret: string, form: Record<string, string>): Promise<Response> {
    return send(
      new Request(`${ORIGIN}/oauth/token`, {
        method: "POST",
        headers: { "Content-Type": "application/x-www-form-urlencoded", Authorization: basicAuth(clientId, secret) },
        body: new URLSearchParams(form),
      }),
      oauthEnv(),
    );
  }

  it("marks nothing when a confidential client's revocation has the wrong secret", async () => {
    const { clientId, secret, tokens } = await signInConfidential("yara.inflight@example.com");
    const revoke = (s: string): Promise<Response> => asConfidential(clientId, s, { token: tokens.refresh_token, token_type_hint: "refresh_token" });
    expect((await revoke("not-its-secret")).status).toBe(401);
    expect(await marked(tokens.refresh_token)).toBe(false);
    expect(await grantsOf("yara.inflight@example.com")).toBe(1);
    expect((await revoke(secret)).status).toBe(200);
    expect(await marked(tokens.refresh_token)).toBe(true);
    expect(await grantsOf("yara.inflight@example.com")).toBe(0);
  });

  it("doesn't let a refresh in flight bring back a Grant its confidential client revoked", async () => {
    const { clientId, secret, tokens } = await signInConfidential("abe.inflight@example.com");
    const held = provider.holdNextRefresh();
    const inFlight = asConfidential(clientId, secret, { grant_type: "refresh_token", refresh_token: tokens.refresh_token });
    await held.reached;
    expect((await asConfidential(clientId, secret, { token: tokens.refresh_token, token_type_hint: "refresh_token" })).status).toBe(200);
    held.release();
    const answer = await inFlight;
    expect(answer.status).toBe(400);
    expect(await answer.json()).toMatchObject({ error: "invalid_grant" });
    expect(await grantsOf("abe.inflight@example.com")).toBe(0);
  });

  it("keeps a confidential client's Grant revoked when a refresh writes it back as soon as it's deleted", async () => {
    const { clientId, secret, tokens } = await signInConfidential("cy.inflight@example.com");
    const { userId, grantId } = idsOf(tokens.refresh_token);
    const kv = oauthEnv().OAUTH_KV;
    const key = `grant:${userId}:${grantId}`;
    const saved = await kv.get(key);
    const remove = kv.delete.bind(kv);
    // As a refresh in flight that writes the Grant back the moment the revocation deletes it.
    const restoring = vi.spyOn(kv, "delete").mockImplementation(async (name: string) => {
      await remove(name);
      if (name === key && saved !== null) {
        await kv.put(name, saved);
      }
    });
    expect((await asConfidential(clientId, secret, { token: tokens.refresh_token, token_type_hint: "refresh_token" })).status).toBe(200);
    restoring.mockRestore();
    expect(await grantsOf("cy.inflight@example.com")).toBe(1);
    const answer = await asConfidential(clientId, secret, { grant_type: "refresh_token", refresh_token: tokens.refresh_token });
    expect(answer.status).toBe(400);
    expect(await answer.json()).toMatchObject({ error: "invalid_grant" });
    expect(await grantsOf("cy.inflight@example.com")).toBe(0);
  });

  /** A key a client assertion is signed with. */
  type SigningKey = Parameters<SignJWT["sign"]>[0];

  /** Signs `email` in through a client named by its metadata document, which authenticates with signed assertions (RFC 7523). */
  async function signInWithAssertions(
    email: string,
  ): Promise<{ readonly clientId: string; readonly assertion: (signedBy?: SigningKey) => Promise<string>; readonly stranger: SigningKey; readonly tokens: Tokens }> {
    const clientId = `https://agent.example/clients/${crypto.randomUUID()}.json`;
    const { publicKey, privateKey } = await generateKeyPair("ES256", { extractable: true });
    const stranger = (await generateKeyPair("ES256")).privateKey;
    const jwk = { ...(await exportJWK(publicKey)), kid: "agent-key", alg: "ES256", use: "sig" };
    const fetches = vi.mocked(globalThis.fetch);
    const forward = fetches.getMockImplementation();
    fetches.mockImplementation(async (input, init) => {
      const request = new Request(input, init);
      if (request.url === clientId) {
        return Response.json({
          client_id: clientId,
          client_name: "An agent with keys",
          redirect_uris: ["https://agent.example/callback"],
          token_endpoint_auth_method: "private_key_jwt",
          token_endpoint_auth_signing_alg: "ES256",
          jwks: { keys: [jwk] },
          grant_types: ["authorization_code", "refresh_token"],
          response_types: ["code"],
        });
      }
      if (forward === undefined) {
        throw new Error(`unexpected fetch of ${request.url}`);
      }
      return forward(input, init);
    });
    const assertion = (signedBy: SigningKey = privateKey): Promise<string> =>
      new SignJWT({})
        .setProtectedHeader({ alg: "ES256", kid: "agent-key" })
        .setIssuer(clientId)
        .setSubject(clientId)
        .setAudience(ORIGIN)
        .setJti(crypto.randomUUID())
        .setIssuedAt()
        .setExpirationTime("2m")
        .sign(signedBy);
    const client: ClientRequest = { clientId, redirectUri: "https://agent.example/callback", resource: `${ORIGIN}/mcp` };
    const browser = new Browser();
    const handle = /name="handle" value="([^"]+)"/.exec(await (await authorize(browser, client)).text())?.[1] ?? "";
    const allow = await browser.fetch(`${ORIGIN}/authorize`, {
      method: "POST",
      body: new URLSearchParams({ handle, decision: "allow" }),
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
    });
    const back = location(await returnFromProvider(browser, provider, await goOn(browser, allow), { email }));
    const exchanged = await exchange(client, back, oauthEnv(), { assertion: await assertion() });
    expect(exchanged.status).toBe(200);
    return { clientId, assertion, stranger, tokens: await exchanged.json<Tokens>() };
  }

  it("marks a Grant its client revokes with an assertion that names no client_id, only once the assertion is verified", async () => {
    const { assertion, stranger, tokens } = await signInWithAssertions("cal.inflight@example.com");
    const revoke = async (signedBy?: SigningKey): Promise<Response> =>
      send(
        new Request(`${ORIGIN}/oauth/token`, {
          method: "POST",
          headers: { "Content-Type": "application/x-www-form-urlencoded" },
          body: new URLSearchParams({
            token: tokens.refresh_token,
            token_type_hint: "refresh_token",
            client_assertion_type: JWT_BEARER,
            client_assertion: await assertion(signedBy),
          }),
        }),
        oauthEnv(),
      );
    expect((await revoke(stranger)).status).toBe(401);
    expect(await marked(tokens.refresh_token)).toBe(false);
    expect(await grantsOf("cal.inflight@example.com")).toBe(1);
    expect((await revoke()).status).toBe(200);
    expect(await marked(tokens.refresh_token)).toBe(true);
    expect(await grantsOf("cal.inflight@example.com")).toBe(0);
  });

  it("marks nothing for a revocation naming another client than the Grant's", async () => {
    const tokens = await signInCli(provider, DEVICE_F, { email: "bea.inflight@example.com" });
    const other = await registerMcpClient();
    const { clientId } = await cliClient();
    const response = await send(
      new Request(`${ORIGIN}/oauth/token`, {
        method: "POST",
        headers: { "Content-Type": "application/x-www-form-urlencoded" },
        body: new URLSearchParams({ token: tokens.refresh_token, token_type_hint: "refresh_token", client_id: other.clientId }),
      }),
      oauthEnv(),
    );
    expect(response.status).toBe(200);
    expect(await marked(tokens.refresh_token)).toBe(false);
    expect((await refresh(clientId, tokens.refresh_token)).status).toBe(200);
  });

  it("refuses the code exchange of a sign-in whose Grant was revoked meanwhile", async () => {
    const browser = new Browser();
    const client = await cliClient(DEVICE_F);
    const upstream = await continueCli(browser, client);
    const back = location(await returnFromProvider(browser, provider, upstream, { email: "zoe.inflight@example.com" }));
    // As a revocation that came between the sign-in and its exchange, and was undone.
    const { userId, grantId } = idsOf(back.searchParams.get("code") ?? "");
    await oauthEnv().OAUTH_KV.put(`flarefs:revoked:${userId}:${grantId}`, "1");
    const answer = await exchange(client, back);
    expect(answer.status).toBe(400);
    const body = await answer.json<Record<string, unknown>>();
    expect(body).toMatchObject({ error: "invalid_grant" });
    expect(body).not.toHaveProperty("access_token");
    expect(await grantsOf("zoe.inflight@example.com")).toBe(0);
  });

  it.each([
    { name: "a token that only names the Grant", token: (t: Tokens) => `${idsOf(t.refresh_token).userId}:${idsOf(t.refresh_token).grantId}:not-its-token`, hint: "refresh_token" },
    { name: "the Grant's access token", token: (t: Tokens) => t.access_token, hint: "access_token" },
  ])("marks nothing, and keeps the Grant, for a revocation of $name", async ({ token, hint }) => {
    const email = `victor.inflight-${hint}@example.com`;
    const tokens = await signInCli(provider, DEVICE_F, { email });
    const { clientId } = await cliClient();
    expect((await revokeToken(clientId, token(tokens), hint)).status).toBe(200);
    expect(await marked(tokens.refresh_token)).toBe(false);
    expect((await refresh(clientId, tokens.refresh_token)).status).toBe(200);
  });
});
