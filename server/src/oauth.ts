import {
  AuthorizationError,
  OAuthAuthorizationServer,
  OAuthError,
  authorizationErrorRedirect,
  type AuthRequest,
  type GrantSummary,
  type OAuthHelpers,
} from "@cloudflare/workers-oauth-provider";
import type { Principal } from "./auth";
import { parseVolumes, type OAuthConfig } from "./config";
import { SignInError, finishSignIn, newSignIn, recheck, signInUrl, type SignInSecrets } from "./oidc";
import { consentPage, errorPage } from "./pages";
import { isDeviceId } from "./volume/devices";
import { volumeObject } from "./volumes";

/**
 * The Worker's own OAuth server (ADR 0034). Users sign in through the one
 * identity provider the deployment names; the Worker issues the tokens,
 * built on `@cloudflare/workers-oauth-provider`, which keeps them hashed in
 * Workers KV. Native clients get tokens for `/v1`, and MCP clients, which
 * register themselves, for `/mcp` (ADR 0035).
 */

/** Where a sign-in starts, and where the consent form posts. */
export const AUTHORIZE_PATH = "/authorize";

/** Where the identity provider sends the browser back. */
export const CALLBACK_PATH = "/oauth/callback";

/** Dynamic client registration (RFC 7591), for MCP clients. */
const REGISTER_PATH = "/oauth/register";

/** What `flarefs login` reads to start a sign-in: the issuer, its client ID and the resource. */
export const LOGIN_PATH = "/v1/login";

/** Where a resource's metadata is (RFC 9728), with the resource's path after it. */
const RESOURCE_METADATA_PREFIX = "/.well-known/oauth-protected-resource";

/** How long an access token lasts: an hour, as revoking one doesn't wait for it (ADR 0034). */
const ACCESS_TOKEN_TTL_S = 60 * 60;

/** How long a Grant lasts unused: 30 days, renewed by each refresh. */
const GRANT_IDLE_TTL_S = 30 * 24 * 60 * 60;

/** How long a checked token is trusted without asking KV again. */
const TOKEN_CACHE_MS = 60_000;

/** The most checked tokens an isolate keeps, so a flood of them can't grow it without bound. */
const TOKEN_CACHE_LIMIT = 10_000;

/** The KV key holding the `flarefs` command line's client ID, which `/v1/login` hands out. */
const CLI_CLIENT_KEY = "flarefs:client:cli";

/**
 * The KV keys marking each client ID that is the command line's, one key
 * each, so two isolates making it at once leave both IDs working.
 */
const CLI_CLIENT_PREFIX = "flarefs:client:cli:";

/**
 * The KV keys recording who has signed in on a Device, one key per Device
 * and Principal (`flarefs:device:<device>:<user ID>`), so a Device's
 * Grants can be found, and two sign-ins at once can't lose each other's.
 */
const DEVICE_KEY_PREFIX = "flarefs:device:";

/** What a Grant's tokens carry, and its metadata records: who it's for, and which Device and Sessions are its. */
export interface GrantProps {
  /** The Principal: the provider's email, in lower case. */
  readonly email: string;
  /** For `flarefs login`'s Grants, the Device it signed in on. */
  readonly device: string | null;
  /**
   * A random ID of the Grant's own, which its Sessions carry, so revoking it
   * can close them. The library's Grant ID isn't known until it's stored.
   */
  readonly key: string;
}

/**
 * What the Grant itself keeps, encrypted: its tokens' props, and the
 * provider's refresh token, with which each refresh asks the provider
 * whether the user may still sign in. Its tokens never carry that.
 */
interface GrantState extends GrantProps {
  readonly upstream: string | null;
}

/**
 * A Grant's metadata, which KV keeps unencrypted, so the admin routes can
 * list Grants: its tokens' props, the provider's subject, for diagnostics,
 * and the sign-in that made it.
 */
interface GrantMetadata extends GrantProps {
  readonly subject: string;
  /**
   * Orders a Device's command line sign-ins: the time in milliseconds,
   * zero-padded, then a random ID, so two sign-ins at once agree which is
   * later, and only the earlier is replaced.
   */
  readonly signIn: string;
}

