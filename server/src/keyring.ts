import { chunkCipher, type ChunkCipher, type VolumeKey } from "./volume/cipher";

/**
 * Each Volume's {@link ChunkCipher}, kept for the isolate's life once the
 * Volume's object has handed over its key (ADR 0023), so later uploads and
 * downloads don't ask for it.
 */
const ciphers = new Map<string, Promise<ChunkCipher>>();

/** One Volume's keys, as the Worker gets them for uploads and downloads. */
export interface Keyring {
  /** The Volume's cipher: the isolate's, or one from the object's key. */
  current(): Promise<ChunkCipher>;
  /**
   * Asks the object for the key again, after a chunk couldn't be found or
   * opened under `stale`, or the object refused one sealed under it, and returns the cipher for whatever it answers:
   * the same key, unless the object has made a new one, as after a
   * point-in-time restore. A call another request already made is shared.
   */
  refresh(stale: ChunkCipher): Promise<ChunkCipher>;
}

/**
 * The {@link Keyring} of `volume`, which asks the Volume's object for its
 * key through `fetchKey`. A failed fetch isn't kept, so the next request
 * tries again.
 */
export function keyring(volume: string, fetchKey: () => Promise<VolumeKey>): Keyring {
  const load = (): Promise<ChunkCipher> => {
    const loading = fetchKey().then(chunkCipher);
    ciphers.set(volume, loading);
    loading.catch(() => {
      if (ciphers.get(volume) === loading) {
        ciphers.delete(volume);
      }
    });
    return loading;
  };
  return {
    current(): Promise<ChunkCipher> {
      return ciphers.get(volume) ?? load();
    },
    async refresh(stale: ChunkCipher): Promise<ChunkCipher> {
      const cached = ciphers.get(volume);
      if (cached !== undefined && (await cached.catch(() => null)) !== stale) {
        return cached;
      }
      // Another download's refresh may have started a fetch while this one
      // awaited: share it.
      const latest = ciphers.get(volume);
      if (latest !== undefined && latest !== cached) {
        return latest;
      }
      return load();
    },
  };
}
