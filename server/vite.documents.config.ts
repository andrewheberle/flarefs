import { defineConfig } from "vite";

/**
 * Bundles the Dynamic Worker documents are parsed in (ADR 0035), with
 * PDF.js, into one module, `build/documents-sandbox.txt`. The Worker
 * imports it as text, under wrangler's rule for `.txt`, and hands it to the
 * Worker Loader. `npm run bundle` runs it, as do installing, testing and
 * wrangler's own builds.
 */
export default defineConfig({
  build: {
    outDir: "build",
    emptyOutDir: false,
    ssr: "src/mcp/documents/sandbox.ts",
    target: "es2024",
    minify: true,
    rolldownOptions: {
      // The runtime's own, under the nodejs_compat flag.
      external: [/^node:/],
      output: { entryFileNames: "documents-sandbox.txt", format: "es" },
    },
  },
  ssr: {
    noExternal: true,
    target: "webworker",
    // unpdf's PDF.js has a build for workerd.
    resolve: { conditions: ["workerd", "worker", "browser"], externalConditions: ["workerd"] },
  },
});
