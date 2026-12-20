import { create } from "@bufbuild/protobuf";
import { DeviceSettingsSchema, type DeviceSettings } from "../gen/flarefs/v1/flarefs_pb";
import { isDeviceId } from "./devices";

/**
 * **Device settings** (ADR 0029): telemetry settings a Volume gives each
 * Device at Hello. The `device_settings` table holds a row for the Volume's
 * own set, under the empty string, and one for each Device with a set of its
 * own, under its device ID. A set is stored as JSON, and validated again as
 * it's read back, as storage is a trust boundary.
 *
 * At a Hello, the Device's set wins over the Volume's field by field, except
 * that the endpoint and headers are one pair: both come from whichever set
 * gives an endpoint, the Device's first. A Device's endpoint never gets the
 * Volume's headers, which may be another endpoint's credentials.
 *
 * Settings aren't carried across a Rollback, so they go back with the rest
 * of the storage, and a Backup's export doesn't hold them: header values,
 * which may be credentials, stay in the object.
 */

/** One set of Device settings, as an operator gives it and as it's stored. Every field is optional. */
export interface Settings {
  readonly traces?: boolean;
  readonly metrics?: boolean;
  readonly logs?: boolean;
  /** An `https` OTLP/HTTP endpoint. */
  readonly endpoint?: string;
  /** Headers for the endpoint, by name. Only with an endpoint. Never logged nor returned. */
  readonly headers?: Readonly<Record<string, string>>;
  /** `--trace-min-duration`, in milliseconds. */
  readonly traceMinDurationMs?: number;
}

/** Thrown for a set of settings that isn't valid. Its message never holds a header value. */
export class SettingsError extends Error {
  override readonly name = "SettingsError";
}

/** The most characters in an endpoint. */
export const MAX_ENDPOINT_LENGTH = 2048;
/** The most headers in a set. */
export const MAX_HEADERS = 16;
/** The most characters in a header's name. */
export const MAX_HEADER_NAME_LENGTH = 64;
/** The most characters in a header's value. */
export const MAX_HEADER_VALUE_LENGTH = 4096;
/** The longest trace minimum duration, in milliseconds: an hour. */
export const MAX_TRACE_MIN_DURATION_MS = 3_600_000;

/** The key of the Volume's own set. */
const VOLUME = "";

const FIELDS: ReadonlySet<string> = new Set(["traces", "metrics", "logs", "endpoint", "headers", "traceMinDurationMs"]);

/** An HTTP token (RFC 9110), as a header's name must be. */
const TOKEN = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/;

/** Visible ASCII and spaces, starting and ending with a visible character. */
const HEADER_VALUE = /^[\x21-\x7e](?:[\x20-\x7e]*[\x21-\x7e])?$/;

/**
 * Checks `value` is a valid set of settings, from an operator or from
 * storage, and returns it as one.
 *
 * @throws {@link SettingsError} naming what's wrong, but never a header value.
 */
export function parseSettings(value: unknown): Settings {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    throw new SettingsError("settings must be a JSON object");
  }
  const fields: Record<string, unknown> = { ...value };
  for (const key of Object.keys(fields)) {
    if (!FIELDS.has(key)) {
      throw new SettingsError(`unknown setting ${JSON.stringify(key.slice(0, 64))}`);
    }
  }
  const settings: { -readonly [K in keyof Settings]: Settings[K] } = {};
  for (const name of ["traces", "metrics", "logs"] as const) {
    const flag = fields[name];
    if (flag !== undefined) {
      if (typeof flag !== "boolean") {
        throw new SettingsError(`${name} must be true or false`);
      }
      settings[name] = flag;
    }
  }
  if (fields.endpoint !== undefined) {
    settings.endpoint = parseEndpoint(fields.endpoint);
  }
  if (fields.headers !== undefined) {
    if (settings.endpoint === undefined) {
      throw new SettingsError("headers need an endpoint: they go only to the endpoint they're set with");
    }
    settings.headers = parseHeaders(fields.headers);
  }
  const duration = fields.traceMinDurationMs;
  if (duration !== undefined) {
    if (typeof duration !== "number" || !Number.isInteger(duration) || duration < 0 || duration > MAX_TRACE_MIN_DURATION_MS) {
      throw new SettingsError(`traceMinDurationMs must be a whole number of milliseconds from 0 to ${String(MAX_TRACE_MIN_DURATION_MS)}`);
    }
    settings.traceMinDurationMs = duration;
  }
  return settings;
}

