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
import { SignInError, finishSignIn, newSignIn, recheck, signInOrigin, signInUrl, type SignInSecrets } from "./oidc";
import { cleanClientName, consentPage, errorPage } from "./pages";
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

/**
 * How long an access token lasts: an hour, as revoking one doesn't wait for
 * it (ADR 0034). Tests shorten it with `FLAREFS_ACCESS_TOKEN_TTL`.
 */
const ACCESS_TOKEN_TTL_S = 60 * 60;

/** How long a Grant lasts unused: 30 days, renewed by each refresh. */
export const GRANT_IDLE_TTL_S = 30 * 24 * 60 * 60;

/**
 * How long a revoked Grant's marker is kept: a Grant's idle lifetime, which a
 * refresh that brings it back renews, and a day's margin.
 */
const REVOKED_TTL_S = GRANT_IDLE_TTL_S + 24 * 60 * 60;

/** How long a checked token is trusted without asking KV again. */
const TOKEN_CACHE_MS = 60_000;

/** The most checked tokens an isolate keeps, so a flood of them can't grow it without bound. */
const TOKEN_CACHE_LIMIT = 10_000;

/** Where the web hostname's sign-ins return, with the code for its OAuth client. */
export const WEB_CALLBACK_PATH = "/login/callback";

/**
 * The Worker's own clients (ADR 0034): the `flarefs` command line, and the
 * web app, whose side the Worker plays on the web hostname. Every other
 * client is an MCP client that registered itself.
 */
type FirstParty = "cli" | "web";

/**
 * The KV key holding each first-party client's ID (`flarefs:client:<kind>`),
 * and the prefix of the keys marking each ID that is that client's, one key
 * each, so two isolates making it at once leave both IDs working.
 */
function clientKey(kind: FirstParty): string {
  return `flarefs:client:${kind}`;
}

/**
 * The KV keys recording who has signed in on a Device, one key per Device
 * and Principal (`flarefs:device:<device>:<user ID>`), so a Device's
 * Grants can be found, and two sign-ins at once can't lose each other's.
 */
const DEVICE_KEY_PREFIX = "flarefs:device:";

/**
 * The prefix of the keys the library keeps Grants under:
 * `grant:<user ID>:<Grant ID>`. That isn't part of its API, so only
 * {@link grantKey} and {@link principalsWithGrants} rely on it, and a test
 * compares what they find with the library's own listing.
 */
const GRANT_KEY_PREFIX = "grant:";

/** The KV key the library keeps a Grant under. */
function grantKey(userId: string, grantId: string): string {
  return `${GRANT_KEY_PREFIX}${userId}:${grantId}`;
}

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

/** Whose client a Grant is: one of the Worker's own, or an MCP client. */
export type ClientKind = FirstParty | "mcp";

/** The resources the OAuth server issues tokens for. */
export interface Resources {
  /** Native clients' routes. */
  readonly native: string;
  /** The MCP server (ADR 0035). */
  readonly mcp: string;
  /** The web hostname's routes, named by its origin, or `null` if the web app is off. */
  readonly web: string | null;
}

/** The resources of `config`'s OAuth server. */
export function resourcesOf(config: OAuthConfig): Resources {
  return { native: `${config.origin}/v1`, mcp: `${config.origin}/mcp`, web: config.web ?? null };
}

/** The OAuth server for each origin and web origin, made once an isolate. */
const servers = new Map<string, OAuthAuthorizationServer<Env>>();

