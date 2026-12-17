import { env } from "cloudflare:workers";
import { serviceAccounts, type Scope } from "../src/service";

/** The service account wrangler.jsonc's dev Volume lets in (ADR 0036). */
export const DEV_ACCOUNT = "dev";

/** A service account's key, and the Device it names. */
export interface DevKey {
  readonly key: string;
  readonly device: string;
}

let issued: Promise<DevKey> | undefined;

/**
 * A key of {@link DEV_ACCOUNT}, issued once a test file, which reaches the
 * dev Volume through the Worker as a native client does. A Session it opens
 * must name its Device in the Hello.
 */
export function devKey(): Promise<DevKey> {
  issued ??= issueKey(DEV_ACCOUNT, ["client"]);
  return issued;
}

/** An `Authorization` header with {@link devKey}'s key. */
export async function devAuth(): Promise<{ Authorization: string }> {
  return { Authorization: `Bearer ${(await devKey()).key}` };
}

/** Issues the account `name` with `scopes` and a key that lasts a day, revoking any account of that name first. */
export async function issueKey(name: string, scopes: readonly Scope[]): Promise<DevKey> {
  const accounts = serviceAccounts(env.OAUTH_KV);
  // KV outlives each test, so an account an earlier one issued goes first.
  const old = await accounts.revoke(name, null);
  if (!("kind" in old)) {
    await old.commit();
  }
  const fresh = await accounts.issue(name, scopes, 1);
  if ("kind" in fresh) {
    throw new Error(`issuing the ${name} account: ${fresh.kind}`);
  }
  return { key: fresh.key.key, device: fresh.account.device };
}
