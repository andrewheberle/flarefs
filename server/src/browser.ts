import { cookie, type Principal } from "./auth";
import type { OAuthConfig } from "./config";
import { GRANT_IDLE_TTL_S, WEB_CALLBACK_PATH, authenticateToken, firstPartyClientId, oauthServer, requestTokens } from "./oauth";
import { errorPage } from "./pages";

/**
 * The web hostname's side of signing a browser in (ADR 0034): the Worker is
 * the web app's OAuth client, a first-party one, and keeps the Grant's
 * tokens in the browser's cookies, where the app's script can't read them.
 */

/** Starts a sign-in, then returns to `next`, a path on the web hostname. */
export const WEB_LOGIN_PATH = "/login";

/** Ends the sign-in: revokes its Grant and clears the cookies. Takes a `POST` from the app. */
export const WEB_LOGOUT_PATH = "/logout";

/**
 * The cookies. `__Host-` makes the browser keep them to this hostname,
 * sent only over a secure connection and set only by it, for the whole site.
 */
const ACCESS_COOKIE = "__Host-flarefs-access";
const REFRESH_COOKIE = "__Host-flarefs-refresh";
/** What the callback needs to finish a sign-in this browser started: its state, PKCE verifier, client and where to go next. */
const SIGN_IN_COOKIE = "__Host-flarefs-signin";
/**
 * The web app's client ID the tokens were issued to, which renewing and
 * revoking them must name. Two isolates making the client at once leave two
 * IDs, and the one KV names may change, so a sign-in keeps its own.
 */
const CLIENT_COOKIE = "__Host-flarefs-client";

/** How long a refresh's answer is shared with other requests that bring the same refresh token. */
const SHARED_REFRESH_MS = 30_000;

/** How long a sign-in may take at the provider before the callback refuses it. */
const SIGN_IN_TTL_S = 10 * 60;

/** What the web hostname's routes need beyond the OAuth server: closing a Grant's Sessions when it signs out. */
export interface SignOut {
  /** Records the Grants' keys as revoked on every Volume and closes their Sessions. */
  readonly closeSessions: (keys: readonly string[]) => Promise<void>;
}

/** Who a browser's request comes from, and the cookies its response must set. */
export type BrowserAuth =
  | { readonly kind: "signed-in"; readonly principal: Principal; readonly cookies: readonly string[] }
  | { readonly kind: "signed-out"; readonly cookies: readonly string[] }
  /** The identity provider couldn't be asked whether the sign-in may be renewed: try again shortly. */
  | { readonly kind: "unavailable" };

/**
 * Answers the web hostname's sign-in routes: `/login`, its callback, and
 * `/logout`. The caller has already refused requests from other sites.
 *
 * @returns the response, or `null` if the request is for none of them.
 */
export async function serveSignIn(
  request: Request,
  env: Env,
  ctx: ExecutionContext,
  config: OAuthConfig,
  signOut: SignOut,
): Promise<Response | null> {
  switch (new URL(request.url).pathname) {
    case WEB_LOGIN_PATH:
      return startSignIn(request, env, config);
    case WEB_CALLBACK_PATH:
      return finishSignIn(request, env, ctx, config);
    case WEB_LOGOUT_PATH:
      return signOutOf(request, env, ctx, config, signOut);
    default:
      return null;
  }
}

/** What the sign-in cookie holds. */
interface Pending {
  readonly state: string;
  readonly verifier: string;
  readonly next: string;
  /** The client ID `/authorize` was given, which the exchange must name. */
  readonly clientId: string;
}

/** Sends the browser to the OAuth server's `/authorize` as the web app's client, remembering the sign-in in a cookie. */
async function startSignIn(request: Request, env: Env, config: OAuthConfig): Promise<Response> {
  const web = webOrigin(config);
  const pending: Pending = {
    state: randomToken(),
    verifier: randomToken(),
    next: safeNext(new URL(request.url).searchParams.get("next")),
    clientId: await webClientId(env, config),
  };
  const authorize = new URL(`${config.origin}/authorize`);
  authorize.searchParams.set("response_type", "code");
  authorize.searchParams.set("client_id", pending.clientId);
  authorize.searchParams.set("redirect_uri", `${web}${WEB_CALLBACK_PATH}`);
  authorize.searchParams.set("state", pending.state);
  authorize.searchParams.set("code_challenge", await challenge(pending.verifier));
  authorize.searchParams.set("code_challenge_method", "S256");
  authorize.searchParams.set("resource", web);
  const headers = new Headers({ Location: authorize.toString(), "Cache-Control": "no-store" });
  headers.append("Set-Cookie", setCookie(SIGN_IN_COOKIE, encodePending(pending), SIGN_IN_TTL_S));
  return new Response(null, { status: 302, headers });
}

