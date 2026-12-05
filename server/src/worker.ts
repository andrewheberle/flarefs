import { authenticate } from "./auth";
import { serveChunk } from "./chunks";
import { ConfigError, parseToken, parseVolumes, type VolumeConfig } from "./config";

import { PRINCIPAL_HEADER, VOLUME_LABEL_HEADER, type VolumeObject } from "./volume/object";

export { VolumeObject } from "./volume/object";

/** A Session's WebSocket: `/v1/volumes/<volume ID>/session`. */
const SESSION_PATH = /^\/v1\/volumes\/([^/]+)\/session$/;

/** A chunk: `/v1/volumes/<volume ID>/chunks/<sha256>` (design review §3.2.6). */
const CHUNK_PATH = /^\/v1\/volumes\/([^/]+)\/chunks\/([^/]+)$/;

/** What a request's path asks for. */
type Route =
  | { readonly kind: "session"; readonly volume: string }
  | { readonly kind: "chunk"; readonly volume: string; readonly hash: string };

export default {
  /**
   * Authenticates each request, then hands a Session's WebSocket to its
   * Volume's object, or serves a chunk.
   */
  async fetch(request, env, ctx): Promise<Response> {
    const config = loadConfig(env);
    if (config === null) {
      return new Response("Server misconfigured", { status: 500 });
    }
    const { token, volumes } = config;

    // Authenticate before anything else, so the responses reveal nothing
    // about which Volumes exist.
    const principal = await authenticate(request, token);
    if (principal === null) {
      return new Response("Unauthorized", {
        status: 401,
        headers: { "WWW-Authenticate": 'Bearer realm="flarefs"' },
      });
    }

    const route = routeOf(new URL(request.url).pathname);
    const volume = volumes.find((v) => v.id === route?.volume);
    if (route === null || volume === undefined) {
      return new Response("Not found", { status: 404 });
    }
    switch (route.kind) {
      case "session": {
        if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
          return new Response("Expected a WebSocket upgrade", { status: 426 });
        }
        // Tell the object who connected, overwriting anything the client
        // sent under the same names.
        const headers = new Headers(request.headers);
        headers.set(PRINCIPAL_HEADER, principal.name);
        headers.set(VOLUME_LABEL_HEADER, volume.label);
        return volumeObject(env, volume).fetch(new Request(request, { headers }));
      }
      case "chunk":
        return serveChunk(
          request,
          {
            bucket: env.CHUNKS,
            cache: caches.default,
            store: (hash, body) => volumeObject(env, volume).storeChunk(volume.id, hash, body),
            waitUntil: (promise) => {
              ctx.waitUntil(promise);
            },
          },
          volume.id,
          route.hash,
        );
      default: {
        const unhandled: never = route;
        throw new Error(`unhandled route ${JSON.stringify(unhandled)}`);
      }
    }
  },
} satisfies ExportedHandler<Env>;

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

/** Reads the Worker's settings, logging and returning `null` if they're invalid. */
function loadConfig(env: Env): { token: string; volumes: readonly VolumeConfig[] } | null {
  try {
    // FLAREFS_TOKEN is a secret, so it isn't in the generated Env type.
    return {
      token: parseToken(Reflect.get(env, "FLAREFS_TOKEN")),
      volumes: parseVolumes(env.FLAREFS_VOLUMES),
    };
  } catch (err) {
    if (err instanceof ConfigError) {
      console.error({ message: "refusing requests: bad configuration", error: err.message });
      return null;
    }
    throw err;
  }
}
