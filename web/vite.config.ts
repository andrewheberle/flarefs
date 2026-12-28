import { readdirSync } from "node:fs";
import { resolve } from "node:path";
import type { Plugin } from "vite";
import { defineConfig } from "vitest/config";

/** Fails a build that leaves a source map in its output, as the Worker would serve it. */
function refuseSourceMaps(): Plugin {
  let outDir = "";
  return {
    name: "refuse-source-maps",
    apply: "build",
    configResolved(config): void {
      outDir = resolve(config.root, config.build.outDir);
    },
    writeBundle(): void {
      const maps = readdirSync(outDir, { recursive: true, encoding: "utf8" }).filter((f) => f.endsWith(".map"));
      if (maps.length > 0) {
        this.error(`source maps mustn't be deployed: ${maps.join(", ")}`);
      }
    },
  };
}

export default defineConfig({
  // JSX through Preact's automatic runtime, with no plugin: the app needs no
  // hot reloading of components.
  oxc: { jsx: { runtime: "automatic", importSource: "preact" } },
  plugins: [refuseSourceMaps()],
  build: {
    // The Worker serves dist/ through Workers Static Assets (server/wrangler.jsonc).
    outDir: "dist",
    sourcemap: false,
    // Keeps the licence notices of code the app is built from, such as the
    // chunker's.
    rolldownOptions: { output: { comments: { legal: true } } },
  },
  test: {
    include: ["test/**/*.test.ts"],
  },
});
