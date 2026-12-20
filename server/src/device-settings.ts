import type { SettingsChange, SettingsRemoval } from "./volume/object";
import type { DeviceSeen, SettingsView } from "./volume/settings";

/**
 * The operator's routes for a Volume's Device settings (ADR 0029):
 * `/v1/admin/volumes/<volume ID>/device-settings` for the Volume's own set,
 * and `/<device ID>` under it for one Device's. The caller has already
 * authenticated the request by the admin token, and checked the Device ID.
 */

/** What the routes need from one Volume's object. */
export interface DeviceSettingsAccess {
  readonly put: (device: string | null, settings: unknown) => Promise<SettingsChange>;
  readonly remove: (device: string | null) => Promise<SettingsRemoval>;
  readonly read: (device: string | null) => Promise<SettingsView | null>;
  readonly devices: () => Promise<readonly DeviceSeen[]>;
}

/** A Device as the Volume's listing shows it. */
export interface ListedDevice {
  readonly device: string;
  /** When it first said Hello, or `null` if it hasn't yet. */
  readonly firstHello: string | null;
  /** Whether it has a set of settings of its own. */
  readonly ownSettings: boolean;
}

/** What `GET` on a Volume's path answers. */
export interface VolumeSettingsAnswer {
  readonly volume: string;
  readonly settings: SettingsView | null;
  readonly devices: readonly ListedDevice[];
}

/** What `GET` on a Device's path, and `PUT` on either, answer. */
export interface SettingsAnswer {
  readonly volume: string;
  /** The Device, or `null` for the Volume's own set. */
  readonly device: string | null;
  readonly settings: SettingsView | null;
}

/**
 * The largest request body taken. The largest valid set is about 135 KiB as
 * JSON, with 16 headers of 4096 characters that are all quotes or
 * backslashes, so each is escaped, and this leaves room for whitespace.
 */
export const MAX_BODY_BYTES = 256 * 1024;

const NO_STORE = { "Cache-Control": "no-store" };

/**
 * Answers a request for the Device settings of `device` in `volume`, or the
 * Volume's own if `device` is `null`:
 *
 * - `GET` answers the set with header values hidden, and on the Volume's
 *   path, the Devices the Volume has seen or has settings for.
 * - `PUT` replaces the set with the JSON body, validated, and answers it as
 *   `GET` would. An invalid one is refused with 400.
 * - `DELETE` removes the set, answering 204.
 *
 * A change logs one line, naming the fields that changed, and whether the
 * set was created or removed, never a header's value.
 */
export async function serveDeviceSettings(request: Request, access: DeviceSettingsAccess, volume: string, device: string | null): Promise<Response> {
  switch (request.method) {
    case "GET": {
      if (device !== null) {
        const answer: SettingsAnswer = { volume, device, settings: await access.read(device) };
        return Response.json(answer, { headers: NO_STORE });
      }
      const [settings, devices] = await Promise.all([access.read(null), access.devices()]);
      const answer: VolumeSettingsAnswer = {
        volume,
        settings,
        devices: devices.map((d) => ({
          device: d.device,
          firstHello: d.firstHelloMs === null ? null : new Date(d.firstHelloMs).toISOString(),
          ownSettings: d.ownSettings,
        })),
      };
      return Response.json(answer, { headers: NO_STORE });
    }
    case "PUT": {
      const body = await readJson(request);
      if (body.kind === "refused") {
        return text(body.status, body.error);
      }
      const change = await access.put(device, body.value);
      if (change.kind === "invalid") {
        return text(400, change.error);
      }
      logChange(volume, device, change.changed, change.created ? "created" : null);
      const answer: SettingsAnswer = { volume, device, settings: change.view };
      return Response.json(answer, { headers: NO_STORE });
    }
    case "DELETE": {
      const removal = await access.remove(device);
      logChange(volume, device, removal.changed, removal.removed ? "removed" : null);
      return new Response(null, { status: 204, headers: NO_STORE });
    }
    default:
      return new Response("Method not allowed", { status: 405, headers: { Allow: "GET, PUT, DELETE", ...NO_STORE } });
  }
}

/**
 * Logs a change, if there was one: `set` says whether the set itself was
 * created or removed, which an empty one can be with no field changing.
 */
function logChange(volume: string, device: string | null, changed: readonly string[], set: "created" | "removed" | null): void {
  if (set !== null) {
    console.log({ message: "changed Device settings", volume, device, set, changed });
  } else if (changed.length > 0) {
    console.log({ message: "changed Device settings", volume, device, changed });
  }
}

type Body = { readonly kind: "json"; readonly value: unknown } | { readonly kind: "refused"; readonly status: number; readonly error: string };

/** The request's body as JSON, or why it was refused. */
async function readJson(request: Request): Promise<Body> {
  const declared = request.headers.get("Content-Length");
  if (declared !== null && Number(declared) > MAX_BODY_BYTES) {
    return { kind: "refused", status: 413, error: `A set of settings is at most ${String(MAX_BODY_BYTES)} bytes` };
  }
  const body = await request.text();
  if (body.length > MAX_BODY_BYTES) {
    return { kind: "refused", status: 413, error: `A set of settings is at most ${String(MAX_BODY_BYTES)} bytes` };
  }
  try {
    return { kind: "json", value: JSON.parse(body) };
  } catch {
    return { kind: "refused", status: 400, error: "The body must be JSON" };
  }
}

function text(status: number, message: string): Response {
  return new Response(message, { status, headers: NO_STORE });
}
