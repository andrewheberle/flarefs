import { WorkerEntrypoint } from "cloudflare:workers";
import { ADMIN_PREFIX, serveAdmin } from "./admin";
import { bearerToken, type Principal } from "./auth";
import { serveExport, serveSealedChunk } from "./backup";
import { authenticateBrowser, serveSignIn, signInHref, withCookies } from "./browser";
import { CorruptChunkError, readChunk, reportLost, serveChunk, uploadChunk, type UploadStore } from "./chunks";
import {
  ConfigError,
  parseAdminToken,
  oauthSettings,
  parseVolumes,
  parseWeb,
  roleOf,
  warnRetiredToken,
  type OAuthConfig,
  type Role,
  type VolumeConfig,
  type WebConfig,
} from "./config";
import { sendPart, serveDownload, type DownloadPart } from "./download";
import { keyring, type Keyring } from "./keyring";
import { converterOf } from "./mcp/documents/convert";
import { MCP_PATH, serveMcp } from "./mcp/server";
import { authenticateToken, challenge, grantStore, resourcesOf, serveOAuth } from "./oauth";

import { openWorkerSession, setSessionHeaders } from "./mcp/session";
import { CHUNK_PASS_HEADER, checkChunkPass, parseChunkPassKey } from "./pass";
import { authenticateServiceKey, isServiceKey, serviceAccounts } from "./service";
import { annotate } from "./tracing";
import { volumeObject } from "./volumes";

export { VolumeObject } from "./volume/object";

/** A Session's WebSocket: `/v1/volumes/<volume ID>/session`. */
const SESSION_PATH = /^\/v1\/volumes\/([^/]+)\/session$/;

/**
 * Renewing a web Session's sign-in, on the web hostname:
 * `/v1/volumes/<volume ID>/session/renew` (ADR 0041, #417).
 */
const RENEW_PATH = /^\/v1\/volumes\/([^/]+)\/session\/renew$/;

/** How long before its access token expires a web Session's renewal refreshes it: the native client's margin. */
const WEB_RENEW_MARGIN_MS = 5 * 60 * 1000;

/** The longest renewal request body the Worker reads: a Session ID is a UUID. */
const MAX_RENEW_BODY = 256;

/** A chunk: `/v1/volumes/<volume ID>/chunks/<sha256>` (design review §3.2.6). */
const CHUNK_PATH = /^\/v1\/volumes\/([^/]+)\/chunks\/([^/]+)$/;

/** The export a Backup reads: `/v1/volumes/<volume ID>/backup/export` (ADR 0028). */
const EXPORT_PATH = /^\/v1\/volumes\/([^/]+)\/backup\/export$/;

/** A chunk as R2 stores it, for a Backup, by its keyed name: `/v1/volumes/<volume ID>/backup/chunks/<name>`. */
const SEALED_CHUNK_PATH = /^\/v1\/volumes\/([^/]+)\/backup\/chunks\/([^/]+)$/;

/** A file's download, on the web hostname: `/v1/volumes/<volume ID>/files/<file ID>` (ADR 0025). */
const FILE_PATH = /^\/v1\/volumes\/([^/]+)\/files\/([^/]+)$/;

/** The Volumes the signed-in user may use from the web, for the start page. */
const VOLUMES_PATH = "/api/volumes";

/**
 * Has a browser use only HTTPS for the hostname that sent it, for a year. It
 * leaves out `includeSubDomains`, as the zone's other hostnames aren't
 * FlareFS's to decide for.
 */
const HSTS = "max-age=31536000";

/** What a request's path asks for. */
type Route =
  | { readonly kind: "session"; readonly volume: string }
  | { readonly kind: "renew"; readonly volume: string }
  | { readonly kind: "chunk"; readonly volume: string; readonly hash: string }
  | { readonly kind: "export"; readonly volume: string }
  | { readonly kind: "sealed chunk"; readonly volume: string; readonly name: string }
  | { readonly kind: "file"; readonly volume: string; readonly file: string };

