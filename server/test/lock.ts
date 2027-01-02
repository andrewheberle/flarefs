import { env } from "cloudflare:workers";
import { vi, type MockInstance } from "vitest";

/** What R2 throws for a write that a bucket lock refuses, whose message the binding ends with the code. */
export function lockedError(): Error {
  return new Error("put: The object is locked by the bucket policy. (10069)");
}

/**
 * Has the chunk bucket refuse every put to a key that has an object, as one
 * with a bucket lock does while the lock holds it (ADR 0030): a put with
 * `If-None-Match: *` throws too, rather than return `null`. The local R2 has
 * no bucket locks. `mockRestore` on the spy undoes it.
 *
 * @returns the spy on the bucket's `put`.
 */
export function lockBucket(): MockInstance<R2Bucket["put"]> {
  // R2Bucket's put is overloaded, which neither this nor the spy's type can
  // follow, hence both casts.
  const put = env.CHUNKS.put.bind(env.CHUNKS) as (...args: unknown[]) => Promise<R2Object | null>;
  const locked = async (...args: unknown[]): Promise<R2Object | null> => {
    if ((await env.CHUNKS.head(String(args[0]))) !== null) {
      throw lockedError();
    }
    return put(...args);
  };
  return vi.spyOn(env.CHUNKS, "put").mockImplementation(locked as never);
}
