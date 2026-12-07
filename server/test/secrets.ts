import { env } from "cloudflare:workers";
import { adminSecretsStore } from "cloudflare:test";
import { beforeAll } from "vitest";

/** The master key the tests' Worker reads from its emulated Secrets Store (ADR 0023). */
export const TEST_MASTER_KEY = "pChDkC25sNb4QVHId2GVcMLO47Kn9OQI5Hl/ag8bz9g=";

// Each test file starts with an empty store, so each seeds the master key.
beforeAll(async () => {
  using admin = adminSecretsStore(env.FLAREFS_MASTER_KEY);
  if ((await admin.list()).length === 0) {
    await admin.create(TEST_MASTER_KEY);
  }
});