/** The Worker's settings, from its environment. */
interface Config {
  /** The operator's token (ADR 0027), or `null` to turn the admin routes off. */
  readonly adminToken: string | null;
  readonly volumes: readonly VolumeConfig[];
  readonly web: WebConfig | null;
  /**
   * The Worker's own OAuth server (ADR 0034), or `null` if signing in is off.
   * The web hostname refuses every request without it, as browsers sign in
   * through it.
   */
  readonly oauth: OAuthConfig | null;
  /** The secret Chunk passes are signed with (ADR 0046), or `null` if none are issued or taken. */
  readonly chunkPassKey: string | null;
}

export default {
  /**
   * Sends a request to the web hostname's handling if it's for that
   * hostname (ADR 0026), and otherwise to the native clients'.
   */
  async fetch(request, env, ctx): Promise<Response> {
    const config = loadConfig(env);
    if (config === null) {
      return new Response("Server misconfigured", { status: 500 });
    }
    const { web, oauth } = config;
    if (web?.hostname === new URL(request.url).hostname) {
      if (oauth === null) {
        // Browsers sign in through the OAuth server, so the web hostname
        // waits for it, and native clients carry on meanwhile.
        console.error({ message: "refusing web requests: FLAREFS_WEB needs FLAREFS_OIDC, as browsers sign in through the Worker" });
        return withHsts(request, new Response("Server misconfigured", { status: 500 }));
      }
      return withHsts(request, await serveWeb(request, env, ctx, config, oauth));
    }
    return serveNative(request, env, ctx, config);
  },
} satisfies ExportedHandler<Env>;

/**
 * Sends the parts of a large web download, each in a call of its own, which
 * has CPU time of its own (ADR 0025, #1020). Only the Worker itself calls it,
 * through `ctx.exports`: it has no `fetch` handler, and a request from outside
 * only ever reaches the default export's. So it checks no sign-in, which the
 * request that calls it has done.
 */
export class DownloadParts extends WorkerEntrypoint<Env> {
  /**
   * Starts sending `part` of a file on `volume`, and returns its bytes, which
   * fail if a chunk can't be read. The caller disposes of the result once it
   * has them all: Cloudflare ends a call when it returns, unless the caller
   * still holds a function or object of its, which `held` is there for.
   */
  send(volume: VolumeConfig, part: DownloadPart): { bytes: ReadableStream<Uint8Array>; held: () => void } {
    const { readable, writable } = new FixedLengthStream(part.end - part.start + 1);
    sendPart((hash) => readForDownload(this.env, this.ctx, volume, hash), part, writable).catch((err: unknown) => {
      // Logged here, as the caller learns only that the part was cut short.
      console.error({ message: "streaming part of a download", volume: volume.id, error: err instanceof Error ? err.message : String(err) });
    });
    return { bytes: readable, held: () => undefined };
  }
}

/**
 * Serves the OAuth server's routes (ADR 0034), then authenticates a native
 * client's request by its bearer token, a service account's key or an OAuth token, and
 * hands a Session's WebSocket to its Volume's object, or serves a chunk.
 */