/** Takes the code the OAuth server sent back, exchanges it for the Grant's tokens, and keeps them in cookies. */
async function finishSignIn(request: Request, env: Env, ctx: ExecutionContext, config: OAuthConfig): Promise<Response> {
  const params = new URL(request.url).searchParams;
  const pending = decodePending(cookie(request, SIGN_IN_COOKIE));
  const clear = new Headers({ "Set-Cookie": setCookie(SIGN_IN_COOKIE, "", 0) });
  const again = { href: WEB_LOGIN_PATH, text: "Sign in again" };
  const error = params.get("error");
  if (error !== null) {
    // The description is the URL's, which anyone can write, so only the code is logged.
    console.warn({ message: "refusing a web sign-in", reason: error });
    return errorPage("You weren't signed in", "The sign-in was refused or cancelled.", 403, clear, again);
  }
  const code = params.get("code");
  if (pending === null || code === null || params.get("state") !== pending.state) {
    console.warn({ message: "refusing a web sign-in", reason: pending === null ? "no-sign-in" : "state-mismatch" });
    return errorPage("This sign-in can't go on", "It didn't start in this browser, or took too long.", 400, clear, again);
  }
  const web = webOrigin(config);
  const answer = await requestTokens(
    env,
    ctx,
    config,
    new URLSearchParams({
      grant_type: "authorization_code",
      code,
      redirect_uri: `${web}${WEB_CALLBACK_PATH}`,
      client_id: pending.clientId,
      code_verifier: pending.verifier,
      resource: web,
    }),
  );
  const tokens = answer.ok ? readTokens(await answer.json()) : null;
  if (tokens === null) {
    console.warn({ message: "refusing a web sign-in", reason: "exchange-refused", status: answer.status });
    return errorPage("This sign-in can't go on", "The sign-in couldn't be finished.", 400, clear, again);
  }
  const headers = new Headers(clear);
  headers.set("Location", pending.next);
  headers.set("Cache-Control", "no-store");
  for (const c of tokenCookies(tokens, pending.clientId)) {
    headers.append("Set-Cookie", c);
  }
  return new Response(null, { status: 302, headers });
}

/**
 * Signs the browser out: closes the Sessions its Grant opened, revokes the
 * Grant, and clears the cookies, then says so.
 */
async function signOutOf(request: Request, env: Env, ctx: ExecutionContext, config: OAuthConfig, signOut: SignOut): Promise<Response> {
  if (request.method !== "POST") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "POST" } });
  }
  const access = cookie(request, ACCESS_COOKIE);
  const principal = access === null || access === "" ? null : await authenticateToken(access, env, config, true, webOrigin(config));
  if (principal?.grant !== undefined) {
    await signOut.closeSessions([principal.grant]);
  }
  // Revoking the refresh token revokes its Grant, and with it every token.
  const refresh = cookie(request, REFRESH_COOKIE);
  if (refresh !== null && refresh !== "") {
    const form = new URLSearchParams({ token: refresh, token_type_hint: "refresh_token", client_id: await clientIdOf(request, env, config) });
    const answer = await requestTokens(env, ctx, config, form);
    if (!answer.ok) {
      console.warn({ message: "revoking a web sign-in", status: answer.status });
    }
  }
  const headers = new Headers();
  for (const c of clearCookies()) {
    headers.append("Set-Cookie", c);
  }
  console.log({ message: "signed out", principal: principal?.name ?? null });
  return errorPage("You've signed out", "You've signed out of FlareFS in this browser.", 200, headers, {
    href: WEB_LOGIN_PATH,
    text: "Sign in again",
  });
}

/**
 * Authenticates a browser's request by its access token cookie. Without a
 * valid one, and with `refresh`, it renews the Grant's tokens with the
 * refresh token cookie, for the response to set. A Session's WebSocket
 * upgrade doesn't refresh, as a browser may not keep cookies from it: the
 * app makes a request first that does.
 *
 * @param fresh - check the access token in KV rather than the isolate's cache, for opening a Session.
 * @param refreshWithin - with `refresh`, also renew an access token that's
 * valid but expires within this many milliseconds, so that renewing a
 * Session's sign-in moves its expiry on (ADR 0041). If the provider can't be
 * asked meanwhile, the answer is `unavailable`, though the token still works.
 */
