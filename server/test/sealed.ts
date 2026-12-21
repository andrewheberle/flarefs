import { env } from "cloudflare:workers";
import { chunkCipher, type ChunkCipher } from "../src/volume/cipher";
import { sealedChunkKey } from "../src/volume/chunks";

/** The cipher of `volume`'s key, as its object hands the key to the Worker (ADR 0023). */
export async function cipherOf(volume = "dev"): Promise<ChunkCipher> {
  return chunkCipher(await env.VOLUMES.get(env.VOLUMES.idFromName(volume)).chunkKey());
}

/** The R2 key the chunk `hash` of `volume` is sealed under. */
export async function sealedKeyOf(hash: string, volume = "dev"): Promise<string> {
  return sealedChunkKey(volume, await (await cipherOf(volume)).name(hash));
}

/** What storing a chunk takes: `chunk` sealed with `cipher`, as the Worker seals an upload. */
export async function sealOf(cipher: ChunkCipher, chunk: { readonly hash: string; readonly bytes: Uint8Array<ArrayBuffer> }): Promise<ArrayBuffer> {
  return (await cipher.seal(chunk.hash, chunk.bytes.slice().buffer)).buffer;
}

/** What the edge cache keeps the chunk `hash` of `volume` under, sealed, for requests to `https://flarefs.test`. */
export async function cacheKeyOf(hash: string, volume = "dev"): Promise<Request> {
  return new Request(`https://flarefs.test/v1/volumes/${volume}/sealed/${await (await cipherOf(volume)).name(hash)}`);
}

/** Drops the chunk `hash` of `volume` from the edge cache, where its upload put it, so the next download reads R2, as in another data centre. */
export async function uncache(hash: string, volume = "dev"): Promise<void> {
  await caches.default.delete(await cacheKeyOf(hash, volume));
}
