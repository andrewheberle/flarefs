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

/**
 * Asks the Worker who is signed in and which Volumes they may use.
 *
 * @throws Error if the request fails or the answer isn't an {@link Account}.
 */
export async function fetchAccount(fetcher: typeof fetch = fetch): Promise<Account> {
  const response = await fetcher("/api/volumes", { headers: { Accept: "application/json" } });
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
