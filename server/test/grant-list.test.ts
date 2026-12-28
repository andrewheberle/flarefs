import { env } from "cloudflare:workers";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { userIdOf } from "../src/oauth";
import { Browser, DEVICE_A, DEVICE_B, ORIGIN, authorize, cliClient, location, oauthEnv, registerMcpClient, returnFromProvider, signInCli, signInMcp, standInForProvider, type Provider } from "./oidc";
import { RETIRED_TOKEN, TEST_ADMIN_TOKEN } from "./token";
import { ACCESS_COOKIE, WEB_ORIGIN, send, signInWeb, webEnv } from "./web";

let provider: Provider;

beforeEach(async () => {
  provider = await standInForProvider();
});

afterEach(() => {
  vi.restoreAllMocks();
});

/** Someone of the test's own, as KV outlives each test. */
function newEmail(): string {
  return `${crypto.randomUUID()}@example.com`;
}

/** Sends the operator's request for `path` under the admin routes. */
function admin(path: string, method = "GET", environment: Env = oauthEnv()): Promise<Response> {
  return send(new Request(`${ORIGIN}/v1/admin/${path}`, { method, headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }), environment);
}

/** How many Grants the list gives each email. */
async function listed(environment: Env = oauthEnv()): Promise<Map<string, number>> {
  const response = await admin("grants/principals", "GET", environment);
  expect(response.status).toBe(200);
  const { principals } = await response.json<{ principals: { principal: string; grants: number }[] }>();
  return new Map(principals.map((p) => [p.principal, p.grants]));
}

/** `email`'s Grants, looked up whole. */
async function grantsOf(email: string, environment: Env = oauthEnv()): Promise<Record<string, unknown>[]> {
  const response = await admin(`grants?principal=${encodeURIComponent(email)}`, "GET", environment);
  expect(response.status).toBe(200);
  return (await response.json<{ grants: Record<string, unknown>[] }>()).grants;
}

/** One call to KV: its method, and its arguments as JSON. */
interface KvCall {
  readonly method: string;
  readonly args: string;
}

/**
 * The tests' environment, whose KV records its calls, answers a list with
 * `list` if that's given, and fails to get a key that starts with `failing`.
 */
function recordingEnv(list?: (options: KVNamespaceListOptions) => Promise<unknown>, failing?: string): { readonly environment: Env; readonly calls: KvCall[] } {
  const calls: KvCall[] = [];
  const kv = new Proxy(env.OAUTH_KV, {
    get(target, property) {
      const value: unknown = Reflect.get(target, property);
      if (typeof value !== "function") {
        return value;
      }
      return (...args: unknown[]): unknown => {
        calls.push({ method: String(property), args: JSON.stringify(args) });
        if (property === "get" && failing !== undefined && String(args[0]).startsWith(failing)) {
          return Promise.reject(new Error(`KV can't get ${String(args[0])}`));
        }
        return property === "list" && list !== undefined ? Reflect.apply(list, undefined, args) : Reflect.apply(value, target, args);
      };
    },
  });
  return { environment: oauthEnv({ OAUTH_KV: kv }), calls };
}

/** Everything the Worker logs from now on, as text. */
function logged(): () => string {
  const spies = (["debug", "log", "info", "warn", "error"] as const).map((level) => vi.spyOn(console, level));
  return () => spies.flatMap((spy) => spy.mock.calls.map((call) => JSON.stringify(call))).join("\n");
}