async function serveNative(request: Request, env: Env, ctx: ExecutionContext, config: Config): Promise<Response> {
  // The operator's routes take the admin token, never clients' (ADR 0027).
  if (new URL(request.url).pathname.startsWith(ADMIN_PREFIX)) {
    const answer = serveAdmin(
      request,
      config.adminToken,
      config.volumes.map((v) => ({
        id: v.id,
        keyStatus: () => volumeObject(env, v).keyStatus(),
        closeSessions: (keys, of) => volumeObject(env, v).closeSessions(keys, of),
        rollback: {
          begin: (target) => volumeObject(env, v).beginRollback(target),
          restart: (attempt) => volumeObject(env, v).restartForRollback(attempt),
          finish: (attempt) => volumeObject(env, v).completeRollback(attempt),
        },
        lost: {
          page: (after) => volumeObject(env, v).lostChunks(after),
          repair: (hash, sealed, keyId) => volumeObject(env, v).repairChunk(v.id, hash, sealed, keyId),
          keys: volumeKeys(env, v),
        },
        settings: {
          put: (device, settings) => volumeObject(env, v).putDeviceSettings(device, settings),
          remove: (device) => volumeObject(env, v).deleteDeviceSettings(device),
          read: (device) => volumeObject(env, v).deviceSettings(device),
          devices: () => volumeObject(env, v).devicesSeen(),
        },
      })),
      config.oauth === null ? null : grantStore(env, config.oauth),
      serviceAccounts(env.OAUTH_KV),
    );
    // A Rollback mustn't stop between its steps because the operator's
    // connection dropped.
    ctx.waitUntil(answer.catch(() => undefined));
    return answer;
  }
  if (config.oauth !== null) {
    const answer = await serveOAuth(request, env, ctx, config.oauth);
    if (answer !== null) {
      // Browsers open its pages to sign in; the rest of this hostname is
      // for clients that aren't browsers.
      return withHsts(request, answer);
    }
  }
  if (new URL(request.url).pathname === MCP_PATH) {
    return serveMcpRoute(request, env, ctx, config);
  }
  // Authenticate before anything else, so the responses reveal nothing
  // about which Volumes exist. Opening a Session checks the token afresh,
  // as a Session outlives the minute a checked token is trusted. A chunk
  // request with a valid Chunk pass reads no KV (ADR 0046).
  const route = routeOf(new URL(request.url).pathname);
  const passed = route?.kind === "chunk" ? await passPrincipal(request, config, route.volume) : null;
  const principal =
    route?.kind === "export" || route?.kind === "sealed chunk"
      ? await authenticateBackup(request, env)
      : (passed ?? (await authenticateNative(request, env, config, route?.kind === "session")));
  if (principal === null) {
    return new Response("Unauthorized", {
      status: 401,
      headers: { "WWW-Authenticate": config.oauth === null ? 'Bearer realm="flarefs"' : challenge(config.oauth.origin, "v1") },
    });
  }

  const volume = config.volumes.find((v) => v.id === route?.volume);
  // A client reaches only the Volumes that list its Principal, and the
  // others look as if they didn't exist.
  const role = volume === undefined ? null : roleOf(volume, principal.name);
  if (route === null || volume === undefined || role === null) {
    return new Response("Not found", { status: 404 });
  }
  // A Viewer is enough for each of these (ADR 0053), but for uploading a chunk,
  // which uploadChunk refuses them, and for some of a Session's calls, which
  // the Volume's object does.
  switch (route.kind) {
    case "session":
      return openSession(request, env, volume, principal);
    case "chunk":
      annotate({ auth: passed === null ? "token" : "pass" });
      return serveChunk(
        request,
        {
          ...uploadStore(env, ctx, volume, principal, role),
          bucket: env.CHUNKS,
          cache: caches.default,
          lost: (hash, began) => volumeObject(env, volume).chunkLost(hash, began),
        },
        volume.id,
        route.hash,
      );
    case "export":
      // A Viewer's Backup takes the history too, as nothing in it can be read
      // without the master key.
      return serveExport(
        request,
        { page: (from) => volumeObject(env, volume).exportPage(from), keys: volumeKeys(env, volume) },
        volume.id,
        principal.name,
      );
    case "sealed chunk":
      return serveSealedChunk(request, env.CHUNKS, volume.id, route.name);
    case "file":
    case "renew":
      // Downloads by file ID, and renewing through a route, are for
      // browsers, on the web hostname; a native client renews over its
      // WebSocket.
      return new Response("Not found", { status: 404 });
    default: {
      const unhandled: never = route;
      throw new Error(`unhandled route ${JSON.stringify(unhandled)}`);
    }
  }
}

/**
 * `response` with `Strict-Transport-Security`, copied so its headers can
 * change, if `request` came over HTTPS. A WebSocket's is left as it is, as a
 * browser has loaded the app before it opens one.
 */
function withHsts(request: Request, response: Response): Response {
  if (response.webSocket !== null || new URL(request.url).protocol !== "https:") {
    return response;
  }
  const copy = new Response(response.body, response);
  copy.headers.set("Strict-Transport-Security", HSTS);
  return copy;
}

/**
 * Refuses requests from other sites, serves the sign-in routes and the app
 * itself, then authenticates a browser's request by its cookies, renewing
 * them if they need it, and serves the web app's API, a Session, a chunk's
 * upload or a download (ADR 0025, ADR 0026, ADR 0034). Every route that names a Volume
 * checks the user may use it from the web, and answers as if it didn't
 * exist if not.
 */
