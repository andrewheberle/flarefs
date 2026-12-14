import { env } from "cloudflare:workers";
import { serviceAccounts } from "../src/service";

/** The service account wrangler.jsonc's dev Volume lets in (ADR 0036). */
export const DEV_ACCOUNT = "dev";

/** A key of {@link DEV_ACCOUNT}, and the Device it names. */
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
  issued ??= issue();
  return issued;
}

/** An `Authorization` header with {@link devKey}'s key. */
export async function devAuth(): Promise<{ Authorization: string }> {
  return { Authorization: `Bearer ${(await devKey()).key}` };
}

async function issue(): Promise<DevKey> {
  const accounts = serviceAccounts(env.OAUTH_KV);
  // KV outlives each test, so an account an earlier one issued goes first.
  const old = await accounts.revoke(DEV_ACCOUNT, null);
  if (!("kind" in old)) {
    await old.commit();
  }
  const fresh = await accounts.issue(DEV_ACCOUNT, ["client"], 1);
  if ("kind" in fresh) {
    throw new Error(`issuing the dev account: ${fresh.kind}`);
  }
  return { key: fresh.key.key, device: fresh.account.device };
}
