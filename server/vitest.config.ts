import { cloudflareTest } from "@cloudflare/vitest-plugin";
import { defineConfig } from "vitest/config";
import { RETIRED_TOKEN, TEST_ADMIN_TOKEN } from "./test/token.ts";

export default defineConfig({
  test: {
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
          FLAREFS_TOKEN: RETIRED_TOKEN,
          FLAREFS_ADMIN_TOKEN: TEST_ADMIN_TOKEN,
          FLAREFS_OIDC: { origin: "https://flarefs.test", provider: { issuer: "https://idp.test", clientId: "flarefs-worker" } },
          FLAREFS_OIDC_CLIENT_SECRET: "the-provider's-client-secret",
        },
      },
    }),
  ],
});
