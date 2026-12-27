import { env } from "cloudflare:workers";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setSessionHeaders } from "../src/mcp/session";
import { GRANT_IDLE_TTL_S } from "../src/oauth";
import { MAX_KEY_DAYS } from "../src/service";
import { GRACE_NS, MARGIN_NS, RUN_INTERVAL_NS } from "../src/volume/gc";
import { DELETED_KEPT_NS, KEEP_NEWEST, NAMES_LEFT_KEPT_NS, SCHEDULE, TUNNEL_NS } from "../src/volume/history";
import { SESSION_GRACE_MS } from "../src/volume/object";
import { CHANGES_KEPT_NS } from "../src/volume/sweep";
import { connect, type TestClient } from "./client";
import { cliClient, refresh, signInCli, standInForProvider, type Tokens } from "./oidc";

/**
 * The periods the docs promise, each written as a plain number, so changing
 * one by accident fails a test (#886). Most other tests use the code's
 * own constants, which tie what the code does to them, whatever their values.
 * To change a period on purpose, change the doc that promises it too.
 */

const SECOND_NS = 1_000_000_000n;
const HOUR_NS = 3_600n * SECOND_NS;
const DAY_NS = 24n * HOUR_NS;

const HOUR_MS = 3_600_000;
const DAY_MS = 24 * HOUR_MS;

describe("the periods the docs promise", () => {
  it.each<{ name: string; doc: string; value: number | bigint; promised: number | bigint }>([
    { name: "a deleted file's history, and a deleted folder's record, stay 30 days", doc: "docs/using.md, ADR 0022", value: DELETED_KEPT_NS, promised: 30n * DAY_NS },
    { name: "the names a file leaves stay 30 days", doc: "docs/using.md, docs/operating.md, ADR 0022", value: NAMES_LEFT_KEPT_NS, promised: 30n * DAY_NS },
    { name: "a file's 10 newest versions stay, whatever their age", doc: "docs/using.md, ADR 0022", value: KEEP_NEWEST, promised: 10 },
    { name: "a file takes over the history of one that left its name within 15 s", doc: "docs/using.md, ADR 0022", value: TUNNEL_NS, promised: 15n * SECOND_NS },
    { name: "a chunk stays 30 days after its last reference", doc: "ADR 0022", value: GRACE_NS, promised: 30n * DAY_NS },
    { name: "a chunk is deleted after 31 days, and none is for 31 days after a Rollback", doc: "README.md, docs/operating.md", value: GRACE_NS + MARGIN_NS, promised: 31n * DAY_NS },
    { name: "the changes log goes back 30 days", doc: "ADR 0022, ADR 0048", value: CHANGES_KEPT_NS, promised: 30n * DAY_NS },
    { name: "garbage collection runs once a day", doc: "README.md, docs/operating.md", value: RUN_INTERVAL_NS, promised: DAY_NS },
    { name: "a dropped Session keeps its Handles for 90 s", doc: "README.md, docs/operating.md, ADR 0040", value: SESSION_GRACE_MS, promised: 90_000 },
    { name: "a sign-in lasts 30 days unused", doc: "docs/using.md, docs/operating.md, ADR 0034", value: GRANT_IDLE_TTL_S, promised: 2_592_000 },
    { name: "a service account's key lasts a year at most", doc: "docs/operating.md, ADR 0036", value: MAX_KEY_DAYS, promised: 365 },
  ])("$name ($doc)", ({ value, promised }) => {
    expect(value).toBe(promised);
  });

  it("every version stays a day, then one an hour for 7 days, one a day for 30 and one a week for 180 (docs/using.md, ADR 0022)", () => {
    expect(SCHEDULE).toEqual([
      { until: DAY_NS, every: 0n },
      { until: 7n * DAY_NS, every: HOUR_NS },
      { until: 30n * DAY_NS, every: DAY_NS },
      { until: 180n * DAY_NS, every: 7n * DAY_NS },
    ]);
  });
});

describe("the periods of a sign-in", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it("are renewed by each use, 30 days from then (docs/operating.md, ADR 0034)", async () => {
    const provider = await standInForProvider();
    const device = crypto.randomUUID().replaceAll("-", "");
    let tokens = await signInCli(provider, device, { email: `${device}@example.com` });
    const { clientId } = await cliClient(device);
    // The second refresh is 58 days after signing in, so only the first can have kept the Grant.
    for (let use = 0; use < 2; use++) {
      vi.setSystemTime(Date.now() + 29 * DAY_MS);
      const response = await refresh(clientId, tokens.refresh_token);
      expect(response.status).toBe(200);
      tokens = await response.json<Tokens>();
    }
    vi.setSystemTime(Date.now() + 30 * DAY_MS + 1000);
    expect((await refresh(clientId, tokens.refresh_token)).status).toBe(400);
  });

  it("have a Volume refuse a revoked Grant for 2 hours (ADR 0034)", async () => {
    const volume = env.VOLUMES.get(env.VOLUMES.newUniqueId());
    const grant = crypto.randomUUID();
    const open = (): Promise<TestClient> =>
      connect({}, (request) => {
        const headers = new Headers(request.headers);
        setSessionHeaders(headers, { name: "revoked@example.com", grant }, { label: "Periods" });
        return volume.fetch(new Request(request, { headers }));
      });
    const revokedAt = Date.now();
    await volume.closeSessions([grant]);

    vi.setSystemTime(revokedAt + 2 * HOUR_MS - 1000);
    await expect(open()).rejects.toThrow("HTTP 401");
    vi.setSystemTime(revokedAt + 2 * HOUR_MS + 1000);
    (await open()).close();
  });
});