function parseEndpoint(value: unknown): string {
  if (typeof value !== "string" || value.length === 0 || value.length > MAX_ENDPOINT_LENGTH) {
    throw new SettingsError(`endpoint must be a URL of 1 to ${String(MAX_ENDPOINT_LENGTH)} characters`);
  }
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    throw new SettingsError("endpoint must be a URL");
  }
  if (url.protocol !== "https:") {
    throw new SettingsError("endpoint must be an https URL");
  }
  // Credentials go in the headers, which are never returned; the endpoint is.
  if (url.username !== "" || url.password !== "") {
    throw new SettingsError("endpoint must not hold credentials: put them in headers");
  }
  return value;
}

function parseHeaders(value: unknown): Record<string, string> {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    throw new SettingsError("headers must be a JSON object of names and values");
  }
  const entries = Object.entries(value);
  if (entries.length > MAX_HEADERS) {
    throw new SettingsError(`at most ${String(MAX_HEADERS)} headers`);
  }
  const seen = new Set<string>();
  const headers: [string, string][] = [];
  for (const [name, header] of entries) {
    if (name.length > MAX_HEADER_NAME_LENGTH || !TOKEN.test(name)) {
      throw new SettingsError(`a header's name must be an HTTP token of at most ${String(MAX_HEADER_NAME_LENGTH)} characters`);
    }
    if (seen.has(name.toLowerCase())) {
      throw new SettingsError(`header ${name} is given twice`);
    }
    seen.add(name.toLowerCase());
    if (typeof header !== "string" || header.length > MAX_HEADER_VALUE_LENGTH || !HEADER_VALUE.test(header)) {
      throw new SettingsError(
        `header ${name}'s value must be 1 to ${String(MAX_HEADER_VALUE_LENGTH)} visible ASCII characters, with spaces only between them`,
      );
    }
    headers.push([name, header]);
  }
  // Own properties, as an assignment to a header named __proto__ would set
  // the object's prototype instead.
  return Object.fromEntries(headers);
}

function keyOf(device: string | null): string {
  if (device === null) {
    return VOLUME;
  }
  if (!isDeviceId(device)) {
    throw new SettingsError("the device ID must be 32 lowercase hex characters");
  }
  return device;
}

/**
 * Replaces the set of settings for `device`, or the Volume's own set if
 * it's `null`, with `settings`, validated first. A Device the Volume hasn't
 * seen yet can be given a set.
 *
 * @throws {@link SettingsError} if `settings` or `device` isn't valid.
 */
export function putSettings(sql: SqlStorage, device: string | null, settings: unknown): Settings {
  const key = keyOf(device);
  const valid = parseSettings(settings);
  sql.exec(
    "INSERT INTO device_settings (device, settings) VALUES (?, ?) ON CONFLICT (device) DO UPDATE SET settings = excluded.settings",
    key,
    JSON.stringify(valid),
  );
  return valid;
}

/**
 * Removes the set of settings for `device`, or the Volume's own set if it's `null`.
 *
 * @returns Whether there was one.
 * @throws {@link SettingsError} if `device` isn't a device ID.
 */
export function deleteSettings(sql: SqlStorage, device: string | null): boolean {
  return sql.exec("DELETE FROM device_settings WHERE device = ?", keyOf(device)).rowsWritten > 0;
}

/** Whether `device`, or the Volume if it's `null`, has a stored set of settings, valid or not. */
export function hasSettings(sql: SqlStorage, device: string | null): boolean {
  return sql.exec("SELECT 1 FROM device_settings WHERE device = ?", keyOf(device)).toArray().length > 0;
}


/**
 * The stored set of settings for `device`, or the Volume's own set if it's
 * `null`, or `null` if there's none.
 *
 * @throws {@link SettingsError} if `device` isn't a device ID, or the stored set isn't valid.
 */
export function readSettings(sql: SqlStorage, device: string | null): Settings | null {
  const row = sql.exec("SELECT settings FROM device_settings WHERE device = ?", keyOf(device)).toArray()[0];
  if (row === undefined) {
    return null;
  }
  const { settings } = row;
  if (typeof settings !== "string") {
    throw new SettingsError("a stored set of settings isn't text");
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(settings);
  } catch {
    throw new SettingsError("a stored set of settings isn't JSON");
  }
  return parseSettings(parsed);
}

/** What a header's value is shown as: values are never returned. */
export const HIDDEN = "<set>";

/** A set of settings as the admin routes show it: every field, but each header's value hidden as {@link HIDDEN}. */
export type SettingsView = Omit<Settings, "headers"> & { readonly headers?: Readonly<Record<string, typeof HIDDEN>> };

