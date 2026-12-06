import { defineConfig } from "eslint/config";
import tseslint from "typescript-eslint";

// The package has no Node types, so the folder comes from the module's URL.
const root = decodeURIComponent(new URL(".", import.meta.url).pathname);

export default defineConfig(
  {
    // e2e/access.mjs is plain JavaScript, run by Node, which the typed rules can't check.
    ignores: ["src/gen/", "dist/", "playwright-report/", "test-results/", ".e2e-state/", "e2e/access.mjs"],
  },
  tseslint.configs.strictTypeChecked,
  tseslint.configs.stylisticTypeChecked,
  {
    languageOptions: {
      parserOptions: { projectService: true, tsconfigRootDir: root },
    },
    rules: {
      "@typescript-eslint/consistent-type-imports": "error",
      "@typescript-eslint/explicit-module-boundary-types": "error",
      "@typescript-eslint/switch-exhaustiveness-check": "error",
    },
  },
);
