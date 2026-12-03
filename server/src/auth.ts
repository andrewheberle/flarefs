/** Who a request was authenticated as. */
export interface Principal {
  /** For diagnostics. Every client shares one token in Phase 2, so this is always the same. */
  readonly name: string;
}

const BEARER = "Bearer ";

/**
 * Checks the request's bearer token against `token` in constant time.
 *
 * This is the one place clients are authenticated, so Cloudflare Access can
 * replace it in Phase 3 without changing its callers.
 *
 * @returns The {@link Principal}, or `null` if the request isn't authenticated.
 */
export async function authenticate(request: Request, token: string): Promise<Principal | null> {
  const header = request.headers.get("Authorization");
  if (header?.startsWith(BEARER) !== true) {
    return null;
  }
  // Compare digests, which are always the same length, so the comparison
  // can't reveal the token's length either.
  const [given, expected] = await Promise.all([
    digest(header.slice(BEARER.length)),
    digest(token),
  ]);
  return crypto.subtle.timingSafeEqual(given, expected) ? { name: "shared-token" } : null;
}

async function digest(value: string): Promise<ArrayBuffer> {
  return crypto.subtle.digest("SHA-256", new TextEncoder().encode(value));
}
