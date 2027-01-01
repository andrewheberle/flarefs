import type { VolumeKey } from "./cipher";

/**
 * Each Device's cache key for the Volume (ADR 0024): random, created the
 * first time the Device says Hello with its device ID, and released at
 * every Hello after. The client seals its caches with it, so a Device the
 * Volume stops answering can't read them. It's kept in the object's
 * storage wrapped by a key derived from the Volume's key (ADR 0023), and
 * is separate from the keys that seal chunks in R2.
 */

/** A cache key, in bytes. */
export const CACHE_KEY_LENGTH = 32;

/** AES-GCM's nonce for wrapping a cache key. */
const WRAP_NONCE_LENGTH = 12;

/** HKDF's info for the key that wraps cache keys. */
const WRAP_INFO = new TextEncoder().encode("flarefs device key wrap v1");

/** A device ID: 16 random bytes, as 32 lowercase hex characters. */
const DEVICE_ID = /^[0-9a-f]{32}$/;

/** Reports whether `id` is a device ID a client may send at Hello. */
export function isDeviceId(id: string): boolean {
  return DEVICE_ID.test(id);
}

/** The cache key's row in the object's storage. */
interface Row {
  readonly volume_key_id: string;
  readonly wrapped: ArrayBuffer;
}

/**
 * The cache key of the Device `device`, which the caller has checked with
 * {@link isDeviceId}: the one stored, unwrapped with `volumeKey`, or a new
 * one, wrapped and stored, if the Device has none. Two Hellos may run at
 * once, so the row is read again, in the same synchronous step as the
 * write, before a new key is stored. `beforeStoring` is called in that step
 * too, and throws if none may be.
 *
 * @throws Error if the stored key was wrapped under another Volume key, or
 * doesn't unwrap.
 */
export async function deviceKey(
  sql: SqlStorage,
  volumeKey: VolumeKey,
  device: string,
  now: bigint,
  beforeStoring: () => void = () => undefined,
): Promise<Uint8Array<ArrayBuffer>> {
  const wrapping = await wrappingKey(volumeKey);
  const stored = readRow(sql, device);
  if (stored !== null) {
    return unwrap(stored, wrapping, volumeKey, device);
  }
  const key = crypto.getRandomValues(new Uint8Array(CACHE_KEY_LENGTH));
  const nonce = crypto.getRandomValues(new Uint8Array(WRAP_NONCE_LENGTH));
  const ciphertext = await crypto.subtle.encrypt({ name: "AES-GCM", iv: nonce, additionalData: aad(device) }, wrapping, key);
  const wrapped = new Uint8Array(WRAP_NONCE_LENGTH + ciphertext.byteLength);
  wrapped.set(nonce);
  wrapped.set(new Uint8Array(ciphertext), WRAP_NONCE_LENGTH);

  // Another Hello from the Device may have stored a key while this one awaited.
  const raced = readRow(sql, device);
  if (raced !== null) {
    return unwrap(raced, wrapping, volumeKey, device);
  }
  beforeStoring();
  sql.exec(
    "INSERT INTO device_keys (device, volume_key_id, wrapped, created_ns) VALUES (?, ?, ?, CAST(? AS INTEGER))",
    device,
    volumeKey.id,
    wrapped.buffer,
    now.toString(),
  );
  return key;
}

/** The AES-GCM key that wraps cache keys, derived from the Volume's key. */
async function wrappingKey(volumeKey: VolumeKey): Promise<CryptoKey> {
  const base = await crypto.subtle.importKey("raw", volumeKey.key, "HKDF", false, ["deriveKey"]);
  return crypto.subtle.deriveKey(
    { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info: WRAP_INFO },
    base,
    { name: "AES-GCM", length: 256 },
    false,
    ["encrypt", "decrypt"],
  );
}

function readRow(sql: SqlStorage, device: string): Row | null {
  const row = sql.exec("SELECT volume_key_id, wrapped FROM device_keys WHERE device = ?", device).toArray()[0];
  if (row === undefined) {
    return null;
  }
  const { volume_key_id, wrapped } = row;
  if (typeof volume_key_id !== "string" || !(wrapped instanceof ArrayBuffer)) {
    throw new Error("malformed device_keys row");
  }
  return { volume_key_id, wrapped };
}

async function unwrap(row: Row, wrapping: CryptoKey, volumeKey: VolumeKey, device: string): Promise<Uint8Array<ArrayBuffer>> {
  if (row.volume_key_id !== volumeKey.id) {
    throw new Error(`the Device's cache key is wrapped under Volume key ${row.volume_key_id}, not ${volumeKey.id}`);
  }
  const bytes = new Uint8Array(row.wrapped);
  const key = await crypto.subtle.decrypt(
    { name: "AES-GCM", iv: bytes.subarray(0, WRAP_NONCE_LENGTH), additionalData: aad(device) },
    wrapping,
    bytes.subarray(WRAP_NONCE_LENGTH),
  );
  return new Uint8Array(key);
}

/** Binds a wrapped cache key to its Device, so one Device's row can't pass as another's. */
function aad(device: string): Uint8Array {
  return new TextEncoder().encode(`flarefs device key ${device}`);
}