/** The resources the OAuth server issues tokens for. */
export interface Resources {
  /** Native clients' routes. */
  readonly native: string;
  /** The MCP server (ADR 0035). */
  readonly mcp: string;
}

/** The resources under `origin`. */
export function resourcesOf(origin: string): Resources {
  return { native: `${origin}/v1`, mcp: `${origin}/mcp` };
}

/** The OAuth server for each origin, made once an isolate. */
const servers = new Map<string, OAuthAuthorizationServer<Env>>();

/** The OAuth server for `config`. */
export function oauthServer(config: OAuthConfig): OAuthAuthorizationServer<Env> {
  let server = servers.get(config.origin);
  if (server === undefined) {
    const resources = resourcesOf(config.origin);
    server = new OAuthAuthorizationServer<Env>({
      issuer: config.origin,
      resources: [resources.native, resources.mcp],
      authorizeEndpoint: `${config.origin}${AUTHORIZE_PATH}`,
      clientRegistrationEndpoint: `${config.origin}${REGISTER_PATH}`,
      clientIdMetadataDocumentEnabled: true,
      accessTokenTTL: ACCESS_TOKEN_TTL_S,
      refreshTokenTTL: GRANT_IDLE_TTL_S,
      refreshTokenIdleTTL: GRANT_IDLE_TTL_S,
      scopesSupported: ["offline_access"],
      tokenExchangeCallback: ({ grantType, props, env }) => checkWithProvider(grantType, props, env, config),
      onError: ({ code, status, internal }) => {
        console.warn({ message: "refusing an OAuth request", code, status, category: internal.category, reason: internal.reason });
      },
    });
    servers.set(config.origin, server);
  }
  return server;
}

/**
 * Answers the OAuth server's routes on the API hostname: the sign-in and
 * consent page, the provider's callback, `flarefs login`'s discovery, the
 * resources' metadata, and the library's own (metadata, token, revocation
 * and registration).
 *
 * @returns the response, or `null` if the request is for none of them.
 */
export async function serveOAuth(request: Request, env: Env, ctx: ExecutionContext, config: OAuthConfig): Promise<Response | null> {
  const url = new URL(request.url);
  const server = oauthServer(config);
  const oauth = server.getOAuthApi(env);
  const resources = resourcesOf(config.origin);
  switch (url.pathname) {
    case AUTHORIZE_PATH:
      return request.method === "POST" ? decideConsent(request, oauth, config) : authorize(request, env, oauth, config);
    case CALLBACK_PATH:
      return callback(request, env, oauth, config);
    case LOGIN_PATH:
      return Response.json(
        { issuer: config.origin, client_id: await cliClientId(env, oauth, config), resource: resources.native },
        { headers: { "Cache-Control": "no-store" } },
      );
    case `${RESOURCE_METADATA_PREFIX}/v1`:
      return resourceMetadata(resources.native, config.origin);
    case `${RESOURCE_METADATA_PREFIX}/mcp`:
      return resourceMetadata(resources.mcp, config.origin);
    case "/.well-known/oauth-authorization-server":
    case "/oauth/token":
    case REGISTER_PATH:
      return server.fetch(request, env, ctx);
    default:
      return null;
  }
}

/** A resource's metadata (RFC 9728). */
function resourceMetadata(resource: string, issuer: string): Response {
  return Response.json(
    { resource, authorization_servers: [issuer], bearer_methods_supported: ["header"], resource_name: "FlareFS" },
    { headers: { "Cache-Control": "public, max-age=3600" } },
  );
}

/** The `WWW-Authenticate` challenge for a request to `resource` without a valid token, naming its metadata. */
export function challenge(origin: string, resource: "v1" | "mcp"): string {
  return `Bearer realm="flarefs", resource_metadata="${origin}${RESOURCE_METADATA_PREFIX}/${resource}"`;
}

/**
 * Starts a sign-in. The command line goes straight to the provider; any other
 * client is first shown the consent page, unless this browser has approved it.
 */
