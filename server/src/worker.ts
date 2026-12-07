import { ADMIN_PREFIX, serveAdmin } from "./admin";
import { ACCESS_JWT_HEADER, authenticate, authenticateAccess, type Principal } from "./auth";
import { readChunk, serveChunk } from "./chunks";
import {
  ConfigError,
  allowedOnWeb,
  parseAdminToken,
  parseToken,
  parseVolumes,
  parseWeb,
  type VolumeConfig,
  type WebConfig,
} from "./config";
import { serveDownload } from "./download";
import { keyring, type Keyring } from "./keyring";

import { PRINCIPAL_HEADER, VOLUME_LABEL_HEADER, type VolumeObject } from "./volume/object";

export { VolumeObject } from "./volume/object";

/** A Session's WebSocket: `/v1/volumes/<volume ID>/session`. */
const SESSION_PATH = /^\/v1\/volumes\/([^/]+)\/session$/;

/** A chunk: `/v1/volumes/<volume ID>/chunks/<sha256>` (design review §3.2.6). */
const CHUNK_PATH = /^\/v1\/volumes\/([^/]+)\/chunks\/([^/]+)$/;

/** A file's download, on the web hostname: `/v1/volumes/<volume ID>/files/<file ID>` (ADR 0025). */
const FILE_PATH = /^\/v1\/volumes\/([^/]+)\/files\/([^/]+)$/;

/** The Volumes the signed-in user may use from the web, for the start page. */
const VOLUMES_PATH = "/api/volumes";

/** What a request's path asks for. */
type Route =
  | { readonly kind: "session"; readonly volume: string }
  | { readonly kind: "chunk"; readonly volume: string; readonly hash: string }
  | { readonly kind: "file"; readonly volume: string; readonly file: string };

/** The Worker's settings, from its environment. */
interface Config {
  readonly token: string;
  /** The operator's token (ADR 0027), or `null` to turn the admin routes off. */
  readonly adminToken: string | null;
  readonly volumes: readonly VolumeConfig[];
  readonly web: WebConfig | null;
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
    const { web } = config;
    if (web !== null && new URL(request.url).hostname === web.hostname) {
      return serveWeb(request, env, config, web);
    }
    return serveNative(request, env, ctx, config);
  },
} satisfies ExportedHandler<Env>;

/**
 * Authenticates a native client's request by its bearer token, then hands a
 * Session's WebSocket to its Volume's object, or serves a chunk.
 */
async function serveNative(request: Request, env: Env, ctx: ExecutionContext, config: Config): Promise<Response> {
  // The operator's routes take the admin token, never clients' (ADR 0027).
  if (new URL(request.url).pathname.startsWith(ADMIN_PREFIX)) {
    return serveAdmin(
      request,
      config.adminToken,
      config.volumes.map((v) => ({ id: v.id, keyStatus: () => volumeObject(env, v).keyStatus() })),
    );
  }
  // Authenticate before anything else, so the responses reveal nothing
  // about which Volumes exist.
  const principal = await authenticate(request, config.token);
  if (principal === null) {
    return new Response("Unauthorized", {
      status: 401,
      headers: { "WWW-Authenticate": 'Bearer realm="flarefs"' },
    });
  }

  const route = routeOf(new URL(request.url).pathname);
  const volume = config.volumes.find((v) => v.id === route?.volume);
  if (route === null || volume === undefined) {
    return new Response("Not found", { status: 404 });
  }
  switch (route.kind) {
    case "session":
      return openSession(request, env, volume, principal);
    case "chunk":
      return serveChunk(
        request,
        {
          bucket: env.CHUNKS,
          cache: caches.default,
          keys: volumeKeys(env, volume),
          store: (hash, body) => volumeObject(env, volume).storeChunk(volume.id, hash, body),
          waitUntil: (promise) => {
            ctx.waitUntil(promise);
          },
        },
        volume.id,
        route.hash,
      );
    case "file":
      // Downloads by file ID are for browsers, on the web hostname.
      return new Response("Not found", { status: 404 });
    default: {
      const unhandled: never = route;
      throw new Error(`unhandled route ${JSON.stringify(unhandled)}`);
    }
  }
}

/**
 * Authenticates a browser's request by its Access JWT, refuses requests from
 * other sites, then serves the web app's API, a Session, a download or the
 * app itself (ADR 0025, ADR 0026). Every route that names a Volume checks
 * the user may use it from the web, and answers as if it didn't exist if not.
 */
