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
import { backToAppPage, commandLinePage, consentPage, errorPage, signInNextPage } from "./pages";
import { isDeviceId } from "./volume/devices";
import { volumeObject } from "./volumes";

/**
 * The Worker's own OAuth server (ADR 0034). Users sign in through the one
 * identity provider the deployment names; the Worker issues the tokens,
 * built on `@cloudflare/workers-oauth-provider`, which keeps them hashed in
 * Workers KV. Native clients get tokens for `/v1`, and MCP clients, which
 * register themselves, for `/mcp` (ADR 0035).
 */

/** Where a sign-in starts, and where the forms of the pages it shows post. */
export const AUTHORIZE_PATH = "/authorize";

/** The page that a form's yes leads to, which goes on to the identity provider. */
const NEXT_PATH = "/oauth/continue";

/** The page that the consent page's no leads to, which goes back to the app. */
const BACK_PATH = "/oauth/back";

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
  /**
   * {@link GrantMetadata.signIn}, which the code exchange needs to replace
   * the Device's earlier Grants, as it isn't given the metadata. `null` for a
   * Grant from before it was kept here.
   */
  readonly signIn: string | null;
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
      tokenExchangeCallback: async ({ grantType, props, env, clientId, userId, grantId }) => {
        const issued = await checkWithProvider(grantType, props, env, config, { userId, grantId });
        await finishDeviceSignIn(grantType, props, env, config, { userId, clientId });
        return issued;
      },
      onError: ({ code, status, internal }) => {
        console.warn({ message: "refusing an OAuth request", code, status, category: internal.category, reason: internal.reason });
      },
    });
    servers.set(id, server);
  }
  return server;
}

/**
 * Answers the OAuth server's routes on the API hostname: the sign-in and its
 * pages, the provider's callback, `flarefs login`'s discovery, the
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
      return request.method === "POST" ? decide(request, env, oauth, config) : authorize(request, env, oauth, config);
    case NEXT_PATH:
      return goOn(request, config);
    case BACK_PATH:
      return goBack(request, config);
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
 * for the client to try again. For the command line, that goes for all the
 * user's command line Grants on its Device, which end together.
 */
async function tokenEndpoint(server: OAuthAuthorizationServer<Env>, request: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
  const revoking = await revocationOf(server, request, env);
  if (revoking?.publicClient === true) {
    const oauth = server.getOAuthApi(env);
    await markRevoked(env, revoking.userId, revoking.grantId);
    const others = await othersOnDevice(oauth, revoking);
    await closeRevokedSessions(env, [revoking.key, ...others.map((other) => other.key)]);
    for (const other of others) {
      await revokeGrant(env, oauth, other.id, revoking.userId);
    }
  }
  const response = await server.fetch(request, env, ctx);
  if (revoking?.publicClient === false && response.ok) {
    await markRevoked(env, revoking.userId, revoking.grantId);
    await closeRevokedSessions(env, [revoking.key]);
  }
  return response;
}

/**
 * The user's other command line Grants on a revoked one's Device, those
 * still to be exchanged included, whatever their keys. None for a Grant
 * without a Device, which isn't the command line's.
 */
async function othersOnDevice(oauth: OAuthHelpers, revoked: Revocation): Promise<{ readonly id: string; readonly key: string }[]> {
  if (revoked.device === null) {
    return [];
  }
  return (await listGrants(oauth, revoked.userId)).flatMap(({ id, metadata }) => {
    const meta = readMetadata(metadata);
    return id !== revoked.grantId && meta?.device === revoked.device ? [{ id, key: meta.key }] : [];
  });
}

/** Has every Volume record revoked Grants' keys, leaving out `null` for a Grant without one, and close the Sessions they opened. */
async function closeRevokedSessions(env: Env, grantKeys: readonly (string | null)[]): Promise<void> {
  const keys = grantKeys.filter((key) => key !== null);
  if (keys.length === 0) {
    return;
  }
  await Promise.all(parseVolumes(env.FLAREFS_VOLUMES).map((v) => volumeObject(env, v).closeSessions(keys)));
}