export async function authenticateBrowser(
  request: Request,
  env: Env,
  ctx: ExecutionContext,
  config: OAuthConfig,
  { fresh, refresh, refreshWithin }: { readonly fresh: boolean; readonly refresh: boolean; readonly refreshWithin?: number },
): Promise<BrowserAuth> {
  const web = webOrigin(config);
  const access = cookie(request, ACCESS_COOKIE);
  const refreshToken = cookie(request, REFRESH_COOKIE);
  const canRefresh = refresh && refreshToken !== null && refreshToken !== "";
  if (access !== null && access !== "") {
    const principal = await authenticateToken(access, env, config, fresh, web);
    if (principal !== null && !(canRefresh && dueWithin(principal, refreshWithin))) {
      return { kind: "signed-in", principal, cookies: [] };
    }
  }
  if (!canRefresh) {
    return { kind: "signed-out", cookies: [] };
  }
  const clientId = await clientIdOf(request, env, config);
  return sharedRefresh(refreshToken, async () => {
    const form = new URLSearchParams({ grant_type: "refresh_token", refresh_token: refreshToken, client_id: clientId });
    let answer = await requestTokens(env, ctx, config, form);
    // A refusal may come from two refreshes of the Grant racing at the
    // provider, which a second try settles (ADR 0034).
    if (!answer.ok && (await errorCode(answer)) === "access_denied") {
      answer = await requestTokens(env, ctx, config, form);
    }
    // The provider couldn't be asked, or the token store is throttled: the
    // refresh token is still good, so the cookies stay for the next try.
    if (answer.status === 503 || answer.status === 429) {
      return { kind: "unavailable" };
    }
    const tokens = answer.ok ? readTokens(await answer.json()) : null;
    const principal = tokens === null ? null : await authenticateToken(tokens.access_token, env, config, true, web);
    if (tokens === null || principal === null) {
      console.log({ message: "a web sign-in wasn't renewed", status: answer.status });
      return { kind: "signed-out", cookies: clearCookies() };
    }
    return { kind: "signed-in", principal, cookies: tokenCookies(tokens, clientId) };
  });
}

/** Whether `principal`'s token expires within `ms` milliseconds; never without `ms`. */
function dueWithin(principal: Principal, ms: number | undefined): boolean {
  return ms !== undefined && principal.expires !== undefined && principal.expires - Date.now() <= ms;
}

/** Refreshes in this isolate, by their refresh token's hash, with when their answer stops being shared. */
const refreshes = new Map<string, { readonly answer: Promise<BrowserAuth>; until: number }>();

/**
 * Runs `refresh` once for requests that bring the same refresh token, such
 * as a page's requests, or two tabs', once its access token has gone, and
 * gives each the same answer. Each refresh rotates the token, so separate
 * refreshes would each set a different one, and the browser would keep
 * whichever arrived last, which the Grant may no longer accept. Requests
 * that reach other isolates still refresh separately.
 */
async function sharedRefresh(refreshToken: string, refresh: () => Promise<BrowserAuth>): Promise<BrowserAuth> {
  const key = await sha256(refreshToken);
  const now = Date.now();
  for (const [k, v] of refreshes) {
    if (v.until <= now) {
      refreshes.delete(k);
    }
  }
  const running = refreshes.get(key);
  if (running !== undefined) {
    return running.answer;
  }
  const entry = { answer: refresh(), until: Infinity };
  refreshes.set(key, entry);
  try {
    const answer = await entry.answer;
    // Only a renewal is worth sharing; anything else is tried afresh.
    if (answer.kind === "signed-in") {
      entry.until = Date.now() + SHARED_REFRESH_MS;
    } else {
      refreshes.delete(key);
    }
    return answer;
  } catch (err) {
    refreshes.delete(key);
    throw err;
  }
}

/** The client ID the browser's tokens were issued to, or the web app's current one for a sign-in from before it was kept. */
async function clientIdOf(request: Request, env: Env, config: OAuthConfig): Promise<string> {
  const kept = cookie(request, CLIENT_COOKIE);
  return kept !== null && kept !== "" ? decodeURIComponent(kept) : webClientId(env, config);
}

/** `response` with `cookies` set, copied so its headers can change. */
export function withCookies(response: Response, cookies: readonly string[]): Response {
  if (cookies.length === 0) {
    return response;
  }
  const copy = new Response(response.body, response);
  for (const c of cookies) {
    copy.headers.append("Set-Cookie", c);
  }
  return copy;
}

/** Where to sign in and come back to `path`. */
export function signInHref(path: string): string {
  return `${WEB_LOGIN_PATH}?next=${encodeURIComponent(safeNext(path))}`;
}

