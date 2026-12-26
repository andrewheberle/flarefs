import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { ConfigError } from "../src/config";
import { CHUNK_PASS_HEADER, checkChunkPass, holderOf, issueChunkPass, parseChunkPassKey, type PassHolder } from "../src/pass";
import type { VolumeObject } from "../src/volume/object";
import { connect, hello, type TestClient } from "./client";
import { OAUTH_VOLUMES, cliClient, oauthEnv, refresh, signInCli, standInForProvider, type Provider, type Tokens } from "./oidc";
import { TEST_CHUNK_PASS_KEY } from "./token";
import { send } from "./web";

const SECRET = TEST_CHUNK_PASS_KEY;
const HOUR_MS = 60 * 60 * 1000;

const HOLDER: PassHolder = { volume: "dev", principal: "alice@example.com", grant: "a-grant", device: "d".repeat(32), expires: Date.now() + HOUR_MS };

describe("a Chunk pass (ADR 0046)", () => {
  it("names who it was issued for, on its Volume, until it expires", async () => {
    const pass = await issueChunkPass(SECRET, HOLDER);
    expect(await checkChunkPass(SECRET, pass, "dev", Date.now())).toEqual({
      name: HOLDER.principal,
      grant: HOLDER.grant,
      device: HOLDER.device,
      expires: HOLDER.expires,
    });
  });

  it("isn't valid on another Volume, once expired, or under another secret", async () => {
    const pass = await issueChunkPass(SECRET, HOLDER);
    expect(await checkChunkPass(SECRET, pass, "open", Date.now())).toBeNull();
    expect(await checkChunkPass(SECRET, pass, "dev", HOLDER.expires)).toBeNull();
    expect(await checkChunkPass(`${SECRET}-rotated`, pass, "dev", Date.now())).toBeNull();
  });

  it("isn't valid once changed, or if it isn't a pass at all", async () => {
    const pass = await issueChunkPass(SECRET, HOLDER);
    const [version, payload, mac] = pass.split(".");
    const other = await issueChunkPass(SECRET, { ...HOLDER, principal: "mallory@example.com" });
    for (const forged of [
      `${String(version)}.${String(other.split(".")[1])}.${String(mac)}`,
      `v2.${String(payload)}.${String(mac)}`,
      `${String(version)}.${String(payload)}`,
      `${pass}.extra`,
      `${String(version)}.${String(payload)}.not base64!`,
      "",
      `${pass}${"A".repeat(4096)}`,
    ]) {
      expect(await checkChunkPass(SECRET, forged, "dev", Date.now()), forged.slice(0, 40)).toBeNull();
    }
  });

  it("isn't valid if what it signs isn't a pass's claims", async () => {
    const b64url = (bytes: Uint8Array): string => btoa(String.fromCharCode(...bytes)).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
    const key = await crypto.subtle.importKey("raw", new TextEncoder().encode(SECRET), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
    /** A pass signed with the right secret, around `payload`. */
    const signed = async (payload: string): Promise<string> => {
      const body = `v1.${b64url(new TextEncoder().encode(payload))}`;
      return `${body}.${b64url(new Uint8Array(await crypto.subtle.sign("HMAC", key, new TextEncoder().encode(body))))}`;
    };
    const claims = { v: "dev", p: "alice@example.com", g: "a-grant", d: "d".repeat(32), e: HOLDER.expires };
    // The helper signs as the Worker does.
    expect(await checkChunkPass(SECRET, await signed(JSON.stringify(claims)), "dev", Date.now())).not.toBeNull();
    for (const [name, payload] of [
      ["not JSON", "{not json"],
      ["null", "null"],
      ["a number", "42"],
      ["no Principal", JSON.stringify({ ...claims, p: undefined })],
      ["an empty Principal", JSON.stringify({ ...claims, p: "" })],
      ["an empty Grant", JSON.stringify({ ...claims, g: "" })],
      ["an empty Device", JSON.stringify({ ...claims, d: "" })],
      ["a Volume that isn't a string", JSON.stringify({ ...claims, v: 1 })],
      ["an expiry as text", JSON.stringify({ ...claims, e: String(HOLDER.expires) })],
      ["a fractional expiry", JSON.stringify({ ...claims, e: HOLDER.expires + 0.5 })],
    ] as const) {
      expect(await checkChunkPass(SECRET, await signed(payload), "dev", Date.now()), name).toBeNull();
    }
    // Base64url's alphabet, but not a length base64 can have.
    const [version, , mac] = (await signed(JSON.stringify(claims))).split(".");
    expect(await checkChunkPass(SECRET, `${String(version)}.A.${String(mac)}`, "dev", Date.now())).toBeNull();
  });

  it("is given only to a native client's sign-in that expires", () => {
    const signIn = { principal: "alice@example.com", grant: "a-grant", device: "d".repeat(32), expires: HOLDER.expires, tool: false };
    expect(holderOf("dev", signIn)).toEqual(HOLDER);
    expect(holderOf("dev", { ...signIn, principal: "svc:backups" })).toBeNull();
    expect(holderOf("dev", { ...signIn, tool: true })).toBeNull();
    expect(holderOf("dev", { ...signIn, device: null })).toBeNull();
    expect(holderOf("dev", { ...signIn, grant: null })).toBeNull();
    expect(holderOf("dev", { ...signIn, expires: null })).toBeNull();
  });

  it("is off without FLAREFS_CHUNK_PASS_KEY, and refuses a short one", () => {
    expect(parseChunkPassKey(undefined)).toBeNull();
    expect(parseChunkPassKey(SECRET)).toBe(SECRET);
    expect(() => parseChunkPassKey("too short")).toThrow(ConfigError);
    expect(() => parseChunkPassKey(42)).toThrow(ConfigError);
  });
});

let provider: Provider;

beforeAll(async () => {
  provider = await standInForProvider();
});

afterEach(() => {
  vi.useRealTimers();
});

/** Counts the KV reads the Worker makes through its env. */
function countingEnv(overrides: Record<string, unknown> = {}): { env: Env; reads: () => number } {
  let reads = 0;
  const kv = new Proxy(env.OAUTH_KV, {
    get(target, property): unknown {
      const value: unknown = Reflect.get(target, property);
      if (typeof value !== "function") {
        return value;
      }
      return (...args: unknown[]): unknown => {
        if (property === "get" || property === "getWithMetadata") {
          reads++;
        }
        return Reflect.apply(value, target, args);
      };
    },
  });
  return { env: oauthEnv({ OAUTH_KV: kv, ...overrides }), reads: () => reads };
}

function newDevice(): string {
  return crypto.randomUUID().replaceAll("-", "");
}

/** Alice's `flarefs login` sign-in on a Device of the test's own, and a Session it opened on dev. */
async function mount(): Promise<{ tokens: Tokens; clientId: string; device: string; client: TestClient; pass: string }> {
  const device = newDevice();
  const tokens = await signInCli(provider, device, { email: "alice@example.com" });
  const clientId = (await cliClient(device)).clientId;
  const client = await connect({ Authorization: `Bearer ${tokens.access_token}` }, (request) => send(request, oauthEnv()));
  const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "passing", deviceId: device, renewsSignIn: true } });
  if (reply.result.case !== "hello") {
    throw new Error(`hello: ${JSON.stringify(reply.result)}`);
  }
  return { tokens, clientId, device, client, pass: reply.result.value.chunkPass };
}

