import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Code, Disposition } from "../src/gen/flarefs/v1/flarefs_pb";
import { EXPIRED_CLOSE } from "../src/volume/object";
import { connect, hello, type TestClient } from "./client";
import { standInForProvider, type Browser, type Provider } from "./oidc";
import { ACCESS_COOKIE, WEB_ORIGIN, send, setCookie, signInWeb } from "./web";

/** The web app renewing its Session's sign-in through a route (ADR 0041, #417). */

const HOUR_MS = 60 * 60 * 1000;

let provider: Provider;

beforeEach(async () => {
  provider = await standInForProvider();
});

afterEach(() => {
  vi.useRealTimers();
});

/** A web Session of `browser`'s on the dev Volume, that renews, with its ID and expiry from the Hello. */
async function webSession(browser: Browser): Promise<{ client: TestClient; session: string; expiresMs: bigint | undefined }> {
  const client = await connect({ Origin: WEB_ORIGIN }, (request) =>
    browser.fetch(`${WEB_ORIGIN}/v1/volumes/dev/session`, { headers: request.headers }),
  );
  const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "Firefox on Linux (web)", renewsSignIn: true } });
  if (reply.result.case !== "hello") {
    throw new Error(`expected a HelloResult, got ${JSON.stringify(reply.result)}`);
  }
  return { client, session: reply.result.value.session, expiresMs: reply.result.value.expiresMs };
}

/** Asks the route to renew `session`, as the app does. */
function renew(browser: Browser, session: string, init: RequestInit = {}): Promise<Response> {
  return browser.fetch(`${WEB_ORIGIN}/v1/volumes/dev/session/renew`, {
    method: "POST",
    headers: { Origin: WEB_ORIGIN, "Content-Type": "application/json" },
    body: JSON.stringify({ session }),
    ...init,
  });
}

/** A Session from the tests' Principal, whose sign-in never expires, to make changes. */
async function other(): Promise<TestClient> {
  const client = await connect();
  await client.call(hello("other"));
  return client;
}

/** The route's answer to a renewal. */
interface Renewed {
  readonly expiresMs: string | null;
  readonly cachesStale: boolean;
}

function readRenewed(value: unknown): Renewed {
  const expiresMs: unknown = typeof value === "object" && value !== null ? Reflect.get(value, "expiresMs") : undefined;
  const cachesStale: unknown = typeof value === "object" && value !== null ? Reflect.get(value, "cachesStale") : undefined;
  if ((typeof expiresMs !== "string" && expiresMs !== null) || typeof cachesStale !== "boolean") {
    throw new Error(`not a renewal: ${JSON.stringify(value)}`);
  }
  return { expiresMs, cachesStale };
}

