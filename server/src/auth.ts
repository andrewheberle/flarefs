import { createRemoteJWKSet, jwtVerify } from "jose";
import type { WebConfig } from "./config";

/** Who a request was authenticated as. */
export interface Principal {
  /**
   * The email of whoever signed in, through the identity provider (ADR 0034)
   * or Access (ADR 0026), in lower case. For the clients' shared token it's
   * always the same, for diagnostics.
   */
  readonly name: string;
  /**
   * Whether the request comes from someone who signed in, so each Volume's
   * `users` list applies. The clients' shared token reaches every Volume
   * until it goes (#338).
   */
  readonly signedIn: boolean;
  /** For an OAuth token, its Grant's own key, which its Sessions carry so revoking the Grant can close them. */
  readonly grant?: string;
  /** For `flarefs login`'s tokens, the Device that signed in, which the Session's Hello must name. */
  readonly device?: string | null;
  /**
   * For an OAuth token, when it expires, in milliseconds since the epoch. A
   * Session it opens ends then, so the client must reconnect with a token
   * the identity provider has renewed (ADR 0034).
   */
  readonly expires?: number;
}

const BEARER = "Bearer ";

/**
 * Checks the request's bearer token against `token` in constant time.
 *
 * This and {@link authenticateAccess} are the one place clients are
 * authenticated, so Cloudflare Access can replace the token for native
 * clients in Phase 3 without changing their callers.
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

/** The header Access puts its JWT in on each request it lets through. */
export const ACCESS_JWT_HEADER = "Cf-Access-Jwt-Assertion";

/** The cookie Access keeps its JWT in on the application's hostname. */
export const ACCESS_COOKIE = "CF_Authorization";

/** Where an Access team publishes the keys it signs JWTs with. */
const CERTS_PATH = "/cdn-cgi/access/certs";

/** The algorithm Access signs with. */
const ACCESS_ALGORITHMS = ["RS256"];

/**
 * Each team's keys, kept for the isolate's life. jose fetches them on first
 * use, again after 10 minutes, and when a JWT names a key it doesn't have,
 * so a rotation needs nothing from here.
 */
const teamKeys = new Map<string, ReturnType<typeof createRemoteJWKSet>>();

/**
 * Checks the Cloudflare Access JWT on a request to the web hostname (ADR
 * 0026): its signature against the team's published keys, its audience,
 * issuer and expiry. The JWT is read from the {@link ACCESS_JWT_HEADER}
 * header, or else the {@link ACCESS_COOKIE} cookie, which carries the same
 * token, so a request Access forwarded without the header still works.
 *
 * @returns The {@link Principal}, named by the JWT's email in lower case, or
 * `null` if the request carries no valid JWT, or one without an email, such
 * as a service token's.
 */
export async function authenticateAccess(request: Request, web: WebConfig): Promise<Principal | null> {
  const jwt = request.headers.get(ACCESS_JWT_HEADER) ?? cookie(request, ACCESS_COOKIE);
  if (jwt === null || jwt === "") {
    return null;
  }
  let keys = teamKeys.get(web.teamDomain);
  if (keys === undefined) {
    keys = createRemoteJWKSet(new URL(CERTS_PATH, web.teamDomain));
    teamKeys.set(web.teamDomain, keys);
  }
  try {
    const { payload } = await jwtVerify(jwt, keys, {
      issuer: web.teamDomain,
      audience: web.audience,
      algorithms: ACCESS_ALGORITHMS,
      requiredClaims: ["exp"],
    });
    const email: unknown = payload.email;
    return typeof email === "string" && email !== "" ? { name: email.toLowerCase(), signedIn: true } : null;
  } catch (err) {
    console.warn({ message: "refusing an Access JWT", error: err instanceof Error ? err.message : String(err) });
    return null;
  }
}

/** The value of the cookie `name` on `request`, or `null` if it has none. */
function cookie(request: Request, name: string): string | null {
  for (const pair of (request.headers.get("Cookie") ?? "").split(";")) {
    const at = pair.indexOf("=");
    if (at !== -1 && pair.slice(0, at).trim() === name) {
      return pair.slice(at + 1).trim();
    }
  }
  return null;
}