/** A chunk of random bytes, and its name. */
async function chunk(): Promise<{ bytes: Uint8Array<ArrayBuffer>; hash: string }> {
  const bytes = crypto.getRandomValues(new Uint8Array(1024));
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  return { bytes, hash: Array.from(digest, (b) => b.toString(16).padStart(2, "0")).join("") };
}

function put(hash: string, bytes: Uint8Array<ArrayBuffer>, headers: Record<string, string>, environment: Env): Promise<Response> {
  return send(
    new Request(`https://flarefs.test/v1/volumes/dev/chunks/${hash}`, {
      method: "PUT",
      body: bytes,
      headers: { ...headers, "Content-Length": String(bytes.byteLength) },
    }),
    environment,
  );
}

function get(hash: string, headers: Record<string, string>, environment: Env): Promise<Response> {
  return send(new Request(`https://flarefs.test/v1/volumes/dev/chunks/${hash}`, { headers }), environment);
}

/** Moves the clock past the minute a checked token is trusted in the isolate. */
function pastTokenCache(): void {
  vi.setSystemTime(Date.now() + 61_000);
}

describe("chunk requests with a Chunk pass (ADR 0046)", () => {
  it("gives a native client's Session a pass, and one whose sign-in doesn't expire none", async () => {
    const { pass } = await mount();
    expect(pass).not.toBe("");
    const forever = await connect();
    const reply = await forever.call(hello("no-pass"));
    expect(reply.result).toMatchObject({ case: "hello", value: { chunkPass: "" } });
  });

  it("is sent in a header Workers Logs redact", () => {
    // Workers Logs keep a request header's value unless its name contains
    // auth, jwt, key, secret or token, and a pass is a credential.
    expect(CHUNK_PASS_HEADER).toBe("X-FlareFS-Chunk-Pass-Token");
    expect(CHUNK_PASS_HEADER.toLowerCase()).toContain("token");
  });

  // v0.8.0 sent its pass in this header, which Workers Logs keep in full
  // (#546). The Worker no longer reads it (#548).
  const OLD_HEADER = "X-FlareFS-Chunk-Pass";

  it("ignores a pass in the old header beside a bearer token, checking the token in KV", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const { tokens, pass } = await mount();
    pastTokenCache();
    const counted = countingEnv();
    const { bytes, hash } = await chunk();
    const old = { Authorization: `Bearer ${tokens.access_token}`, [OLD_HEADER]: pass };
    expect((await put(hash, bytes, old, counted.env)).status).toBe(201);
    expect(counted.reads()).toBeGreaterThan(0);
    pastTokenCache();
    const reads = counted.reads();
    expect((await get(hash, old, counted.env)).status).toBe(200);
    expect(counted.reads()).toBeGreaterThan(reads);
  });

  it("refuses a pass in the old header alone", async () => {
    const { pass } = await mount();
    const { bytes, hash } = await chunk();
    expect((await put(hash, bytes, { [OLD_HEADER]: pass }, oauthEnv())).status).toBe(401);
    expect((await get(hash, { [OLD_HEADER]: pass }, oauthEnv())).status).toBe(401);
  });

  it("uploads and downloads with a valid pass, reading no KV", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const { tokens, pass } = await mount();
    pastTokenCache();
    const counted = countingEnv();
    const auth = { Authorization: `Bearer ${tokens.access_token}`, [CHUNK_PASS_HEADER]: pass };
    const { bytes, hash } = await chunk();

    expect((await put(hash, bytes, auth, counted.env)).status).toBe(201);
    const got = await get(hash, auth, counted.env);
    expect(got.status).toBe(200);
    expect(new Uint8Array(await got.arrayBuffer())).toEqual(bytes);
    expect(counted.reads()).toBe(0);
  });

  it("checks the bearer token in KV without a pass, as before", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const { tokens } = await mount();
    pastTokenCache();
    const counted = countingEnv();
    const { bytes, hash } = await chunk();
    expect((await put(hash, bytes, { Authorization: `Bearer ${tokens.access_token}` }, counted.env)).status).toBe(201);
    expect(counted.reads()).toBeGreaterThan(0);
  });

  it("falls back to the bearer token for a pass that isn't valid", async () => {
    const { tokens, pass } = await mount();
    const forged = `${pass.slice(0, -4)}AAAA`;
    const { bytes, hash } = await chunk();
    expect((await put(hash, bytes, { Authorization: `Bearer ${tokens.access_token}`, [CHUNK_PASS_HEADER]: forged }, oauthEnv())).status).toBe(201);
    expect((await get(hash, { [CHUNK_PASS_HEADER]: forged }, oauthEnv())).status).toBe(401);
  });

  it("takes a valid pass without a bearer token, and none on a deployment without the secret", async () => {
    const { pass } = await mount();
    const { bytes, hash } = await chunk();
    expect((await put(hash, bytes, { [CHUNK_PASS_HEADER]: pass }, oauthEnv())).status).toBe(201);
    expect((await get(hash, { [CHUNK_PASS_HEADER]: pass }, oauthEnv({ FLAREFS_CHUNK_PASS_KEY: undefined }))).status).toBe(401);
  });

  it("checks the bearer token instead of a pass whose Principal the Volume no longer lists", async () => {
    const { pass } = await mount();
    const bob = await signInCli(provider, newDevice(), { email: "bob@example.com" });
    const { bytes, hash } = await chunk();
    const withoutAlice = oauthEnv({ FLAREFS_VOLUMES: OAUTH_VOLUMES.map((v) => (v.id === "dev" ? { ...v, users: ["bob@example.com"] } : v)) });
    expect((await put(hash, bytes, { [CHUNK_PASS_HEADER]: pass }, withoutAlice)).status).toBe(401);
    expect((await put(hash, bytes, { Authorization: `Bearer ${bob.access_token}`, [CHUNK_PASS_HEADER]: pass }, withoutAlice)).status).toBe(201);
  });

  it("takes no pass with signing in off", async () => {
    const { pass } = await mount();
    const { bytes, hash } = await chunk();
    expect((await put(hash, bytes, { [CHUNK_PASS_HEADER]: pass }, oauthEnv({ FLAREFS_OIDC: undefined }))).status).toBe(401);
  });

  it("refuses an upload from a revoked sign-in, though its pass is still valid", async () => {
    const { device, pass } = await mount();
    const dev = env.VOLUMES.get(env.VOLUMES.idFromName("dev"));
    await runInDurableObject(dev, (_: VolumeObject, state) => {
      for (const ws of state.getWebSockets()) {
        const a: unknown = ws.deserializeAttachment();
        if (typeof a === "object" && a !== null && Reflect.get(a, "device") === device) {
          state.storage.sql.exec("INSERT INTO revoked_grants (grant_key, until_ms) VALUES (?, ?)", String(Reflect.get(a, "grant")), Date.now() + HOUR_MS);
        }
      }
    });
    const { bytes, hash } = await chunk();
    const refused = await put(hash, bytes, { [CHUNK_PASS_HEADER]: pass }, oauthEnv());
    expect(refused.status).toBe(401);
    expect(await refused.text()).toContain("revoked");
  });

  it("refuses an upload with the pass of a sign-in its command line logged out of", async () => {
    const { tokens, clientId, pass } = await mount();
    const revoked = await send(
      new Request("https://flarefs.test/oauth/token", {
        method: "POST",
        headers: { "Content-Type": "application/x-www-form-urlencoded" },
        body: new URLSearchParams({ token: tokens.refresh_token, token_type_hint: "refresh_token", client_id: clientId }),
      }),
      oauthEnv(),
    );
    expect(revoked.status).toBe(200);
    const { bytes, hash } = await chunk();
    const refused = await put(hash, bytes, { [CHUNK_PASS_HEADER]: pass }, oauthEnv());
    expect(refused.status).toBe(401);
    expect(await refused.text()).toContain("revoked");
  });

  it("gives a new pass with each Renew, expiring with the renewed sign-in", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const { tokens, clientId, client, pass } = await mount();
    vi.setSystemTime(Date.now() + 10 * 60_000);
    const response = await refresh(clientId, tokens.refresh_token);
    expect(response.status).toBe(200);
    const renewed = await response.json<Tokens>();
    const reply = await client.call({ case: "renew", value: { credential: renewed.access_token } });
    if (reply.result.case !== "renew") {
      throw new Error(`renew: ${JSON.stringify(reply.result)}`);
    }
    const next = reply.result.value.chunkPass;
    expect(next).not.toBe("");
    expect(next).not.toBe(pass);
    const holder = await checkChunkPass(SECRET, next, "dev", Date.now());
    expect(holder?.expires).toBe(Number(reply.result.value.expiresMs));
  });
});
