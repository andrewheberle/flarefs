import { createExecutionContext, waitOnExecutionContext } from "cloudflare:test";
import { expect } from "vitest";
import worker from "../src/worker";
import { Browser, location, oauthEnv, returnFromProvider, type Claims, type Provider } from "./oidc";

export const WEB_HOSTNAME = "web.flarefs.test";
export const WEB_ORIGIN = `https://${WEB_HOSTNAME}`;

/** The cookies the Worker keeps a browser's tokens in. */
export const ACCESS_COOKIE = "__Host-flarefs-access";
export const REFRESH_COOKIE = "__Host-flarefs-refresh";
export const SIGN_IN_COOKIE = "__Host-flarefs-signin";
export const CLIENT_COOKIE = "__Host-flarefs-client";

/**
 * The Volumes the web tests' Worker serves: one for everyone, one for a
 * list, and one for no one. The dev account's key writes to the first.
 */
export const WEB_VOLUMES = [
  { id: "dev", label: "FlareFS dev", users: ["*", "svc:dev"] },
  { id: "listed", label: "Listed", users: ["alice@example.com"] },
  { id: "native", label: "Native only" },
];

/** A request as the Worker receives it, which is how its fetch handler types it. */
const IncomingRequest = Request<unknown, IncomingRequestCfProperties>;

/**
 * The tests' environment with the OAuth server and the web hostname
 * configured. `overrides` can replace bindings, such as ASSETS.
 */
export function webEnv(overrides: Partial<Record<string, unknown>> = {}): Env {
  return oauthEnv({ FLAREFS_VOLUMES: WEB_VOLUMES, FLAREFS_WEB: { hostname: WEB_HOSTNAME }, ...overrides });
}

/** Sends `request` to the Worker with `environment`, and waits for what it does after responding. */
export async function send(request: Request, environment: Env = webEnv()): Promise<Response> {
  const ctx = createExecutionContext();
  const response = await worker.fetch(new IncomingRequest(request), environment, ctx);
  await waitOnExecutionContext(ctx);
  return response;
}

/** A browser signed in on the web hostname, and the last response of its sign-in. */
export interface SignedIn {
  readonly browser: Browser;
  /** The callback's answer, which set the cookies. */
  readonly response: Response;
}

/**
 * Signs a browser in on the web hostname, start to finish: `/login`, the
 * OAuth server's `/authorize`, the provider, and back through the callback.
 */
export async function signInWeb(provider: Provider, claims?: Claims, next = "/", environment: Env = webEnv()): Promise<SignedIn> {
  const browser = new Browser(environment);
  const toAuthorize = location(await browser.fetch(`${WEB_ORIGIN}/login?next=${encodeURIComponent(next)}`));
  const upstream = location(await browser.fetch(toAuthorize.toString()));
  const back = location(await returnFromProvider(browser, provider, upstream, claims));
  expect(back.origin + back.pathname).toBe(`${WEB_ORIGIN}/login/callback`);
  const response = await browser.fetch(back.toString());
  return { browser, response };
}

/** The `Set-Cookie` header that sets `name`, failing the test if there's none. */
export function setCookie(response: Response, name: string): string {
  const found = response.headers.getSetCookie().find((c) => c.startsWith(`${name}=`));
  expect(found, `a Set-Cookie for ${name}`).toBeDefined();
  return found ?? "";
}
