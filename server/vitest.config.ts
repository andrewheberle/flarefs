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
      miniflare: { bindings: { FLAREFS_TOKEN: RETIRED_TOKEN, FLAREFS_ADMIN_TOKEN: TEST_ADMIN_TOKEN } },
    }),
  ],
});