async function authorize(request: Request, env: Env, oauth: OAuthHelpers, config: OAuthConfig): Promise<Response> {
  let authRequest: AuthRequest;
  try {
    authRequest = await oauth.parseAuthRequest(request);
  } catch (err) {
    return refuseRequest(err);
  }
  const resources = resourcesOf(config.origin);
  const cli = await isCliClient(env, authRequest.clientId);
  // The command line's tokens are for native clients' routes, and every other
  // client's for MCP's, so an MCP token can't open a Session (ADR 0034).
  if (authRequest.resource !== (cli ? resources.native : resources.mcp)) {
    return redirect(authorizationErrorRedirect(authRequest, "invalid_target", "this client can't ask for that resource"));
  }
  let device: string | null = null;
  if (cli) {
    device = new URL(request.url).searchParams.get("device_id");
    if (device === null || !isDeviceId(device)) {
      return redirect(authorizationErrorRedirect(authRequest, "invalid_request", "the command line must give its device_id"));
    }
    return startSignIn(oauth, config, authRequest, device, new Headers());
  }
  if (await oauth.isConsentRemembered(request, authRequest, { secret: await consentSecret(config) })) {
    return startSignIn(oauth, config, authRequest, null, new Headers());
  }
  const description = await oauth.describeConsent(authRequest);
  const consent = await oauth.beginConsent(authRequest);
  return consentPage(
    {
      clientName: description.clientName,
      ...(description.clientDomain === undefined ? {} : { clientDomain: description.clientDomain }),
      redirectHost: description.redirectHost,
      redirectIsLoopback: description.redirectIsLoopback,
      handle: consent.handle,
      action: AUTHORIZE_PATH,
    },
    consent.headers,
  );
}

/** Takes the consent form's answer: on Allow, remembers it for this browser and starts the sign-in. */
async function decideConsent(request: Request, oauth: OAuthHelpers, config: OAuthConfig): Promise<Response> {
  let form: FormData;
  try {
    form = await request.formData();
  } catch {
    return errorPage("This sign-in can't go on", "The consent form wasn't sent as expected. Start the sign-in again from the app.", 400);
  }
  const handle = form.get("handle");
  if (typeof handle !== "string") {
    return errorPage("This sign-in can't go on", "The consent form wasn't sent as expected. Start the sign-in again from the app.", 400);
  }
  try {
    if (form.get("decision") !== "allow") {
      const denied = await oauth.denyConsent(request, handle);
      return new Response(null, { status: 302, headers: denied.headers });
    }
    const approved = await oauth.approveConsent(request, handle, { remember: { secret: await consentSecret(config) } });
    return await startSignIn(oauth, config, approved.request, null, approved.headers);
  } catch (err) {
    return refuseRequest(err);
  }
}

/** What the provider's callback needs back: the sign-in's secrets, and the Device, if the command line signed in. */
interface Pending extends SignInSecrets {
  readonly device: string | null;
}

/** Sends the browser to the provider, keeping what the callback needs with the request. */
async function startSignIn(
  oauth: OAuthHelpers,
  config: OAuthConfig,
  authRequest: AuthRequest,
  device: string | null,
  headers: Headers,
): Promise<Response> {
  const secrets = newSignIn();
  const pending: Pending = { ...secrets, device };
  const upstream = await oauth.beginUpstream(authRequest, { data: pending, headers });
  try {
    upstream.headers.set("Location", await signInUrl(config.provider, callbackUrl(config), upstream.state, secrets));
  } catch (err) {
    return refuseSignIn(err, authRequest);
  }
  upstream.headers.set("Cache-Control", "no-store");
  return new Response(null, { status: 302, headers: upstream.headers });
}

/**
 * Finishes a sign-in at the provider's callback: checks the ID token, then
 * records the Grant and sends the browser back to the client with its code.
 */
