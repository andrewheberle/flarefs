import type { Principal } from "./auth";
import { ConfigError } from "./config";
import { SERVICE_PREFIX } from "./service";

/**
 * The header a native client sends its Chunk pass in on chunk requests,
 * beside its bearer token (ADR 0046). A pass is a credential, so the name
 * contains "token": Workers Logs keep a request header's value unless its
 * name contains auth, jwt, key, secret or token.
 */
export const CHUNK_PASS_HEADER = "X-FlareFS-Chunk-Pass-Token";

/**
 * The header older clients send their Chunk pass in, which Workers
 * Logs keep in full. Still read, after {@link CHUNK_PASS_HEADER}, so those
 * clients skip KV until they upgrade; #548 removes it.
 */
export const OLD_CHUNK_PASS_HEADER = "X-FlareFS-Chunk-Pass";

/** The shortest `FLAREFS_CHUNK_PASS_KEY` taken. `openssl rand -hex 32` gives 64 characters. */
export const MIN_CHUNK_PASS_KEY_LENGTH = 32;

/** The longest Chunk pass the Worker reads, well past any it issues, so a client can't make it hash megabytes. */
const MAX_PASS_LENGTH = 2048;

/** The version a pass starts with, so its format can change. */
const VERSION = "v1";

/** Who a Chunk pass is for: a native client's Session on one Volume, until its sign-in expires. */
export interface PassHolder {
  /** The Volume's ID. */
  readonly volume: string;
  /** The Principal's name. */
  readonly principal: string;
  /** The Grant's own key. */
  readonly grant: string;
  /** The Device the Grant is tied to. */
  readonly device: string;
  /** When the sign-in expires, in milliseconds since the epoch. */
  readonly expires: number;
}

/** What a Session's attachment tells of its sign-in, for {@link holderOf}. */
export interface SessionSignIn {
  readonly principal: string;
  readonly grant: string | null;
  readonly device: string | null;
  readonly expires: number | null;
  /** Whether the Worker holds the Session for one MCP tool call. */
  readonly tool: boolean;
}

/**
 * Reads `FLAREFS_CHUNK_PASS_KEY`, an optional secret: unset, no passes are
 * issued or taken.
 *
 * @returns the secret, or `null` if it isn't set.
 * @throws {@link ConfigError} if it's set but isn't a string of at least {@link MIN_CHUNK_PASS_KEY_LENGTH} characters.
 */
export function parseChunkPassKey(value: unknown): string | null {
  if (value === undefined || value === null) {
    return null;
  }
  if (typeof value !== "string" || value.length < MIN_CHUNK_PASS_KEY_LENGTH) {
    throw new ConfigError(`FLAREFS_CHUNK_PASS_KEY must be at least ${String(MIN_CHUNK_PASS_KEY_LENGTH)} characters, if set`);
  }
  return value;
}

/** Each secret's HMAC key, imported once an isolate. */
const keys = new Map<string, Promise<CryptoKey>>();

function hmacKey(secret: string): Promise<CryptoKey> {
  let key = keys.get(secret);
  if (key === undefined) {
    key = crypto.subtle.importKey("raw", new TextEncoder().encode(secret), { name: "HMAC", hash: "SHA-256" }, false, ["sign", "verify"]);
    keys.set(secret, key);
  }
  return key;
}

/**
 * Who a Session's Chunk pass would be for, or `null` if it gets none: only
 * a native client's sign-in that expires, with a Grant and a Device, gets
 * one. A Service account's never expires or renews, a tool call's Session
 * reads no chunks, and the web app signs in on no Device (ADR 0046).
 */
export function holderOf(volume: string, signIn: SessionSignIn): PassHolder | null {
  const { principal, grant, device, expires, tool } = signIn;
  if (tool || principal.startsWith(SERVICE_PREFIX) || grant === null || device === null || expires === null) {
    return null;
  }
  return { volume, principal, grant, device, expires };
}

/** Issues a Chunk pass for `holder`, signed with `secret`. */
export async function issueChunkPass(secret: string, holder: PassHolder): Promise<string> {
  const payload = base64url(
    new TextEncoder().encode(JSON.stringify({ v: holder.volume, p: holder.principal, g: holder.grant, d: holder.device, e: holder.expires })),
  );
  const signed = `${VERSION}.${payload}`;
  const mac = await crypto.subtle.sign("HMAC", await hmacKey(secret), new TextEncoder().encode(signed));
  return `${signed}.${base64url(new Uint8Array(mac))}`;
}

/**
 * Checks a Chunk pass for Volume `volume` at `now`: its signature with
 * `secret`, that it names the Volume, and that it hasn't expired. It reads
 * no KV and calls nothing (ADR 0046).
 *
 * @returns the Principal the pass is for, or `null` if it isn't valid here.
 */
export async function checkChunkPass(secret: string, pass: string, volume: string, now: number): Promise<Principal | null> {
  if (pass.length > MAX_PASS_LENGTH) {
    return null;
  }
  const parts = pass.split(".");
  if (parts.length !== 3 || parts[0] !== VERSION) {
    return null;
  }
  const [, payload = "", mac = ""] = parts;
  const macBytes = unbase64url(mac);
  const payloadBytes = unbase64url(payload);
  if (macBytes === null || payloadBytes === null) {
    return null;
  }
  const valid = await crypto.subtle.verify("HMAC", await hmacKey(secret), macBytes, new TextEncoder().encode(`${VERSION}.${payload}`));
  if (!valid) {
    return null;
  }
  // Signed by this Worker, but checked as any data crossing a trust boundary.
  let claims: unknown;
  try {
    claims = JSON.parse(new TextDecoder().decode(payloadBytes));
  } catch {
    return null;
  }
  if (typeof claims !== "object" || claims === null) {
    return null;
  }
  const v: unknown = Reflect.get(claims, "v");
  const p: unknown = Reflect.get(claims, "p");
  const g: unknown = Reflect.get(claims, "g");
  const d: unknown = Reflect.get(claims, "d");
  const e: unknown = Reflect.get(claims, "e");
  if (
    typeof v !== "string" ||
    typeof p !== "string" ||
    p === "" ||
    typeof g !== "string" ||
    g === "" ||
    typeof d !== "string" ||
    d === "" ||
    typeof e !== "number" ||
    !Number.isSafeInteger(e)
  ) {
    return null;
  }
  if (v !== volume || e <= now) {
    return null;
  }
  return { name: p, grant: g, device: d, expires: e };
}

function base64url(bytes: Uint8Array): string {
  let binary = "";
  for (const b of bytes) {
    binary += String.fromCharCode(b);
  }
  return btoa(binary).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

function unbase64url(text: string): Uint8Array<ArrayBuffer> | null {
  if (!/^[A-Za-z0-9_-]*$/.test(text)) {
    return null;
  }
  try {
    const binary = atob(text.replaceAll("-", "+").replaceAll("_", "/"));
    return Uint8Array.from(binary, (c) => c.charCodeAt(0));
  } catch {
    return null;
  }
}
