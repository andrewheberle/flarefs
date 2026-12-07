import { defineConfig, devices } from "@playwright/test";

/** Where `wrangler dev` listens. `localhost` is the web hostname, and `127.0.0.1` the native one. */
const PORT = 8788;

/** The bearer token native clients use, for the tests' writes. Not a secret: it's for this run only. */
export const E2E_TOKEN = "e2e-token-0123456789abcdef0123456789";

/** The Worker's web settings, with the stand-in for Access (e2e/access.ts) as the team. */
const WEB = { hostname: "localhost", teamDomain: "http://127.0.0.1:8790", audience: "flarefs-e2e" };

/**
 * The master key that wraps each Volume's key (ADR 0023): 32 bytes in
 * base64. Not a secret: it's for this run's empty Volumes only.
 */
const E2E_MASTER_KEY = "ZTJlLW1hc3Rlci1rZXktMDEyMzQ1Njc4OWFiY2RlZjA=";

/** One Volume on the web for everyone, and one off it. */
const VOLUMES = [
  { id: "dev", label: "FlareFS dev", web: ["*"] },
  { id: "hidden", label: "Hidden" },
];

/** Single-quoted for the shell. None of the values holds a single quote. */
const arg = (value: string): string => `'${value}'`;

export default defineConfig({
  testDir: "e2e",
  // The tests share one Volume, and each run starts with an empty one.
  workers: 1,
  fullyParallel: false,
  timeout: 30_000,
  reporter: [["list"], ["html", { open: "never" }]],
  use: {
    baseURL: `http://localhost:${String(PORT)}`,
    trace: "retain-on-failure",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
  webServer: [
    {
      command: "node e2e/access.ts",
      url: "http://127.0.0.1:8790/cdn-cgi/access/certs",
      reuseExistingServer: false,
    },
    {
      // Serves dist/, so `npm run e2e` builds first.
      command: [
        "rm -rf ../web/.e2e-state &&",
        // The master key, in the Secrets Store wrangler dev emulates, under
        // the names wrangler.jsonc binds.
        "node_modules/.bin/wrangler secrets-store secret create flarefs-dev --name flarefs-master-key",
        `--value ${arg(E2E_MASTER_KEY)} --scopes workers --persist-to ../web/.e2e-state &&`,
        "node_modules/.bin/wrangler dev",
        `--port ${String(PORT)} --ip 127.0.0.1`,
        "--persist-to ../web/.e2e-state",
        `--var ${arg(`FLAREFS_TOKEN:${E2E_TOKEN}`)}`,
        `--var ${arg(`FLAREFS_WEB:${JSON.stringify(WEB)}`)}`,
        `--var ${arg(`FLAREFS_VOLUMES:${JSON.stringify(VOLUMES)}`)}`,
      ].join(" "),
      cwd: "../server",
      url: `http://127.0.0.1:${String(PORT)}/`,
      reuseExistingServer: false,
      timeout: 120_000,
    },
  ],
});
