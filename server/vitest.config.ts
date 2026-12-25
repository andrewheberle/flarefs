import { cloudflareTest } from "@cloudflare/vitest-plugin";
import { defineConfig } from "vitest/config";
import { RETIRED_TOKEN, TEST_ADMIN_TOKEN, TEST_CHUNK_PASS_KEY } from "./test/token.ts";

export default defineConfig({
  test: {
    // vitest's default of 5 s is too short for the slowest tests on a slow
    // machine, where they can take over 10 s with nothing wrong.
    testTimeout: 20_000,
    // Seeds the master key in the emulated Secrets Store.
    setupFiles: ["./test/secrets.ts"],
    // workerd has no V8 coverage, so coverage is istanbul's instrumentation.
    coverage: {
      provider: "istanbul",
      include: ["src/**/*.ts"],
      exclude: ["src/gen/**"],
      reporter: ["text-summary", "lcov"],
    },
  },
  plugins: [
    cloudflareTest({
      wrangler: { configPath: "./wrangler.jsonc" },
      // FLAREFS_TOKEN as a deployment may still have it, which the Worker refuses (#338).
      // Signing in is on, as test/oidc.ts's oauthEnv() has it, so the Volume's
      // object, which reads its own env, can check a Renew's token (ADR 0041).
      miniflare: {
        bindings: {
          // The Volume's object checks its own copy of the list for the
          // Sessions it has open (ADR 0041), so it names everyone the tests
          // open Sessions as and keep them open.
          FLAREFS_VOLUMES: [{ id: "dev", label: "FlareFS dev", users: ["*", "svc:dev"] }],
          FLAREFS_TOKEN: RETIRED_TOKEN,
          FLAREFS_ADMIN_TOKEN: TEST_ADMIN_TOKEN,
          FLAREFS_OIDC: { origin: "https://flarefs.test", provider: { issuer: "https://idp.test", clientId: "flarefs-worker" } },
          FLAREFS_OIDC_CLIENT_SECRET: "the-provider's-client-secret",
          // Chunk passes (ADR 0046), which the Volume's object, reading its own env, issues.
          FLAREFS_CHUNK_PASS_KEY: TEST_CHUNK_PASS_KEY,
        },
      },
    }),
  ],
});
