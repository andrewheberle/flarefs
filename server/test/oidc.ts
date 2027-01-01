import { env } from "cloudflare:workers";
import { SignJWT, exportJWK, generateKeyPair, type JWK } from "jose";
import { expect, vi } from "vitest";
import { send } from "./web";

/**
 * A stand-in for the identity provider (ADR 0034), and a browser that signs
 * in through the Worker's OAuth server, for the OAuth tests.
 */

export const ORIGIN = "https://flarefs.test";
export const IDP = "https://idp.test";
export const IDP_CLIENT_ID = "flarefs-worker";
export const IDP_CLIENT_SECRET = "the-provider's-client-secret";

/** Volumes for one user, for everyone, and for someone else. */
export const OAUTH_VOLUMES = [
  { id: "dev", label: "FlareFS dev", users: ["alice@example.com"] },
  { id: "open", label: "Open", users: ["*"] },
  { id: "bobs", label: "Bob's", users: ["bob@example.com"] },
];

/** A Device ID, and another. */
export const DEVICE_A = "a".repeat(32);
export const DEVICE_B = "b".repeat(32);

/** The tests' environment with the OAuth server on. */
export function oauthEnv(overrides: Partial<Record<string, unknown>> = {}): Env {
  // The generated Env has no FLAREFS_OIDC, and types FLAREFS_VOLUMES as
  // wrangler.jsonc's value; the Worker validates both, so any value is safe.
  return {
    ...env,
    FLAREFS_VOLUMES: OAUTH_VOLUMES,
    FLAREFS_OIDC: { origin: ORIGIN, provider: { issuer: IDP, clientId: IDP_CLIENT_ID } },
    FLAREFS_OIDC_CLIENT_SECRET: IDP_CLIENT_SECRET,
    ...overrides,
  } as unknown as Env;
}

/** What the stand-in's ID token for a code differs in from a valid one. */
export interface Claims {
  /** Gives no refresh token, as a provider that doesn't do offline access. */
  readonly noRefreshToken?: boolean;
  readonly email?: string | null;
  readonly emailVerified?: boolean | string;
  readonly issuer?: string;
  readonly audience?: string;
  readonly nonce?: string;
  readonly sub?: string;
}

/** The stand-in provider's signing key. */
let keyPair: ReturnType<typeof generateKeyPair> | undefined;

/** The stand-in provider. */
export interface Provider {
  /** Issues a code for a sign-in the Worker started, as the provider would once the user signed in. */
  issue(upstream: URL, claims?: Claims): string;
  /** How many token requests it has answered. */
  tokenRequests(): number;
  /** How many refresh token requests it has answered. */
  refreshRequests(): number;
  /** Disables a user, as offboarding them at the provider would: their refresh tokens stop working. */
  disable(email: string): void;
  /** Makes the token endpoint answer 503, or work again. */
  setDown(down: boolean): void;
  /**
   * Holds the next refresh token request until `release` is called, as a
   * slow provider would; `reached` resolves once the request arrives.
   */
  holdNextRefresh(): { readonly reached: Promise<unknown>; readonly release: () => void };
}

/**
 * Stands in for the identity provider: answers the Worker's fetches of its
 * discovery document, keys and token endpoint. Any other outbound fetch
 * fails the test.
 */