async function serveWeb(request: Request, env: Env, ctx: ExecutionContext, config: Config, oauth: OAuthConfig): Promise<Response> {
  // The browser sends its cookies on a request to this hostname that another
  // site starts from a link or form, so anything that can change state must
  // come from the app's own pages.
  const url = new URL(request.url);
  const upgrade = request.headers.get("Upgrade")?.toLowerCase() === "websocket";
  if ((upgrade || (request.method !== "GET" && request.method !== "HEAD")) && request.headers.get("Origin") !== url.origin) {
    return new Response("Requests from other sites are refused", { status: 403 });
  }
  const signIn = await serveSignIn(request, env, ctx, oauth, {
    closeSessions: async (keys) => {
      await Promise.all(config.volumes.map((v) => volumeObject(env, v).closeSessions(keys)));
    },
  });
  if (signIn !== null) {
    return signIn;
  }
  // The app's own files hold nothing of the user's, and a browser fetches
  // some, such as its manifest, without cookies.
  if (!url.pathname.startsWith("/v1/") && !url.pathname.startsWith("/api/")) {
    return serveApp(request, env, url);
  }

  const route = routeOf(url.pathname);
  const auth = await authenticateBrowser(request, env, ctx, oauth, {
    fresh: route?.kind === "session" || route?.kind === "renew",
    refresh: route?.kind !== "session",
    ...(route?.kind === "renew" ? { refreshWithin: WEB_RENEW_MARGIN_MS } : {}),
  });
  switch (auth.kind) {
    case "signed-in":
      return withCookies(await serveSignedIn(request, env, ctx, config, auth.principal, url, route), auth.cookies);
    case "signed-out":
      // A download is a link the user followed, so it goes to sign in and
      // comes back; the app's own requests get a 401 and do the same.
      if (route?.kind === "file" && request.method === "GET") {
        return withCookies(
          new Response(null, { status: 302, headers: { Location: signInHref(url.pathname), "Cache-Control": "no-store" } }),
          auth.cookies,
        );
      }
      return withCookies(new Response("Sign in first", { status: 401, headers: { "Cache-Control": "no-store" } }), auth.cookies);
    case "unavailable":
      return new Response("The identity provider couldn't be reached; try again shortly", {
        status: 503,
        headers: { "Retry-After": "30", "Cache-Control": "no-store" },
      });
    default: {
      const unhandled: never = auth;
      throw new Error(`unhandled sign-in ${JSON.stringify(unhandled)}`);
    }
  }
}

/** Serves a signed-in browser's request for the web app's API, a Session, a chunk's upload or a download. */
async function serveSignedIn(
  request: Request,
  env: Env,
  ctx: ExecutionContext,
  config: Config,
  principal: Principal,
  url: URL,
  route: Route | null,
): Promise<Response> {
  const usable = config.volumes.filter((v) => roleOf(v, principal.name) !== null);
  if (url.pathname === VOLUMES_PATH) {
    return Response.json(
      { email: principal.name, volumes: usable.map(({ id, label }) => ({ id, label })) },
      { headers: { "Cache-Control": "no-store" } },
    );
  }
  if (route === null) {
    return new Response("Not found", { status: 404 });
  }
  const volume = usable.find((v) => v.id === route.volume);
  const role = volume === undefined ? null : roleOf(volume, principal.name);
  if (volume === undefined || role === null) {
    return new Response("Not found", { status: 404 });
  }
  // As in serveNative, a Viewer is enough for each of these but an upload: a
  // download by file ID is always of the current content.
  switch (route.kind) {
    case "session":
      return openSession(request, env, volume, principal);
    case "renew":
      return renewWebSession(request, env, volume, principal);
    case "file":
      return serveDownload(
        request,
        {
          read: (hash) => readForDownload(env, ctx, volume, hash),
          lookup: (id) => volumeObject(env, volume).download(id),
          callForPart: (part) => ctx.exports.DownloadParts.send(volume, part),
        },
        volume.id,
        route.file,
      );
    case "chunk":
      // The app only uploads chunks (ADR 0025): a download goes by file ID.
      if (request.method !== "PUT") {
        return new Response("Method not allowed", { status: 405, headers: { Allow: "PUT" } });
      }
      annotate({ auth: "cookie" });
      // The edge cache is keyed by hostname, and nothing reads chunks from
      // it under this one.
      return uploadChunk(request, { ...uploadStore(env, ctx, volume, principal, role), cache: null }, volume.id, route.hash);
    case "export":
    case "sealed chunk":
      // A Backup reads these from the API's hostname, with a key.
      return new Response("Not found", { status: 404 });
    default: {
      const unhandled: never = route;
      throw new Error(`unhandled route ${JSON.stringify(unhandled)}`);
    }
  }
}