async function callback(request: Request, env: Env, oauth: OAuthHelpers, config: OAuthConfig): Promise<Response> {
  let resumed: Awaited<ReturnType<typeof oauth.finishUpstream>>;
  try {
    resumed = await oauth.finishUpstream(request);
  } catch (err) {
    return refuseRequest(err);
  }
  const { request: authRequest, headers } = resumed;
  const pending = readPending(resumed.data);
  const params = new URL(request.url).searchParams;
  const code = params.get("code");
  if (pending === null || params.has("error") || code === null) {
    console.warn({ message: "refusing a sign-in", reason: params.get("error") ?? "no-code", client: authRequest.clientId });
    return redirect(authorizationErrorRedirect(authRequest, "access_denied", "the identity provider didn't sign you in"), headers);
  }
  let identity;
  try {
    identity = await finishSignIn(config.provider, callbackUrl(config), code, pending);
  } catch (err) {
    return refuseSignIn(err, authRequest, headers);
  }
  const cli = pending.device !== null;
  const userId = userIdOf(identity.email);
  // A command line sign-in on a Device the Principal already uses keeps its
  // Grant's key, so the Sessions the replaced Grant opened can still be
  // closed by revoking the new one.
  const key = (pending.device === null ? null : await deviceGrantKey(oauth, userId, authRequest.clientId, pending.device)) ?? crypto.randomUUID();
  const signIn = `${String(Date.now()).padStart(15, "0")}-${crypto.randomUUID()}`;
  const props: GrantProps = { email: identity.email, device: pending.device, key };
  const metadata: GrantMetadata = { ...props, subject: identity.subject, signIn };
  const state: GrantState = { ...props, upstream: identity.refreshToken };
  const { redirectTo } = await oauth.completeAuthorization({
    request: authRequest,
    userId,
    metadata,
    scope: authRequest.scope,
    props: state,
    // The command line's client is shared by all of a user's Devices, so a
    // sign-in replaces only this Device's earlier Grant, below.
    ...(cli ? { revokeExistingGrants: false } : {}),
  });
  if (pending.device !== null) {
    await replaceDeviceGrants(env, oauth, userId, authRequest.clientId, pending.device, signIn, key);
  }
  console.log({ message: "signed in", principal: identity.email, client: authRequest.clientId, device: pending.device });
  return redirect(redirectTo, headers);
}

/**
 * Runs as each token is issued. A token never carries the provider's refresh
 * token. At a refresh, it asks the provider whether the user may still sign
 * in (ADR 0034). If the provider refuses, or can't answer, the refresh fails
 * and the Grant is kept: a refusal may only mean another refresh of the same
 * Grant rotated the provider's token first, which a retry then uses. A user
 * the provider really refuses gets no new token, so their Sessions end when
 * the last one expires, and the Grant when it goes unused.
 */
async function checkWithProvider(
  grantType: string,
  props: unknown,
  env: Env,
  config: OAuthConfig,
): Promise<{ newProps?: GrantState; accessTokenProps: GrantProps } | undefined> {
  const state = readState(props);
  if (state === null) {
    return undefined;
  }
  const forToken: GrantProps = { email: state.email, device: state.device, key: state.key };
  if (grantType !== "refresh_token" || state.upstream === null) {
    return { accessTokenProps: forToken };
  }
  const result = await recheck(config.provider, state.upstream);
  switch (result.kind) {
    case "current":
      return { newProps: { ...state, upstream: result.refreshToken }, accessTokenProps: forToken };
    case "revoked":
      // Not invalid_grant, which would make the library revoke the Grant.
      console.warn({ message: "the identity provider refused a refresh", principal: state.email, reason: result.reason });
      throw new OAuthError("access_denied", {
        description: "the identity provider refused to renew this sign-in; try again shortly, and sign in again if it's refused again",
      });
    case "unavailable":
      console.warn({ message: "couldn't ask the identity provider at a refresh", principal: state.email, reason: result.reason });
      throw new OAuthError("temporarily_unavailable", {
        description: "the identity provider couldn't be reached; try again shortly",
        statusCode: 503,
        headers: { "Retry-After": "30" },
      });
    default: {
      const unhandled: never = result;
      throw new Error(`unhandled recheck ${JSON.stringify(unhandled)}`);
    }
  }
}