export async function standInForProvider(): Promise<Provider> {
  // One key for every test: the Worker keeps the provider's keys for the isolate's life.
  keyPair ??= generateKeyPair("RS256", { extractable: true });
  const pair = await keyPair;
  const jwk: JWK = { ...(await exportJWK(pair.publicKey)), kid: "idp-key", alg: "RS256", use: "sig" };
  const codes = new Map<string, { challenge: string; redirect: string; idToken: Promise<string>; refreshToken: string | null }>();
  // Each refresh token, for its user. Using one replaces it, as providers that rotate them do.
  const refreshTokens = new Map<string, string>();
  const disabled = new Set<string>();
  let tokenRequests = 0;
  let refreshRequests = 0;
  let down = false;
  let hold: { readonly arrived: () => void; readonly released: Promise<unknown> } | null = null;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const request = new Request(input, init);
    switch (request.url) {
      case `${IDP}/.well-known/openid-configuration`:
        return Response.json({
          issuer: IDP,
          authorization_endpoint: `${IDP}/authorize`,
          token_endpoint: `${IDP}/token`,
          jwks_uri: `${IDP}/jwks`,
          scopes_supported: ["openid", "email", "offline_access"],
        });
      case `${IDP}/jwks`:
        return Response.json({ keys: [jwk] });
      case `${IDP}/token`: {
        tokenRequests++;
        const form = new URLSearchParams(await request.text());
        if (down) {
          return Response.json({ error: "temporarily_unavailable" }, { status: 503 });
        }
        const basic = `Basic ${btoa(`${encodeURIComponent(IDP_CLIENT_ID)}:${encodeURIComponent(IDP_CLIENT_SECRET)}`)}`;
        if (form.get("grant_type") === "refresh_token") {
          refreshRequests++;
          if (hold !== null) {
            const held = hold;
            hold = null;
            held.arrived();
            await held.released;
          }
          const old = form.get("refresh_token") ?? "";
          const email = refreshTokens.get(old);
          refreshTokens.delete(old);
          if (request.headers.get("Authorization") !== basic || email === undefined || disabled.has(email)) {
            return Response.json({ error: "invalid_grant" }, { status: 400 });
          }
          const next = crypto.randomUUID();
          refreshTokens.set(next, email);
          return Response.json({ access_token: "unused", token_type: "Bearer", refresh_token: next });
        }
        const issued = codes.get(form.get("code") ?? "");
        if (issued === undefined) {
          return Response.json({ error: "invalid_grant" }, { status: 400 });
        }
        if (
          request.headers.get("Authorization") !== basic ||
          form.get("redirect_uri") !== issued.redirect ||
          (await s256(form.get("code_verifier") ?? "")) !== issued.challenge
        ) {
          return Response.json({ error: "invalid_grant" }, { status: 400 });
        }
        codes.delete(form.get("code") ?? "");
        return Response.json({
          id_token: await issued.idToken,
          token_type: "Bearer",
          ...(issued.refreshToken === null ? {} : { refresh_token: issued.refreshToken }),
        });
      }
      default:
        throw new Error(`unexpected fetch of ${request.url}`);
    }
  });
  return {
    issue(upstream, claims = {}) {
      const params = upstream.searchParams;
      const email = claims.email === undefined ? "alice@example.com" : claims.email;
      const body: Record<string, unknown> = { nonce: claims.nonce ?? params.get("nonce") };
      if (email !== null) {
        body.email = email;
      }
      if (claims.emailVerified !== undefined) {
        body.email_verified = claims.emailVerified;
      }
      const idToken = new SignJWT(body)
        .setProtectedHeader({ alg: "RS256", kid: "idp-key" })
        .setIssuer(claims.issuer ?? IDP)
        .setAudience(claims.audience ?? IDP_CLIENT_ID)
        .setSubject(claims.sub ?? "subject-of-" + (email ?? "nobody"))
        .setIssuedAt()
        .setExpirationTime("5m")
        .sign(pair.privateKey);
      const code = crypto.randomUUID();
      const offline = (params.get("scope") ?? "").split(" ").includes("offline_access") && claims.noRefreshToken !== true;
      const refreshToken = offline && email !== null ? crypto.randomUUID() : null;
      if (refreshToken !== null && email !== null) {
        refreshTokens.set(refreshToken, email.toLowerCase());
      }
      codes.set(code, { challenge: params.get("code_challenge") ?? "", redirect: params.get("redirect_uri") ?? "", idToken, refreshToken });
      return code;
    },
    tokenRequests: () => tokenRequests,
    refreshRequests: () => refreshRequests,
    disable: (email) => disabled.add(email),
    setDown: (value) => {
      down = value;
    },
    holdNextRefresh: () => {
      const reached = Promise.withResolvers<undefined>();
      const released = Promise.withResolvers<undefined>();
      hold = {
        arrived: () => {
          reached.resolve(undefined);
        },
        released: released.promise,
      };
      return {
        reached: reached.promise,
        release: () => {
          released.resolve(undefined);
        },
      };
    },
  };
}

/** A browser with its own cookies, sending requests to the Worker. */
export class Browser {
  private readonly cookies = new Map<string, string>();

  constructor(private environment: Env = oauthEnv()) {}

  /** Sends requests to a Worker with `environment` from now on. */
  use(environment: Env): void {
    this.environment = environment;
  }

  async fetch(url: string, init: RequestInit = {}): Promise<Response> {
    const headers = new Headers(init.headers);
    if (this.cookies.size > 0) {
      headers.set("Cookie", [...this.cookies].map(([k, v]) => `${k}=${v}`).join("; "));
    }
    const response = await send(new Request(url, { ...init, headers, redirect: "manual" }), this.environment);
    for (const cookie of response.headers.getSetCookie()) {
      const [pair = ""] = cookie.split(";");
      const at = pair.indexOf("=");
      this.cookies.set(pair.slice(0, at).trim(), pair.slice(at + 1).trim());
    }
    return response;
  }

  /** The value of cookie `name`, or `undefined` if it has none. */
  cookie(name: string): string | undefined {
    return this.cookies.get(name);
  }

  /** Drops cookie `name`, or sets it to `value`, as its expiry or a test would. */
  setCookie(name: string, value?: string): void {
    if (value === undefined) {
      this.cookies.delete(name);
    } else {
      this.cookies.set(name, value);
    }
  }
}

