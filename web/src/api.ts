import { renewPath } from "./routes";
import type { Renewal } from "./session";

/** A Volume the signed-in user may use from the web. */
export interface WebVolume {
  readonly id: string;
  readonly label: string;
}

/** Who is signed in, and the Volumes they may use. */
export interface Account {
  readonly email: string;
  readonly volumes: readonly WebVolume[];
}

/** The browser isn't signed in, or its sign-in couldn't be renewed. */
export class SignedOut extends Error {
  override readonly name = "SignedOut";
}

/** How a request to the Worker failed. */
export type RequestFault =
  /** It answered with an error's HTTP status. */
  | { readonly kind: "status"; readonly status: number }
  /** The request or its answer didn't get through. */
  | { readonly kind: "no-answer" }
  /** The answer isn't one the app understands. */
  | { readonly kind: "unexpected-answer" };

/** A request to the Worker that failed. */
export class RequestFailed extends Error {
  override readonly name = "RequestFailed";

  constructor(readonly fault: RequestFault) {
    super(requestFaultText(fault));
  }
}

function requestFaultText(fault: RequestFault): string {
  switch (fault.kind) {
    case "status":
      return `the server answered ${String(fault.status)}`;
    case "no-answer":
      return "the server didn't answer";
    case "unexpected-answer":
      return "the server's answer wasn't one the app understands";
    default: {
      const unhandled: never = fault;
      throw new Error(`unhandled fault ${JSON.stringify(unhandled)}`);
    }
  }
}

/** How long the app waits for the server to answer, before it takes it that no answer will come (#962). */
export const ANSWER_LIMIT_MS = 30_000;

/** Makes a request through `ask`, whose signal ends it, its answer's body included, once {@link ANSWER_LIMIT_MS} is up. */
async function limited<T>(ask: (signal: AbortSignal) => Promise<T>): Promise<T> {
  // Not AbortSignal.timeout, whose clock tests can't control.
  const abort = new AbortController();
  const timer = setTimeout(() => {
    abort.abort();
  }, ANSWER_LIMIT_MS);
  try {
    return await ask(abort.signal);
  } finally {
    clearTimeout(timer);
  }
}

/** Waits for a request, or for its answer's body, which fails if the connection does. */
async function answered<T>(answer: Promise<T>): Promise<T> {
  try {
    return await answer;
  } catch {
    throw new RequestFailed({ kind: "no-answer" });
  }
}

/** Reads an answer's JSON, whose shape `parse` checks. */
async function readAnswer<T>(response: Response, parse: (value: unknown) => T): Promise<T> {
  const text = await answered(response.text());
  try {
    return parse(JSON.parse(text));
  } catch {
    throw new RequestFailed({ kind: "unexpected-answer" });
  }
}

/**
 * Asks the Worker who is signed in and which Volumes they may use. The
 * Worker renews the browser's sign-in if it needs it, so the app asks before
 * each Session it opens, whose WebSocket upgrade doesn't renew it.
 *
 * @throws {@link SignedOut} if the browser isn't signed in, or
 * {@link RequestFailed} if the request fails, isn't answered within
 * {@link ANSWER_LIMIT_MS}, or the answer isn't an {@link Account}.
 */
export function fetchAccount(fetcher: typeof fetch = fetch): Promise<Account> {
  return limited(async (signal) => {
    const response = await answered(fetcher("/api/volumes", { headers: { Accept: "application/json" }, signal }));
    if (response.status === 401) {
      throw new SignedOut("not signed in");
    }
    if (!response.ok) {
      throw new RequestFailed({ kind: "status", status: response.status });
    }
    return readAnswer(response, parseAccount);
  });
}

/** Checks the Worker's answer has the shape the app expects. */
export function parseAccount(value: unknown): Account {
  if (typeof value !== "object" || value === null) {
    throw new Error("the server's answer isn't an object");
  }
  const email: unknown = Reflect.get(value, "email");
  const volumes: unknown = Reflect.get(value, "volumes");
  if (typeof email !== "string" || !Array.isArray(volumes)) {
    throw new Error("the server's answer has no email or Volumes");
  }
  return {
    email,
    volumes: volumes.map((v: unknown): WebVolume => {
      const id: unknown = typeof v === "object" && v !== null ? Reflect.get(v, "id") : undefined;
      const label: unknown = typeof v === "object" && v !== null ? Reflect.get(v, "label") : undefined;
      if (typeof id !== "string" || typeof label !== "string") {
        throw new Error("the server's answer has a Volume without an ID or label");
      }
      return { id, label };
    }),
  };
}

/** How long to wait, in milliseconds, before trying a renewal again that the server couldn't make. */
const RENEW_RETRY_MS = 30_000;

/**
 * Asks the Worker to renew the sign-in of the Session `session` on Volume
 * `volume` (ADR 0041). The Worker renews the browser's cookies if they're
 * due, so the Session's expiry moves on. Never throws: a request that fails,
 * or isn't answered within {@link ANSWER_LIMIT_MS}, is `unavailable`.
 */
export async function renewSession(volume: string, session: string, fetcher: typeof fetch = fetch): Promise<Renewal> {
  try {
    return await limited(async (signal): Promise<Renewal> => {
      const response = await answered(
        fetcher(renewPath(volume), {
          method: "POST",
          headers: { "Content-Type": "application/json", Accept: "application/json" },
          body: JSON.stringify({ session }),
          signal,
        }),
      );
      switch (response.status) {
        case 200:
          return await readAnswer(response, parseRenewal);
        case 401:
          return { kind: "signed-out" };
        case 404:
        case 409:
          // The Session has gone, or the Volume closed it: its WebSocket's close
          // starts the usual reconnect.
          return { kind: "ended" };
        default:
          throw new RequestFailed({ kind: "status", status: response.status });
      }
    });
  } catch (err) {
    if (!(err instanceof RequestFailed)) {
      throw err;
    }
    return { kind: "unavailable", failure: err, retryMs: RENEW_RETRY_MS };
  }
}

/** Checks the Worker's answer to a renewal has the shape the app expects. */
export function parseRenewal(value: unknown): Renewal {
  if (typeof value !== "object" || value === null) {
    throw new Error("the server's answer isn't an object");
  }
  const expiresMs: unknown = Reflect.get(value, "expiresMs");
  const cachesStale: unknown = Reflect.get(value, "cachesStale");
  if (typeof cachesStale !== "boolean" || (expiresMs !== null && (typeof expiresMs !== "string" || !/^\d{1,16}$/.test(expiresMs)))) {
    throw new Error("the server's answer has no expiry or caches_stale");
  }
  return { kind: "renewed", expiresMs: expiresMs === null ? null : Number(expiresMs), cachesStale };
}

/**
 * Where to sign in and come back to `path`, a path on this hostname, such
 * as the page's own.
 */
export function signInHref(path: string): string {
  return `/login?next=${encodeURIComponent(path)}`;
}

/** Sends the browser to sign in, and back to the page it's on. */
export function signIn(): void {
  location.assign(signInHref(location.pathname + location.search));
}
