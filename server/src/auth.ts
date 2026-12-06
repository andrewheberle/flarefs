import { createRemoteJWKSet, jwtVerify } from "jose";
import type { WebConfig } from "./config";

/** Who a request was authenticated as. */
export interface Principal {
  /**
   * For diagnostics. Every native client shares one token in Phase 2, so for
   * them it's always the same; for a browser it's the email Access signed in.
   */
  readonly name: string;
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
  return crypto.subtle.timingSafeEqual(given, expected) ? { name: "shared-token" } : null;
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
    return typeof email === "string" && email !== "" ? { name: email.toLowerCase() } : null;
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
