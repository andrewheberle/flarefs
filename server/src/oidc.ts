import { createRemoteJWKSet, jwtVerify } from "jose";
import type { ProviderConfig } from "./config";

/** Where the identity provider signs users in, from its discovery document. */
interface ProviderEndpoints {
  readonly authorization: string;
  readonly token: string;
  readonly jwks: string;
  /** Whether the token endpoint takes the client secret in the form, rather than HTTP Basic. */
  readonly secretInForm: boolean;
  /** Whether the provider lists the `offline_access` scope, which asks it for a refresh token. */
  readonly offline: boolean;
}

/** The scopes the Worker asks the provider for: an ID token with the user's email. */
const SCOPES = "openid email";

/** How long a request to the provider may take, reading its body included. */
const PROVIDER_TIMEOUT_MS = 10_000;

/** Google's issuer, which gives a refresh token for `access_type=offline` rather than a scope. */
const GOOGLE = "https://accounts.google.com";

/** The signing algorithms an ID token may use: asymmetric ones only, so a client secret can't sign one. */
const ID_TOKEN_ALGORITHMS = ["RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA"];

/** The longest email address SMTP allows. */
const MAX_EMAIL_LENGTH = 254;

/** Something with an `@` and no spaces or control characters. */
const EMAIL = /^[^\s@\x00-\x1f\x7f]+@[^\s@\x00-\x1f\x7f]+$/;

/** Loopback hosts, where `http` is allowed for local testing. */
const LOOPBACK = new Set(["localhost", "127.0.0.1", "[::1]"]);

/** Each provider's endpoints, discovered once an isolate, and again after a failure. */
const discovered = new Map<string, Promise<ProviderEndpoints>>();

/** Each provider's signing keys, which jose refetches when an ID token names one it doesn't have. */
const keySets = new Map<string, ReturnType<typeof createRemoteJWKSet>>();

/** Thrown when the provider's sign-in can't be finished, with what to tell the user. */
export class SignInError extends Error {
  override readonly name = "SignInError";

  /**
   * @param reason - A short, stable slug for the logs, such as `email-unverified`.
   * @param message - What went wrong, which may be shown to the user.
   */
  constructor(
    readonly reason: string,
    message: string,
  ) {
    super(message);
  }
}

/** Who the provider signed in (ADR 0034). */
export interface Identity {
  /** The ID token's `email`, in lower case: the Principal. */
  readonly email: string;
  /** The ID token's `sub`, kept for diagnostics. */
  readonly subject: string;
  /**
   * The provider's refresh token, if it gave one, with which each of the
   * Grant's refreshes asks the provider whether the user may still sign in.
   */
  readonly refreshToken: string | null;
}

/** What asking the provider again found (ADR 0034). */
export type Recheck =
  /** The user may still sign in. The provider may have rotated its refresh token. */
  | { readonly kind: "current"; readonly refreshToken: string }
  /** The provider refused the refresh token: the user was disabled or removed, or revoked the Worker. */
  | { readonly kind: "revoked"; readonly reason: string }
  /** The provider couldn't answer, so the Grant is left for the client to try again. */
  | { readonly kind: "unavailable"; readonly reason: string };

/** A sign-in's secrets, kept with the request until the provider's callback, and never sent to the browser. */
export interface SignInSecrets {
  /** The PKCE verifier, which the callback sends with the code. */
  readonly verifier: string;
  /** The nonce the ID token must carry. */
  readonly nonce: string;
}

/** Makes a new sign-in's secrets, for {@link signInUrl} and {@link finishSignIn}. */
export function newSignIn(): SignInSecrets {
  return { verifier: randomToken(), nonce: randomToken() };
}

/**
 * Where to send the browser to sign in at the provider: the authorization
 * code flow with PKCE and a nonce, returning to `redirectUri` with `state`.
 *
 * @throws {@link SignInError} if the provider's discovery document can't be had.
 */
export async function signInUrl(
  provider: ProviderConfig,
  redirectUri: string,
  state: string,
  { verifier, nonce }: SignInSecrets,
): Promise<string> {
  const endpoints = await discover(provider);
  const url = new URL(endpoints.authorization);
  url.searchParams.set("response_type", "code");
  url.searchParams.set("client_id", provider.clientId);
  url.searchParams.set("redirect_uri", redirectUri);
  url.searchParams.set("scope", endpoints.offline ? `${SCOPES} offline_access` : SCOPES);
  if (provider.issuer === GOOGLE) {
    // Google gives a refresh token only for offline access, and only when it asks for consent.
    url.searchParams.set("access_type", "offline");
    url.searchParams.set("prompt", "consent");
  }
  url.searchParams.set("state", state);
  url.searchParams.set("nonce", nonce);
  url.searchParams.set("code_challenge", await challenge(verifier));
  url.searchParams.set("code_challenge_method", "S256");
  return url.toString();
}