/** The OAuth server for `config`. */
export function oauthServer(config: OAuthConfig): OAuthAuthorizationServer<Env> {
  const ttl = config.accessTokenTtl ?? ACCESS_TOKEN_TTL_S;
  const id = `${config.origin} ${config.web ?? ""} ${String(ttl)}`;
  let server = servers.get(id);
  if (server === undefined) {
    const resources = resourcesOf(config);
    server = new OAuthAuthorizationServer<Env>({
      issuer: config.origin,
      resources: [resources.native, resources.mcp, ...(resources.web === null ? [] : [resources.web])],
      authorizeEndpoint: `${config.origin}${AUTHORIZE_PATH}`,
      clientRegistrationEndpoint: `${config.origin}${REGISTER_PATH}`,
      clientIdMetadataDocumentEnabled: true,
      accessTokenTTL: ttl,
      refreshTokenTTL: GRANT_IDLE_TTL_S,
      refreshTokenIdleTTL: GRANT_IDLE_TTL_S,
      scopesSupported: ["offline_access"],
      tokenExchangeCallback: ({ grantType, props, env, userId, grantId }) => checkWithProvider(grantType, props, env, config, { userId, grantId }),
      onError: ({ code, status, internal }) => {
        console.warn({ message: "refusing an OAuth request", code, status, category: internal.category, reason: internal.reason });
      },
    });
    servers.set(id, server);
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
  const resources = resourcesOf(config);
  switch (url.pathname) {
    case AUTHORIZE_PATH:
      return request.method === "POST" ? decideConsent(request, oauth, config) : authorize(request, env, oauth, config);
    case CALLBACK_PATH:
      return callback(request, env, oauth, config);
    case LOGIN_PATH:
      return Response.json(
        { issuer: config.origin, client_id: await firstPartyClientId(env, oauth, config, "cli"), resource: resources.native },
        { headers: { "Cache-Control": "no-store" } },
      );
    case `${RESOURCE_METADATA_PREFIX}/v1`:
      return resourceMetadata(resources.native, config.origin);
    case `${RESOURCE_METADATA_PREFIX}/mcp`:
      return resourceMetadata(resources.mcp, config.origin);
    case "/oauth/token":
      return tokenEndpoint(server, request, env, ctx);
    case "/.well-known/oauth-authorization-server":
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
 * Sends a form to the OAuth server's token endpoint, as a client would, but
 * within the Worker: the web hostname's side of the web app exchanges its
 * codes, refreshes and revokes its tokens this way.
 */
export function requestTokens(env: Env, ctx: ExecutionContext, config: OAuthConfig, form: URLSearchParams): Promise<Response> {
  const request = new Request(`${config.origin}/oauth/token`, {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: form,
  });
  return tokenEndpoint(oauthServer(config), request, env, ctx);
}

/**
 * Passes a request to the library's token endpoint. A revocation (RFC 7009)
 * of a Grant's refresh token, by the Grant's own client, also marks the
 * Grant revoked (see {@link revokedKey}), so a refresh in flight can't bring
 * it back. A public client proves nothing but its ID, which the refresh
 * token's holder knows anyway, so its Grant is marked first, as
 * {@link revokeGrant} does. Any other client is authenticated by the
 * library, so its Grant is marked once the library has accepted the
 * revocation: a wrong secret marks nothing. That's whether or not the Grant
 * is still gone, so one a refresh in flight brought back meanwhile is
 * refused all the same.
 *
 * Each Volume also records the Grant's key, as revoking it from the admin
 * routes does, closing its Sessions and refusing uploads with their Chunk
 * passes (ADR 0046), which the Worker takes without reading KV. A public
 * client's Volumes record it first, so a failure leaves the Grant in place
 * for the client to try again.
 */
async function tokenEndpoint(server: OAuthAuthorizationServer<Env>, request: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
  const revoking = await revocationOf(server, request, env);
  if (revoking?.publicClient === true) {
    await markRevoked(env, revoking.userId, revoking.grantId);
    await closeRevokedSessions(env, revoking.key);
  }
  const response = await server.fetch(request, env, ctx);
  if (revoking?.publicClient === false && response.ok) {
    await markRevoked(env, revoking.userId, revoking.grantId);
    await closeRevokedSessions(env, revoking.key);
  }
  return response;
}

/** Has every Volume record a revoked Grant's key, if it has one, and close the Sessions it opened. */
async function closeRevokedSessions(env: Env, key: string | null): Promise<void> {
  if (key === null) {
    return;
  }
  await Promise.all(parseVolumes(env.FLAREFS_VOLUMES).map((v) => volumeObject(env, v).closeSessions([key])));
}

/** A revocation of a Grant's own refresh token, by its own client. */
interface Revocation {
  readonly userId: string;
  readonly grantId: string;
  /** Whether the request is from a public client, sending only its ID. */
  readonly publicClient: boolean;
  /** The Grant's own key, which its Sessions carry, or `null` if its metadata has none. */
  readonly key: string | null;
}

/**
 * The Grant `request` revokes with its refresh token, current or previous,
 * if it's one, naming the Grant's own client. A token that merely names a
 * Grant, or another client, revokes nothing, as the library checks too.
 */
async function revocationOf(server: OAuthAuthorizationServer<Env>, request: Request, env: Env): Promise<Revocation | null> {
  // The library's own tests for a form, and for a revocation.
  const type = (request.headers.get("Content-Type") ?? "").split(";")[0]?.trim().toLowerCase();
  if (request.method !== "POST" || type !== "application/x-www-form-urlencoded") {
    return null;
  }
  const form = new URLSearchParams(await request.clone().text());
  const token = form.get("token");
  if (form.get("grant_type") || token === null || token === "") {
    return null;
  }
  const parts = token.split(":");
  if (parts.length !== 3) {
    return null;
  }
  const [userId = "", grantId = ""] = parts;
  const grant: unknown = await env.OAUTH_KV.get(grantKey(userId, grantId), "json");
  if (typeof grant !== "object" || grant === null) {
    return null;
  }
  // The library keys a refresh token by the hex SHA-256 of the whole token.
  const id = await sha256Hex(token);
  const clientId: unknown = Reflect.get(grant, "clientId");
  if (
    (Reflect.get(grant, "refreshTokenId") !== id && Reflect.get(grant, "previousRefreshTokenId") !== id) ||
    typeof clientId !== "string" ||
    clientIdOf(request, form) !== clientId
  ) {
    return null;
  }
  const bare =
    request.headers.get("Authorization") === null && !form.get("client_secret") && !form.get("client_assertion") && !form.get("client_assertion_type");
  const client = bare ? await server.getOAuthApi(env).lookupClient(clientId) : null;
  const key = readMetadata(Reflect.get(grant, "metadata"))?.key ?? null;
  return { userId, grantId, publicClient: client?.tokenEndpointAuthMethod === "none", key };
}

/**
 * The client ID a token endpoint request names, read as the library reads
 * it: from HTTP Basic credentials, else the form's `client_id`, else the
 * issuer of its client assertion. It's only a claim: the library
 * authenticates the client, and {@link tokenEndpoint} marks a Grant for a
 * client that proves more than its ID only once the library has accepted it.
 *
 * @returns the client ID, or `null` if the request names none.
 */
function clientIdOf(request: Request, form: URLSearchParams): string | null {
  const header = request.headers.get("Authorization");
  const basic = header === null ? null : /^basic[ \t]+(\S+)\s*$/i.exec(header);
  if (header !== null && basic === null) {
    return null;
  }
  if (basic?.[1] !== undefined) {
    try {
      const credentials = atob(basic[1]);
      const at = credentials.indexOf(":");
      return at === -1 ? null : decodeURIComponent(credentials.slice(0, at).replace(/\+/g, " "));
    } catch {
      return null;
    }
  }
  const named = form.get("client_id");
  if (named !== null && named !== "") {
    return named;
  }
  return assertionIssuer(form.get("client_assertion"));
}

/** The `iss` claim of a client assertion, a JWT, read without verifying it, or `null` if it has none. */
function assertionIssuer(assertion: string | null): string | null {
  const payload = assertion?.split(".")[1];
  if (payload === undefined) {
    return null;
  }
  try {
    const claims: unknown = JSON.parse(atob(payload.replace(/-/g, "+").replace(/_/g, "/")));
    const iss: unknown = typeof claims === "object" && claims !== null ? Reflect.get(claims, "iss") : undefined;
    return typeof iss === "string" && iss !== "" ? iss : null;
  } catch {
    return null;
  }
}

/**
 * The KV key of a revoked Grant's marker. A refresh that was waiting on the
 * identity provider when its Grant was revoked writes the Grant back, as the
 * library doesn't check that it's still there (#344), and so does a sign-in's
 * code exchange; the marker lets {@link checkWithProvider} refuse the Grant
 * any further token.
 */
function revokedKey(userId: string, grantId: string): string {
  return `flarefs:revoked:${userId}:${grantId}`;
}

/** Records that a Grant was revoked, for as long as a Grant brought back could live. */
async function markRevoked(env: Env, userId: string, grantId: string): Promise<void> {
  await env.OAUTH_KV.put(revokedKey(userId, grantId), "1", { expirationTtl: REVOKED_TTL_S });
}

/**
 * Revokes a Grant, marking it first, so a refresh in flight that brings it
 * back is refused at the next refresh (see {@link revokedKey}).
 */
async function revokeGrant(env: Env, oauth: OAuthHelpers, grantId: string, userId: string): Promise<void> {
  await markRevoked(env, userId, grantId);
  await oauth.revokeGrant(grantId, userId);
}

/**
 * Starts a sign-in. The Worker's own clients go straight to the provider; any
 * other client is first shown the consent page, unless this browser has
 * approved it.
 */
async function authorize(request: Request, env: Env, oauth: OAuthHelpers, config: OAuthConfig): Promise<Response> {
  let authRequest: AuthRequest;
  try {
    authRequest = await oauth.parseAuthRequest(request);
  } catch (err) {
    return refuseRequest(err);
  }
  const resources = resourcesOf(config);
  const kind = await clientKindOf(env, authRequest.clientId);
  // The command line's tokens are for native clients' routes, the web app's
  // for the web hostname's, and every other client's for MCP's, so an MCP
  // token can't open a Session (ADR 0034).
  const resource = kind === "cli" ? resources.native : kind === "web" ? resources.web : resources.mcp;
  if (resource === null || authRequest.resource !== resource) {
    return redirect(authorizationErrorRedirect(authRequest, "invalid_target", "this client can't ask for that resource"));
  }
  if (kind === "cli") {
    const device = new URL(request.url).searchParams.get("device_id");
    if (device === null || !isDeviceId(device)) {
      return redirect(authorizationErrorRedirect(authRequest, "invalid_request", "the command line must give its device_id"));
    }
    return startSignIn(oauth, config, authRequest, device, new Headers());
  }
  if (kind === "web") {
    return startSignIn(oauth, config, authRequest, null, new Headers());
  }
  if (await oauth.isConsentRemembered(request, authRequest, { secret: await consentSecret(config) })) {
    return startSignIn(oauth, config, authRequest, null, new Headers());
  }
  let provider: string;
  try {
    provider = await signInOrigin(config.provider);
  } catch (err) {
    return refuseSignIn(err, authRequest);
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
      onward: [provider, authRequest.redirectUri],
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
  // The Worker's own clients are shared by all of a user's Devices and
  // browsers, so a sign-in through one keeps the user's other Grants.
  const firstParty = (await clientKindOf(env, authRequest.clientId)) !== "mcp";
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
    // A command line sign-in replaces only this Device's earlier Grant, below.
    ...(firstParty ? { revokeExistingGrants: false } : {}),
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
 *
 * Last, any token is refused with `invalid_grant`, which makes the library
 * revoke the Grant again, if the Grant has been revoked: a refresh, or the
 * code exchange that finishes a sign-in, was in flight then and brought it
 * back (see {@link revokedKey}). It's checked after asking the provider, the
 * slow part, so a revocation made meanwhile is seen.
 */
async function checkWithProvider(
  grantType: string,
  props: unknown,
  env: Env,
  config: OAuthConfig,
  grant: { readonly userId: string; readonly grantId: string },
): Promise<{ newProps?: GrantState; accessTokenProps: GrantProps } | undefined> {
  const state = readState(props);
  const held = state?.upstream ?? null;
  const upstream = grantType !== "refresh_token" || state === null || held === null ? null : await renewUpstream(config, state.email, held);
  if ((await env.OAUTH_KV.get(revokedKey(grant.userId, grant.grantId))) !== null) {
    console.warn({ message: "refusing tokens for a revoked Grant", principal: state?.email ?? null, grantType });
    throw new OAuthError("invalid_grant", { description: "this sign-in was revoked; sign in again" });
  }
  if (state === null) {
    return undefined;
  }
  return upstream === null ? { accessTokenProps: forToken(state) } : { newProps: { ...state, upstream }, accessTokenProps: forToken(state) };
}

/** What an access token carries of a Grant's state: never the provider's refresh token. */
function forToken(state: GrantState): GrantProps {
  return { email: state.email, device: state.device, key: state.key };
}

/**
 * Asks the provider whether the user may still sign in, with its refresh
 * token `upstream`.
 *
 * @returns the provider's rotated refresh token.
 * @throws OAuthError if the provider refuses or can't answer.
 */
async function renewUpstream(config: OAuthConfig, email: string, upstream: string): Promise<string> {
  const result = await recheck(config.provider, upstream);
  switch (result.kind) {
    case "current":
      return result.refreshToken;
    case "revoked":
      // Not invalid_grant, which would make the library revoke the Grant.
      console.warn({ message: "the identity provider refused a refresh", principal: email, reason: result.reason });
      throw new OAuthError("access_denied", {
        description: "the identity provider refused to renew this sign-in; try again shortly, and sign in again if it's refused again",
      });
    case "unavailable":
      console.warn({ message: "couldn't ask the identity provider at a refresh", principal: email, reason: result.reason });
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
    await revokeGrant(env, oauth, grant.id, userId);
  }
  const member = `${DEVICE_KEY_PREFIX}${device}:${userId}`;
  if ((await env.OAUTH_KV.get(member)) === null) {
    await env.OAUTH_KV.put(member, "1");
  }
}

/** The user IDs of everyone who has signed in on `device`. */
function devicePrincipals(env: Env, device: string): Promise<string[]> {
  return keysAfter(env, `${DEVICE_KEY_PREFIX}${device}:`);
}

/**
 * Everyone who has a Grant, with how many, sorted by email. It lists the
 * Grants' keys, up to 1,000 a list, and reads none of the Grants.
 */
async function principalsWithGrants(env: Env): Promise<PrincipalGrants[]> {
  const counts = new Map<string, number>();
  for (const key of await keysAfter(env, GRANT_KEY_PREFIX)) {
    // Neither ID holds a colon: see userIdOf.
    const userId = key.slice(0, key.indexOf(":"));
    counts.set(userId, (counts.get(userId) ?? 0) + 1);
  }
  return [...counts]
    .map(([userId, grants]) => ({ principal: decodeURIComponent(userId), grants }))
    .sort((a, b) => (a.principal < b.principal ? -1 : 1));
}

/** What follows `prefix` in the name of each KV key that starts with it. */
async function keysAfter(env: Env, prefix: string): Promise<string[]> {
  const names: string[] = [];
  let cursor: string | undefined;
  for (;;) {
    const page = await env.OAUTH_KV.list(cursor === undefined ? { prefix } : { prefix, cursor });
    names.push(...page.keys.map((k) => k.name.slice(prefix.length)));
    // Not whether the page has keys: an empty one can have more after it.
    if (page.list_complete) {
      return names;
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

/** How each first-party client is registered: a public client, as neither keeps a secret it could be asked for. */
function firstPartyInfo(config: OAuthConfig, kind: FirstParty): { readonly name: string; readonly redirect: string } | null {
  switch (kind) {
    case "cli":
      return { name: "FlareFS command line", redirect: "http://127.0.0.1/callback" };
    case "web":
      return config.web === undefined ? null : { name: "FlareFS web app", redirect: `${config.web}${WEB_CALLBACK_PATH}` };
    default: {
      const unhandled: never = kind;
      throw new Error(`unhandled client ${String(unhandled)}`);
    }
  }
}

/**
 * A first-party client's ID: the command line's, which `/v1/login` hands
 * out, with loopback redirects, or the web app's, which returns to the web
 * hostname. It's made the first time it's needed, and again if the web
 * hostname has moved. Two isolates making it at once each make one, and both
 * stay that client's ({@link clientKindOf}), though only the one stored last
 * is used.
 *
 * @throws Error for the web app's client when the web app is off.
 */
export async function firstPartyClientId(env: Env, oauth: OAuthHelpers, config: OAuthConfig, kind: FirstParty): Promise<string> {
  const info = firstPartyInfo(config, kind);
  if (info === null) {
    throw new Error(`no ${kind} client: the web app is off`);
  }
  const stored = await env.OAUTH_KV.get(clientKey(kind));
  if (stored !== null && (await oauth.lookupClient(stored))?.redirectUris.includes(info.redirect) === true) {
    return stored;
  }
  const client = await oauth.createClient({
    clientName: info.name,
    redirectUris: [info.redirect],
    tokenEndpointAuthMethod: "none",
    grantTypes: ["authorization_code", "refresh_token"],
    responseTypes: ["code"],
    clientUri: config.origin,
  });
  // Marked before it's used, so it's never taken for an MCP client.
  await env.OAUTH_KV.put(`${clientKey(kind)}:${client.clientId}`, "1");
  await env.OAUTH_KV.put(clientKey(kind), client.clientId);
  console.log({ message: "made a first-party OAuth client", kind, client: client.clientId });
  return client.clientId;
}

/** The first-party client IDs this isolate has seen marked. A mark is never removed, so only these are kept. */
const firstPartyClients = new Map<string, FirstParty>();

/** Which of the Worker's own clients `clientId` is, or `"mcp"` for one an MCP client registered. */
async function clientKindOf(env: Env, clientId: string): Promise<ClientKind> {
  const seen = firstPartyClients.get(clientId);
  if (seen !== undefined) {
    return seen;
  }
  for (const kind of ["cli", "web"] as const) {
    if ((await env.OAUTH_KV.get(`${clientKey(kind)}:${clientId}`)) !== null) {
      firstPartyClients.set(clientId, kind);
      return kind;
    }
  }
  return "mcp";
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
 * Checks an OAuth access token for `resource` (ADR 0034): native clients'
 * routes unless it says otherwise. A checked token, valid or not, is trusted
 * for up to a minute, so a mount's chunk requests don't each read KV; a
 * revoked token works for at most that long. A `fresh` check, for opening a
 * Session, which outlives that minute, always reads KV.
 *
 * @returns the Principal, with its Grant, Device and expiry, or `null` if the token isn't valid for `resource`.
 */
export async function authenticateToken(
  token: string,
  env: Env,
  config: OAuthConfig,
  fresh = false,
  resource: string = resourcesOf(config).native,
): Promise<Principal | null> {
  const hash = `${resource} ${await sha256(token)}`;
  const now = Date.now();
  const hit = checked.get(hash);
  if (!fresh && hit !== undefined && hit.until > now) {
    return hit.principal;
  }
  const validated = await oauthServer(config).validateToken<unknown>(resource, token, env);
  const props = validated === null ? null : readMetadata(validated.props);
  const principal: Principal | null =
    props === null || validated === null
      ? null
      : {
          name: props.email,
          grant: props.key,
          device: props.device,
          expires: validated.expiresAt * 1000,
          client: validated.clientId,
        };
  const until = Math.min(now + TOKEN_CACHE_MS, validated === null ? Infinity : validated.expiresAt * 1000);
  if (checked.size >= TOKEN_CACHE_LIMIT) {
    checked.clear();
  }
  checked.set(hash, { principal, until });
  return principal;
}

/** The hex SHA-256 of `text`, as the library names tokens by. */
async function sha256Hex(text: string): Promise<string> {
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text)));
  return Array.from(digest, (b) => b.toString(16).padStart(2, "0")).join("");
}

async function sha256(text: string): Promise<string> {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text));
  return btoa(String.fromCharCode(...new Uint8Array(digest)));
}

/**
 * The kind of client a Grant for `resource` is, as {@link authorize} signs
 * each in only for its own kind's: see {@link resourcesOf}. It goes by the
 * path, so a Grant from before a hostname moved still says its kind.
 *
 * @returns the kind, or `null` for a Grant that names no such resource.
 */
function kindForResource(resource: string | null): ClientKind | null {
  const path = resource === null ? null : (URL.parse(resource)?.pathname ?? null);
  switch (path) {
    case "/v1":
      return "cli";
    case "/mcp":
      return "mcp";
    case "/":
      return "web";
    case null:
    default:
      return null;
  }
}

/**
 * The web address that identifies a client (a client ID metadata document),
 * or `null` for one that's registered. The library takes no other URL, and
 * the IDs it makes up aren't URLs.
 */
function clientUrlOf(clientId: string): string | null {
  const url = URL.parse(clientId);
  return url?.protocol === "https:" ? url.href : null;
}

/** One Grant, as the admin routes list it. */
export interface GrantView {
  readonly id: string;
  readonly principal: string;
  readonly client: string;
  /** What its client is, which the client can't choose, or `null` if the Grant doesn't tell. */
  readonly kind: ClientKind | null;
  /** The web address that identifies an MCP client, or `null` for one that registered itself, and for other kinds. */
  readonly clientUrl: string | null;
  /** The host an MCP client's sign-in was sent back to, which the library checked against its redirect URIs. `null` for other kinds. */
  readonly redirectHost: string | null;
  readonly device: string | null;
  readonly resource: string | null;
  /** Seconds since the epoch. */
  readonly created: number;
  readonly expires: number | null;
  /** The Grant's own key, which its Sessions carry. */
  readonly key: string;
}

/** A Principal who has a Grant, as the admin routes list everyone. */
export interface PrincipalGrants {
  readonly principal: string;
  /** How many Grants they have. */
  readonly grants: number;
}

/** What the admin routes need of the OAuth server: Grants listed and revoked. */
export interface GrantStore {
  /** Everyone who has a Grant, sorted by email. */
  principals(): Promise<PrincipalGrants[]>;
  /** A Principal's Grants. */
  byPrincipal(email: string): Promise<GrantView[]>;
  /** The Grants of everyone who has signed in on a Device, made there. */
  byDevice(device: string): Promise<GrantView[]>;
  /**
   * The names that the MCP clients of `grants` registered, by client ID,
   * made safe to show. A client chooses its name, and can choose any. One
   * that gave none, whose record has gone or can't be read, or that's
   * identified by a web address isn't in it.
   */
  clientNames(grants: readonly GrantView[]): Promise<ReadonlyMap<string, string>>;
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
    const resource = typeof grant.resource === "string" ? grant.resource : null;
    const kind = kindForResource(resource);
    return {
      id: grant.id,
      principal: meta.email,
      client: grant.clientId,
      kind,
      clientUrl: kind === "mcp" ? clientUrlOf(grant.clientId) : null,
      redirectHost: kind === "mcp" && grant.redirectUri !== undefined ? (URL.parse(grant.redirectUri)?.hostname ?? null) : null,
      device: meta.device,
      resource,
      created: grant.createdAt,
      expires: grant.expiresAt ?? null,
      key: meta.key,
    };
  };
  const byPrincipal = async (email: string): Promise<GrantView[]> =>
    (await listGrants(oauth, userIdOf(email))).map(view).filter((g): g is GrantView => g !== null);
  return {
    principals: () => principalsWithGrants(env),
    byPrincipal,
    byDevice: async (device) => {
      const users = await devicePrincipals(env, device);
      const grants = await Promise.all(users.map((u) => byPrincipal(decodeURIComponent(u))));
      return grants.flat().filter((g) => g.device === device);
    },
    clientNames: async (grants) => {
      // Looking up a client identified by a web address would fetch from its site, and write to KV.
      const registered = new Set(grants.filter((g) => g.kind === "mcp" && g.clientUrl === null).map((g) => g.client));
      const names = new Map<string, string>();
      let failed = 0;
      await Promise.all(
        [...registered].map(async (id) => {
          try {
            const name = cleanClientName((await oauth.lookupClient(id))?.clientName ?? "");
            if (name !== null) {
              names.set(id, name);
            }
          } catch {
            // As past the 1,000 KV calls one request may make. The Grants matter more than their clients' names.
            failed++;
          }
        }),
      );
      if (failed > 0) {
        console.warn({ message: "couldn't read MCP clients' names", failed });
      }
      return names;
    },
    revoke: (grant) => revokeGrant(env, oauth, grant.id, userIdOf(grant.principal)),
  };
}