/** Validates what a Grant keeps, as it comes back from storage. */
function readState(value: unknown): GrantState | null {
  const props = readMetadata(value);
  if (props === null || typeof value !== "object" || value === null) {
    return null;
  }
  const upstream: unknown = Reflect.get(value, "upstream") ?? null;
  return upstream === null || typeof upstream === "string" ? { ...props, upstream } : null;
}

/** The key of the Principal's latest command line Grant on `device`, if they have one. */
async function deviceGrantKey(oauth: OAuthHelpers, userId: string, client: string, device: string): Promise<string | null> {
  const mine = (await listGrants(oauth, userId))
    .map((g) => ({ client: g.clientId, meta: readSignIn(g.metadata) }))
    .filter((g) => g.client === client && g.meta?.device === device)
    .sort((a, b) => ((a.meta?.signIn ?? "") < (b.meta?.signIn ?? "") ? 1 : -1));
  return mine[0]?.meta?.key ?? null;
}

/**
 * Revokes the Principal's command line Grants on `device` from sign-ins
 * before `signIn`, and records that they've signed in there. Two sign-ins
 * at once agree which was earlier, so the later always keeps its Grant; if
 * the earlier stores its Grant after the later has replaced, both stay, and
 * the next sign-in on the Device replaces both.
 */
async function replaceDeviceGrants(
  env: Env,
  oauth: OAuthHelpers,
  userId: string,
  client: string,
  device: string,
  signIn: string,
  key: string,
): Promise<void> {
  const replaced = (await listGrants(oauth, userId))
    .map((grant) => ({ grant, meta: readSignIn(grant.metadata) }))
    .filter(({ grant, meta }) => grant.clientId === client && meta?.device === device && meta.signIn < signIn);
  // A Grant with another key comes from a sign-in at the same time as this
  // one, which found no Grant to take the key of. Nothing could reach its
  // Sessions once it's gone, so first every Volume refuses and closes them,
  // as revoking does. If a Volume fails, nothing has been revoked, and the
  // next sign-in tries again.
  const lost = replaced.flatMap(({ meta }) => (meta === null || meta.key === key ? [] : [meta.key]));
  if (lost.length > 0) {
    const volumes = parseVolumes(env.FLAREFS_VOLUMES);
    await Promise.all(volumes.map((v) => volumeObject(env, v).closeSessions(lost)));
  }
  for (const { grant } of replaced) {
    await oauth.revokeGrant(grant.id, userId);
  }
  const member = `${DEVICE_KEY_PREFIX}${device}:${userId}`;
  if ((await env.OAUTH_KV.get(member)) === null) {
    await env.OAUTH_KV.put(member, "1");
  }
}

/** The user IDs of everyone who has signed in on `device`. */
async function devicePrincipals(env: Env, device: string): Promise<string[]> {
  const prefix = `${DEVICE_KEY_PREFIX}${device}:`;
  const users: string[] = [];
  let cursor: string | undefined;
  for (;;) {
    const page = await env.OAUTH_KV.list(cursor === undefined ? { prefix } : { prefix, cursor });
    users.push(...page.keys.map((k) => k.name.slice(prefix.length)));
    if (page.list_complete) {
      return users;
    }
    cursor = page.cursor;
  }
}

/** A command line Grant's metadata with its sign-in's order, or `null`. A Grant without one sorts first. */
function readSignIn(value: unknown): (GrantProps & { readonly signIn: string }) | null {
  const props = readMetadata(value);
  if (props === null || typeof value !== "object" || value === null) {
    return null;
  }
  const signIn: unknown = Reflect.get(value, "signIn");
  return { ...props, signIn: typeof signIn === "string" ? signIn : "" };
}

/** Every Grant of `userId`, across the library's pages. */
async function listGrants(oauth: OAuthHelpers, userId: string): Promise<GrantSummary[]> {
  const grants: GrantSummary[] = [];
  let cursor: string | undefined;
  do {
    const page = await oauth.listUserGrants(userId, cursor === undefined ? {} : { cursor });
    grants.push(...page.items);
    cursor = page.cursor;
  } while (cursor !== undefined);
  return grants;
}

/** The provider's redirect back to the Worker. */
function callbackUrl(config: OAuthConfig): string {
  return `${config.origin}${CALLBACK_PATH}`;
}