/** A client's side of a sign-in: its PKCE verifier and what it sends to /authorize. */
export interface ClientRequest {
  readonly clientId: string;
  readonly redirectUri: string;
  readonly resource: string;
  readonly device?: string;
}

/** Where a 302 goes, failing the test if it isn't one. */
export function location(response: Response): URL {
  expect(response.status).toBe(302);
  return new URL(response.headers.get("Location") ?? "");
}

/** The PKCE verifier every test client uses. */
const VERIFIER = "a-test-verifier-that-is-long-enough-for-pkce-0123456789";

/** The address a client's sign-in starts at. */
export async function authorizeUrl(client: ClientRequest, extra: Record<string, string> = {}): Promise<string> {
  const url = new URL(`${ORIGIN}/authorize`);
  url.searchParams.set("response_type", "code");
  url.searchParams.set("client_id", client.clientId);
  url.searchParams.set("redirect_uri", client.redirectUri);
  url.searchParams.set("state", "client-state");
  url.searchParams.set("code_challenge", await s256(VERIFIER));
  url.searchParams.set("code_challenge_method", "S256");
  url.searchParams.set("resource", client.resource);
  if (client.device !== undefined) {
    url.searchParams.set("device_id", client.device);
  }
  for (const [k, v] of Object.entries(extra)) {
    url.searchParams.set(k, v);
  }
  return url.toString();
}

/** Starts a client's sign-in at /authorize, as its browser would. */
export async function authorize(browser: Browser, client: ClientRequest, extra: Record<string, string> = {}): Promise<Response> {
  return browser.fetch(await authorizeUrl(client, extra));
}

/** What a page's form posts: each hidden field by its name, as a browser would send them. */
export function formFields(html: string): Record<string, string> {
  return Object.fromEntries([...html.matchAll(/<input type="hidden" name="([^"]+)" value="([^"]*)">/g)].map(([, name = "", value = ""]) => [name, value]));
}

/** Answers the form of a page `/authorize` showed, as pressing one of its buttons would. */
export function decide(browser: Browser, fields: Record<string, string>, decision: "allow" | "deny" = "allow"): Promise<Response> {
  return browser.fetch(`${ORIGIN}/authorize`, {
    method: "POST",
    body: new URLSearchParams({ ...fields, decision }),
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
  });
}

/**
 * Follows a form's answer to the page that goes on to the provider, and
 * returns the address its link goes to, having checked that it goes on to the
 * same one by itself.
 */
export function goOn(browser: Browser, answer: Response): Promise<URL> {
  return follow(browser, answer, "Go to sign-in");
}

/** Follows a form's answer to the page that goes back to the app, as {@link goOn} does. */
export function goBack(browser: Browser, answer: Response): Promise<URL> {
  return follow(browser, answer, "Go back to the app");
}

async function follow(browser: Browser, answer: Response, text: string): Promise<URL> {
  expect(answer.status).toBe(303);
  const page = await browser.fetch(new URL(answer.headers.get("Location") ?? "", ORIGIN).toString());
  expect(page.status).toBe(200);
  return nextAddress(await page.text(), text);
}

/** Where a page that goes on by itself goes, having checked that its link, saying `text`, goes there too. */
export function nextAddress(html: string, text: string): URL {
  const link = new RegExp(`<a href="([^"]+)">${text}</a>`).exec(html)?.[1] ?? "";
  expect(/<meta http-equiv="refresh" content="2;url=([^"]+)">/.exec(html)?.[1]).toBe(link);
  return new URL(unescaped(link));
}

