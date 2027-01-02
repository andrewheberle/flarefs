import { RequestFailed, SignedOut, type RequestFault } from "./api";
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
 * ended, and with {@link RequestFailed} if the chunk couldn't be sent.
 */
export function chunkStore(volume: string, fetcher: typeof fetch = (...args) => fetch(...args)): ChunkStore {
  return {
    put: async (hash, bytes, signal) => {
      const path = chunkPath(volume, hex(hash));
      for (let attempt = 0; ; attempt++) {
        const fault = await tryPut(fetcher, path, bytes, signal);
        if (fault === null) {
          return;
        }
        const delay = RETRY_DELAYS_MS[attempt];
        if (delay === undefined) {
          throw new RequestFailed(fault);
        }
        await wait(delay, signal);
      }
    },
  };
}

/** Sends a chunk once. Returns `null` if it was stored, or why not if trying again may help, and throws if it won't. */
async function tryPut(fetcher: typeof fetch, path: string, bytes: Uint8Array<ArrayBuffer>, signal: AbortSignal): Promise<RequestFault | null> {
  let response: Response;
  try {
    response = await fetcher(path, { method: "PUT", body: bytes, signal });
  } catch {
    signal.throwIfAborted();
    return { kind: "no-answer" };
  }
  if (response.ok) {
    return null;
  }
  if (response.status === 401) {
    throw new SignedOut("the sign-in has ended");
  }
  const fault: RequestFault = { kind: "status", status: response.status };
  if (response.status >= 500 || response.status === 429) {
    return fault;
  }
  throw new RequestFailed(fault);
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
