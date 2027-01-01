/**
 * A Volume's key and the master key that wraps it (ADR 0023). The master key
 * is a secret in the Secrets Store, which only the Volume's object reads.
 * Each Volume's key is random, created the first time the object needs it,
 * and kept in the object's storage wrapped by the master key, with the ID of
 * the master key that wrapped it.
 *
 * Rotating the master key re-wraps each Volume's key and never re-encrypts
 * a chunk (#189). Each master key is a new secret: the Worker is bound to
 * the current one, and during a rotation to the one before it too, and an
 * object that finds its key wrapped by the previous one re-wraps it with
 * the current one.
 *
 * The master key also signs a Rollback's marker (rollback.ts), with a key
 * derived from it for that alone.
 */

import { VOLUME_KEY_LENGTH, toHex, type VolumeKey } from "./cipher";

/** The master key, in bytes: its secret is these in base64. */
const MASTER_KEY_LENGTH = 32;

/** AES-GCM's nonce for wrapping a Volume's key. */
const WRAP_NONCE_LENGTH = 12;

/** The message the master key's ID is the HMAC of. */
const MASTER_ID_INFO = new TextEncoder().encode("flarefs master key id v1");

/** HKDF's info for the key that signs a Rollback's marker. */
const MARKER_KEY_INFO = new TextEncoder().encode("flarefs rollback marker v1");

/** The master key, ready to wrap and unwrap Volume keys, and to sign Rollback markers. */
export interface MasterKey {
  /**
   * Tells this master key from another without revealing it: the first 8
   * bytes of an HMAC under it, in lowercase hex. A wrapped Volume key records
   * it, so rotation (#189) can tell which master key to unwrap with.
   */
  readonly id: string;
  /** The key, for AES-GCM, and not extractable. */
  readonly key: CryptoKey;
  /** The key derived from it that signs a Rollback's marker (rollback.ts), for HMAC-SHA-256, and not extractable. */
  readonly markerSigningKey: CryptoKey;
}

/**
 * The master keys the Worker is bound to: the current one, which wraps every
 * new or re-wrapped Volume key, and the one before it, bound only while a
 * rotation runs and read only by an object whose key it still wraps, or whose
 * unfinished Rollback has a marker it signed.
 */
export interface MasterKeys {
  readonly current: MasterKey;
  /** The previous master key, or `null` if none is bound. */
  readonly previous: () => Promise<MasterKey | null>;
}

/** The binding of the current master key. */
export const MASTER_KEY_BINDING = "FLAREFS_MASTER_KEY";

/** The binding of the previous master key, during a rotation. */
export const PREVIOUS_MASTER_KEY_BINDING = "FLAREFS_MASTER_KEY_PREVIOUS";

/** A master key that's missing or malformed, or not the one a Volume's key needs. */
export class MasterKeyError extends Error {
  override readonly name = "MasterKeyError";
}

/**
 * Reads a master key from its Secrets Store binding, `name`: 32 bytes, in
 * base64, as `openssl rand -base64 32` prints them.
 *
 * @throws MasterKeyError if there's no binding, no secret, or the secret
 * isn't 32 bytes in base64.
 */
