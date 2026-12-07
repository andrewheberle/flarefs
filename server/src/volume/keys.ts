/**
 * A Volume's key and the master key that wraps it (ADR 0023). The master key
 * is a secret in the Secrets Store, which only the Volume's object reads.
 * Each Volume's key is random, created the first time the object needs it,
 * and kept in the object's storage wrapped by the master key, with the ID of
 * the master key that wrapped it.
 */

import { VOLUME_KEY_LENGTH, toHex, type VolumeKey } from "./cipher";

/** The master key, in bytes: its secret is these in base64. */
const MASTER_KEY_LENGTH = 32;

/** AES-GCM's nonce for wrapping a Volume's key. */
const WRAP_NONCE_LENGTH = 12;

/** The message the master key's ID is the HMAC of. */
const MASTER_ID_INFO = new TextEncoder().encode("flarefs master key id v1");

/** The master key, ready to wrap and unwrap Volume keys. */
export interface MasterKey {
  /**
   * Tells this master key from another without revealing it: the first 8
   * bytes of an HMAC under it, in lowercase hex. A wrapped Volume key records
   * it, so rotation (#189) can tell which master key to unwrap with.
   */
  readonly id: string;
  /** The key, for AES-GCM, and not extractable. */
  readonly key: CryptoKey;
}

/** A master key that's missing or malformed: a configuration error. */
export class MasterKeyError extends Error {
  override readonly name = "MasterKeyError";
}

/**
 * Reads the master key from its Secrets Store binding: 32 bytes, in base64,
 * as `openssl rand -base64 32` prints them.
 *
 * @throws MasterKeyError if there's no binding, no secret, or the secret
 * isn't 32 bytes in base64.
 */
export async function readMasterKey(binding: unknown): Promise<MasterKey> {
  if (typeof binding !== "object" || binding === null || !("get" in binding) || typeof binding.get !== "function") {
    throw new MasterKeyError("FLAREFS_MASTER_KEY isn't bound to a Secrets Store secret");
  }
  let value: unknown;
  try {
    // The binding is checked to have a get method, and the Secrets Store's
    // get takes no arguments.
    value = await (binding as SecretsStoreSecret).get();
  } catch (err) {
    throw new MasterKeyError(`reading FLAREFS_MASTER_KEY: ${err instanceof Error ? err.message : String(err)}`);
  }
  const raw = typeof value === "string" ? fromBase64(value.trim()) : null;
  if (raw?.byteLength !== MASTER_KEY_LENGTH) {
    throw new MasterKeyError(`FLAREFS_MASTER_KEY must be ${String(MASTER_KEY_LENGTH)} random bytes in base64`);
  }
  const hmac = await crypto.subtle.importKey("raw", raw, { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  const id = toHex(await crypto.subtle.sign("HMAC", hmac, MASTER_ID_INFO)).slice(0, 16);
  const key = await crypto.subtle.importKey("raw", raw, "AES-GCM", false, ["encrypt", "decrypt"]);
  return { id, key };
}

/** The Volume key's row in the object's storage. */
interface Row {
  readonly key_id: string;
  readonly wrapped: ArrayBuffer;
  readonly master_id: string;
}

/**
 * The Volume's key: the one stored, unwrapped with `master`, or a new one,
 * wrapped and stored, if the Volume has none. A point-in-time restore to
 * before the key was created makes a new one; chunks sealed under the old
 * key are then lost with it, as everything else written after the restore
 * point is.
 *
 * Two calls may run at once, so the row is read again, in the same
 * synchronous step as the insert, before a new key is stored.
 *
 * @throws Error if the stored key was wrapped by another master key, which
 * rotation (#189) will handle, or doesn't unwrap.
 */
export async function volumeKey(sql: SqlStorage, master: MasterKey, now: bigint): Promise<VolumeKey> {
  const stored = readRow(sql);
  if (stored !== null) {
    return unwrap(stored, master);
  }
  const key = crypto.getRandomValues(new Uint8Array(VOLUME_KEY_LENGTH));
  const id = toHex(crypto.getRandomValues(new Uint8Array(16)));
  const nonce = crypto.getRandomValues(new Uint8Array(WRAP_NONCE_LENGTH));
  const ciphertext = await crypto.subtle.encrypt({ name: "AES-GCM", iv: nonce, additionalData: wrapAad(id) }, master.key, key);
  const wrapped = new Uint8Array(WRAP_NONCE_LENGTH + ciphertext.byteLength);
  wrapped.set(nonce);
  wrapped.set(new Uint8Array(ciphertext), WRAP_NONCE_LENGTH);

  // Another call may have stored a key while this one awaited.
  const raced = readRow(sql);
  if (raced !== null) {
    return unwrap(raced, master);
  }
  sql.exec(
    "INSERT INTO volume_key (only, key_id, wrapped, master_id, created_ns) VALUES (1, ?, ?, ?, CAST(? AS INTEGER))",
    id,
    wrapped.buffer,
    master.id,
    now.toString(),
  );
  return { id, key: key.buffer };
}

function readRow(sql: SqlStorage): Row | null {
  const row = sql.exec("SELECT key_id, wrapped, master_id FROM volume_key").toArray()[0];
  if (row === undefined) {
    return null;
  }
  const { key_id, wrapped, master_id } = row;
  if (typeof key_id !== "string" || !(wrapped instanceof ArrayBuffer) || typeof master_id !== "string") {
    throw new Error("malformed volume_key row");
  }
  return { key_id, wrapped, master_id };
}

async function unwrap(row: Row, master: MasterKey): Promise<VolumeKey> {
  if (row.master_id !== master.id) {
    throw new MasterKeyError(
      `the Volume's key is wrapped by master key ${row.master_id}, but FLAREFS_MASTER_KEY is ${master.id}`,
    );
  }
  const bytes = new Uint8Array(row.wrapped);
  const key = await crypto.subtle.decrypt(
    { name: "AES-GCM", iv: bytes.subarray(0, WRAP_NONCE_LENGTH), additionalData: wrapAad(row.key_id) },
    master.key,
    bytes.subarray(WRAP_NONCE_LENGTH),
  );
  return { id: row.key_id, key };
}

/** Binds a wrapped key to its ID, so one Volume key's wrapping can't pass as another's. */
function wrapAad(id: string): Uint8Array {
  return new TextEncoder().encode(`flarefs volume key ${id}`);
}

/** Decodes standard base64, or returns `null` if `text` isn't base64. */
function fromBase64(text: string): Uint8Array<ArrayBuffer> | null {
  if (!/^[A-Za-z0-9+/]*={0,2}$/.test(text)) {
    return null;
  }
  try {
    return Uint8Array.from(atob(text), (c) => c.charCodeAt(0));
  } catch {
    return null;
  }
}