/** A revocation of a Grant's own refresh token, by its own client. */
interface Revocation {
  readonly userId: string;
  readonly grantId: string;
  /** Whether the request is from a public client, sending only its ID. */
  readonly publicClient: boolean;
  /** The Grant's own key, which its Sessions carry, or `null` if its metadata has none. */
  readonly key: string | null;
  /** The Device, for a command line Grant. */
  readonly device: string | null;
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
  const grant: unknown = await env.OAUTH_KV.get(`grant:${userId}:${grantId}`, "json");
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
  const meta = readMetadata(Reflect.get(grant, "metadata"));
  return { userId, grantId, publicClient: client?.tokenEndpointAuthMethod === "none", key: meta?.key ?? null, device: meta?.device ?? null };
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
 * Starts a sign-in. The web app goes straight to the provider. The command
 * line is first shown its page, at every sign-in, and any other client the
 * consent page, unless this browser has approved it.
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
  if (kind === "web") {
    return startSignIn(oauth, config, authRequest, null, new Headers());
  }
  const device = kind === "cli" ? new URL(request.url).searchParams.get("device_id") : null;
  if (kind === "cli") {
    if (device === null || !isDeviceId(device)) {
      return redirect(authorizationErrorRedirect(authRequest, "invalid_request", "the command line must give its device_id"));
    }
  } else if (await oauth.isConsentRemembered(request, authRequest, { secret: await consentSecret(config) })) {
    return startSignIn(oauth, config, authRequest, null, new Headers());
  }
  try {
    // Before asking, so nobody's asked about a sign-in that can't start.
    await signInOrigin(config.provider);
  } catch (err) {
    return refuseSignIn(err, authRequest);
  }
  if (device !== null) {
    const { handle, headers } = await oauth.beginConsent(authRequest);
    return commandLinePage({ device, handle, action: AUTHORIZE_PATH, redirectUri: authRequest.redirectUri }, headers);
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

/**
 * Takes the answer to the form of the consent page or of the command line's
 * page. An answer to the consent page that redirects back to the app goes by
 * way of a page that says so. The command line takes its answer at a loopback
 * address, so that goes there at once.
 */
async function decide(request: Request, env: Env, oauth: OAuthHelpers, config: OAuthConfig): Promise<Response> {
  let form: FormData;
  try {
    form = await request.formData();
  } catch {
    return refuseForm("app");
  }
  const answer = await answerForm(request, form, env, oauth, config);
  return answer.status === 302 && !form.has("device_id") ? showBack(config, answer) : answer;
}

/**
 * Answers a page's form, and on Allow or Continue starts the sign-in. A 302
 * goes back to the client, at the redirect URI the library checked. Only the
 * command line's form has a Device ID, and only the consent page's answer is
 * remembered for this browser. The form says which it is, as the library gives
 * the request back only once it has the answer, and the client is then checked
 * against it.
 */
async function answerForm(request: Request, form: FormData, env: Env, oauth: OAuthHelpers, config: OAuthConfig): Promise<Response> {
  const handle = form.get("handle");
  const device = form.get("device_id");
  const from = device === null ? "app" : "command line";
  if (typeof handle !== "string" || (device !== null && (typeof device !== "string" || !isDeviceId(device)))) {
    return refuseForm(from);
  }
  try {
    if (form.get("decision") !== "allow") {
      const denied = await oauth.denyConsent(request, handle);
      return new Response(null, { status: 302, headers: denied.headers });
    }
    const approved = await oauth.approveConsent(request, handle, device === null ? { remember: { secret: await consentSecret(config) } } : {});
    if (((await clientKindOf(env, approved.request.clientId)) === "cli") !== (device !== null)) {
      return refuseForm(from);
    }
    return await showSignIn(oauth, config, approved.request, device, approved.headers);
  } catch (err) {
    return refuseRequest(err, from);
  }
}

/** Where someone starts a sign-in again. */
type StartedFrom = "app" | "command line" | "app or the command line";

/** Answers a form that isn't one of the Worker's own pages' as they sent it. */
function refuseForm(from: StartedFrom): Response {
  return errorPage("This sign-in can't go on", `The form wasn't sent as expected. Start the sign-in again from the ${from}.`, 400);
}

/** What the provider's callback needs back: the sign-in's secrets, and the Device, if the command line signed in. */
interface Pending extends SignInSecrets {
  readonly device: string | null;
}

/** A sign-in that's ready to go on to the provider, at `url`, with the headers that tie it to this browser. */
interface Upstream {
  readonly url: string;
  readonly state: string;
  readonly headers: Headers;
}

/**
 * Makes a sign-in at the provider, keeping what the callback needs with the request.
 *
 * @returns the sign-in, or the answer if the provider can't be reached.
 */
async function beginSignIn(
  oauth: OAuthHelpers,
  config: OAuthConfig,
  authRequest: AuthRequest,
  device: string | null,
  headers: Headers,
): Promise<Upstream | Response> {
  const secrets = newSignIn();
  const pending: Pending = { ...secrets, device };
  const upstream = await oauth.beginUpstream(authRequest, { data: pending, headers });
  try {
    return { url: await signInUrl(config.provider, callbackUrl(config), upstream.state, secrets), state: upstream.state, headers: upstream.headers };
  } catch (err) {
    return refuseSignIn(err, authRequest);
  }
}

/** Sends the browser straight to the provider. */
async function startSignIn(
  oauth: OAuthHelpers,
  config: OAuthConfig,
  authRequest: AuthRequest,
  device: string | null,
  headers: Headers,
): Promise<Response> {
  const upstream = await beginSignIn(oauth, config, authRequest, device, headers);
  return upstream instanceof Response ? upstream : redirect(upstream.url, upstream.headers);
}

/**
 * The cookie holding the provider's address for the page that goes on there,
 * with part of the state's hash after it, so two sign-ins in one browser
 * don't share it.
 */
const NEXT_COOKIE_PREFIX = "__Host-flarefs-sign-in-";

/** The cookie holding an app's address for the page that goes back there, with an ID of the page's own after it. */
const BACK_COOKIE_PREFIX = "__Host-flarefs-back-";

/** How long those cookies last: as long as the library keeps a sign-in that the callback hasn't ended. */
const NEXT_COOKIE_TTL_S = 10 * 60;

/**
 * The longest value to keep in one. Browsers drop a cookie whose name and
 * value are over 4,096 bytes, so the page for a longer address answers the
 * form itself. It can't be gone back to.
 */
const MAX_COOKIE_VALUE = 3_800;

/**
 * Answers a form that was posted with the page that goes on to the provider,
 * as a browser would hold a redirect there, and any after it, to the form's
 * form-action. The page has an address of its own, so going back to it, or
 * reloading it, doesn't post the form again.
 */
async function showSignIn(
  oauth: OAuthHelpers,
  config: OAuthConfig,
  authRequest: AuthRequest,
  device: string | null,
  headers: Headers,
): Promise<Response> {
  const upstream = await beginSignIn(oauth, config, authRequest, device, headers);
  if (upstream instanceof Response) {
    return upstream;
  }
  const id = await nextId(upstream.state);
  const out = new Headers(upstream.headers);
  const value = encodeURIComponent(upstream.url);
  if (value.length > MAX_COOKIE_VALUE) {
    return signInNextPage(upstream.url, out);
  }
  out.append("Set-Cookie", nextCookie(`${NEXT_COOKIE_PREFIX}${id}`, value, NEXT_COOKIE_TTL_S));
  out.set("Location", `${NEXT_PATH}?sign_in=${id}`);
  out.set("Cache-Control", "no-store");
  return new Response(null, { status: 303, headers: out });
}

/** Names a sign-in on the page that goes on to the provider, by its state, without giving that. */
async function nextId(state: string): Promise<string> {
  return (await sha256Hex(state)).slice(0, 16);
}

/** The `Set-Cookie` that keeps `value` in the cookie `name`, or drops it if `maxAge` is 0. */
function nextCookie(name: string, value: string, maxAge: number): string {
  return `${name}=${value}; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=${String(maxAge)}`;
}

/** The ID of a page that goes on by itself, in its address and its cookie's name. */
const NEXT_ID = /^[0-9a-f]{16}$/;

/** Shows the page that goes on to the provider, at the address {@link showSignIn} kept in this browser. */
async function goOn(request: Request, config: OAuthConfig): Promise<Response> {
  const id = new URL(request.url).searchParams.get("sign_in") ?? "";
  const kept = NEXT_ID.test(id) ? readNext(request, `${NEXT_COOKIE_PREFIX}${id}`) : null;
  const url = kept !== null && URL.canParse(kept) ? new URL(kept) : null;
  const ended = (): Response => errorPage("This sign-in can't go on", "Start the sign-in again from the app or the command line.", 400);
  if (url === null) {
    return ended();
  }
  try {
    return url.origin === (await signInOrigin(config.provider)) ? signInNextPage(url.toString()) : ended();
  } catch (err) {
    if (!(err instanceof SignInError)) {
      throw err;
    }
    // The sign-in is still good, so the same page works once the provider answers.
    console.warn({ message: "couldn't go on to the identity provider", reason: err.reason });
    return errorPage("Couldn't reach the identity provider", "Wait a moment, then reload this page.", 503);
  }
}

/**
 * Turns `answer`, a redirect back to an app, into the page that goes there,
 * for the same reason and at an address of its own, as {@link showSignIn}
 * does. The app's address is kept in this browser with a tag that only the
 * Worker can make, so the page goes only where the library's checked redirect
 * would have.
 */
async function showBack(config: OAuthConfig, answer: Response): Promise<Response> {
  const url = answer.headers.get("Location") ?? "";
  const out = new Headers(answer.headers);
  const id = crypto.getRandomValues(new Uint8Array(8)).toHex();
  const tag = new Uint8Array(await crypto.subtle.sign("HMAC", await backKey(config), backTagged(id, url))).toHex();
  const value = `${tag}.${encodeURIComponent(url)}`;
  if (value.length > MAX_COOKIE_VALUE) {
    out.delete("Location");
    return backToAppPage(url, out);
  }
  out.append("Set-Cookie", nextCookie(`${BACK_COOKIE_PREFIX}${id}`, value, NEXT_COOKIE_TTL_S));
  out.set("Location", `${BACK_PATH}?to=${id}`);
  return new Response(null, { status: 303, headers: out });
}

/** Shows the page that goes back to the app, at the address {@link showBack} kept in this browser. */
async function goBack(request: Request, config: OAuthConfig): Promise<Response> {
  const id = new URL(request.url).searchParams.get("to") ?? "";
  const [, tag = "", url = ""] = /^([0-9a-f]{64})\.(.+)$/.exec((NEXT_ID.test(id) ? readNext(request, `${BACK_COOKIE_PREFIX}${id}`) : null) ?? "") ?? [];
  return (await crypto.subtle.verify("HMAC", await backKey(config), Uint8Array.fromHex(tag), backTagged(id, url)))
    ? backToAppPage(url)
    : errorPage("This sign-in can't go on", "Start the sign-in again from the app.", 400);
}

/** What the tag of an app's address covers: the address, and the page it's for. */
function backTagged(id: string, url: string): Uint8Array<ArrayBuffer> {
  return new TextEncoder().encode(`${id} ${url}`);
}

/** The key of those tags, made from the provider's client secret, which every isolate has. */
function backKey(config: OAuthConfig): Promise<CryptoKey> {
  const key = new TextEncoder().encode(`flarefs-back:${config.provider.clientSecret}`);
  return crypto.subtle.importKey("raw", key, { name: "HMAC", hash: "SHA-256" }, false, ["sign", "verify"]);
}

/** The value of cookie `name`, decoded, or `null` if there's none that decodes. */
function readNext(request: Request, name: string): string | null {
  const pair = (request.headers.get("Cookie") ?? "")
    .split(";")
    .map((c) => c.trim())
    .find((c) => c.startsWith(`${name}=`));
  try {
    return pair === undefined ? null : decodeURIComponent(pair.slice(name.length + 1));
  } catch {
    return null;
  }
}

/**
 * Finishes a sign-in at the provider's callback: checks the ID token, then
 * records the Grant and sends the browser back to the client with its code.
 * The library drops a Grant whose code isn't exchanged within 10 minutes.
 */
async function callback(request: Request, env: Env, oauth: OAuthHelpers, config: OAuthConfig): Promise<Response> {
  let resumed: Awaited<ReturnType<typeof oauth.finishUpstream>>;
  try {
    resumed = await oauth.finishUpstream(request);
  } catch (err) {
    // The library doesn't say whose sign-in it was.
    return refuseRequest(err, "app or the command line");
  }
  const { request: authRequest, headers } = resumed;
  const pending = readPending(resumed.data);
  const params = new URL(request.url).searchParams;
  // The sign-in at the provider is over, so the page that goes on there is too.
  headers.append("Set-Cookie", nextCookie(`${NEXT_COOKIE_PREFIX}${await nextId(params.get("state") ?? "")}`, "", 0));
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
  const state: GrantState = { ...props, upstream: identity.refreshToken, signIn };
  const { redirectTo } = await oauth.completeAuthorization({
    request: authRequest,
    userId,
    metadata,
    scope: authRequest.scope,
    props: state,
    // A command line sign-in replaces only this Device's earlier Grant, once its code is exchanged.
    ...(firstParty ? { revokeExistingGrants: false } : {}),
  });
  if (pending.device !== null) {
    await recordDevicePrincipal(env, pending.device, userId);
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

/** What an access token carries of a Grant's state: never the provider's refresh token, nor the sign-in's order. */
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
  const signIn: unknown = Reflect.get(value, "signIn");
  return upstream === null || typeof upstream === "string" ? { ...props, upstream, signIn: typeof signIn === "string" ? signIn : null } : null;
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
 * Finishes a command line sign-in as its code is exchanged, replacing the
 * Device's earlier Grants. The library has checked the code by then, and stores the tokens
 * after. A code issued before {@link GrantState.signIn} was kept has already
 * replaced them, at the provider's callback.
 *
 * @throws OAuthError if a Volume can't be reached, with no Grant revoked.
 */
async function finishDeviceSignIn(
  grantType: string,
  props: unknown,
  env: Env,
  config: OAuthConfig,
  grant: { readonly userId: string; readonly clientId: string },
): Promise<void> {
  const state = grantType === "authorization_code" ? readState(props) : null;
  if (state === null || state.device === null || state.signIn === null) {
    return;
  }
  await replaceDeviceGrants(env, oauthServer(config).getOAuthApi(env), grant.userId, grant.clientId, state.device, state.signIn, state.key);
}

/**
 * Revokes the Principal's command line Grants on `device` from sign-ins
 * before `signIn`. Two sign-ins at once agree which was earlier, so the later always keeps its Grant. If
 * the earlier's code is exchanged after the later's, it's refused, and if
 * both are at once, the earlier's Grant may be stored again, but is refused
 * at its first refresh (see {@link revokedKey}). If the earlier first stores
 * its Grant after the later has replaced, both stay, and the next sign-in on
 * the Device replaces both.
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
  // as revoking does. If a Volume fails, no Grant is revoked, but one that
  // answered may already have closed the earlier sign-in's Sessions, and
  // refuses its key. Signing in again tries again, and replaces it.
  const lost = replaced.flatMap(({ meta }) => (meta === null || meta.key === key ? [] : [meta.key]));
  if (lost.length > 0) {
    const volumes = parseVolumes(env.FLAREFS_VOLUMES);
    try {
      await Promise.all(volumes.map((v) => volumeObject(env, v).closeSessions(lost)));
    } catch (err) {
      console.warn({ message: "couldn't finish a sign-in: a Volume couldn't be reached", device, error: err instanceof Error ? err.message : String(err) });
      throw new OAuthError("temporarily_unavailable", {
        description: "the sign-in couldn't be finished; sign in again shortly",
        statusCode: 503,
        headers: { "Retry-After": "30" },
      });
    }
  }
  for (const { grant } of replaced) {
    await revokeGrant(env, oauth, grant.id, userId);
  }
}

/** Records that the user has signed in on `device`, so its Grants can be found, with one that's still to be exchanged. */
async function recordDevicePrincipal(env: Env, device: string, userId: string): Promise<void> {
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
async function clientKindOf(env: Env, clientId: string): Promise<FirstParty | "mcp"> {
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
function refuseRequest(err: unknown, from: StartedFrom = "app"): Response {
  if (err instanceof AuthorizationError) {
    if (err.redirectTo !== undefined) {
      return redirect(err.redirectTo);
    }
    return errorPage("This sign-in can't go on", `${err.description}. Start the sign-in again from the ${from}.`, 400);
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
    revoke: (grant) => revokeGrant(env, oauth, grant.id, userIdOf(grant.principal)),
  };
}
