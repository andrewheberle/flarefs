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
