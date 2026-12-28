import { create, fromBinary, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import { env } from "cloudflare:workers";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { KeyRevocationReport } from "../src/admin";
import { ClientMessageSchema, Code, ServerMessageSchema, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { EXPIRED_CLOSE } from "../src/volume/object";
import { serviceAccounts, type AccountView, type IssuedKey } from "../src/service";
import { restoreObjectVolumes, setObjectVolumes } from "./client";
import { RETIRED_TOKEN, TEST_ADMIN_TOKEN } from "./token";
import { send } from "./web";

const ORIGIN = "https://flarefs.test";

// KV outlives each test, so each issues accounts of its own, which these Volumes name.
const ACCOUNTS = ["revoking", "unlisted", "revoking-reissued", "unseen", "replaced", "ci", "client-one", "device", "expiring", "revoke-one", "revoke-all", "renewed", "mcp-only", "backup-only", "ci-cache", "sized", "device-tool", "renewing", "renewing-other", "revoke-used"];

/**
 * The tests' Volumes: one that names the accounts, one for everyone who
 * signs in, and one that names only another account.
 */
const VOLUMES = [
  { id: "robots", label: "Robots", users: ACCOUNTS.map((a) => `svc:${a}`), size: "1 GiB" },
  { id: "open", label: "Open", users: ["*"] },
  { id: "others", label: "Others", users: ["svc:someone-else"] },
];

/** The tests' Worker, without signing in, to show service accounts don't need it. */
function serviceEnv(): Env {
  // The generated Env types FLAREFS_VOLUMES as wrangler.jsonc's value; the Worker validates it.
  return { ...env, FLAREFS_VOLUMES: VOLUMES } as unknown as Env;
}

/** What issuing an account or a key answers. */
interface Issued {
  readonly account: AccountView;
  readonly key: IssuedKey;
}

beforeEach(() => {
  setObjectVolumes(VOLUMES);
});

afterEach(() => {
  restoreObjectVolumes();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/** Calls a service account route with `token`, the admin token by default. */
function admin(path: string, method = "GET", body?: unknown, token = TEST_ADMIN_TOKEN): Promise<Response> {
  return send(
    new Request(`${ORIGIN}/v1/admin/service-accounts${path}`, {
      method,
      headers: { Authorization: `Bearer ${token}` },
      body: body === undefined ? null : JSON.stringify(body),
    }),
    serviceEnv(),
  );
}

/** Issues an account, expecting it to succeed. */
async function issue(name: string, scopes: string[] = ["client"], days?: number): Promise<Issued> {
  const response = await admin("", "POST", { name, scopes, days });
  expect(response.status).toBe(201);
  return response.json<Issued>();
}

/** The accounts the admin routes list. */
async function list(): Promise<AccountView[]> {
  const response = await admin("");
  expect(response.status).toBe(200);
  return (await response.json<{ accounts: AccountView[] }>()).accounts;
}

/** Opens a Session's WebSocket with `key` on `volume`. */
function openSession(key: string, volume = "robots"): Promise<Response> {
  return send(
    new Request(`${ORIGIN}/v1/volumes/${volume}/session`, { headers: { Upgrade: "websocket", Authorization: `Bearer ${key}` } }),
    serviceEnv(),
  );
}

/** The WebSocket a Session's upgrade answered with, accepted. */
function socket(response: Response): WebSocket {
  if (response.webSocket === null) {
    throw new Error(`no WebSocket: HTTP ${String(response.status)}`);
  }
  response.webSocket.accept();
  return response.webSocket;
}

/** The code `ws` closes with. */
function closeCode(ws: WebSocket): Promise<number> {
  return new Promise<number>((resolve) => {
    ws.addEventListener("close", (event) => {
      resolve(event.code);
    });
  });
}

/** Sends a Hello naming `device` over `ws`, an accepted WebSocket, and returns its Reply. */
function helloOver(ws: WebSocket, device: string, id = 1n): Promise<Reply> {
  return callOver(ws, id, { case: "hello", value: { protocolVersion: 1, machine: "ci-runner", deviceId: device } });
}

/** Sends `call` with `id` over `ws`, an accepted WebSocket, and returns its Reply. */
function callOver(ws: WebSocket, id: bigint, call: MessageInitShape<typeof ClientMessageSchema>["call"]): Promise<Reply> {
  const reply = new Promise<Reply>((resolve) => {
    ws.addEventListener("message", (event) => {
      const data: unknown = event.data;
      if (data instanceof Blob) {
        void data.arrayBuffer().then((bytes) => {
          const message = fromBinary(ServerMessageSchema, new Uint8Array(bytes));
          if (message.kind.case === "reply" && message.kind.value.id === id) {
            resolve(message.kind.value);
          }
        });
      }
    });
  });
  ws.send(toBinary(ClientMessageSchema, create(ClientMessageSchema, { id, call })));
  return reply;
}

/** Opens a Session with `issued`'s key on its Device, expecting the Hello to succeed. */
async function mount(issued: Issued, volume = "robots"): Promise<WebSocket> {
  const ws = socket(await openSession(issued.key.key, volume));
  expect((await helloOver(ws, issued.account.device)).result.case).toBe("hello");
  return ws;
}

/** A chunk request with `key`, on the Volume that names the accounts. */
function chunk(key: string): Promise<Response> {
  return send(
    new Request(`${ORIGIN}/v1/volumes/robots/chunks/${"0".repeat(64)}`, { headers: { Authorization: `Bearer ${key}` } }),
    serviceEnv(),
  );
}

describe("the service account routes", () => {
  it.each<{ name: string; headers: Record<string, string> }>([
    { name: "no token", headers: {} },
    { name: "clients' retired shared token", headers: { Authorization: `Bearer ${RETIRED_TOKEN}` } },
  ])("refuse $name", async ({ headers }) => {
    for (const [path, method] of [["", "GET"], ["", "POST"], ["/ci/keys", "POST"], ["/ci", "DELETE"], ["/ci/keys/abc", "DELETE"]] as const) {
      const response = await send(new Request(`${ORIGIN}/v1/admin/service-accounts${path}`, { method, headers }), serviceEnv());
      expect(response.status).toBe(401);
    }
  });

  it("refuse a service account's own key", async () => {
    const { key } = await issue("own-key");
    expect((await admin("", "GET", undefined, key.key)).status).toBe(401);
  });

  it("issue an account with a key, shown once, that expires in a year by default, and a Device of its own, which the key names", async () => {
    const before = Date.now();
    const { account, key } = await issue("ci");
    expect(account).toMatchObject({ name: "ci", principal: "svc:ci", scopes: ["client"], keys: [{ id: key.id, expires: key.expires }] });
    expect(account.device).toMatch(/^[0-9a-f]{32}$/);
    expect(key.key).toMatch(new RegExp(`^flarefs_sa_${account.device}_[A-Za-z0-9_-]{43}$`));
    const expires = Date.parse(key.expires);
    expect(expires).toBeGreaterThanOrEqual(before + 365 * 24 * 60 * 60 * 1000);
    expect(expires).toBeLessThanOrEqual(Date.now() + 365 * 24 * 60 * 60 * 1000);

    const listed = (await list()).find((a) => a.name === "ci");
    expect(listed).toEqual(account);
    // Neither the key nor its hash is ever listed.
    expect(JSON.stringify(await list())).not.toContain(key.key);
    expect(JSON.stringify(listed)).not.toContain("hash");
  });

  it("renew an account with a second key on the same Device, refuse a third, and list both", async () => {
    const first = await issue("renewed", ["client"], 30);
    const renew = await admin("/renewed/keys", "POST", { days: 90 });
    expect(renew.status).toBe(201);
    const second = await renew.json<Issued>();
    expect(second.account.device).toBe(first.account.device);
    expect(second.key.key).not.toBe(first.key.key);
    expect(second.key.key.startsWith(`flarefs_sa_${first.account.device}_`)).toBe(true);
    expect(Date.parse(second.key.expires) - Date.parse(second.key.created)).toBe(90 * 24 * 60 * 60 * 1000);

    const third = await admin("/renewed/keys", "POST");
    expect(third.status).toBe(409);
    const listed = (await list()).find((a) => a.name === "renewed");
    expect(listed?.keys.map((k) => k.id).sort()).toEqual([first.key.id, second.key.id].sort());

    // Both keys work until one is revoked; then there's room for another.
    for (const issued of [first, second]) {
      (await mount(issued)).close();
    }
    expect((await admin(`/renewed/keys/${first.key.id}`, "DELETE")).status).toBe(200);
    expect((await admin("/renewed/keys", "POST")).status).toBe(201);
  });

  it.each([
    { name: "a name in upper case", body: { name: "CI", scopes: ["client"] } },
    { name: "a name with a dot", body: { name: "ci.example", scopes: ["client"] } },
    { name: "no scopes", body: { name: "bad-scopes", scopes: [] } },
    { name: "an unknown scope", body: { name: "bad-scopes", scopes: ["admin"] } },
    { name: "a scope twice", body: { name: "bad-scopes", scopes: ["client", "client"] } },
    { name: "backup with another scope", body: { name: "bad-scopes", scopes: ["backup", "client"] } },
    { name: "an expiry over a year away", body: { name: "bad-days", scopes: ["client"], days: 366 } },
    { name: "an expiry in the past", body: { name: "bad-days", scopes: ["client"], days: 0 } },
    { name: "an expiry that isn't whole days", body: { name: "bad-days", scopes: ["client"], days: 1.5 } },
    { name: "a body that isn't JSON", body: "{" },
  ])("refuse to issue $name", async ({ body }) => {
    const response = await send(
      new Request(`${ORIGIN}/v1/admin/service-accounts`, {
        method: "POST",
        headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` },
        body: typeof body === "string" ? body : JSON.stringify(body),
      }),
      serviceEnv(),
    );
    expect(response.status).toBe(400);
  });

  it("accept the backup scope alone, and mcp with client", async () => {
    expect((await issue("backup-alone", ["backup"])).account.scopes).toEqual(["backup"]);
    expect((await issue("mcp-and-client", ["mcp", "client"])).account.scopes).toEqual(["client", "mcp"]);
  });

  it("refuse to issue an account that exists, and to renew or revoke one that doesn't", async () => {
    await issue("exists");
    expect((await admin("", "POST", { name: "exists", scopes: ["client"] })).status).toBe(409);
    expect((await admin("/missing/keys", "POST")).status).toBe(404);
    expect((await admin("/missing", "DELETE")).status).toBe(404);
    expect((await admin("/exists/keys/0123456789abcdef", "DELETE")).status).toBe(404);
  });

  it("log each change without the key", async () => {
    const lines: unknown[] = [];
    vi.spyOn(console, "log").mockImplementation((line: unknown) => {
      lines.push(line);
    });
    const { key } = await issue("logged");
    await admin("/logged/keys", "POST");
    await admin("/logged", "DELETE");
    const messageOf = (line: unknown): unknown => (typeof line === "object" && line !== null ? Reflect.get(line, "message") : undefined);
    expect(lines.map(messageOf)).toEqual([
      "issued a service account",
      "issued a service account key",
      "revoked a service account",
    ]);
    expect(JSON.stringify(lines)).not.toContain(key.key);
  });
});

describe("changes to a service account at the same time", () => {
  it("keep at most two live keys, every one listed, and revoking the account refuses them all", async () => {
    const first = await issue("racing");
    const renewals = await Promise.all([1, 2, 3].map(() => admin("/racing/keys", "POST")));
    expect(renewals.every((r) => r.status === 201 || r.status === 409)).toBe(true);
    const renewed = await Promise.all(renewals.filter((r) => r.status === 201).map((r) => r.json<Issued>()));
    expect(renewed.length).toBeLessThanOrEqual(1);

    const issuedKeys = [first.key, ...renewed.map((r) => r.key)];
    const listed = (await list()).find((a) => a.name === "racing")?.keys.map((k) => k.id) ?? [];
    expect(listed.length).toBeLessThanOrEqual(2);
    expect(listed.sort()).toEqual(issuedKeys.map((k) => k.id).sort());

    const report = await (await admin("/racing", "DELETE")).json<KeyRevocationReport>();
    expect([...report.keys].sort()).toEqual(issuedKeys.map((k) => k.id).sort());
    for (const key of issuedKeys) {
      expect((await openSession(key.key)).status).toBe(401);
    }
  });

  it("keep one account of two issued at once, and only its key", async () => {
    const responses = await Promise.all([1, 2].map(() => admin("", "POST", { name: "twice", scopes: ["client"] })));
    const issued = await Promise.all(responses.filter((r) => r.status === 201).map((r) => r.json<Issued>()));
    expect(issued.length).toBeGreaterThanOrEqual(1);
    const listed = (await list()).find((a) => a.name === "twice");
    // Only a key on the account as it stands is kept; any other was taken back.
    expect(listed?.keys.map((k) => k.id)).toEqual(issued.filter((i) => i.account.device === listed?.device).map((i) => i.key.id));
    for (const other of issued.filter((i) => i.account.device !== listed?.device)) {
      expect((await openSession(other.key.key)).status).toBe(401);
    }
  });
});

describe("revoking an account while it changes", () => {
  it("stops a key renewed while the revocation was under way, closing its Sessions", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const store = serviceAccounts(env.OAUTH_KV);
    await issue("revoking");
    // The revocation lists the account's keys, then a renewal lands before it finishes.
    const revocation = await store.revoke("revoking", null);
    const renewed = await store.renew("revoking", 30);
    if ("kind" in revocation || "kind" in renewed) {
      throw new Error("expected the revocation and the renewal to go ahead");
    }
    expect(revocation.keys).not.toContain(renewed.key.id);
    const ws = await mount(renewed);
    const closed = closeCode(ws);

    const robots = env.VOLUMES.get(env.VOLUMES.idFromName("robots"));
    expect(await robots.closeSessions(revocation.sessionKeys)).toBe(1);
    await revocation.commit();
    expect(await closed).toBe(1008);
    expect((await openSession(renewed.key.key)).status).toBe(401);
    vi.setSystemTime(Date.now() + 61_000);
    expect((await chunk(renewed.key.key)).status).toBe(401);
  });

  it("stops a key the listing of its keys missed, closing its Sessions", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const first = await issue("unlisted");
    const missed = await (await admin("/unlisted/keys", "POST")).json<Issued>();
    const ws = await mount(missed);
    const closed = closeCode(ws);
    // KV's listing may not show a key issued moments ago yet.
    const list = env.OAUTH_KV.list.bind(env.OAUTH_KV);
    vi.spyOn(env.OAUTH_KV, "list").mockImplementation(async (options?: KVNamespaceListOptions) => {
      const page = await list(options);
      return { ...page, keys: page.keys.filter((k) => !k.name.endsWith(missed.key.id)) };
    });

    const report = await (await admin("/unlisted", "DELETE")).json<KeyRevocationReport>();
    expect(report).toEqual({ account: "unlisted", keys: [first.key.id], sessionsClosed: 1 });
    expect(await closed).toBe(1008);
    expect((await openSession(missed.key.key)).status).toBe(401);
    vi.setSystemTime(Date.now() + 61_000);
    expect((await chunk(missed.key.key)).status).toBe(401);
  });

  it("refuses to go ahead while KV doesn't show the account, so the operator tries again", async () => {
    const first = await issue("unseen");
    const missed = await (await admin("/unseen/keys", "POST")).json<Issued>();
    const ws = await mount(missed);
    const closed = closeCode(ws);
    // KV may answer that the account record doesn't exist, as it cached that
    // before the account was issued elsewhere, and the listing may miss a key.
    const get = env.OAUTH_KV.get.bind(env.OAUTH_KV);
    const listKeys = env.OAUTH_KV.list.bind(env.OAUTH_KV);
    const reads = vi.spyOn(env.OAUTH_KV, "get").mockImplementation(((key: string, type: "json") =>
      key === "flarefs:sa:account:unseen" ? Promise.resolve(null) : get(key, type)) as typeof env.OAUTH_KV.get);
    vi.spyOn(env.OAUTH_KV, "list").mockImplementation(async (options?: KVNamespaceListOptions) => {
      const page = await listKeys(options);
      return { ...page, keys: page.keys.filter((k) => !k.name.endsWith(missed.key.id)) };
    });

    expect((await admin("/unseen", "DELETE")).status).toBe(404);
    expect((await list()).find((a) => a.name === "unseen")).toBeUndefined();

    // Once KV shows it, the revocation goes ahead and stops the missed key too.
    reads.mockRestore();
    const report = await (await admin("/unseen", "DELETE")).json<KeyRevocationReport>();
    expect(report).toEqual({ account: "unseen", keys: [first.key.id], sessionsClosed: 1 });
    expect(await closed).toBe(1008);
    expect((await openSession(missed.key.key)).status).toBe(401);
  });

  it("closes the Sessions of an account that one issued under its name at the same time replaced", async () => {
    const earlier = await issue("replaced");
    const missed = await (await admin("/replaced/keys", "POST")).json<Issued>();
    const ws = await mount(missed);
    const closed = closeCode(ws);
    // Issued elsewhere while KV there didn't show the account yet, so it
    // replaced the record, and KV now shows only the later account.
    const get = env.OAUTH_KV.get.bind(env.OAUTH_KV);
    let hidden = false;
    const reads = vi.spyOn(env.OAUTH_KV, "get").mockImplementation(((key: string, type: "json") => {
      if (key === "flarefs:sa:account:replaced" && !hidden) {
        hidden = true;
        return Promise.resolve(null);
      }
      return get(key, type);
    }) as typeof env.OAUTH_KV.get);
    const later = await issue("replaced");
    reads.mockRestore();
    expect(later.account.device).not.toBe(earlier.account.device);
    // The listing finds the earlier account's first key, but misses its second.
    const listKeys = env.OAUTH_KV.list.bind(env.OAUTH_KV);
    vi.spyOn(env.OAUTH_KV, "list").mockImplementation(async (options?: KVNamespaceListOptions) => {
      const page = await listKeys(options);
      return { ...page, keys: page.keys.filter((k) => !k.name.endsWith(missed.key.id)) };
    });

    const report = await (await admin("/replaced", "DELETE")).json<KeyRevocationReport>();
    expect([...report.keys].sort()).toEqual([earlier.key.id, later.key.id].sort());
    expect(await closed).toBe(1008);
  });

  it("doesn't refuse a new account of the same name", async () => {
    await issue("revoking-reissued");
    expect((await admin("/revoking-reissued", "DELETE")).status).toBe(200);
    const again = await issue("revoking-reissued");
    (await mount(again)).close();
  });
});

describe("a service account's key", () => {
  it("opens a Session on a Volume that names its account, but not on one for everyone, nor one naming another", async () => {
    const issued = await issue("client-one");
    (await mount(issued)).close();
    expect((await openSession(issued.key.key, "open")).status).toBe(404);
    expect((await openSession(issued.key.key, "others")).status).toBe(404);
    expect((await chunk(issued.key.key)).status).not.toBe(401);
  });

  it("opens a Session told the Volume's label and size from the Worker's config (ADR 0037)", async () => {
    const issued = await issue("sized");
    const ws = socket(await openSession(issued.key.key));
    const reply = await helloOver(ws, issued.account.device);
    ws.close();
    expect(reply.result).toMatchObject({ case: "hello", value: { volumeLabel: "Robots", size: 2n ** 30n } });
  });

  it("refuses a Hello naming no Device even when the client says it's a tool call's Session", async () => {
    const issued = await issue("device-tool");
    const response = await send(
      new Request(`${ORIGIN}/v1/volumes/robots/session`, {
        headers: { Upgrade: "websocket", Authorization: `Bearer ${issued.key.key}`, "X-FlareFS-Tool": "1" },
      }),
      serviceEnv(),
    );
    const reply = await helloOver(socket(response), "");
    expect(reply.result).toMatchObject({ case: "error", value: { code: Code.ACCESS_DENIED } });
  });

  it("refuses a Hello from another Device than its account's, or none", async () => {
    const issued = await issue("device");
    for (const device of ["b".repeat(32), ""]) {
      const reply = await helloOver(socket(await openSession(issued.key.key)), device);
      if (reply.result.case !== "error") {
        throw new Error(`expected a refusal, got ${String(reply.result.case)}`);
      }
      expect(reply.result.value.code).toBe(Code.ACCESS_DENIED);
      expect(reply.result.value.detail).toContain("service account");
    }
  });

  it.each([
    { account: "mcp-only", scopes: ["mcp"] },
    { account: "backup-only", scopes: ["backup"] },
  ])("is refused on /v1 without the client scope: $scopes", async ({ account, scopes }) => {
    const { key } = await issue(account, scopes);
    expect((await openSession(key.key)).status).toBe(401);
    expect((await chunk(key.key)).status).toBe(401);
  });

  it("is refused once it expires, and ends its Sessions then", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const issued = await issue("expiring", ["client"], 1);
    const ws = await mount(issued);
    const closed = closeCode(ws);
    vi.setSystemTime(Date.now() + 24 * 60 * 60 * 1000 + 1);
    // The next call after expiry closes the Session.
    void helloOver(ws, issued.account.device, 2n);
    expect(await closed).toBe(EXPIRED_CLOSE);
    expect((await openSession(issued.key.key)).status).toBe(401);
    expect((await chunk(issued.key.key)).status).toBe(401);
  });

  it("renews its Session with another key of the same account, and not another account's (ADR 0041)", async () => {
    const first = await issue("renewing", ["client"], 30);
    const ws = await mount(first);
    const renew = await admin("/renewing/keys", "POST", { days: 90 });
    expect(renew.status).toBe(201);
    const second = await renew.json<Issued>();
    const renewed = await callOver(ws, 2n, { case: "renew", value: { credential: second.key.key } });
    if (renewed.result.case !== "renew") {
      throw new Error(`expected a RenewResult, got ${JSON.stringify(renewed.result)}`);
    }
    expect(Number(renewed.result.value.expiresMs)).toBe(Date.parse(second.key.expires));

    const closed = closeCode(ws);
    const other = await issue("renewing-other");
    void callOver(ws, 3n, { case: "renew", value: { credential: other.key.key } });
    expect(await closed).toBe(EXPIRED_CLOSE);
  });

  it("is refused for a key that was never issued", async () => {
    expect((await openSession(`flarefs_sa_${"A".repeat(43)}`)).status).toBe(401);
  });

  it("reads KV once a minute for chunk requests, not on every request", async () => {
    const { key } = await issue("ci-cache");
    const environment = serviceEnv();
    const reads = vi.spyOn(environment.OAUTH_KV, "get");
    const request = (): Promise<Response> =>
      send(new Request(`${ORIGIN}/v1/volumes/robots/chunks/${"0".repeat(64)}`, { headers: { Authorization: `Bearer ${key.key}` } }), environment);
    await request();
    const first = reads.mock.calls.length;
    expect(first).toBeGreaterThan(0);
    await request();
    await request();
    expect(reads.mock.calls.length).toBe(first);
  });
});

describe("revoking a service account", () => {
  it("revokes one key, closing its Sessions and refusing it, and leaves the other key's", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const first = await issue("revoke-one");
    const second = await (await admin("/revoke-one/keys", "POST")).json<Issued>();
    const revoked = await mount(first);
    const kept = await mount(second);
    const revokedClosed = closeCode(revoked);

    const response = await admin(`/revoke-one/keys/${first.key.id}`, "DELETE");
    expect(await response.json<KeyRevocationReport>()).toEqual({ account: "revoke-one", keys: [first.key.id], sessionsClosed: 1 });
    expect(await revokedClosed).toBe(1008);
    // A Session checks KV afresh at once; chunks may use the key for up to a minute.
    expect((await openSession(first.key.key)).status).toBe(401);
    vi.setSystemTime(Date.now() + 61_000);
    expect((await chunk(first.key.key)).status).toBe(401);

    expect((await helloOver(kept, second.account.device, 2n)).result).toMatchObject({ case: "error", value: { code: Code.SESSION_EXISTS } });
    expect((await list()).find((a) => a.name === "revoke-one")?.keys.map((k) => k.id)).toEqual([second.key.id]);
    kept.close();
  });

  it("refuses a revoked key that was in use for chunks within a minute or so (docs/operating.md)", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const { key } = await issue("revoke-used");
    // The check of this request is what's trusted. Opening a Session would check the key afresh.
    expect((await chunk(key.key)).status).toBe(404);
    expect((await admin(`/revoke-used/keys/${key.id}`, "DELETE")).status).toBe(200);
    vi.setSystemTime(Date.now() + 61_000);
    expect((await chunk(key.key)).status).toBe(401);
  });

  it("revokes a whole account, closing every Session its keys opened, and refusing them", async () => {
    const first = await issue("revoke-all");
    const second = await (await admin("/revoke-all/keys", "POST")).json<Issued>();
    const sockets = [await mount(first), await mount(second)];
    const closed = sockets.map(closeCode);

    const response = await admin("/revoke-all", "DELETE");
    expect(await response.json<KeyRevocationReport>()).toEqual({ account: "revoke-all", keys: [first.key.id, second.key.id], sessionsClosed: 2 });
    expect(await Promise.all(closed)).toEqual([1008, 1008]);
    for (const issued of [first, second]) {
      expect((await openSession(issued.key.key)).status).toBe(401);
    }
    expect((await list()).some((a) => a.name === "revoke-all")).toBe(false);
  });
});