/** Returns `settings` with each header's value hidden. */
export function viewOf(settings: Settings): SettingsView {
  const { headers, ...rest } = settings;
  return headers === undefined ? rest : { ...rest, headers: Object.fromEntries(Object.keys(headers).map((name) => [name, HIDDEN])) };
}

/** The fields that differ between two sets, either of which may be none, by name. A header's value counts, but isn't given. */
export function changedFields(before: Settings | null, after: Settings | null): string[] {
  const names = ["traces", "metrics", "logs", "endpoint", "headers", "traceMinDurationMs"] as const;
  return names.filter((name) => JSON.stringify(before?.[name]) !== JSON.stringify(after?.[name]));
}

/** A Device the Volume has seen, or has a set of settings for. */
export interface DeviceSeen {
  readonly device: string;
  /** When it first said Hello, in milliseconds since the epoch, or `null` if it hasn't yet. */
  readonly firstHelloMs: number | null;
  /** Whether it has a set of settings of its own. */
  readonly ownSettings: boolean;
}

/** Every Device the Volume has seen, from its cache keys (ADR 0024), and every Device with settings of its own, by ID. */
export function devicesSeen(sql: SqlStorage): DeviceSeen[] {
  const seen = new Map<string, DeviceSeen>();
  for (const row of sql.exec("SELECT device, CAST(created_ns AS TEXT) AS created FROM device_keys")) {
    const { device, created } = row;
    if (typeof device !== "string" || typeof created !== "string") {
      throw new Error("malformed device_keys row");
    }
    seen.set(device, { device, firstHelloMs: Number(BigInt(created) / 1_000_000n), ownSettings: false });
  }
  for (const row of sql.exec("SELECT device FROM device_settings WHERE device != ?", VOLUME)) {
    const { device } = row;
    if (typeof device !== "string") {
      throw new Error("malformed device_settings row");
    }
    seen.set(device, { device, firstHelloMs: seen.get(device)?.firstHelloMs ?? null, ownSettings: true });
  }
  return [...seen.values()].sort((a, b) => a.device.localeCompare(b.device));
}

/**
 * Merges the Volume's set and a Device's own: field by field, with the
 * Device's winning, but the endpoint and its headers as one pair, from
 * whichever set gives an endpoint, the Device's first.
 */
export function mergeSettings(volume: Settings | null, device: Settings | null): Settings {
  const pick = <K extends keyof Settings>(key: K): Settings[K] => device?.[key] ?? volume?.[key];
  const endpointFrom = device?.endpoint !== undefined ? device : volume?.endpoint !== undefined ? volume : null;
  const merged: { -readonly [K in keyof Settings]: Settings[K] } = {};
  for (const key of ["traces", "metrics", "logs", "traceMinDurationMs"] as const) {
    const value = pick(key);
    if (value !== undefined) {
      Object.assign(merged, { [key]: value });
    }
  }
  if (endpointFrom?.endpoint !== undefined) {
    merged.endpoint = endpointFrom.endpoint;
    if (endpointFrom.headers !== undefined) {
      merged.headers = endpointFrom.headers;
    }
  }
  return merged;
}

/**
 * The Device settings for a Hello from `device`: at most two rows read,
 * the Volume's set and the Device's own, merged by {@link mergeSettings}.
 * `undefined` if the Hello named no Device or neither set has anything. A
 * set that isn't valid is logged, without its values, and left out, so a
 * bad row costs telemetry rather than the mount.
 */
export function helloSettings(sql: SqlStorage, device: string | null): DeviceSettings | undefined {
  if (device === null) {
    return undefined;
  }
  const read = (of: string | null): Settings | null => {
    try {
      return readSettings(sql, of);
    } catch (err) {
      console.error({
        message: "a stored set of Device settings isn't valid",
        device: of ?? "(the Volume's)",
        error: err instanceof Error ? err.message : String(err),
      });
      return null;
    }
  };
  const merged = mergeSettings(read(null), read(device));
  if (Object.keys(merged).length === 0) {
    return undefined;
  }
  return create(DeviceSettingsSchema, {
    telemetry: {
      ...(merged.traces === undefined ? {} : { traces: merged.traces }),
      ...(merged.metrics === undefined ? {} : { metrics: merged.metrics }),
      ...(merged.logs === undefined ? {} : { logs: merged.logs }),
      ...(merged.endpoint === undefined ? {} : { endpoint: merged.endpoint }),
      headers: { ...merged.headers },
      ...(merged.traceMinDurationMs === undefined ? {} : { traceMinDurationMs: merged.traceMinDurationMs }),
    },
  });
}
