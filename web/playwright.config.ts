import { defineConfig, devices } from "@playwright/test";

/** Where `wrangler dev` listens. `localhost` is the web hostname, and `127.0.0.1` the native one. */
const PORT = 8788;

/**
 * Where a second `wrangler dev` listens, whose access tokens last a minute
 * (`FLAREFS_ACCESS_TOKEN_TTL`), for the test of renewing a Session's
 * sign-in (ADR 0041, #417). The other tests keep tokens that last an hour.
 */
export const SHORT_TOKENS_PORT = 8789;

/** How long the second server's access tokens last, in seconds. */
export const SHORT_TOKEN_TTL_S = 60;

/**
 * The operator's token, which issues the service account the tests' writes
 * use (ADR 0036). Not a secret: it's for this run only.
 */
export const E2E_ADMIN_TOKEN = "e2e-admin-token-0123456789abcdef01234";

/** The service account the tests' writer uploads chunks as. */
export const WRITER_ACCOUNT = "e2e-writer";


/** The Worker's web settings: `localhost`, which signs in through the OAuth server. */
const WEB = { hostname: "localhost" };

/**
 * The Worker's OAuth server, with the stand-in identity provider
 * (e2e/provider.ts). Its client secret isn't a secret: it's for this run only.
 */
const oidc = (port: number): unknown => ({ origin: `http://127.0.0.1:${String(port)}`, provider: { issuer: "http://127.0.0.1:8790", clientId: "flarefs-e2e" } });
const OIDC_CLIENT_SECRET = "e2e-provider-secret";

/**
 * The master key that wraps each Volume's key (ADR 0023): 32 bytes in
 * base64. Not a secret: it's for this run's empty Volumes only.
 */
const E2E_MASTER_KEY = "ZTJlLW1hc3Rlci1rZXktMDEyMzQ1Njc4OWFiY2RlZjA=";

/** One Volume for everyone who signs in, and the writer, and one for no one. */
const VOLUMES = [
  { id: "dev", label: "FlareFS dev", users: ["*", `svc:${WRITER_ACCOUNT}`] },
  { id: "hidden", label: "Hidden" },
];

/** Single-quoted for the shell. None of the values holds a single quote. */
const arg = (value: string): string => `'${value}'`;

/**
 * The command that starts `wrangler dev` on `port`, with an empty state in
 * `state` and `vars` beside the usual settings.
 */
function wranglerDev(port: number, state: string, vars: readonly string[] = []): string {
  return [
    `rm -rf ${state} &&`,
    // The master key, in the Secrets Store wrangler dev emulates, under
    // the names wrangler.jsonc binds.
    "node_modules/.bin/wrangler secrets-store secret create flarefs-dev --name flarefs-master-key",
    `--value ${arg(E2E_MASTER_KEY)} --scopes workers --persist-to ${state} &&`,
    "node_modules/.bin/wrangler dev",
    `--port ${String(port)} --ip 127.0.0.1`,
    `--persist-to ${state}`,
    `--var ${arg(`FLAREFS_ADMIN_TOKEN:${E2E_ADMIN_TOKEN}`)}`,
    `--var ${arg(`FLAREFS_WEB:${JSON.stringify(WEB)}`)}`,
    `--var ${arg(`FLAREFS_OIDC:${JSON.stringify(oidc(port))}`)}`,
    `--var ${arg(`FLAREFS_OIDC_CLIENT_SECRET:${OIDC_CLIENT_SECRET}`)}`,
    `--var ${arg(`FLAREFS_VOLUMES:${JSON.stringify(VOLUMES)}`)}`,
    ...vars.map((v) => `--var ${arg(v)}`),
  ].join(" ");
}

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
      command: "node e2e/provider.ts",
      url: "http://127.0.0.1:8790/.well-known/openid-configuration",
      reuseExistingServer: false,
    },
    {
      // Serves dist/, so `npm run e2e` builds first.
      command: wranglerDev(PORT, "../web/.e2e-state"),
      cwd: "../server",
      url: `http://127.0.0.1:${String(PORT)}/`,
      reuseExistingServer: false,
      timeout: 120_000,
    },
    {
      command: wranglerDev(SHORT_TOKENS_PORT, "../web/.e2e-state-short", [`FLAREFS_ACCESS_TOKEN_TTL:${String(SHORT_TOKEN_TTL_S)}`]),
      cwd: "../server",
      url: `http://127.0.0.1:${String(SHORT_TOKENS_PORT)}/`,
      reuseExistingServer: false,
      timeout: 120_000,
    },
  ],
});
