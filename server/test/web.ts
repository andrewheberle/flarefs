import { env } from "cloudflare:workers";
import { createExecutionContext, waitOnExecutionContext } from "cloudflare:test";
import { SignJWT, exportJWK, generateKeyPair, type JWK } from "jose";
import { vi } from "vitest";
import worker from "../src/worker";

/** The tests' Access team, whose keys {@link standInForAccess} publishes. */
export const TEAM = "https://flarefs-test.cloudflareaccess.com";
export const AUDIENCE = "test-audience";
export const WEB_HOSTNAME = "web.flarefs.test";
export const WEB_ORIGIN = `https://${WEB_HOSTNAME}`;

/** The Volumes the web tests' Worker serves: one for everyone, one for a list, and one off the web. */
export const WEB_VOLUMES = [
  { id: "dev", label: "FlareFS dev", web: ["*"] },
  { id: "listed", label: "Listed", web: ["alice@example.com"] },
  { id: "native", label: "Native only" },
];

/** The key the tests' JWTs name. */
const KID = "test-key";

/** A request as the Worker receives it, which is how its fetch handler types it. */
const IncomingRequest = Request<unknown, IncomingRequestCfProperties>;

/** A key to sign JWTs with, of the type jose gives. */
type SigningKey = Awaited<ReturnType<typeof generateKeyPair>>["privateKey"];

/** What {@link standInForAccess} returns: keys to sign JWTs with. */
export interface Access {
  /** The key Access signs with, whose public half it publishes. */
  readonly key: SigningKey;
  /** A key with the same ID that Access never published. */
  readonly forged: SigningKey;
  /** How many times the Worker fetched the team's keys. */
  readonly fetches: () => number;
}

/**
 * Stands in for an Access team: makes a key pair, and answers the Worker's
 * fetches of `<team>/cdn-cgi/access/certs` with its public half. Any other
 * outbound fetch fails the test.
 */
export async function standInForAccess(): Promise<Access> {
  const pair = await generateKeyPair("RS256", { extractable: true });
  const forged = await generateKeyPair("RS256");
  const jwk: JWK = { ...(await exportJWK(pair.publicKey)), kid: KID, alg: "RS256", use: "sig" };
  let fetches = 0;
  vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
    const url = input instanceof Request ? input.url : String(input);
    if (url !== `${TEAM}/cdn-cgi/access/certs`) {
      return Promise.reject(new Error(`unexpected fetch of ${url}`));
    }
    fetches++;
    return Promise.resolve(Response.json({ keys: [jwk] }));
  });
  return { key: pair.privateKey, forged: forged.privateKey, fetches: () => fetches };
}

/** What a test JWT differs in from a valid one. */
export interface Claims {
  readonly email?: string | null;
  readonly audience?: string;
  readonly issuer?: string;
  /** Seconds since the epoch. */
  readonly expires?: number;
}

/** Signs a JWT as Access would, for `alice@example.com` unless `claims` says otherwise. */
export function jwt(key: SigningKey, claims: Claims = {}): Promise<string> {
  const email = claims.email === undefined ? "alice@example.com" : claims.email;
  return new SignJWT(email === null ? {} : { email })
    .setProtectedHeader({ alg: "RS256", kid: KID })
    .setIssuer(claims.issuer ?? TEAM)
    .setAudience(claims.audience ?? AUDIENCE)
    .setIssuedAt()
    .setExpirationTime(claims.expires ?? Math.floor(Date.now() / 1000) + 300)
    .sign(key);
}

/**
 * The tests' environment with the web hostname configured. `overrides` can
 * replace bindings, such as ASSETS.
 */
export function webEnv(overrides: Partial<Record<string, unknown>> = {}): Env {
  // The generated Env types FLAREFS_VOLUMES as wrangler.jsonc's value, and
  // has no FLAREFS_WEB; the Worker validates both, so any value is safe here.
  return {
    ...env,
    FLAREFS_VOLUMES: WEB_VOLUMES,
    FLAREFS_WEB: { hostname: WEB_HOSTNAME, teamDomain: TEAM, audience: AUDIENCE },
    ...overrides,
  } as unknown as Env;
}

/** Sends `request` to the Worker with `environment`, and waits for what it does after responding. */
export async function send(request: Request, environment: Env = webEnv()): Promise<Response> {
  const ctx = createExecutionContext();
  const response = await worker.fetch(new IncomingRequest(request), environment, ctx);
  await waitOnExecutionContext(ctx);
  return response;
}

/** Sends a request to `path` on the web hostname, with Access's header carrying `token` unless it's null. */
export function web(path: string, token: string | null, init: RequestInit = {}, environment?: Env): Promise<Response> {
  const headers = new Headers(init.headers);
  if (token !== null) {
    headers.set("Cf-Access-Jwt-Assertion", token);
  }
  return send(new Request(`${WEB_ORIGIN}${path}`, { ...init, headers }), environment);
}
