import { authenticate } from "./auth";
import { ConfigError, parseToken, parseVolumes, type VolumeConfig } from "./config";

import { PRINCIPAL_HEADER, VOLUME_LABEL_HEADER } from "./volume/object";

export { VolumeObject } from "./volume/object";

/** A Session's WebSocket: `/v1/volumes/<volume ID>/session`. */
const SESSION_PATH = /^\/v1\/volumes\/([^/]+)\/session$/;

export default {
  /** Authenticates each request, then hands a Session's WebSocket to its Volume's object. */
  async fetch(request, env): Promise<Response> {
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

    const match = SESSION_PATH.exec(new URL(request.url).pathname);
    const volume = volumes.find((v) => v.id === match?.[1]);
    if (volume === undefined) {
      return new Response("Not found", { status: 404 });
    }
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return new Response("Expected a WebSocket upgrade", { status: 426 });
    }
    // Unknown IDs were refused above, so a typo can't create an object in the
    // wrong place (ADR 0003).
    const id = env.VOLUMES.idFromName(volume.id);
    const stub =
      volume.locationHint === undefined
        ? env.VOLUMES.get(id)
        : env.VOLUMES.get(id, { locationHint: volume.locationHint });
    // Tell the object who connected, overwriting anything the client sent
    // under the same names.
    const headers = new Headers(request.headers);
    headers.set(PRINCIPAL_HEADER, principal.name);
    headers.set(VOLUME_LABEL_HEADER, volume.label);
    return stub.fetch(new Request(request, { headers }));
  },
} satisfies ExportedHandler<Env>;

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