/**
 * Serves the web app's files, with headers that let its pages load scripts
 * and styles, connect and post forms only to the app's own origin, and that
 * keep other sites from framing them.
 */
async function serveApp(request: Request, env: Env, url: URL): Promise<Response> {
  const response = await env.ASSETS.fetch(request);
  const copy = new Response(response.body, response);
  const socket = `${url.protocol === "https:" ? "wss:" : "ws:"}//${url.host}`;
  // web/public/_headers gives the same, for when the Worker doesn't run first.
  copy.headers.set(
    "Content-Security-Policy",
    `default-src 'self'; connect-src 'self' ${socket}; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`,
  );
  copy.headers.set("X-Content-Type-Options", "nosniff");
  // Paths name folders and files, so they never go to other sites. The app's
  // own requests keep theirs, so a form it posts carries its Origin rather
  // than "null", which the Origin check would refuse.
  copy.headers.set("Referrer-Policy", "same-origin");
  return copy;
}

/**
 * Authenticates a request to the MCP server by a service account's key with
 * the `mcp` scope (ADR 0036), or an OAuth token issued for `/mcp`, never one
 * for `/v1`, and serves it with the Volumes whose list includes the
 * Principal (ADR 0035). Service accounts don't need signing in on, so
 * neither does a key here.
 */
async function serveMcpRoute(request: Request, env: Env, ctx: ExecutionContext, config: Config): Promise<Response> {
  const principal = await authenticateMcp(request, env, config);
  if (principal === null) {
    return new Response("Unauthorized", {
      status: 401,
      headers: { "WWW-Authenticate": config.oauth === null ? 'Bearer realm="flarefs"' : challenge(config.oauth.origin, "mcp") },
    });
  }
  const volumes = config.volumes.flatMap((v) => {
    const role = roleOf(v, principal.name);
    return role === null ? [] : [{ ...v, role }];
  });
  const configOf = (id: string): VolumeConfig => {
    const volume = volumes.find((v) => v.id === id);
    if (volume === undefined) {
      // The tools take Volumes only from the list they're given.
      throw new Error("a tool asked for a Volume it wasn't given");
    }
    return volume;
  };
  return serveMcp(request, principal, {
    volumes,
    open: (v) => {
      const volume = configOf(v.id);
      return openWorkerSession((r) => volumeObject(env, volume).fetch(r), principal, volume);
    },
    read: (v, hash) => readForDownload(env, ctx, configOf(v.id), hash),
    // Workers AI's binding, which turns on reading documents: optional, so
    // not in the generated Env.
    converter: converterOf(Reflect.get(env, "AI")),
  });
}

/** Hands a Session's WebSocket to `volume`'s object, telling it who connected. */
function openSession(request: Request, env: Env, volume: VolumeConfig, principal: Principal): Promise<Response> | Response {
  if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
    return new Response("Expected a WebSocket upgrade", { status: 426 });
  }
  // Overwrite anything the client sent under the same names.
  const headers = new Headers(request.headers);
  setSessionHeaders(headers, principal, volume);
  return volumeObject(env, volume).fetch(new Request(request, { headers }));
}

/**
 * Renews the web app's Session named in the request's body, as `principal`,
 * whose cookies the Worker has just checked, renewing them if they were
 * due (ADR 0041, #417). The answer gives the new expiry, as the app can't
 * read its token. A Session that isn't `principal`'s is answered as if it
 * didn't exist, and one whose renewal the Volume refused has been closed.
 */
