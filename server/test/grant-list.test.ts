import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DEVICE_A, DEVICE_B, ORIGIN, oauthEnv, signInCli, signInMcp, standInForProvider, type Provider } from "./oidc";
import { TEST_ADMIN_TOKEN } from "./token";
import { send } from "./web";

let provider: Provider;

beforeEach(async () => {
  provider = await standInForProvider();
});

afterEach(() => {
  vi.restoreAllMocks();
});

/** Someone of the test's own, as KV outlives each test. */
function newEmail(): string {
  return `${crypto.randomUUID()}@example.com`;
}

/** Sends the operator's request for `path` under the admin routes. */
function admin(path: string, method = "GET", environment: Env = oauthEnv()): Promise<Response> {
  return send(new Request(`${ORIGIN}/v1/admin/${path}`, { method, headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }), environment);
}

/** How many Grants the list gives each email. */
async function listed(environment: Env = oauthEnv()): Promise<Map<string, number>> {
  const response = await admin("grants/principals", "GET", environment);
  expect(response.status).toBe(200);
  const { principals } = await response.json<{ principals: { principal: string; grants: number }[] }>();
  return new Map(principals.map((p) => [p.principal, p.grants]));
}

/** `email`'s Grants, looked up whole. */
async function grantsOf(email: string, environment: Env = oauthEnv()): Promise<Record<string, unknown>[]> {
  const response = await admin(`grants?principal=${encodeURIComponent(email)}`, "GET", environment);
  expect(response.status).toBe(200);
  return (await response.json<{ grants: Record<string, unknown>[] }>()).grants;
}

describe("listing everyone with a Grant", () => {
  // The list reads the library's own names for KV's keys, which aren't part of
  // its API, so this is what fails if an update of the library changes them.
  it("counts what looking each email up finds", async () => {
    const [ann, ben] = [newEmail(), newEmail()];
    await signInCli(provider, DEVICE_A, { email: ann });
    await signInCli(provider, DEVICE_B, { email: ann });
    await signInMcp(provider, { email: ann });
    await signInCli(provider, DEVICE_A, { email: ben.toUpperCase() });

    const list = await listed();
    expect(list.get(ann)).toBe(3);
    expect(list.get(ben)).toBe(1);
    for (const [email, count] of list) {
      expect(await grantsOf(email)).toHaveLength(count);
    }
  });
});
