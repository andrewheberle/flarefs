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

/**
 * Asks the Worker who is signed in and which Volumes they may use. The
 * Worker renews the browser's sign-in if it needs it, so the app asks before
 * each Session it opens, whose WebSocket upgrade doesn't renew it.
 *
 * @throws {@link SignedOut} if the browser isn't signed in, or Error if the
 * request fails or the answer isn't an {@link Account}.
 */
export async function fetchAccount(fetcher: typeof fetch = fetch): Promise<Account> {
  const response = await fetcher("/api/volumes", { headers: { Accept: "application/json" } });
  if (response.status === 401) {
    throw new SignedOut("not signed in");
  }
  if (!response.ok) {
    throw new Error(`the server answered ${String(response.status)}`);
  }
  return parseAccount(await response.json());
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
