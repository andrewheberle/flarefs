/** Who a request was authenticated as. */
export interface Principal {
  /**
   * The email of whoever signed in, through the identity provider (ADR 0034),
   * in lower case, or a service account's `svc:<name>` (ADR 0036). For the
   * clients' shared token it's always the same, for diagnostics.
   */
  readonly name: string;
  /**
   * Whether the request comes from someone who signed in, so each Volume's
   * `users` list applies. The clients' shared token reaches every Volume
   * until it goes (#338).
   */
  readonly signedIn: boolean;
  /**
   * For an OAuth token, its Grant's own key, which its Sessions carry so
   * revoking the Grant can close them; for a service account's key, the
   * key's Session key, for the same.
   */
  readonly grant?: string;
  /** For `flarefs login`'s tokens, the Device that signed in, and for a service account, its Device, which the Session's Hello must name. */
  readonly device?: string | null;
  /**
   * For an OAuth token or a service account's key, when it expires, in
   * milliseconds since the epoch. A Session it opens ends then, so the
   * client must reconnect with a token the identity provider has renewed
   * (ADR 0034), or a new key.
   */
  readonly expires?: number;
  /** For an OAuth token, the OAuth client it was issued to, for logs. */
  readonly client?: string;
}

const BEARER = "Bearer ";

/**
 * Checks the request's bearer token against `token` in constant time.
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
  return crypto.subtle.timingSafeEqual(given, expected) ? { name: "shared-token", signedIn: false } : null;
}

/** The bearer token a request carries, or `null` if it has none. */
export function bearerToken(request: Request): string | null {
  const header = request.headers.get("Authorization");
  if (header?.startsWith(BEARER) !== true) {
    return null;
  }
  const token = header.slice(BEARER.length);
  return token === "" ? null : token;
}

async function digest(value: string): Promise<ArrayBuffer> {
  return crypto.subtle.digest("SHA-256", new TextEncoder().encode(value));
}

/** The value of the cookie `name` on `request`, or `null` if it has none. */
export function cookie(request: Request, name: string): string | null {
  for (const pair of (request.headers.get("Cookie") ?? "").split(";")) {
    const at = pair.indexOf("=");
    if (at !== -1 && pair.slice(0, at).trim() === name) {
      return pair.slice(at + 1).trim();
    }
  }
  return null;
}
