import { SignJWT, exportJWK, generateKeyPair, type JWK } from "jose";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ProviderConfig } from "../src/config";
import { SignInError, finishSignIn, newSignIn, recheck, signInUrl } from "../src/oidc";

/**
 * The provider side of signing in (ADR 0034), against providers that
 * answer differently: each test has an issuer of its own, as the Worker
 * keeps each issuer's discovery document for the isolate's life.
 */

const keys = generateKeyPair("RS256", { extractable: true });
const REDIRECT = "https://flarefs.test/oauth/callback";

afterEach(() => {
  vi.restoreAllMocks();
});

/** How a test's provider answers. */
interface Behaviour {
  /** Changes its discovery document, or answers it with a status. */
  readonly discovery?: (doc: Record<string, unknown>) => Record<string, unknown> | number;
  /** Answers its token endpoint, given the request's form and headers. */
  readonly token?: (form: URLSearchParams, headers: Headers) => Response | Promise<Response>;
  /** Fails the token endpoint's fetch, as a network error would. */
  readonly unreachable?: boolean;
}

/** A provider at a fresh issuer, answering as `behaviour` says. */
function provider(behaviour: Behaviour, issuer = `https://${crypto.randomUUID()}.idp.test`): ProviderConfig {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const request = new Request(input, init);
    if (request.url === `${issuer}/.well-known/openid-configuration`) {
      const doc = { issuer, authorization_endpoint: `${issuer}/authorize`, token_endpoint: `${issuer}/token`, jwks_uri: `${issuer}/jwks` };
      const answer = behaviour.discovery?.(doc) ?? doc;
      return typeof answer === "number" ? new Response("no", { status: answer }) : Response.json(answer);
    }
    if (request.url === `${issuer}/jwks`) {
      const jwk: JWK = { ...(await exportJWK((await keys).publicKey)), kid: "k", alg: "RS256" };
      return Response.json({ keys: [jwk] });
    }
    if (request.url === `${issuer}/token`) {
      if (behaviour.unreachable === true) {
        throw new TypeError("network connection lost");
      }
      const form = new URLSearchParams(await request.text());
      return behaviour.token?.(form, request.headers) ?? Response.json({ error: "invalid_request" }, { status: 400 });
    }
    throw new Error(`unexpected fetch of ${request.url}`);
  });
  return { issuer, clientId: "worker", clientSecret: "secret" };
}

/** An ID token from `config`'s issuer, with `claims`. */
async function idToken(config: ProviderConfig, nonce: string, claims: Record<string, unknown> = { email: "alice@example.com" }, sub: string | null = "s"): Promise<string> {
  const jwt = new SignJWT({ nonce, ...claims })
    .setProtectedHeader({ alg: "RS256", kid: "k" })
    .setIssuer(config.issuer)
    .setAudience(config.clientId)
    .setIssuedAt()
    .setExpirationTime("5m");
  return (sub === null ? jwt : jwt.setSubject(sub)).sign((await keys).privateKey);
}

/** What `finishSignIn` throws, or `null`. */
async function refusal(promise: Promise<unknown>): Promise<string | null> {
  try {
    await promise;
    return null;
  } catch (err) {
    if (err instanceof SignInError) {
      return err.reason;
    }
    throw err;
  }
}

describe("starting a sign-in", () => {
  it("asks for offline access only from a provider that lists it", async () => {
    const plain = provider({});
    const plainUrl = new URL(await signInUrl(plain, REDIRECT, "st", newSignIn()));
    expect(plainUrl.searchParams.get("scope")).toBe("openid email");
    const offline = provider({ discovery: (doc) => ({ ...doc, scopes_supported: ["openid", "offline_access"] }) });
    const offlineUrl = new URL(await signInUrl(offline, REDIRECT, "st", newSignIn()));
    expect(offlineUrl.searchParams.get("scope")).toBe("openid email offline_access");
  });

  it("asks Google for offline access its own way", async () => {
    const google = provider({}, "https://accounts.google.com");
    const url = new URL(await signInUrl(google, REDIRECT, "st", newSignIn()));
    expect(url.searchParams.get("access_type")).toBe("offline");
    expect(url.searchParams.get("prompt")).toBe("consent");
  });

  it.each([
    { name: "can't be read", discovery: () => 503, reason: "discovery-failed" },
    { name: "names another issuer", discovery: (doc: Record<string, unknown>) => ({ ...doc, issuer: "https://other.test" }), reason: "discovery-invalid" },
    { name: "has an http endpoint", discovery: (doc: Record<string, unknown>) => ({ ...doc, token_endpoint: "http://idp.example/token" }), reason: "discovery-invalid" },
    { name: "has no keys", discovery: (doc: Record<string, unknown>) => ({ ...doc, jwks_uri: undefined }), reason: "discovery-invalid" },
  ])("refuses a provider whose discovery document $name", async ({ discovery, reason }) => {
    expect(await refusal(signInUrl(provider({ discovery }), REDIRECT, "st", newSignIn()))).toBe(reason);
  });
});

