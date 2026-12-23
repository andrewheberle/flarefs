import { defineConfig } from "vitest/config";

export default defineConfig({
  // JSX through Preact's automatic runtime, with no plugin: the app needs no
  // hot reloading of components.
  oxc: { jsx: { runtime: "automatic", importSource: "preact" } },
  build: {
    // The Worker serves dist/ through Workers Static Assets (server/wrangler.jsonc).
    outDir: "dist",
    sourcemap: true,
    // Keeps the licence notices of code the app is built from, such as the
    // chunker's.
    rolldownOptions: { output: { comments: { legal: true } } },
  },
  test: {
    include: ["test/**/*.test.ts"],
  },
});