async function renewWebSession(request: Request, env: Env, volume: VolumeConfig, principal: Principal): Promise<Response> {
  const noStore = { "Cache-Control": "no-store" };
  if (request.method !== "POST") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "POST", ...noStore } });
  }
  const session = await readSessionId(request);
  if (session === null) {
    return new Response("Expected {\"session\": \"<Session ID>\"}", { status: 400, headers: noStore });
  }
  const renewal = await volumeObject(env, volume).renewWebSession(session, principal);
  switch (renewal.kind) {
    case "renewed":
      return Response.json(
        { expiresMs: renewal.expiresMs === null ? null : String(renewal.expiresMs), cachesStale: renewal.cachesStale, role: renewal.role },
        { headers: noStore },
      );
    case "unknown":
      return new Response("Not found", { status: 404, headers: noStore });
    case "refused":
      return new Response("The sign-in can't renew this Session, which has ended", { status: 409, headers: noStore });
    default: {
      const unhandled: never = renewal;
      throw new Error(`unhandled renewal ${JSON.stringify(unhandled)}`);
    }
  }
}

/** The Session ID in a renewal's JSON body, or `null` if it has none or is too long to be one. */
async function readSessionId(request: Request): Promise<string | null> {
  const text = await request.text();
  if (text.length > MAX_RENEW_BODY) {
    return null;
  }
  let body: unknown;
  try {
    body = JSON.parse(text);
  } catch {
    return null;
  }
  const session: unknown = typeof body === "object" && body !== null ? Reflect.get(body, "session") : undefined;
  return typeof session === "string" && session !== "" && session.length <= MAX_RENEW_BODY ? session : null;
}

/**
 * Authenticates a request to the MCP server: a service account's key with
 * the `mcp` scope, or an OAuth access token for `/mcp`. A key's Principal
 * keeps its account's Device, so revoking the account closes and refuses
 * its tool calls' Sessions too, though they aren't a Device (ADR 0035).
 */
async function authenticateMcp(request: Request, env: Env, config: Config): Promise<Principal | null> {
  const token = bearerToken(request);
  if (token === null) {
    return null;
  }
  if (isServiceKey(token)) {
    return authenticateServiceKey(token, env.OAUTH_KV, "mcp");
  }
  return config.oauth === null ? null : authenticateToken(token, env, config.oauth, false, resourcesOf(config.oauth).mcp);
}

/**
 * Authenticates a native client's request: a service account's key with the
 * `client` scope (ADR 0036), or an OAuth access token for `/v1` (ADR 0034).
 * Clients' shared token is no longer taken (#338). Keys and tokens are
 * checked in KV rather than the isolate's cache when `fresh`.
 */
async function authenticateNative(request: Request, env: Env, config: Config, fresh: boolean): Promise<Principal | null> {
  const token = bearerToken(request);
  if (token === null) {
    return null;
  }
  if (isServiceKey(token)) {
    return authenticateServiceKey(token, env.OAUTH_KV, "client", fresh);
  }
  return config.oauth === null ? null : authenticateToken(token, env, config.oauth, fresh);
}

/**
 * The Principal a native client's Chunk pass names, if the request carries
 * one valid for Volume `volume` (ADR 0046) and the Volume still lists its
 * Principal, in either role, or `null`, so its bearer token is checked
 * instead. With signing in off, no pass is taken, as passes come only from
 * sign-ins.
 */
async function passPrincipal(request: Request, config: Config, volume: string): Promise<Principal | null> {
  const pass = request.headers.get(CHUNK_PASS_HEADER);
  const listed = config.volumes.find((v) => v.id === volume);
  if (pass === null || config.chunkPassKey === null || config.oauth === null || listed === undefined) {
    return null;
  }
  const principal = await checkChunkPass(config.chunkPassKey, pass, volume, Date.now());
  return principal !== null && roleOf(listed, principal.name) !== null ? principal : null;
}

/**
 * Authenticates a Backup's request: a service account's key with the
 * `backup` scope (ADR 0036), and nothing else. A key can have no other scope
 * beside it, so it reads exports and chunks, and is refused every other call.
 */
async function authenticateBackup(request: Request, env: Env): Promise<Principal | null> {
  const token = bearerToken(request);
  return token !== null && isServiceKey(token) ? authenticateServiceKey(token, env.OAUTH_KV, "backup") : null;
}