describe("finishing a sign-in", () => {
  it("sends the client secret in the form to a provider that takes only that", async () => {
    const secrets = newSignIn();
    let sent: URLSearchParams | null = null;
    let auth: string | null = "unset";
    const config = provider({
      discovery: (doc) => ({ ...doc, token_endpoint_auth_methods_supported: ["client_secret_post"] }),
      token: async (form, headers) => {
        sent = form;
        auth = headers.get("Authorization");
        return Response.json({ id_token: await idToken(config, secrets.nonce), refresh_token: "upstream" });
      },
    });
    const identity = await finishSignIn(config, REDIRECT, "code", secrets);
    expect(identity).toEqual({ email: "alice@example.com", subject: "s", refreshToken: "upstream" });
    expect(auth).toBeNull();
    expect(sent).toMatchObject({});
    expect((sent as URLSearchParams | null)?.get("client_secret")).toBe("secret");
  });

  it.each([
    { name: "the provider refuses the code", token: () => Response.json({ error: "invalid_grant" }, { status: 400 }), reason: "token-refused" },
    { name: "the provider sends no ID token", token: () => Response.json({ access_token: "a" }), reason: "no-id-token" },
  ])("refuses the sign-in when $name", async ({ token, reason }) => {
    expect(await refusal(finishSignIn(provider({ token }), REDIRECT, "code", newSignIn()))).toBe(reason);
  });

  it("refuses an ID token without a subject", async () => {
    const secrets = newSignIn();
    const config = provider({ token: async () => Response.json({ id_token: await idToken(config, secrets.nonce, { email: "a@example.com" }, null) }) });
    expect(await refusal(finishSignIn(config, REDIRECT, "code", secrets))).toBe("id-token-invalid");
  });

  it("refuses the sign-in when the provider can't be reached", async () => {
    expect(await refusal(finishSignIn(provider({ unreachable: true }), REDIRECT, "code", newSignIn()))).toBe("token-unreachable");
  });
});

describe("asking the provider again", () => {
  it("keeps the refresh token when the provider doesn't rotate it", async () => {
    const config = provider({ token: () => Response.json({ access_token: "a" }) });
    expect(await recheck(config, "upstream")).toEqual({ kind: "current", refreshToken: "upstream" });
  });

  it.each([
    { name: "can't be reached", behaviour: { unreachable: true } },
    { name: "answers with another error", behaviour: { token: () => Response.json({ error: "temporarily_unavailable" }, { status: 503 }) } },
    { name: "answers without JSON", behaviour: { token: () => new Response("bad gateway", { status: 502 }) } },
    { name: "has no discovery document", behaviour: { discovery: () => 500 } },
    { name: "answers 200 without a token", behaviour: { token: () => Response.json({}) } },
    { name: "answers 200 with a page", behaviour: { token: () => new Response("<html>sign in</html>", { headers: { "Content-Type": "text/html" } }) } },
  ])("calls the provider unavailable when it $name", async ({ behaviour }) => {
    expect((await recheck(provider(behaviour), "upstream")).kind).toBe("unavailable");
  });
});

describe("a provider that stalls", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  /** A response whose body never ends, until the request's signal aborts it. */
  function stalled(init: RequestInit | undefined): Response {
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(new TextEncoder().encode("{"));
        init?.signal?.addEventListener("abort", () => {
          controller.error(init.signal?.reason);
        });
      },
    });
    return new Response(body, { headers: { "Content-Type": "application/json" } });
  }

  it("gives up on a token response's body after ten seconds, and calls the provider unavailable", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const config = provider({});
    const real = vi.mocked(globalThis.fetch).getMockImplementation();
    vi.mocked(globalThis.fetch).mockImplementation((input, init) =>
      new Request(input, init).url.endsWith("/token") ? Promise.resolve(stalled(init)) : (real?.(input, init) ?? Promise.reject(new Error("no fetch"))),
    );
    const result = recheck(config, "upstream");
    await vi.advanceTimersByTimeAsync(10_000);
    expect(await result).toMatchObject({ kind: "unavailable" });
  });

  it("gives up on a discovery document after ten seconds, and tries it again at the next sign-in", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const issuer = `https://${crypto.randomUUID()}.idp.test`;
    let stall = true;
    const config = provider({}, issuer);
    const real = vi.mocked(globalThis.fetch).getMockImplementation();
    vi.mocked(globalThis.fetch).mockImplementation((input, init) =>
      stall && new Request(input, init).url.endsWith("/openid-configuration")
        ? Promise.resolve(stalled(init))
        : (real?.(input, init) ?? Promise.reject(new Error("no fetch"))),
    );
    const first = refusal(signInUrl(config, REDIRECT, "st", newSignIn()));
    await vi.advanceTimersByTimeAsync(10_000);
    expect(await first).toBe("discovery-failed");
    stall = false;
    expect(new URL(await signInUrl(config, REDIRECT, "st", newSignIn())).origin).toBe(issuer);
  });
});