async function serveWeb(request: Request, env: Env, config: Config, web: WebConfig): Promise<Response> {
  const principal = await authenticateAccess(request, web);
  if (principal === null) {
    return new Response("Sign in through Cloudflare Access", { status: 403, headers: { "Cache-Control": "no-store" } });
  }
  // The browser sends Access's cookie on any request to this hostname, even
  // one another site makes, so anything that can change state must come
  // from the app's own pages.
  const url = new URL(request.url);
  const upgrade = request.headers.get("Upgrade")?.toLowerCase() === "websocket";
  if ((upgrade || (request.method !== "GET" && request.method !== "HEAD")) && request.headers.get("Origin") !== url.origin) {
    return new Response("Requests from other sites are refused", { status: 403 });
  }

  const allowed = config.volumes.filter((v) => allowedOnWeb(v, principal.name));
  if (url.pathname === VOLUMES_PATH) {
    return Response.json(
      { email: principal.name, volumes: allowed.map(({ id, label }) => ({ id, label })) },
      { headers: { "Cache-Control": "no-store" } },
    );
  }
  const route = routeOf(url.pathname);
  if (route === null) {
    if (url.pathname.startsWith("/v1/") || url.pathname.startsWith("/api/")) {
      return new Response("Not found", { status: 404 });
    }
    return serveApp(request, env, url);
  }
  const volume = allowed.find((v) => v.id === route.volume);
  if (volume === undefined) {
    return new Response("Not found", { status: 404 });
  }
  switch (route.kind) {
    case "session":
      // Whether Access forwards its header on a WebSocket upgrade, or only
      // the cookie arrives (#210). Neither the email nor the JWT is logged.
      console.log({
        message: "opening a web Session",
        volume: volume.id,
        jwtFrom: request.headers.has(ACCESS_JWT_HEADER) ? "header" : "cookie",
      });
      return openSession(request, env, volume, principal);
    case "file":
      return serveDownload(
        request,
        {
          read: async (hash) =>
            (await readChunk({ bucket: env.CHUNKS, keys: volumeKeys(env, volume) }, volume.id, hash))?.bytes ?? null,
          lookup: (id) => volumeObject(env, volume).download(id),
        },
        volume.id,
        route.file,
      );
    case "chunk":
      // Uploads from the web come with a later slice (#212).
      return new Response("Not found", { status: 404 });
    default: {
      const unhandled: never = route;
      throw new Error(`unhandled route ${JSON.stringify(unhandled)}`);
    }
  }
}

/**
 * Serves the web app's files, with headers that let its pages load scripts
 * and styles, and connect, only to the app's own origin, and that keep other
 * sites from framing them.
 */
async function serveApp(request: Request, env: Env, url: URL): Promise<Response> {
  const response = await env.ASSETS.fetch(request);
  const copy = new Response(response.body, response);
  const socket = `${url.protocol === "https:" ? "wss:" : "ws:"}//${url.host}`;
  copy.headers.set(
    "Content-Security-Policy",
    `default-src 'self'; connect-src 'self' ${socket}; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`,
  );
  copy.headers.set("X-Content-Type-Options", "nosniff");
  copy.headers.set("Referrer-Policy", "no-referrer");
  return copy;
}

/** Hands a Session's WebSocket to `volume`'s object, telling it who connected. */
function openSession(request: Request, env: Env, volume: VolumeConfig, principal: Principal): Promise<Response> | Response {
  if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
    return new Response("Expected a WebSocket upgrade", { status: 426 });
  }
  // Overwrite anything the client sent under the same names.
  const headers = new Headers(request.headers);
  headers.set(PRINCIPAL_HEADER, principal.name);
  headers.set(VOLUME_LABEL_HEADER, volume.label);
  return volumeObject(env, volume).fetch(new Request(request, { headers }));
}

/** Works out what `pathname` asks for, or `null` if it's nothing the Worker serves. */
function routeOf(pathname: string): Route | null {
  const session = SESSION_PATH.exec(pathname);
  if (session?.[1] !== undefined) {
    return { kind: "session", volume: session[1] };
  }
  const chunk = CHUNK_PATH.exec(pathname);
  if (chunk?.[1] !== undefined && chunk[2] !== undefined) {
    return { kind: "chunk", volume: chunk[1], hash: chunk[2] };
  }
  const file = FILE_PATH.exec(pathname);
  if (file?.[1] !== undefined && file[2] !== undefined) {
    return { kind: "file", volume: file[1], file: file[2] };
  }
  return null;
}

/**
 * The stub of `volume`'s object. Only configured Volumes reach here, so a
 * typo can't create an object in the wrong place (ADR 0003).
 */
function volumeObject(env: Env, volume: VolumeConfig): DurableObjectStub<VolumeObject> {
  const id = env.VOLUMES.idFromName(volume.id);
  return volume.locationHint === undefined
    ? env.VOLUMES.get(id)
    : env.VOLUMES.get(id, { locationHint: volume.locationHint });
}

/** `volume`'s keys, which the isolate gets from the Volume's object once (ADR 0023). */
function volumeKeys(env: Env, volume: VolumeConfig): Keyring {
  return keyring(volume.id, () => volumeObject(env, volume).chunkKey());
}

/** Reads the Worker's settings, logging and returning `null` if they're invalid. */
function loadConfig(env: Env): Config | null {
  try {
    // FLAREFS_TOKEN and FLAREFS_ADMIN_TOKEN are secrets, and FLAREFS_WEB is
    // optional, so none is in the generated Env type.
    const token = parseToken(Reflect.get(env, "FLAREFS_TOKEN"));
    return {
      token,
      adminToken: parseAdminToken(Reflect.get(env, "FLAREFS_ADMIN_TOKEN"), token),
      volumes: parseVolumes(env.FLAREFS_VOLUMES),
      web: parseWeb(Reflect.get(env, "FLAREFS_WEB")),
    };
  } catch (err) {
    if (err instanceof ConfigError) {
      console.error({ message: "refusing requests: bad configuration", error: err.message });
      return null;
    }
    throw err;
  }
}
