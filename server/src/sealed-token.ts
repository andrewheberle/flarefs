import { SEAL_OVERHEAD, type ChunkCipher } from "./volume/cipher";

/**
 * Tokens the Worker gives a caller to hand back, such as a listing's cursor,
 * sealed under the Volume's key as what they hold can be a chunk's SHA-256,
 * which would confirm a known file (ADR 0023). Each kind has a label of its
 * own, which none of an export's records has (export.ts), so one can't be
 * passed off as another.
 */

/** Seals `value` as a token of the kind `label`, in base64url. */
export async function sealToken(cipher: ChunkCipher, label: string, value: string): Promise<string> {
  const sealed = await cipher.sealRecord(await cipher.recordName(label), new TextEncoder().encode(value));
  return sealed.toBase64({ alphabet: "base64url", omitPadding: true });
}

/** Opens what {@link sealToken} sealed, or returns `null` if it wasn't sealed with this key and `label`. */
export async function openToken(cipher: ChunkCipher, label: string, sealed: Uint8Array<ArrayBuffer>): Promise<string | null> {
  const value = await cipher.openRecord(await cipher.recordName(label), sealed);
  return value === null ? null : new TextDecoder().decode(value);
}

/** Decodes a token from a request, or returns `null` if it can't be one. */
export function decodeToken(token: string): Uint8Array<ArrayBuffer> | null {
  try {
    const sealed = Uint8Array.fromBase64(token, { alphabet: "base64url" });
    return sealed.byteLength > SEAL_OVERHEAD ? sealed : null;
  } catch {
    return null;
  }
}