/**
 * Where {@link signInUrl} sends the browser: the origin of the provider's
 * authorization endpoint.
 *
 * @throws {@link SignInError} if the provider's discovery document can't be had.
 */
export async function signInOrigin(provider: ProviderConfig): Promise<string> {
  return new URL((await discover(provider)).authorization).origin;
}

/**
 * Finishes a sign-in at the provider: exchanges `code` for an ID token, and
 * checks its signature, issuer, audience, expiry and nonce. The email is the
 * Principal: it's refused if the token says it's unverified, and accepted if
 * the token doesn't say, as Cloudflare Access's don't (ADR 0034).
 *
 * @throws {@link SignInError} if the exchange fails, or the ID token or its email is refused.
 */
export async function finishSignIn(
  provider: ProviderConfig,
  redirectUri: string,
  code: string,
  start: SignInSecrets,
): Promise<Identity> {
  const endpoints = await discover(provider);
  const form = new URLSearchParams({ grant_type: "authorization_code", code, redirect_uri: redirectUri, code_verifier: start.verifier });
  const { status, body } = await tokenRequest(provider, endpoints, form);
  if (status !== 200) {
    const error = stringField(body, "error");
    throw new SignInError("token-refused", `the identity provider refused the sign-in (${error ?? String(status)})`);
  }
  const idToken = stringField(body, "id_token");
  if (idToken === null) {
    throw new SignInError("no-id-token", "the identity provider sent no ID token");
  }
  let keys = keySets.get(endpoints.jwks);
  if (keys === undefined) {
    keys = createRemoteJWKSet(new URL(endpoints.jwks));
    keySets.set(endpoints.jwks, keys);
  }
  let payload: Record<string, unknown>;
  try {
    ({ payload } = await jwtVerify(idToken, keys, {
      issuer: provider.issuer,
      audience: provider.clientId,
      algorithms: ID_TOKEN_ALGORITHMS,
      requiredClaims: ["exp", "iat", "sub"],
    }));
  } catch (err) {
    throw new SignInError("id-token-invalid", `the identity provider's ID token was refused: ${message(err)}`);
  }
  if (payload.nonce !== start.nonce) {
    throw new SignInError("nonce-mismatch", "the identity provider's ID token wasn't for this sign-in");
  }
  const { email, sub } = payload;
  if (typeof email !== "string" || email.length > MAX_EMAIL_LENGTH || !EMAIL.test(email)) {
    throw new SignInError("no-email", "the identity provider gave no email for this account");
  }
  // Some providers send the claim as text.
  if (payload.email_verified === false || payload.email_verified === "false") {
    throw new SignInError("email-unverified", "the identity provider says this account's email isn't verified");
  }
  if (typeof sub !== "string" || sub === "") {
    throw new SignInError("no-subject", "the identity provider's ID token has no subject");
  }
  return { email: email.toLowerCase(), subject: sub, refreshToken: stringField(body, "refresh_token") };
}

/**
 * Asks the provider whether the user may still sign in, by using its
 * refresh token (ADR 0034): a provider refuses one for a user it has
 * disabled or removed. A provider that rotates refresh tokens sends a new
 * one, which the next check must use.
 */
export async function recheck(provider: ProviderConfig, refreshToken: string): Promise<Recheck> {
  let answer: TokenAnswer;
  try {
    const endpoints = await discover(provider);
    answer = await tokenRequest(provider, endpoints, new URLSearchParams({ grant_type: "refresh_token", refresh_token: refreshToken }));
  } catch (err) {
    return { kind: "unavailable", reason: message(err) };
  }
  const { status, body } = answer;
  // A 200 counts only with a token response's body, so an error page or a
  // proxy's answer isn't taken for the provider's.
  if (status === 200 && stringField(body, "access_token") !== null) {
    return { kind: "current", refreshToken: stringField(body, "refresh_token") ?? refreshToken };
  }
  if (status === 200) {
    return { kind: "unavailable", reason: "the token response had no access token" };
  }
  const error = stringField(body, "error");
  // invalid_grant is RFC 6749's answer for a refresh token that's expired or
  // revoked. Anything else may pass, so the Grant is kept for now.
  if (error === "invalid_grant") {
    return { kind: "revoked", reason: error };
  }
  return { kind: "unavailable", reason: error ?? `HTTP ${String(status)}` };
}

/** The token endpoint's status and JSON body. */
interface TokenAnswer {
  readonly status: number;
  readonly body: unknown;
}

/**
 * Sends `form` to the provider's token endpoint, authenticated with the
 * Worker's client secret.
 *
 * @throws {@link SignInError} if the provider can't be reached.
 */