/** The token endpoint's answer, as far as the cookies need it. */
interface Tokens {
  readonly access_token: string;
  readonly refresh_token: string;
  readonly expires_in: number;
}

/** Validates the token endpoint's answer. */
function readTokens(value: unknown): Tokens | null {
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const access: unknown = Reflect.get(value, "access_token");
  const refresh: unknown = Reflect.get(value, "refresh_token");
  const expires: unknown = Reflect.get(value, "expires_in");
  if (typeof access !== "string" || typeof refresh !== "string" || typeof expires !== "number" || !(expires > 0)) {
    return null;
  }
  return { access_token: access, refresh_token: refresh, expires_in: expires };
}

/** The OAuth error code of a refused token request, or `null`. */
async function errorCode(response: Response): Promise<string | null> {
  try {
    const body: unknown = await response.clone().json();
    const code: unknown = typeof body === "object" && body !== null ? Reflect.get(body, "error") : null;
    return typeof code === "string" ? code : null;
  } catch {
    return null;
  }
}

/** The cookies keeping a Grant's tokens, and the client they were issued to: each lasts as long as its token. */
function tokenCookies(tokens: Tokens, clientId: string): string[] {
  return [
    setCookie(ACCESS_COOKIE, tokens.access_token, Math.floor(tokens.expires_in)),
    setCookie(REFRESH_COOKIE, tokens.refresh_token, GRANT_IDLE_TTL_S),
    setCookie(CLIENT_COOKIE, encodeURIComponent(clientId), GRANT_IDLE_TTL_S),
  ];
}

/** Cookies that clear the tokens' and their client's. */
function clearCookies(): string[] {
  return [setCookie(ACCESS_COOKIE, "", 0), setCookie(REFRESH_COOKIE, "", 0), setCookie(CLIENT_COOKIE, "", 0)];
}

/**
 * A `Set-Cookie` value. `SameSite=Lax` sends it on a link from another
 * site, but not on that site's requests, and the `Origin` check refuses
 * those that could change anything (ADR 0026).
 */
function setCookie(name: string, value: string, maxAge: number): string {
  return `${name}=${value}; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=${String(maxAge)}`;
}

/** `next` if it's a path on this hostname, or `/`, so a sign-in can't send the browser elsewhere. */
function safeNext(next: string | null): string {
  if (next === null || !next.startsWith("/") || next.startsWith("//") || next.includes("\\") || /[\x00-\x1f]/.test(next)) {
    return "/";
  }
  return next;
}

function encodePending(pending: Pending): string {
  return base64url(new TextEncoder().encode(JSON.stringify(pending)));
}

/** Reads the sign-in cookie, as the browser is a trust boundary. */
function decodePending(value: string | null): Pending | null {
  if (value === null || value === "") {
    return null;
  }
  try {
    const bytes = Uint8Array.from(atob(value.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));
    const parsed: unknown = JSON.parse(new TextDecoder().decode(bytes));
    if (typeof parsed !== "object" || parsed === null) {
      return null;
    }
    const state: unknown = Reflect.get(parsed, "state");
    const verifier: unknown = Reflect.get(parsed, "verifier");
    const next: unknown = Reflect.get(parsed, "next");
    const clientId: unknown = Reflect.get(parsed, "clientId");
    if (
      typeof state !== "string" ||
      state === "" ||
      typeof verifier !== "string" ||
      typeof next !== "string" ||
      typeof clientId !== "string" ||
      clientId === ""
    ) {
      return null;
    }
    return { state, verifier, next: safeNext(next), clientId };
  } catch {
    return null;
  }
}

/** The web app's client ID at the OAuth server. */
function webClientId(env: Env, config: OAuthConfig): Promise<string> {
  return firstPartyClientId(env, oauthServer(config).getOAuthApi(env), config, "web");
}

/** The web hostname's origin, which `config` has whenever the web routes are on. */
function webOrigin(config: OAuthConfig): string {
  if (config.web === undefined) {
    throw new Error("the web routes are on without the web hostname's origin");
  }
  return config.web;
}

/** The S256 PKCE challenge for a verifier. */
async function challenge(verifier: string): Promise<string> {
  return base64url(new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier))));
}

async function sha256(text: string): Promise<string> {
  return base64url(new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text))));
}

function randomToken(): string {
  return base64url(crypto.getRandomValues(new Uint8Array(32)));
}

function base64url(bytes: Uint8Array): string {
  return btoa(String.fromCharCode(...bytes)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}
