/**
 * How a Volume's chunks are sealed in R2 (ADR 0023), shared by the Volume's
 * object, which seals them as it stores them, and the Worker, which opens
 * them as it serves downloads. Everything here works from the Volume's key:
 * wrapping that key is the object's business (keys.ts).
 */

/** The first byte of every sealed chunk: the format below. */
const FORMAT = 1;

/** AES-GCM's nonce, in bytes: random for each seal. */
const NONCE_LENGTH = 12;

/** AES-GCM's tag, in bytes. */
const TAG_LENGTH = 16;

/** How much longer a sealed chunk is than its plaintext: the format byte, nonce and tag. */
export const SEAL_OVERHEAD = 1 + NONCE_LENGTH + TAG_LENGTH;

/** A Volume's key, in bytes. */
export const VOLUME_KEY_LENGTH = 32;

/** HKDF's info for the key that names chunks. */
const NAME_INFO = new TextEncoder().encode("flarefs chunk name v1");

/** HKDF's info for a chunk's key, before the chunk's SHA-256. */
const CHUNK_INFO = new TextEncoder().encode("flarefs chunk key v1");

/**
 * A Volume's key, as the object hands it to the Worker: random bytes, and
 * an ID that changes only when the key does.
 */
export interface VolumeKey {
  /** Tells this key from any other the Volume has had: 32 lowercase hex characters. */
  readonly id: string;
  /** The key: {@link VOLUME_KEY_LENGTH} bytes. */
  readonly key: ArrayBuffer;
}

/**
 * Seals, opens and names one Volume's chunks under its key. Chunks are named
 * here by their plaintext SHA-256, as everything above R2 names them.
 */
export interface ChunkCipher {
  /** The ID of the Volume key this works under: see {@link VolumeKey}. */
  readonly id: string;
  /** The chunk's name in R2: HMAC-SHA-256 of its hash, in lowercase hex. */
  name(hash: string): Promise<string>;
  /** Encrypts a chunk for R2, under its own key and a random nonce. */
  seal(hash: string, plaintext: ArrayBuffer): Promise<Uint8Array<ArrayBuffer>>;
  /**
   * Decrypts a sealed chunk, or returns `null` if it isn't one this key
   * sealed for `hash`: altered, truncated, or sealed for another chunk.
   */
  open(hash: string, sealed: ArrayBuffer): Promise<Uint8Array<ArrayBuffer> | null>;
}

/**
 * The {@link ChunkCipher} for `volumeKey`. Its keys are derived with HKDF and
 * kept as non-extractable `CryptoKey`s: the one that names chunks, and one
 * for each chunk, from the chunk's hash.
 *
 * @throws Error if the key isn't {@link VOLUME_KEY_LENGTH} bytes, or its ID
 * isn't 32 lowercase hex characters.
 */
export async function chunkCipher(volumeKey: VolumeKey): Promise<ChunkCipher> {
  if (!/^[0-9a-f]{32}$/.test(volumeKey.id)) {
    throw new Error(`malformed Volume key ID ${JSON.stringify(volumeKey.id)}`);
  }
  if (volumeKey.key.byteLength !== VOLUME_KEY_LENGTH) {
    throw new Error(`a Volume key is ${String(VOLUME_KEY_LENGTH)} bytes, not ${String(volumeKey.key.byteLength)}`);
  }
  const base = await crypto.subtle.importKey("raw", volumeKey.key, "HKDF", false, ["deriveKey"]);
  const nameKey = await crypto.subtle.deriveKey(
    hkdf(NAME_INFO),
    base,
    { name: "HMAC", hash: "SHA-256", length: 256 },
    false,
    ["sign"],
  );
  const chunkKey = (hash: string): Promise<CryptoKey> =>
    crypto.subtle.deriveKey(hkdf(concat(CHUNK_INFO, hexToBytes(hash))), base, { name: "AES-GCM", length: 256 }, false, [
      "encrypt",
      "decrypt",
    ]);

  return {
    id: volumeKey.id,
    async name(hash: string): Promise<string> {
      return toHex(await crypto.subtle.sign("HMAC", nameKey, hexToBytes(hash)));
    },
    async seal(hash: string, plaintext: ArrayBuffer): Promise<Uint8Array<ArrayBuffer>> {
      const nonce = crypto.getRandomValues(new Uint8Array(NONCE_LENGTH));
      const ciphertext = await crypto.subtle.encrypt(
        { name: "AES-GCM", iv: nonce, additionalData: hexToBytes(hash), tagLength: TAG_LENGTH * 8 },
        await chunkKey(hash),
        plaintext,
      );
      const sealed = new Uint8Array(1 + NONCE_LENGTH + ciphertext.byteLength);
      sealed[0] = FORMAT;
      sealed.set(nonce, 1);
      sealed.set(new Uint8Array(ciphertext), 1 + NONCE_LENGTH);
      return sealed;
    },
    async open(hash: string, sealed: ArrayBuffer): Promise<Uint8Array<ArrayBuffer> | null> {
      const bytes = new Uint8Array(sealed);
      if (bytes.byteLength < SEAL_OVERHEAD || bytes[0] !== FORMAT) {
        return null;
      }
      try {
        const plaintext = await crypto.subtle.decrypt(
          {
            name: "AES-GCM",
            iv: bytes.subarray(1, 1 + NONCE_LENGTH),
            additionalData: hexToBytes(hash),
            tagLength: TAG_LENGTH * 8,
          },
          await chunkKey(hash),
          bytes.subarray(1 + NONCE_LENGTH),
        );
        return new Uint8Array(plaintext);
      } catch {
        // Web Crypto reports a failed tag check as an OperationError.
        return null;
      }
    },
  };
}

/** HKDF-SHA-256 with no salt, as the Volume's key is already uniformly random. */
function hkdf(info: Uint8Array): SubtleCryptoDeriveKeyAlgorithm {
  return { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info };
}

function concat(a: Uint8Array, b: Uint8Array): Uint8Array<ArrayBuffer> {
  const joined = new Uint8Array(a.byteLength + b.byteLength);
  joined.set(a);
  joined.set(b, a.byteLength);
  return joined;
}

/** Decodes lowercase hex, which the caller has already checked. */
function hexToBytes(hex: string): Uint8Array<ArrayBuffer> {
  const bytes = new Uint8Array(hex.length / 2);
  for (let i = 0; i < bytes.length; i++) {
    bytes[i] = Number.parseInt(hex.slice(i * 2, i * 2 + 2), 16);
  }
  return bytes;
}

/** Encodes bytes as lowercase hex. */
export function toHex(bytes: ArrayBuffer | Uint8Array): string {
  return Array.from(bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes), (b) => b.toString(16).padStart(2, "0")).join(
    "",
  );
}