/** Text from a page's HTML, with its character references, which the Worker writes as numbers, as the characters they stand for. */
export function unescaped(html: string): string {
  return html.replace(/&#(\d+);/g, (_, code: string) => String.fromCharCode(Number(code)));
}

/** Starts a command line sign-in and presses Continue on its page, and returns where that goes: the provider. */
export async function continueCli(browser: Browser, client: ClientRequest): Promise<URL> {
  const page = await authorize(browser, client);
  expect(page.status).toBe(200);
  return goOn(browser, await decide(browser, formFields(await page.text())));
}

/** Comes back from the provider with a code for the sign-in `upstream` started. */
export function returnFromProvider(browser: Browser, provider: Provider, upstream: URL, claims?: Claims): Promise<Response> {
  expect(upstream.origin + upstream.pathname).toBe(`${IDP}/authorize`);
  const code = provider.issue(upstream, claims);
  const state = upstream.searchParams.get("state") ?? "";
  return browser.fetch(`${ORIGIN}/oauth/callback?code=${encodeURIComponent(code)}&state=${encodeURIComponent(state)}`);
}

/** Tokens from the token endpoint. */
export interface Tokens {
  readonly access_token: string;
  readonly refresh_token: string;
  readonly expires_in: number;
}

/** How a confidential client authenticates: with its secret, by HTTP Basic, or with a client assertion (RFC 7523). */
export type Credentials = { readonly secret: string } | { readonly assertion: string };

/** Exchanges the client's code for tokens, authenticating with `credentials` if the client has any. */
export async function exchange(client: ClientRequest, back: URL, environment: Env = oauthEnv(), credentials?: Credentials, verifier = VERIFIER): Promise<Response> {
  expect(back.searchParams.get("state")).toBe("client-state");
  const form = new URLSearchParams({
    grant_type: "authorization_code",
    code: back.searchParams.get("code") ?? "",
    redirect_uri: client.redirectUri,
    code_verifier: verifier,
    resource: client.resource,
  });
  const headers = new Headers({ "Content-Type": "application/x-www-form-urlencoded" });
  if (credentials === undefined) {
    form.set("client_id", client.clientId);
  } else if ("secret" in credentials) {
    headers.set("Authorization", basicAuth(client.clientId, credentials.secret));
  } else {
    form.set("client_assertion_type", JWT_BEARER);
    form.set("client_assertion", credentials.assertion);
  }
  return send(new Request(`${ORIGIN}/oauth/token`, { method: "POST", headers, body: form }), environment);
}

/** A client assertion's type (RFC 7523). */
export const JWT_BEARER = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer";

/** An HTTP Basic `Authorization` value for a client's ID and secret (RFC 6749 section 2.3.1). */
export function basicAuth(clientId: string, secret: string): string {
  return `Basic ${btoa(`${encodeURIComponent(clientId)}:${encodeURIComponent(secret)}`)}`;
}

/** The command line's client, read from /v1/login, on a loopback port. */
export async function cliClient(device: string = DEVICE_A, environment: Env = oauthEnv()): Promise<ClientRequest> {
  const response = await send(new Request(`${ORIGIN}/v1/login`), environment);
  const login: unknown = await response.json();
  const clientId: unknown = typeof login === "object" && login !== null ? Reflect.get(login, "client_id") : undefined;
  expect(typeof clientId).toBe("string");
  return { clientId: String(clientId), redirectUri: "http://127.0.0.1:49152/callback", resource: `${ORIGIN}/v1`, device };
}

/** Signs in through the command line's client, start to finish, and returns its tokens. */
export async function signInCli(provider: Provider, device: string = DEVICE_A, claims?: Claims, environment: Env = oauthEnv()): Promise<Tokens> {
  const browser = new Browser(environment);
  const client = await cliClient(device, environment);
  const upstream = await continueCli(browser, client);
  const back = location(await returnFromProvider(browser, provider, upstream, claims));
  expect(back.searchParams.get("error")).toBeNull();
  const response = await exchange(client, back, environment);
  expect(response.status).toBe(200);
  return response.json<Tokens>();
}

/** Refreshes a Grant's tokens, as its client would. */
export function refresh(clientId: string, refreshToken: string, environment: Env = oauthEnv()): Promise<Response> {
  return send(
    new Request(`${ORIGIN}/oauth/token`, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams({ grant_type: "refresh_token", refresh_token: refreshToken, client_id: clientId }),
    }),
    environment,
  );
}

/** The S256 PKCE challenge for a verifier. */
export async function s256(verifier: string): Promise<string> {
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier)));
  return btoa(String.fromCharCode(...digest)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

/** Registers an MCP client dynamically (RFC 7591), redirecting to a hosted callback. */
export async function registerMcpClient(name = "An agent"): Promise<ClientRequest> {
  const response = await send(
    new Request(`${ORIGIN}/oauth/register`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        client_name: name,
        redirect_uris: ["https://agent.example/callback"],
        token_endpoint_auth_method: "none",
        grant_types: ["authorization_code", "refresh_token"],
        response_types: ["code"],
      }),
    }),
    oauthEnv(),
  );
  expect(response.status).toBe(201);
  const body: unknown = await response.json();
  const clientId: unknown = typeof body === "object" && body !== null ? Reflect.get(body, "client_id") : undefined;
  return { clientId: String(clientId), redirectUri: "https://agent.example/callback", resource: `${ORIGIN}/mcp` };
}

/**
 * Signs in through a newly registered MCP client, start to finish,
 * consenting on the Worker's page, and returns its tokens, for `/mcp`.
 */
export async function signInMcp(provider: Provider, claims?: Claims): Promise<Tokens> {
  const client = await registerMcpClient();
  const browser = new Browser();
  const allow = await decide(browser, formFields(await (await authorize(browser, client)).text()));
  const back = location(await returnFromProvider(browser, provider, await goOn(browser, allow), claims));
  const response = await exchange(client, back);
  expect(response.status).toBe(200);
  return response.json<Tokens>();
}