/**
 * The library's user ID for a Principal. Its IDs can't hold `:`, which an
 * email rarely does but may, so it's percent-encoded.
 */
export function userIdOf(email: string): string {
  return encodeURIComponent(email);
}

/**
 * The `flarefs` command line's client ID, a public client with loopback
 * redirects, made the first time it's needed. Two isolates making it at once
 * each make one, and both stay the command line's ({@link isCliClient}),
 * though `/v1/login` hands out only the one stored last.
 */
async function cliClientId(env: Env, oauth: OAuthHelpers, config: OAuthConfig): Promise<string> {
  const stored = await env.OAUTH_KV.get(CLI_CLIENT_KEY);
  if (stored !== null && (await oauth.lookupClient(stored)) !== null) {
    return stored;
  }
  const client = await oauth.createClient({
    clientName: "FlareFS command line",
    redirectUris: ["http://127.0.0.1/callback"],
    tokenEndpointAuthMethod: "none",
    grantTypes: ["authorization_code", "refresh_token"],
    responseTypes: ["code"],
    clientUri: config.origin,
  });
  // Marked before it's handed out, so it's never taken for an MCP client.
  await env.OAUTH_KV.put(`${CLI_CLIENT_PREFIX}${client.clientId}`, "1");
  await env.OAUTH_KV.put(CLI_CLIENT_KEY, client.clientId);
  console.log({ message: "made the command line's OAuth client", client: client.clientId });
  return client.clientId;
}

/** The command line's client IDs this isolate has seen marked. A mark is never removed, so only these are kept. */
const cliClients = new Set<string>();

/** Whether `clientId` is one the Worker made for the command line, rather than one an MCP client registered. */
async function isCliClient(env: Env, clientId: string): Promise<boolean> {
  if (cliClients.has(clientId)) {
    return true;
  }
  if ((await env.OAUTH_KV.get(`${CLI_CLIENT_PREFIX}${clientId}`)) === null) {
    return false;
  }
  cliClients.add(clientId);
  return true;
}

/**
 * The key that signs the cookie remembering a browser's approvals: derived
 * from the provider's client secret, so it's as secret, and at least the 32
 * characters the library needs.
 */
async function consentSecret(config: OAuthConfig): Promise<string> {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(`flarefs-consent:${config.provider.clientSecret}`));
  return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, "0")).join("");
}

/** Answers a request the library refused: back to the client when that's safe, and otherwise with the error page. */
function refuseRequest(err: unknown): Response {
  if (err instanceof AuthorizationError) {
    if (err.redirectTo !== undefined) {
      return redirect(err.redirectTo);
    }
    return errorPage("This sign-in can't go on", `${err.description}. Start the sign-in again from the app.`, 400);
  }
  throw err;
}

/** Answers a sign-in the provider's side refused, sending the browser back to the client with the reason. */
function refuseSignIn(err: unknown, authRequest: AuthRequest, headers = new Headers()): Response {
  if (!(err instanceof SignInError)) {
    throw err;
  }
  console.warn({ message: "refusing a sign-in", reason: err.reason, client: authRequest.clientId, error: err.message });
  return redirect(authorizationErrorRedirect(authRequest, "access_denied", err.message), headers);
}

function redirect(location: string, headers = new Headers()): Response {
  const out = new Headers(headers);
  out.set("Location", location);
  out.set("Cache-Control", "no-store");
  return new Response(null, { status: 302, headers: out });
}

/** Validates what `startSignIn` kept, as storage is a trust boundary. */
function readPending(value: unknown): Pending | null {
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const verifier: unknown = Reflect.get(value, "verifier");
  const nonce: unknown = Reflect.get(value, "nonce");
  const device: unknown = Reflect.get(value, "device");
  if (typeof verifier !== "string" || typeof nonce !== "string" || (device !== null && (typeof device !== "string" || !isDeviceId(device)))) {
    return null;
  }
  return { verifier, nonce, device };
}

