import { SignedOut } from "./api";
import { hex } from "./hex";
import { chunkPath } from "./routes";

/** Where an upload sends the chunks a **Volume** lacks. Tests give it a fake. */
export interface ChunkStore {
  /** Uploads the chunk `bytes`, whose SHA-256 is `hash`. Rejects with `signal`'s reason if it aborts first. */
  put(hash: Uint8Array, bytes: Uint8Array<ArrayBuffer>, signal: AbortSignal): Promise<void>;
}

/** How long to wait before each new try of a chunk's upload that failed for a reason that may pass, in milliseconds. */
const RETRY_DELAYS_MS = [500, 1_000, 2_000, 4_000, 8_000];

/**
 * The Worker's chunk route for Volume `volume`, on the web hostname. A chunk
 * is sent again if the network or the server fails it, which is harmless, as
 * the server keeps one copy.
 *
 * Its `put` rejects with {@link SignedOut} if the browser's sign-in has
 * ended.
 */
export function chunkStore(volume: string, fetcher: typeof fetch = (...args) => fetch(...args)): ChunkStore {
  return {
    put: async (hash, bytes, signal) => {
      const path = chunkPath(volume, hex(hash));
      for (let attempt = 0; ; attempt++) {
        const problem = await tryPut(fetcher, path, bytes, signal);
        if (problem === null) {
          return;
        }
        const delay = RETRY_DELAYS_MS[attempt];
        if (delay === undefined) {
          throw new Error(problem);
        }
        await wait(delay, signal);
      }
    },
  };
}

/** Sends a chunk once. Returns `null` if it was stored, or why not if trying again may help, and throws if it won't. */
async function tryPut(fetcher: typeof fetch, path: string, bytes: Uint8Array<ArrayBuffer>, signal: AbortSignal): Promise<string | null> {
  let response: Response;
  try {
    response = await fetcher(path, { method: "PUT", body: bytes, signal });
  } catch (err) {
    signal.throwIfAborted();
    return err instanceof Error ? err.message : String(err);
  }
  if (response.ok) {
    return null;
  }
  if (response.status === 401) {
    throw new SignedOut("the sign-in has ended");
  }
  const problem = `the server answered ${String(response.status)}`;
  if (response.status >= 500 || response.status === 429) {
    return problem;
  }
  throw new Error(problem);
}

/** Waits `ms` milliseconds, or rejects with `signal`'s reason once it aborts. */
function wait(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const aborted = (): void => {
      clearTimeout(timer);
      // The reason is what the upload was stopped with, an Error.
      reject(signal.reason as Error);
    };
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", aborted);
      resolve();
    }, ms);
    if (signal.aborted) {
      aborted();
    } else {
      signal.addEventListener("abort", aborted, { once: true });
    }
  });
}