/** Works out what `pathname` asks for, or `null` if it's nothing the Worker serves. */
function routeOf(pathname: string): Route | null {
  const renew = RENEW_PATH.exec(pathname);
  if (renew?.[1] !== undefined) {
    return { kind: "renew", volume: renew[1] };
  }
  const session = SESSION_PATH.exec(pathname);
  if (session?.[1] !== undefined) {
    return { kind: "session", volume: session[1] };
  }
  const chunk = CHUNK_PATH.exec(pathname);
  if (chunk?.[1] !== undefined && chunk[2] !== undefined) {
    return { kind: "chunk", volume: chunk[1], hash: chunk[2] };
  }
  const exported = EXPORT_PATH.exec(pathname);
  if (exported?.[1] !== undefined) {
    return { kind: "export", volume: exported[1] };
  }
  const sealed = SEALED_CHUNK_PATH.exec(pathname);
  if (sealed?.[1] !== undefined && sealed[2] !== undefined) {
    return { kind: "sealed chunk", volume: sealed[1], name: sealed[2] };
  }
  const file = FILE_PATH.exec(pathname);
  if (file?.[1] !== undefined && file[2] !== undefined) {
    return { kind: "file", volume: file[1], file: file[2] };
  }
  return null;
}

/**
 * Reads the chunk `hash` of `volume` for a file's download, telling the
 * Volume's object if its object is missing or damaged (ADR 0030).
 */
async function readForDownload(env: Env, ctx: ExecutionContext, volume: VolumeConfig, hash: string): Promise<Uint8Array | null> {
  const lost = (h: string, began: number): Promise<void> => volumeObject(env, volume).chunkLost(h, began);
  const began = Date.now();
  try {
    const read = await readChunk({ bucket: env.CHUNKS, keys: volumeKeys(env, volume) }, volume.id, hash);
    if (read === null) {
      ctx.waitUntil(reportLost(lost, volume.id, hash, began));
    }
    return read?.bytes ?? null;
  } catch (err) {
    if (err instanceof CorruptChunkError) {
      ctx.waitUntil(reportLost(lost, volume.id, hash, began));
    }
    throw err;
  }
}

/** What storing a chunk that `principal`, whose role is `role`, uploads to `volume` needs, but for the edge cache. */
function uploadStore(env: Env, ctx: ExecutionContext, volume: VolumeConfig, principal: Principal, role: Role): Omit<UploadStore, "cache"> {
  return {
    role,
    keys: volumeKeys(env, volume),
    store: (hash, sealed, keyId) =>
      volumeObject(env, volume).storeSealedChunk(volume.id, hash, sealed, keyId, {
        principal: principal.name,
        grant: principal.grant ?? null,
        device: principal.device ?? null,
      }),
    waitUntil: (promise) => {
      ctx.waitUntil(promise);
    },
  };
}

/** `volume`'s keys, which the isolate gets from the Volume's object once (ADR 0023). */
function volumeKeys(env: Env, volume: VolumeConfig): Keyring {
  return keyring(volume.id, () => volumeObject(env, volume).chunkKey());
}

/** Reads the Worker's settings, logging and returning `null` if they're invalid. */
function loadConfig(env: Env): Config | null {
  try {
    // FLAREFS_ADMIN_TOKEN and FLAREFS_OIDC_CLIENT_SECRET are secrets, and
    // FLAREFS_WEB and FLAREFS_OIDC are optional, so none is in the generated
    // Env type, nor is FLAREFS_TOKEN, which a deployment may still have.
    const retired: unknown = Reflect.get(env, "FLAREFS_TOKEN");
    warnRetiredToken(retired);
    return {
      adminToken: parseAdminToken(Reflect.get(env, "FLAREFS_ADMIN_TOKEN"), retired),
      volumes: parseVolumes(env.FLAREFS_VOLUMES),
      web: parseWeb(Reflect.get(env, "FLAREFS_WEB")),
      oauth: oauthSettings((name) => Reflect.get(env, name)),
      chunkPassKey: parseChunkPassKey(Reflect.get(env, "FLAREFS_CHUNK_PASS_KEY")),
    };
  } catch (err) {
    if (err instanceof ConfigError) {
      console.error({ message: "refusing requests: bad configuration", error: err.message });
      return null;
    }
    throw err;
  }
}