/** Validates a Grant's props or metadata, as they come back from storage. */
function readMetadata(value: unknown): GrantProps | null {
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const email: unknown = Reflect.get(value, "email");
  const device: unknown = Reflect.get(value, "device");
  const key: unknown = Reflect.get(value, "key");
  if (typeof email !== "string" || email === "" || typeof key !== "string" || (device !== null && typeof device !== "string")) {
    return null;
  }
  return { email, device, key };
}

/** A checked token, and until when it's trusted without asking KV. */
interface Checked {
  readonly principal: Principal | null;
  readonly until: number;
}

/** Checked tokens, by their SHA-256, for up to {@link TOKEN_CACHE_MS}. */
const checked = new Map<string, Checked>();

/**
 * Checks an OAuth access token for native clients' routes (ADR 0034). A
 * checked token, valid or not, is trusted for up to a minute, so a mount's
 * chunk requests don't each read KV; a revoked token works for at most that
 * long. A `fresh` check, for opening a Session, which outlives that minute,
 * always reads KV.
 *
 * @returns the Principal, with its Grant, Device and expiry, or `null` if the token isn't valid for `/v1`.
 */
export async function authenticateToken(token: string, env: Env, config: OAuthConfig, fresh = false): Promise<Principal | null> {
  const hash = await sha256(token);
  const now = Date.now();
  const hit = checked.get(hash);
  if (!fresh && hit !== undefined && hit.until > now) {
    return hit.principal;
  }
  const validated = await oauthServer(config).validateToken<unknown>(resourcesOf(config.origin).native, token, env);
  const props = validated === null ? null : readMetadata(validated.props);
  const principal: Principal | null =
    props === null || validated === null
      ? null
      : { name: props.email, grant: props.key, device: props.device, signedIn: true, expires: validated.expiresAt * 1000 };
  const until = Math.min(now + TOKEN_CACHE_MS, validated === null ? Infinity : validated.expiresAt * 1000);
  if (checked.size >= TOKEN_CACHE_LIMIT) {
    checked.clear();
  }
  checked.set(hash, { principal, until });
  return principal;
}

async function sha256(text: string): Promise<string> {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text));
  return btoa(String.fromCharCode(...new Uint8Array(digest)));
}

/** One Grant, as the admin routes list it. */
export interface GrantView {
  readonly id: string;
  readonly principal: string;
  readonly client: string;
  readonly device: string | null;
  readonly resource: string | null;
  /** Seconds since the epoch. */
  readonly created: number;
  readonly expires: number | null;
  /** The Grant's own key, which its Sessions carry. */
  readonly key: string;
}

/** What the admin routes need of the OAuth server: Grants listed and revoked. */
export interface GrantStore {
  /** A Principal's Grants. */
  byPrincipal(email: string): Promise<GrantView[]>;
  /** The Grants of everyone who has signed in on a Device, made there. */
  byDevice(device: string): Promise<GrantView[]>;
  /** Revokes one Grant. */
  revoke(grant: GrantView): Promise<void>;
}

/** The {@link GrantStore} of `config`'s OAuth server. */
export function grantStore(env: Env, config: OAuthConfig): GrantStore {
  const oauth = oauthServer(config).getOAuthApi(env);
  const view = (grant: GrantSummary): GrantView | null => {
    const meta = readMetadata(grant.metadata);
    if (meta === null) {
      return null;
    }
    return {
      id: grant.id,
      principal: meta.email,
      client: grant.clientId,
      device: meta.device,
      resource: typeof grant.resource === "string" ? grant.resource : null,
      created: grant.createdAt,
      expires: grant.expiresAt ?? null,
      key: meta.key,
    };
  };
  const byPrincipal = async (email: string): Promise<GrantView[]> =>
    (await listGrants(oauth, userIdOf(email))).map(view).filter((g): g is GrantView => g !== null);
  return {
    byPrincipal,
    byDevice: async (device) => {
      const users = await devicePrincipals(env, device);
      const grants = await Promise.all(users.map((u) => byPrincipal(decodeURIComponent(u))));
      return grants.flat().filter((g) => g.device === device);
    },
    revoke: (grant) => oauth.revokeGrant(grant.id, userIdOf(grant.principal)),
  };
}