export async function readMasterKey(binding: unknown, name = MASTER_KEY_BINDING): Promise<MasterKey> {
  if (typeof binding !== "object" || binding === null || !("get" in binding) || typeof binding.get !== "function") {
    throw new MasterKeyError(`${name} isn't bound to a Secrets Store secret`);
  }
  let value: unknown;
  try {
    // The binding is checked to have a get method, and the Secrets Store's
    // get takes no arguments.
    value = await (binding as SecretsStoreSecret).get();
  } catch (err) {
    throw new MasterKeyError(`reading ${name}: ${err instanceof Error ? err.message : String(err)}`);
  }
  const raw = typeof value === "string" ? fromBase64(value.trim()) : null;
  if (raw?.byteLength !== MASTER_KEY_LENGTH) {
    throw new MasterKeyError(`${name} must be ${String(MASTER_KEY_LENGTH)} random bytes in base64`);
  }
  const hmac = await crypto.subtle.importKey("raw", raw, { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  const id = toHex(await crypto.subtle.sign("HMAC", hmac, MASTER_ID_INFO)).slice(0, 16);
  const key = await crypto.subtle.importKey("raw", raw, "AES-GCM", false, ["encrypt", "decrypt"]);
  // No salt, as the master key is already uniformly random.
  const markerSigningKey = await crypto.subtle.deriveKey(
    { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info: MARKER_KEY_INFO },
    await crypto.subtle.importKey("raw", raw, "HKDF", false, ["deriveKey"]),
    { name: "HMAC", hash: "SHA-256", length: 256 },
    false,
    ["sign", "verify"],
  );
  return { id, key, markerSigningKey };
}

/**
 * Reads the previous master key from its binding, or returns `null` if
 * nothing is bound there, as outside a rotation.
 *
 * @throws MasterKeyError if it's bound but can't be read, or is malformed.
 */
export async function readPreviousMasterKey(binding: unknown): Promise<MasterKey | null> {
  return binding === undefined || binding === null ? null : readMasterKey(binding, PREVIOUS_MASTER_KEY_BINDING);
}

/**
 * The bound master key whose ID is `id`: the current one, or the previous
 * one, which is read only if it isn't the current one. `use` says what it's
 * needed for, for the error.
 *
 * @throws MasterKeyError if it's neither.
 */
export async function masterKeyFor(masters: MasterKeys, id: string, use: string): Promise<MasterKey> {
  const { current } = masters;
  if (id === current.id) {
    return current;
  }
  const previous = await masters.previous();
  if (previous?.id !== id) {
    throw new MasterKeyError(
      `${use} master key ${id}, but ${MASTER_KEY_BINDING} is ${current.id}` +
        (previous === null ? ` and ${PREVIOUS_MASTER_KEY_BINDING} isn't bound` : ` and ${PREVIOUS_MASTER_KEY_BINDING} is ${previous.id}`),
    );
  }
  return previous;
}

/** The Volume key's row in the object's storage. */
interface Row {
  readonly key_id: string;
  readonly wrapped: ArrayBuffer;
  readonly master_id: string;
}

/**
 * Which master key wraps a Volume's key, as the operator's rotation report
 * gives it (#189): none yet; the current one, perhaps only just re-wrapped
 * from the previous one; or one neither bound key is, or that failed.
 */
export type KeyStatus =
  | { readonly state: "none" }
  | {
      readonly state: "current";
      readonly master: string;
      /** The master key it was re-wrapped from in answering this report, or `null`. */
      readonly rewrappedFrom: string | null;
    }
  | { readonly state: "error"; readonly master: string; readonly error: string };

/** The Volume's key, and whether getting it re-wrapped it. */
export interface Unwrapped {
  readonly key: VolumeKey;
  /** The ID of the master key it was wrapped by, if it was re-wrapped; otherwise `null`. */
  readonly rewrappedFrom: string | null;
}

/**
 * The Volume's key: the one stored, unwrapped, or a new one, wrapped and
 * stored, if the Volume has none. A key wrapped by the previous master key
 * is re-wrapped with the current one, which never changes the key itself,
 * so its chunks still open. A Rollback carries the key across its restore
 * (rollback.ts), so going back to before it was created keeps it.
 *
 * Two calls may run at once, so the row is read again, in the same
 * synchronous step as the write, before a key is stored or re-wrapped.
 * `beforeStoring` is called in that step too, before a new key is stored,
 * and throws if none may be.
 *
 * @throws MasterKeyError if the stored key was wrapped by a master key
 * that's neither bound one, leaving it as it is.
 * @throws Error if the stored key doesn't unwrap.
 */
export async function volumeKey(
  sql: SqlStorage,
  masters: MasterKeys,
  now: bigint,
  beforeStoring: () => void = () => undefined,
): Promise<Unwrapped> {
  const { current } = masters;
  const stored = readRow(sql);
  if (stored === null) {
    const key = crypto.getRandomValues(new Uint8Array(VOLUME_KEY_LENGTH));
    const id = toHex(crypto.getRandomValues(new Uint8Array(16)));
    const wrapped = await wrap(id, key, current);

    // Another call may have stored a key while this one awaited.
    if (readRow(sql) !== null) {
      return volumeKey(sql, masters, now, beforeStoring);
    }
    beforeStoring();
    sql.exec(
      "INSERT INTO volume_key (only, key_id, wrapped, master_id, created_ns) VALUES (1, ?, ?, ?, CAST(? AS INTEGER))",
      id,
      wrapped,
      current.id,
      now.toString(),
    );
    return { key: { id, key: key.buffer }, rewrappedFrom: null };
  }
  const master = await masterKeyFor(masters, stored.master_id, "the Volume's key is wrapped by");
  const key = await unwrap(stored, master);
  if (master === current) {
    return { key, rewrappedFrom: null };
  }
  const wrapped = await wrap(key.id, new Uint8Array(key.key), current);
  // Another call may have re-wrapped it while this one awaited, and would
  // have written the same key, so this one writes only if it's unchanged.
  sql.exec(
    "UPDATE volume_key SET wrapped = ?, master_id = ? WHERE key_id = ? AND master_id = ?",
    wrapped,
    current.id,
    stored.key_id,
    stored.master_id,
  );
  return { key, rewrappedFrom: stored.master_id };
}

/**
 * The ID of the master key that wraps the Volume's key, or `null` if the
 * Volume has no key yet.
 */
export function wrappingMasterId(sql: SqlStorage): string | null {
  return readRow(sql)?.master_id ?? null;
}

/** The Volume's key as it's stored, wrapped, for a Backup. */
export interface WrappedVolumeKey {
  /** See {@link VolumeKey.id}. */
  readonly id: string;
  /** The nonce, then the ciphertext. */
  readonly wrapped: ArrayBuffer;
  /** The ID of the master key that wraps it: see {@link MasterKey.id}. */
  readonly masterId: string;
}

/** Reads the Volume's key as it's stored, or returns `null` if it has none yet. */
export function wrappedVolumeKey(sql: SqlStorage): WrappedVolumeKey | null {
  const row = readRow(sql);
  return row === null ? null : { id: row.key_id, wrapped: row.wrapped, masterId: row.master_id };
}

/** Wraps the Volume key `key`, whose ID is `id`, with `master`: the nonce, then the ciphertext. */
async function wrap(id: string, key: Uint8Array<ArrayBuffer>, master: MasterKey): Promise<ArrayBuffer> {
  const nonce = crypto.getRandomValues(new Uint8Array(WRAP_NONCE_LENGTH));
  const ciphertext = await crypto.subtle.encrypt({ name: "AES-GCM", iv: nonce, additionalData: wrapAad(id) }, master.key, key);
  const wrapped = new Uint8Array(WRAP_NONCE_LENGTH + ciphertext.byteLength);
  wrapped.set(nonce);
  wrapped.set(new Uint8Array(ciphertext), WRAP_NONCE_LENGTH);
  return wrapped.buffer;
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

/** Unwraps the stored key with `master`, which the caller has matched to it. */
async function unwrap(row: Row, master: MasterKey): Promise<VolumeKey> {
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
