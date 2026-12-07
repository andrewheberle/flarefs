import { cloudflareTest } from "@cloudflare/vitest-plugin";
import { defineConfig } from "vitest/config";
import { TEST_ADMIN_TOKEN, TEST_TOKEN } from "./test/token.ts";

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
      miniflare: { bindings: { FLAREFS_TOKEN: TEST_TOKEN, FLAREFS_ADMIN_TOKEN: TEST_ADMIN_TOKEN } },
    }),
  ],
});