async function tokenRequest(provider: ProviderConfig, endpoints: ProviderEndpoints, form: URLSearchParams): Promise<TokenAnswer> {
  const headers = new Headers({ "Content-Type": "application/x-www-form-urlencoded", Accept: "application/json" });
  if (endpoints.secretInForm) {
    form.set("client_id", provider.clientId);
    form.set("client_secret", provider.clientSecret);
  } else {
    // RFC 6749 §2.3.1 form-encodes both before joining them.
    const id = encodeURIComponent(provider.clientId);
    const secret = encodeURIComponent(provider.clientSecret);
    headers.set("Authorization", `Basic ${btoa(`${id}:${secret}`)}`);
  }
  try {
    return await withDeadline(async (signal) => {
      const response = await fetch(endpoints.token, { method: "POST", headers, body: form, signal });
      const body: unknown = await response.json().catch((err: unknown) => {
        // Running out of time isn't a malformed body.
        if (signal.aborted) {
          throw err;
        }
        return null;
      });
      return { status: response.status, body };
    });
  } catch (err) {
    throw new SignInError("token-unreachable", `the identity provider couldn't be reached: ${message(err)}`);
  }
}

/**
 * Runs a request to the provider, aborting it after
 * {@link PROVIDER_TIMEOUT_MS}, reading its body included, so a provider that
 * stalls can't hold a sign-in, or the discovery every sign-in waits on.
 */
async function withDeadline<T>(request: (signal: AbortSignal) => Promise<T>): Promise<T> {
  const controller = new AbortController();
  const timer = setTimeout(() => {
    controller.abort(new Error(`no answer within ${String(PROVIDER_TIMEOUT_MS / 1000)} seconds`));
  }, PROVIDER_TIMEOUT_MS);
  try {
    return await request(controller.signal);
  } finally {
    clearTimeout(timer);
  }
}

/** A non-empty string field of a JSON body, or `null`. */
function stringField(body: unknown, name: string): string | null {
  const value: unknown = typeof body === "object" && body !== null ? Reflect.get(body, name) : undefined;
  return typeof value === "string" && value !== "" ? value : null;
}

/** The provider's endpoints, from its discovery document, fetched once an isolate. */
function discover(provider: ProviderConfig): Promise<ProviderEndpoints> {
  let endpoints = discovered.get(provider.issuer);
  if (endpoints === undefined) {
    endpoints = fetchDiscovery(provider.issuer);
    discovered.set(provider.issuer, endpoints);
    // A failure isn't kept, so the next sign-in tries again.
    endpoints.catch(() => discovered.delete(provider.issuer));
  }
  return endpoints;
}

async function fetchDiscovery(issuer: string): Promise<ProviderEndpoints> {
  const url = `${issuer.replace(/\/$/, "")}/.well-known/openid-configuration`;
  let doc: unknown;
  try {
    doc = await withDeadline(async (signal) => {
      const response = await fetch(url, { headers: { Accept: "application/json" }, signal });
      if (!response.ok) {
        throw new Error(`HTTP ${String(response.status)}`);
      }
      const json: unknown = await response.json();
      return json;
    });
  } catch (err) {
    throw new SignInError("discovery-failed", `the identity provider's discovery document couldn't be read: ${message(err)}`);
  }
  if (typeof doc !== "object" || doc === null || Reflect.get(doc, "issuer") !== issuer) {
    throw new SignInError("discovery-invalid", "the identity provider's discovery document names another issuer");
  }
  const methods: unknown = Reflect.get(doc, "token_endpoint_auth_methods_supported");
  const scopes: unknown = Reflect.get(doc, "scopes_supported");
  // OIDC Discovery's default is HTTP Basic.
  const secretInForm = Array.isArray(methods) && !methods.includes("client_secret_basic") && methods.includes("client_secret_post");
  return {
    authorization: endpoint(doc, "authorization_endpoint"),
    token: endpoint(doc, "token_endpoint"),
    jwks: endpoint(doc, "jwks_uri"),
    secretInForm,
    offline: Array.isArray(scopes) && scopes.includes("offline_access"),
  };
}

/** Reads an endpoint from a discovery document: an `https` URL, or `http` on a loopback address. */
function endpoint(doc: object, name: string): string {
  const value: unknown = Reflect.get(doc, name);
  if (typeof value === "string" && URL.canParse(value)) {
    const url = new URL(value);
    if (url.protocol === "https:" || (url.protocol === "http:" && LOOPBACK.has(url.hostname))) {
      return value;
    }
  }
  throw new SignInError("discovery-invalid", `the identity provider's discovery document has no valid ${name}`);
}

function message(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

/** 32 random bytes, base64url-encoded. */
function randomToken(): string {
  return base64url(crypto.getRandomValues(new Uint8Array(32)));
}

/** The PKCE S256 challenge for a verifier. */
async function challenge(verifier: string): Promise<string> {
  return base64url(new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier))));
}

function base64url(bytes: Uint8Array): string {
  return btoa(String.fromCharCode(...bytes)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}