describe("renewing a web Session's sign-in", () => {
  it("gives the Session's expiry in its HelloResult", async () => {
    const { browser } = await signInWeb(provider);
    const { client, expiresMs } = await webSession(browser);
    expect(Number(expiresMs)).toBeGreaterThan(Date.now() + HOUR_MS - 60_000);
    expect(Number(expiresMs)).toBeLessThanOrEqual(Date.now() + HOUR_MS);
    client.close();
  });

  it("renews the cookie's Session once its token has expired, moving its expiry and pushing what it withheld", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const { browser } = await signInWeb(provider);
    const a = await webSession(browser);
    const b = await other();
    vi.setSystemTime(Date.now() + HOUR_MS + 1000);
    const name = `web-renewed-${crypto.randomUUID()}`;
    const made = await b.call({
      case: "open",
      value: { path: [name], disposition: Disposition.CREATE, access: { read: true }, share: { read: true, write: true, delete: true } },
    });
    if (made.result.case !== "open") {
      throw new Error(`creating ${name}: ${JSON.stringify(made.result)}`);
    }
    const id = made.result.value.entry?.id;
    const refused = await a.client.call({ case: "lookup", value: { path: [name] } });
    expect(refused.result).toMatchObject({ case: "error", value: { code: Code.SIGN_IN_EXPIRED } });

    const response = await renew(browser, a.session);
    expect(response.status).toBe(200);
    expect(response.headers.get("Cache-Control")).toBe("no-store");
    // The access token had expired, so the cookies were renewed.
    expect(setCookie(response, ACCESS_COOKIE)).toContain("Max-Age=3600");
    const renewed = readRenewed(await response.json());
    expect(renewed.cachesStale).toBe(false);
    expect(Number(renewed.expiresMs)).toBeGreaterThan(Date.now());
    // Pushed before the answer, and the Session answers again.
    expect(a.client.pushed.some((c) => c.id === id)).toBe(true);
    expect((await a.client.call({ case: "lookup", value: { path: [name] } })).result.case).toBe("lookup");
    a.client.close();
    b.close();
  });

  it("renews the cookies when the access token expires within 5 minutes, and not before", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const { browser } = await signInWeb(provider);
    const a = await webSession(browser);

    const early = await renew(browser, a.session);
    expect(early.status).toBe(200);
    expect(early.headers.getSetCookie().some((c) => c.startsWith(`${ACCESS_COOKIE}=`))).toBe(false);
    expect(BigInt(readRenewed(await early.json()).expiresMs ?? "0")).toBe(a.expiresMs);

    vi.setSystemTime(Date.now() + HOUR_MS - 2 * 60 * 1000);
    const due = await renew(browser, a.session);
    expect(due.status).toBe(200);
    expect(setCookie(due, ACCESS_COOKIE)).toContain("Max-Age=3600");
    expect(BigInt(readRenewed(await due.json()).expiresMs ?? "0")).toBeGreaterThan(a.expiresMs ?? 0n);
    a.client.close();
  });

  it("leaves another Principal's Session, another Grant's, or an unknown one as it is", async () => {
    const alice = await signInWeb(provider);
    const bob = await signInWeb(provider, { email: "bob@example.com" });
    const aliceElsewhere = await signInWeb(provider);
    const bobs = await webSession(bob.browser);
    const alices = await webSession(aliceElsewhere.browser);

    expect((await renew(alice.browser, bobs.session)).status).toBe(404);
    expect((await renew(alice.browser, alices.session)).status).toBe(404);
    expect((await renew(alice.browser, crypto.randomUUID())).status).toBe(404);
    // Neither was closed, and both still answer.
    for (const s of [bobs, alices]) {
      expect((await s.client.call({ case: "lookup", value: { path: ["nothing-here"] } })).result).toMatchObject({
        case: "error",
        value: { code: Code.NOT_FOUND },
      });
      s.client.close();
    }
  });

  it("closes a Session whose Grant the Volume has recorded as revoked, answering 409", async () => {
    const { browser } = await signInWeb(provider);
    const a = await webSession(browser);
    await runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName("dev")), (_, state) => {
      for (const ws of state.getWebSockets()) {
        const attachment: unknown = ws.deserializeAttachment();
        const session: unknown = typeof attachment === "object" && attachment !== null ? Reflect.get(attachment, "session") : null;
        const grant: unknown = typeof attachment === "object" && attachment !== null ? Reflect.get(attachment, "grant") : null;
        if (session === a.session && typeof grant === "string") {
          state.storage.sql.exec("INSERT INTO revoked_grants (grant_key, until_ms) VALUES (?, ?)", grant, Date.now() + HOUR_MS);
        }
      }
    });
    expect((await renew(browser, a.session)).status).toBe(409);
    expect(await a.client.closed).toBe(EXPIRED_CLOSE);
  });

  it("answers 401 when the sign-in can't be renewed", async () => {
    const { browser } = await signInWeb(provider, { email: "carol@example.com" });
    const a = await webSession(browser);
    provider.disable("carol@example.com");
    browser.setCookie(ACCESS_COOKIE);
    expect((await renew(browser, a.session)).status).toBe(401);
    a.client.close();
  });

  const cases: { name: string; init: RequestInit; status: number }[] = [
    { name: "a POST without an Origin", init: { headers: { "Content-Type": "application/json" } }, status: 403 },
    { name: "a POST from another site", init: { headers: { Origin: "https://evil.example" } }, status: 403 },
    { name: "a GET", init: { method: "GET", body: null }, status: 405 },
    { name: "a body without a Session", init: { body: "{}" }, status: 400 },
    { name: "a body that isn't JSON", init: { body: "session" }, status: 400 },
  ];

  it.each(cases)("answers $status to $name", async ({ init, status }) => {
    const { browser } = await signInWeb(provider);
    const a = await webSession(browser);
    expect((await renew(browser, a.session, init)).status).toBe(status);
    a.client.close();
  });

  it("isn't served on the native hostname, where a client renews over its WebSocket", async () => {
    const response = await send(new Request("https://flarefs.test/v1/volumes/dev/session/renew", { method: "POST", body: "{}" }));
    expect(response.status).toBe(401);
  });
});
