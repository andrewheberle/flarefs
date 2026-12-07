import { env } from "cloudflare:workers";
import { adminSecretsStore } from "cloudflare:test";
import { beforeAll } from "vitest";

/** The master key the tests' Worker reads from its emulated Secrets Store (ADR 0023). */
export const TEST_MASTER_KEY = "pChDkC25sNb4QVHId2GVcMLO47Kn9OQI5Hl/ag8bz9g=";

/** The previous master key, as during a rotation (#189). */
export const TEST_PREVIOUS_MASTER_KEY = "x1X7sodHJ3aJKXj6phGs1Qju9ngDJxxI5RRbqY/TtNg=";

/** Creates the secret `binding` is bound to with `value`, unless the store has it. */
async function seed(binding: SecretsStoreSecret, name: string, value: string): Promise<void> {
  using admin = adminSecretsStore(binding);
  if (!(await admin.list()).some((s) => s.name === name)) {
    await admin.create(value);
  }
}

// Each test file starts with an empty store, so each seeds the master keys.
beforeAll(async () => {
  await seed(env.FLAREFS_MASTER_KEY, "flarefs-master-key", TEST_MASTER_KEY);
  await seed(env.FLAREFS_MASTER_KEY_PREVIOUS, "flarefs-master-key-previous", TEST_PREVIOUS_MASTER_KEY);
});