describe("listing everyone with a Grant", () => {
  // The list reads the library's own names for KV's keys, which aren't part of
  // its API, so this is what fails if an update of the library changes them.
  it("counts what looking each email up finds", async () => {
    const [ann, ben] = [newEmail(), newEmail()];
    await signInCli(provider, DEVICE_A, { email: ann });
    await signInCli(provider, DEVICE_B, { email: ann });
    await signInMcp(provider, { email: ann });
    await signInCli(provider, DEVICE_A, { email: ben.toUpperCase() });

    const list = await listed();
    expect(list.get(ann)).toBe(3);
    expect(list.get(ben)).toBe(1);
    for (const [email, count] of list) {
      expect(await grantsOf(email)).toHaveLength(count);
    }
  });

  it.each(["o'brien+files@example.com", "a:b@example.com", "100%25@example.com", "a/b@example.com", "zoë@example.com"])("gives %s whole", async (email) => {
    await signInCli(provider, DEVICE_A, { email });
    expect((await listed()).get(email)).toBe(1);
    expect(await grantsOf(email)).toHaveLength(1);
  });

  it("is sorted by email, and isn't cached", async () => {
    for (const email of ["sorted-b@example.com", "sorted-c@example.com", "sorted-a@example.com"]) {
      await signInCli(provider, DEVICE_A, { email });
    }
    expect([...(await listed()).keys()].filter((e) => e.startsWith("sorted-"))).toEqual([
      "sorted-a@example.com",
      "sorted-b@example.com",
      "sorted-c@example.com",
    ]);
    expect((await admin("grants/principals")).headers.get("Cache-Control")).toBe("no-store");
  });

  it("counts more Grants than one KV list holds", async () => {
    const [ann, ben] = [newEmail(), newEmail()];
    await signInCli(provider, DEVICE_A, { email: ann });
    await signInCli(provider, DEVICE_B, { email: ann });
    await signInCli(provider, DEVICE_A, { email: ben });
    // KV itself, holding one key a list rather than 1,000, which take too long to write.
    const { environment, calls } = recordingEnv((options) => env.OAUTH_KV.list({ ...options, limit: 1 }));
    const list = await listed(environment);
    expect(list.get(ann)).toBe(2);
    expect(list.get(ben)).toBe(1);
    expect(list).toEqual(await listed());
    expect(calls.length).toBeGreaterThanOrEqual(3);
  });

  it("goes on after an empty page, until KV says the list is complete", async () => {
    const page = (names: readonly string[], cursor?: string): unknown => ({
      keys: names.map((name) => ({ name })),
      ...(cursor === undefined ? { list_complete: true } : { list_complete: false, cursor }),
    });
    const pages = new Map<string | undefined, unknown>([
      [undefined, page(["grant:pat%40example.com:one"], "second")],
      ["second", page([], "third")],
      ["third", page(["grant:pat%40example.com:two", "grant:sam%40example.com:three"])],
    ]);
    const { environment } = recordingEnv((options) => Promise.resolve(pages.get(options.cursor ?? undefined)));
    expect([...(await listed(environment))]).toEqual([
      ["pat@example.com", 2],
      ["sam@example.com", 1],
    ]);
  });

  it("leaves out a revoked Grant", async () => {
    const email = newEmail();
    await signInCli(provider, DEVICE_A, { email });
    await signInCli(provider, DEVICE_B, { email });
    const id = String((await grantsOf(email))[0]?.id);
    await admin(`grants?principal=${email}&grant=${id}`, "DELETE");
    expect((await listed()).get(email)).toBe(1);
    await admin(`grants?principal=${email}`, "DELETE");
    expect((await listed()).has(email)).toBe(false);
  });

  // KV stops listing a key once it expires, and takes no expiry under a
  // minute away, so this checks that each key has its Grant's expiry.
  it("has KV drop a Grant when it expires, and one whose sign-in was never finished after 10 minutes", async () => {
    const [done, unfinished] = [newEmail(), newEmail()];
    await signInCli(provider, DEVICE_A, { email: done });
    const browser = new Browser();
    const upstream = location(await authorize(browser, await cliClient()));
    await returnFromProvider(browser, provider, upstream, { email: unfinished });
    expect((await listed()).get(unfinished)).toBe(1);

    const expiry = async (email: string): Promise<number> => (await env.OAUTH_KV.list({ prefix: `grant:${userIdOf(email)}:` })).keys[0]?.expiration ?? Infinity;
    const [grant] = await grantsOf(done);
    expect(Math.abs((await expiry(done)) - Number(grant?.expires))).toBeLessThanOrEqual(5);
    expect(await expiry(unfinished)).toBeLessThanOrEqual(Date.now() / 1000 + 600);
  });

  it("only lists KV's keys, and wakes no Volume's object", async () => {
    const email = newEmail();
    await signInCli(provider, DEVICE_A, { email });
    const { environment, calls } = recordingEnv();
    const volumes = new Proxy(env.VOLUMES, {
      get: () => {
        throw new Error("the list asked for a Volume's object");
      },
    });
    expect((await listed({ ...environment, VOLUMES: volumes })).get(email)).toBe(1);
    // A trace names the keys KV is asked for, so this also keeps emails out of it, but for what a cursor may hold.
    expect(calls).toEqual([{ method: "list", args: '[{"prefix":"grant:"}]' }]);
  });

  it("puts no email in the logs, or in the error if KV fails partway", async () => {
    const email = newEmail();
    await signInCli(provider, DEVICE_A, { email });
    const logs = logged();
    expect((await listed()).get(email)).toBe(1);
    expect(logs()).toBe("");

    const { environment } = recordingEnv((options) =>
      options.cursor === undefined
        ? Promise.resolve({ keys: [{ name: `grant:${userIdOf(email)}:one` }], list_complete: false, cursor: "next" })
        : Promise.reject(new Error("KV is down")),
    );
    await expect(admin("grants/principals", "GET", environment)).rejects.toThrow(/^KV is down$/);
    expect(logs()).toBe("");
  });

  it.each(["POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"])("refuses %s, and revokes nothing", async (method) => {
    const email = newEmail();
    await signInCli(provider, DEVICE_A, { email });
    const response = await admin("grants/principals", method);
    expect(response.status).toBe(405);
    expect(response.headers.get("Allow")).toBe("GET");
    expect(await grantsOf(email)).toHaveLength(1);
  });
});

