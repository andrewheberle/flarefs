import { cloudflareTest } from "@cloudflare/vitest-pool-workers";
import { defineConfig } from "vitest/config";

// Runs the tests inside workerd, with the Durable Object and its SQLite real.
export default defineConfig({
	test: { testTimeout: 60_000 },
	plugins: [
		cloudflareTest({
			wrangler: { configPath: "./wrangler.jsonc" },
			miniflare: { bindings: { SPIKE_TOKEN: "test-token" } },
		}),
	],
});