describe("who can list everyone", () => {
  const url = `${ORIGIN}/v1/admin/grants/principals`;

  /** Checks that `response` refuses with `status`, and names no one. */
  async function expectRefused(response: Response, status: number): Promise<void> {
    expect(response.status).toBe(status);
    expect(await response.text()).not.toContain("example.com");
  }

  it("refuses anyone without the admin token, someone signed in and a Service account included", async () => {
    const email = newEmail();
    const cli = await signInCli(provider, DEVICE_A, { email });
    const mcp = await signInMcp(provider, { email });
    const { browser } = await signInWeb(provider, { email });
    const issued = await send(
      new Request(`${ORIGIN}/v1/admin/service-accounts`, {
        method: "POST",
        headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` },
        body: JSON.stringify({ name: "grant-list", scopes: ["backup"] }),
      }),
      oauthEnv(),
    );
    expect(issued.status).toBe(201);
    const account = await issued.json<{ key: { key: string } }>();
    const credentials = [
      cli.access_token,
      cli.refresh_token,
      mcp.access_token,
      browser.cookie(ACCESS_COOKIE) ?? "",
      account.key.key,
      RETIRED_TOKEN,
      `${TEST_ADMIN_TOKEN}x`,
      TEST_ADMIN_TOKEN.slice(0, -1),
      "",
    ];
    for (const credential of credentials) {
      await expectRefused(await send(new Request(url, { headers: { Authorization: `Bearer ${credential}` } }), oauthEnv()), 401);
    }
    await expectRefused(await send(new Request(url), oauthEnv()), 401);
    await expectRefused(await send(new Request(`${url}?token=${TEST_ADMIN_TOKEN}`), oauthEnv()), 401);
  });

  it("isn't there without an admin token set, or on the web hostname", async () => {
    await signInCli(provider, DEVICE_A, { email: newEmail() });
    await expectRefused(await admin("grants/principals", "GET", oauthEnv({ FLAREFS_ADMIN_TOKEN: undefined })), 404);
    const headers = { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` };
    const web = await send(new Request(`${WEB_ORIGIN}/v1/admin/grants/principals`, { headers }), webEnv());
    expect(web.ok).toBe(false);
    expect(await web.text()).not.toContain("example.com");
  });
});

describe("looking up Grants", () => {
  it.each([
    { name: "no filter", query: "" },
    { name: "a misspelt filter", query: "?princpal=tim@example.com" },
    { name: "only a Grant's ID", query: "?grant=x" },
  ])("is refused with $name, for GET and DELETE", async ({ query }) => {
    expect((await admin(`grants${query}`)).status).toBe(400);
    expect((await admin(`grants${query}`, "DELETE")).status).toBe(400);
  });

  it("matches only a whole email", async () => {
    const email = `tim.${newEmail()}`;
    await signInCli(provider, DEVICE_A, { email });
    for (const part of ["", "tim", "tim.", email.slice(0, -1), email.slice(1), `${email}:`, "*", "%", "tim*", "_"]) {
      expect(await grantsOf(part), part).toEqual([]);
      expect(await (await admin(`grants?principal=${encodeURIComponent(part)}`, "DELETE")).json(), part).toMatchObject({ revoked: 0 });
    }
    expect(await grantsOf(email)).toHaveLength(1);
  });
});

describe("what each Grant's client is", () => {
  /** Has the stand-in serve `document` at `url`, and count what's fetched from now on. */
  function serveDocument(url: string, document: object): () => number {
    const fetched = vi.mocked(fetch);
    const others = fetched.getMockImplementation();
    fetched.mockImplementation((input, init) =>
      new Request(input, init).url === url ? Promise.resolve(Response.json(document)) : (others?.(input, init) ?? Promise.reject(new Error("no stand-in"))),
    );
    return () => fetched.mock.calls.length;
  }

  it("says the kind of each, from what the Grant is for", async () => {
    const email = newEmail();
    await signInCli(provider, DEVICE_A, { email });
    await signInWeb(provider, { email });
    await signInMcp(provider, { email }, await registerMcpClient("FlareFS web app"));
    const grants = await grantsOf(email, webEnv());
    const none = { clientName: null, clientUrl: null, redirectHost: null };
    expect(grants).toHaveLength(3);
    expect(grants.find((g) => g.kind === "cli")).toMatchObject({ ...none, resource: `${ORIGIN}/v1`, device: DEVICE_A });
    expect(grants.find((g) => g.kind === "web")).toMatchObject({ ...none, resource: WEB_ORIGIN, device: null });
    expect(grants.find((g) => g.kind === "mcp")).toMatchObject({
      clientName: "FlareFS web app",
      clientUrl: null,
      redirectHost: "agent.example",
      resource: `${ORIGIN}/mcp`,
      device: null,
    });
  });

  it("keeps what the route gave before, and still leaves out the Grant's key", async () => {
    const email = newEmail();
    await signInCli(provider, DEVICE_A, { email });
    const [grant] = await grantsOf(email);
    expect(Object.keys(grant ?? {}).sort()).toEqual(
      ["client", "clientName", "clientUrl", "created", "device", "expires", "id", "kind", "principal", "redirectHost", "resource"].sort(),
    );
    expect(grant).toMatchObject({ principal: email, client: (await cliClient()).clientId, device: DEVICE_A });
  });

  it.each([
    { name: "a very long one", given: "a".repeat(5000), shown: `${"a".repeat(100)}…` },
    { name: "one with HTML, as text", given: "<img src=x onerror=alert(1)>", shown: "<img src=x onerror=alert(1)>" },
    { name: "one that reverses text or holds control characters", given: "\u202eAg\u0000ent\n", shown: "Agent" },
    { name: "an empty one", given: "", shown: null },
    { name: "one that shows nothing", given: "\u200b \u202e", shown: null },
  ])("gives an MCP client's name safely: $name", async ({ given, shown }) => {
    const email = newEmail();
    await signInMcp(provider, { email }, await registerMcpClient(given));
    expect(await grantsOf(email)).toMatchObject([{ kind: "mcp", clientName: shown }]);
  });

  it("gives no name for a client that gave none", async () => {
    const email = newEmail();
    await signInMcp(provider, { email }, await registerMcpClient(null));
    expect(await grantsOf(email)).toMatchObject([{ kind: "mcp", clientName: null, redirectHost: "agent.example" }]);
  });

  it.each([
    { redirect: "http://127.0.0.1:49152/callback", host: "127.0.0.1" },
    { redirect: "https://agent.example:8443/callback?to=elsewhere.example", host: "agent.example" },
  ])("says a sign-in sent back to $redirect went to $host", async ({ redirect, host }) => {
    const email = newEmail();
    await signInMcp(provider, { email }, await registerMcpClient("An agent", redirect));
    expect(await grantsOf(email)).toMatchObject([{ redirectHost: host }]);
  });

  it("still lists a client whose record has gone, without its name", async () => {
    const email = newEmail();
    const client = await registerMcpClient();
    await signInMcp(provider, { email }, client);
    await env.OAUTH_KV.delete(`client:${client.clientId}`);
    expect(await grantsOf(email)).toMatchObject([{ kind: "mcp", client: client.clientId, clientName: null, redirectHost: "agent.example" }]);
  });

  // As when the reads of someone with hundreds of clients pass what KV allows one request.
  it("still lists the Grants if KV can't give their clients' names, and logs no email", async () => {
    const email = newEmail();
    await signInMcp(provider, { email });
    await signInMcp(provider, { email });
    const { environment } = recordingEnv(undefined, "client:");
    const logs = logged();
    expect(await grantsOf(email, environment)).toMatchObject([
      { kind: "mcp", clientName: null },
      { kind: "mcp", clientName: null },
    ]);
    expect(logs()).toBe('[{"message":"couldn\'t read MCP clients\' names","failed":2}]');
  });

  it("gives the web address of a client identified by one, fetching nothing and writing nothing", async () => {
    const email = newEmail();
    const url = `https://client.example/${crypto.randomUUID()}/client.json`;
    const fetches = serveDocument(url, {
      client_id: url,
      client_name: "Example Client",
      redirect_uris: ["https://client.example/callback"],
      token_endpoint_auth_method: "none",
      grant_types: ["authorization_code", "refresh_token"],
      response_types: ["code"],
    });
    await signInMcp(provider, { email }, { clientId: url, redirectUri: "https://client.example/callback", resource: `${ORIGIN}/mcp` });
    const before = fetches();
    expect(before).toBeGreaterThan(0);

    const { environment, calls } = recordingEnv();
    expect(await grantsOf(email, environment)).toMatchObject([
      { kind: "mcp", client: url, clientName: null, clientUrl: url, redirectHost: "client.example" },
    ]);
    expect(fetches()).toBe(before);
    // The list, and the Grant itself.
    expect(calls.map((c) => c.method)).toEqual(["list", "get"]);
  });

  it("reads each registered client once, writes nothing, and reads none to revoke", async () => {
    const email = newEmail();
    const client = await registerMcpClient();
    await signInMcp(provider, { email }, client);
    await signInCli(provider, DEVICE_A, { email });
    const { environment, calls } = recordingEnv();
    expect(await grantsOf(email, environment)).toHaveLength(2);
    expect(calls.map((c) => c.method).sort()).toEqual(["get", "get", "get", "list"]);
    expect(calls.filter((c) => c.args.includes(client.clientId))).toHaveLength(1);

    calls.length = 0;
    await admin(`grants?principal=${email}`, "DELETE", environment);
    expect(calls.filter((c) => c.args.includes(`client:${client.clientId}`))).toEqual([]);
  });
});
