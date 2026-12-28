import { authenticateAdmin } from "./auth";
import { serveDeviceSettings, type DeviceSettingsAccess } from "./device-settings";
import type { GrantStore, GrantView } from "./oauth";
import { serveLostChunks, serveRepair, type LostChunks } from "./repair";
import { ACCOUNT_NAME, MAX_KEY_DAYS, MAX_LIVE_KEYS, parseScopes, type Refused, type Revocation, type ServiceAccountStore } from "./service";
import type { KeyStatus } from "./volume/keys";
import type { SessionsOf } from "./volume/object";
import type { Begun, RollbackTarget } from "./volume/rollback";

/** The operator's routes: `/v1/admin/...`, on the native hostname (ADR 0027). */
export const ADMIN_PREFIX = "/v1/admin/";

/** The master key report, which re-wraps as it goes (#189). */
const MASTER_KEYS_PATH = `${ADMIN_PREFIX}master-keys`;

/** Listing and revoking Grants (ADR 0034). */
const GRANTS_PATH = `${ADMIN_PREFIX}grants`;

/** Listing everyone who has a Grant. */
const GRANT_PRINCIPALS_PATH = `${GRANTS_PATH}/principals`;

/** Issuing, listing, renewing and revoking service accounts (ADR 0036). */
const SERVICE_ACCOUNTS_PATH = `${ADMIN_PREFIX}service-accounts`;

/** One service account, `/<name>`, or its keys, `/<name>/keys`, or one key, `/<name>/keys/<key ID>`. */
const SERVICE_ACCOUNT_PATH = /^\/v1\/admin\/service-accounts\/([^/]+)(?:\/(keys)(?:\/([^/]+))?)?$/;

/** Rolling a Volume back (ADR 0027), by its ID. */
const ROLLBACK_PATH = /^\/v1\/admin\/volumes\/([^/]+)\/rollback$/;

/** Listing a Volume's lost chunks, by its ID, or `/<ref>`, repairing one (ADR 0030). */
const LOST_CHUNKS_PATH = /^\/v1\/admin\/volumes\/([^/]+)\/lost-chunks(?:\/([^/]+))?$/;

/** A Volume's Device settings, by its ID, or `/<device ID>`, one Device's (ADR 0029). */
const DEVICE_SETTINGS_PATH = /^\/v1\/admin\/volumes\/([^/]+)\/device-settings(?:\/([^/]+))?$/;

/** A bookmark, as the object's point-in-time recovery writes them. */
const BOOKMARK = /^[0-9A-Za-z-]{1,200}$/;

/** A time with its zone, such as `2026-12-19T09:00:00Z` or `2026-12-19T20:00+11:00`. */
const ZONED_TIME = /^(\d{4})-(\d{2})-(\d{2})T\d{2}:\d{2}(:\d{2}(\.\d{1,9})?)?(Z|[+-]\d{2}:\d{2})$/;

/** How far back a Rollback can go: the 30 days of point-in-time recovery. */
const MAX_ROLLBACK_MS = 30 * 24 * 60 * 60 * 1000;

/** How many times a Rollback's second step is tried. */
const FINISH_TRIES = 6;

/** The pause after the first failed try, which doubles each time: about 3 s in all. */
const FINISH_PAUSE_MS = 100;

/** A Device ID: 32 lowercase hex characters (ADR 0024). */
const DEVICE_ID = /^[0-9a-f]{32}$/;

/** A Volume the admin routes can reach. */
export interface AdminVolume {
  readonly id: string;
  /** Asks the Volume's object which master key wraps its key, re-wrapping it if needed. */
  readonly keyStatus: () => Promise<KeyStatus>;
  /**
   * Records these Grants' keys as revoked, refusing Sessions with them, and
   * closes those open, and all of `of`'s if it's given, returning how many.
   */
  readonly closeSessions: (keys: readonly string[], of?: SessionsOf | null) => Promise<number>;
  readonly rollback: RollbackSteps;
  /** Its lost chunks, for a repair from a Backup. */
  readonly lost: LostChunks;
  /** Its Device settings (ADR 0029). */
  readonly settings: DeviceSettingsAccess;
}

/** A Rollback's calls to the Volume's object, each on a new stub, as a restart breaks the last one's. */
export interface RollbackSteps {
  /** Has the object's next restart bring its storage back to `target`. */
  readonly begin: (target: RollbackTarget) => Promise<Begun>;
  /** Restarts the object, if it's still to go back for `attempt`, which fails the call. */
  readonly restart: (attempt: string) => Promise<void>;
  /** Finishes `attempt` on the restarted object, returning the Volume's new Incarnation, or `null` if the storage hasn't gone back for it. */
  readonly finish: (attempt: string) => Promise<string | null>;
}

/** What a Rollback did, as the route answers and logs it. */
export interface RollbackReport {
  readonly volume: string;
  /** The time asked for, or `null` if a bookmark was. */
  readonly time: string | null;
  /** The bookmark the Volume went back to. */
  readonly bookmark: string;
  /** The bookmark that undoes the Rollback, for 30 days. */
  readonly undo: string;
  /** The Volume's new Incarnation, in hex. */
  readonly incarnation: string;
}

/** One Volume's line in the master key report. */
export type VolumeKeyReport = { readonly volume: string } & KeyStatus;

/** The master key report's body. */
export interface MasterKeyReport {
  readonly volumes: readonly VolumeKeyReport[];
  /**
   * How many Volumes still need attention: their key isn't wrapped by the
   * current master key. Once it's 0, the previous master key's secret can
   * be removed.
   */
  readonly remaining: number;
}

/** What revoking service account keys did. */
export interface KeyRevocationReport {
  readonly account: string;
  readonly keys: readonly string[];
  /** The Sessions the keys opened, closed across every Volume. */
  readonly sessionsClosed: number;
}

/** What revoking Grants did. */
export interface RevocationReport {
  readonly revoked: number;
  /** The Sessions closed across every Volume, as a WebSocket outlives its token. */
  readonly sessionsClosed: number;
}

/**
 * Answers an operator's request, authenticated by `adminToken` rather than
 * clients' token. With no admin token set, the routes don't exist.
 *
 * `POST /v1/admin/master-keys` wakes every configured Volume's object, which
 * re-wraps its key if the previous master key wraps it (#189), and answers
 * with each Volume's state and how many still need attention. It logs one
 * line with the counts.
 *
 * `GET /v1/admin/grants` lists Grants (ADR 0034), given `principal` (an
 * email) or `device` (a Device ID), each with what its client is. `DELETE` on the same route revokes
 * them: one, given `principal` and `grant`; all of a Principal's, given
 * `principal`; or all made on a Device, given `device`. Revoking first
 * has every Volume refuse new Sessions with the Grants and close those they
 * opened, then revokes the Grants, and logs one line. Without `grant`, it
 * also closes the Principal's or Device's other Sessions, whose Grants may
 * have expired (ADR 0041).
 *
 * `GET /v1/admin/grants/principals` lists the email of everyone who has a
 * Grant, with how many, so one can be found by a part of it. It only reads,
 * and logs nothing. Without the OAuth server, neither route exists.
 *
 * `/v1/admin/service-accounts` issues and lists service accounts (ADR
 * 0036), `/v1/admin/service-accounts/<name>/keys` issues another key on
 * one, and `DELETE` on an account or one of its keys revokes it. See
 * {@link serveServiceAccounts}.
 *
 * `POST /v1/admin/volumes/<volume ID>/rollback` rolls a Volume back (ADR
 * 0027). See {@link serveRollback}.
 *
 * `GET /v1/admin/volumes/<volume ID>/lost-chunks` lists a Volume's lost
 * chunks, and `PUT` on `/<ref>` under it puts one back from a Backup (ADR
 * 0030). See {@link serveLostChunks} and {@link serveRepair}.
 *
 * `/v1/admin/volumes/<volume ID>/device-settings`, and `/<device ID>` under
 * it, read, replace and remove a Volume's Device settings (ADR 0029). See
 * {@link serveDeviceSettings}.
 */
export async function serveAdmin(
  request: Request,
  adminToken: string | null,
  volumes: readonly AdminVolume[],
  grants: GrantStore | null = null,
  accounts: ServiceAccountStore | null = null,
): Promise<Response> {
  if (adminToken === null) {
    return new Response("Not found", { status: 404 });
  }
  if (!(await authenticateAdmin(request, adminToken))) {
    return new Response("Unauthorized", { status: 401, headers: { "WWW-Authenticate": 'Bearer realm="flarefs-admin"' } });
  }
  const { pathname } = new URL(request.url);
  if (pathname === GRANTS_PATH && grants !== null) {
    return serveGrants(request, volumes, grants);
  }
  if (pathname === GRANT_PRINCIPALS_PATH && grants !== null) {
    return serveGrantPrincipals(request, grants);
  }
  if ((pathname === SERVICE_ACCOUNTS_PATH || pathname.startsWith(`${SERVICE_ACCOUNTS_PATH}/`)) && accounts !== null) {
    return serveServiceAccounts(request, pathname, volumes, accounts);
  }
  const rollback = ROLLBACK_PATH.exec(pathname);
  if (rollback !== null) {
    return serveRollback(request, volumes.find((v) => v.id === rollback[1]));
  }
  const lost = LOST_CHUNKS_PATH.exec(pathname);
  if (lost !== null) {
    const volume = volumes.find((v) => v.id === lost[1]);
    if (volume === undefined) {
      return new Response("Not found", { status: 404 });
    }
    const ref = lost[2];
    return ref === undefined ? serveLostChunks(request, volume.lost, volume.id) : serveRepair(request, volume.lost, volume.id, ref);
  }
  const settings = DEVICE_SETTINGS_PATH.exec(pathname);
  if (settings !== null) {
    const volume = volumes.find((v) => v.id === settings[1]);
    if (volume === undefined) {
      return new Response("Not found", { status: 404 });
    }
    const device = settings[2] ?? null;
    if (device !== null && !DEVICE_ID.test(device)) {
      return new Response("The Device ID must be 32 lowercase hex characters", { status: 400 });
    }
    return serveDeviceSettings(request, volume.settings, volume.id, device);
  }
  if (pathname !== MASTER_KEYS_PATH) {
    return new Response("Not found", { status: 404 });
  }
  if (request.method !== "POST") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "POST" } });
  }
  const report = await masterKeyReport(volumes);
  console.log({
    message: "master key report",
    volumes: report.volumes.length,
    rewrapped: report.volumes.filter((v) => v.state === "current" && v.rewrappedFrom !== null).length,
    remaining: report.remaining,
  });
  return Response.json(report, { headers: { "Cache-Control": "no-store" } });
}

/**
 * Rolls `volume` back to the body's `{"time"}`, with its zone, within the
 * last 30 days, or to its `{"bookmark"}`, as an undo is. It has the
 * Volume's object restore its storage and restart, then give the Volume its
 * new Incarnation, and answers with a {@link RollbackReport}, which it logs.
 * If the second step keeps failing, the answer and the log hold the undo
 * bookmark, and the object finishes the Rollback itself before it next opens
 * a Session.
 */
async function serveRollback(request: Request, volume: AdminVolume | undefined): Promise<Response> {
  if (volume === undefined) {
    return new Response("Not found", { status: 404 });
  }
  if (request.method !== "POST") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "POST" } });
  }
  const target = parseTarget(await readBody(request), Date.now());
  if (typeof target === "string") {
    return new Response(target, { status: 400 });
  }
  const noStore = { "Cache-Control": "no-store" };
  const time = target.kind === "time" ? new Date(target.ms).toISOString() : null;
  let begun: Begun;
  try {
    begun = await volume.rollback.begin(target);
  } catch (err) {
    const error = messageOf(err);
    console.error({ message: "a Rollback didn't begin", volume: volume.id, time, error });
    return Response.json({ volume: volume.id, error: `the Rollback didn't begin: ${error}` }, { status: 502, headers: noStore });
  }
  const { bookmark, undo } = begun;
  const outcome = await finish(volume.rollback, begun);
  if ("error" in outcome) {
    const { error } = outcome;
    console.error({ message: "a Rollback isn't confirmed", volume: volume.id, time, bookmark, undo, error });
    return Response.json(
      { volume: volume.id, time, bookmark, undo, error: `couldn't confirm the Rollback, which the Volume finishes by itself when it's next used: ${error}` },
      { status: 500, headers: noStore },
    );
  }
  const report: RollbackReport = { volume: volume.id, time, bookmark, undo, incarnation: outcome.incarnation };
  console.log({ message: "rolled back a Volume", ...report });
  return Response.json(report, { headers: noStore });
}

/** Restarts the Volume's object and runs a Rollback's second step, trying each again until the step succeeds. */
async function finish(steps: RollbackSteps, { attempt }: Begun): Promise<{ incarnation: string } | { error: string }> {
  let error = "";
  let restored = false;
  for (let i = 0; i < FINISH_TRIES; i++) {
    if (i > 0) {
      await new Promise((resolve) => setTimeout(resolve, FINISH_PAUSE_MS * 2 ** (i - 1)));
    }
    if (!restored) {
      // The restart ends this call, so it says nothing: the step tells.
      await steps.restart(attempt).catch(() => undefined);
      restored = true;
    }
    try {
      const incarnation = await steps.finish(attempt);
      if (incarnation !== null) {
        return { incarnation };
      }
      error = "the Volume hasn't gone back, or another Rollback followed";
      restored = false;
    } catch (err) {
      error = messageOf(err);
    }
  }
  return { error };
}

/** Where a Rollback's body asks to go back to at `now`, or what's wrong with it. */
function parseTarget(body: object | null, now: number): RollbackTarget | string {
  const time: unknown = body === null ? undefined : Reflect.get(body, "time");
  const bookmark: unknown = body === null ? undefined : Reflect.get(body, "bookmark");
  if ((time === undefined) === (bookmark === undefined)) {
    return "Give time, such as 2026-12-19T09:00:00Z, or bookmark, such as the one that undoes a Rollback";
  }
  if (bookmark !== undefined) {
    return typeof bookmark === "string" && BOOKMARK.test(bookmark) ? { kind: "bookmark", bookmark } : "bookmark isn't a bookmark";
  }
  const match = typeof time === "string" ? ZONED_TIME.exec(time) : null;
  const ms = match === null ? Number.NaN : Date.parse(match[0]);
  // Date.parse takes a day past its month's end, as 30 February, for one in the next.
  if (Number.isNaN(ms) || new Date(Date.UTC(Number(match?.[1]), Number(match?.[2]) - 1, Number(match?.[3]))).getUTCDate() !== Number(match?.[3])) {
    return "time must be a date and time with its zone, such as 2026-12-19T09:00:00Z";
  }
  return ms <= now && ms >= now - MAX_ROLLBACK_MS ? { kind: "time", ms } : "time must be within the last 30 days";
}

function messageOf(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

/**
 * Lists everyone who has a Grant, with how many. It's a route of its own, so
 * that a filter left out of {@link serveGrants}, or misspelt, never means everyone.
 */
async function serveGrantPrincipals(request: Request, grants: GrantStore): Promise<Response> {
  if (request.method !== "GET") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "GET" } });
  }
  return Response.json({ principals: await grants.principals() }, { headers: { "Cache-Control": "no-store" } });
}

/** Lists or revokes Grants, chosen by the request's query. */
async function serveGrants(request: Request, volumes: readonly AdminVolume[], grants: GrantStore): Promise<Response> {
  if (request.method !== "GET" && request.method !== "DELETE") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "GET, DELETE" } });
  }
  const params = new URL(request.url).searchParams;
  const principal = params.get("principal")?.toLowerCase() ?? null;
  const device = params.get("device");
  const grant = params.get("grant");
  if ((principal === null) === (device === null) || (device !== null && (!DEVICE_ID.test(device) || grant !== null))) {
    return new Response("Give principal (an email), optionally with grant, or device (a Device ID)", { status: 400 });
  }
  let chosen = principal !== null ? await grants.byPrincipal(principal) : await grants.byDevice(device ?? "");
  if (grant !== null) {
    chosen = chosen.filter((g) => g.id === grant);
  }
  if (request.method === "GET") {
    const names = await grants.clientNames(chosen);
    return Response.json({ grants: chosen.map((g) => listed(g, names.get(g.client) ?? null)) }, { headers: { "Cache-Control": "no-store" } });
  }
  // A Session carries its Grant's key, not its ID, so one Grant that has gone can't be matched to its Sessions.
  let of: SessionsOf | null = null;
  if (principal !== null) {
    of = grant === null ? { kind: "principal", principal } : null;
  } else if (device !== null) {
    of = { kind: "device", device };
  }
  const report = await revoke(chosen, of, volumes, grants);
  console.log({ message: "revoked Grants", principal, device, grant, ...report });
  return Response.json(report, { headers: { "Cache-Control": "no-store" } });
}

/**
 * Serves the service account routes (ADR 0036):
 *
 * - `GET /v1/admin/service-accounts` lists every account, with its keys' IDs and expiries.
 * - `POST /v1/admin/service-accounts`, with `{"name", "scopes", "days"}`, issues an
 *   account and its first key, which the answer holds, the only time it's shown.
 * - `POST /v1/admin/service-accounts/<name>/keys`, with an optional `{"days"}`,
 *   issues another key on the account, as long as it holds fewer than two live ones.
 * - `DELETE /v1/admin/service-accounts/<name>/keys/<key ID>` revokes one key, and
 *   `DELETE /v1/admin/service-accounts/<name>` the whole account.
 *
 * Each change logs one line, without the key.
 */
async function serveServiceAccounts(
  request: Request,
  pathname: string,
  volumes: readonly AdminVolume[],
  accounts: ServiceAccountStore,
): Promise<Response> {
  const noStore = { "Cache-Control": "no-store" };
  if (pathname === SERVICE_ACCOUNTS_PATH) {
    if (request.method === "GET") {
      return Response.json({ accounts: await accounts.list() }, { headers: noStore });
    }
    if (request.method !== "POST") {
      return new Response("Method not allowed", { status: 405, headers: { Allow: "GET, POST" } });
    }
    const body = await readBody(request);
    const name: unknown = body === null ? undefined : Reflect.get(body, "name");
    const scopes = parseScopes(body === null ? undefined : Reflect.get(body, "scopes"));
    const days = parseDays(body);
    if (body === null || typeof name !== "string" || !ACCOUNT_NAME.test(name)) {
      return new Response("name must be 1-32 lower-case letters, digits or dashes, starting and ending with a letter or digit", { status: 400 });
    }
    if (typeof scopes === "string") {
      return new Response(scopes, { status: 400 });
    }
    if (days === null) {
      return new Response(`days must be a whole number from 1 to ${String(MAX_KEY_DAYS)}`, { status: 400 });
    }
    const issued = await accounts.issue(name, scopes, days);
    if ("kind" in issued) {
      return refused(issued, name);
    }
    console.log({ message: "issued a service account", account: name, scopes, device: issued.account.device, key: issued.key.id, expires: issued.key.expires });
    return Response.json(issued, { status: 201, headers: noStore });
  }
  const match = SERVICE_ACCOUNT_PATH.exec(pathname);
  const name = match?.[1];
  if (match === null || name === undefined || !ACCOUNT_NAME.test(name)) {
    return new Response("Not found", { status: 404 });
  }
  const keys = match[2] !== undefined;
  const key = match[3] ?? null;
  if (keys && key === null) {
    if (request.method !== "POST") {
      return new Response("Method not allowed", { status: 405, headers: { Allow: "POST" } });
    }
    const body = await readBody(request, true);
    const days = parseDays(body);
    if (body === null || days === null) {
      return new Response(`days must be a whole number from 1 to ${String(MAX_KEY_DAYS)}`, { status: 400 });
    }
    const renewed = await accounts.renew(name, days);
    if ("kind" in renewed) {
      return refused(renewed, name);
    }
    console.log({ message: "issued a service account key", account: name, key: renewed.key.id, expires: renewed.key.expires });
    return Response.json(renewed, { status: 201, headers: noStore });
  }
  if (request.method !== "DELETE") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "DELETE" } });
  }
  const revocation = await accounts.revoke(name, key);
  if ("kind" in revocation) {
    return refused(revocation, name);
  }
  const report = await revokeKeys(revocation, volumes);
  console.log({ message: key === null ? "revoked a service account" : "revoked a service account key", ...report });
  return Response.json(report, { headers: noStore });
}

/**
 * Revokes service account keys as Grants are revoked: each Volume first
 * records their Session keys, refusing new Sessions with them, and closes
 * those they opened; only then do the keys go from KV. A failure before
 * that leaves every key in place, so retrying the request finds them.
 */
async function revokeKeys(revocation: Revocation, volumes: readonly AdminVolume[]): Promise<KeyRevocationReport> {
  const { sessionKeys } = revocation;
  const closed = sessionKeys.length === 0 ? [] : await Promise.all(volumes.map((v) => v.closeSessions(sessionKeys)));
  await revocation.commit();
  return { account: revocation.account, keys: revocation.keys, sessionsClosed: closed.reduce((a, b) => a + b, 0) };
}

/** The answer to a change the service account store refused. */
function refused(why: Refused, name: string): Response {
  switch (why.kind) {
    case "exists":
      return new Response(`the service account ${name} already exists: issue it another key, or revoke it first`, { status: 409 });
    case "missing":
      // KV may not show an account, or a key, issued moments ago elsewhere yet.
      return new Response("Not found: if it was issued moments ago, try again shortly", { status: 404 });
    case "conflict":
      return new Response(`the service account ${name} changed at the same time: try again`, { status: 409 });
    case "too-many-keys":
      return new Response(
        `the service account ${name} already has ${String(MAX_LIVE_KEYS)} live keys: revoke one first`,
        { status: 409 },
      );
    default: {
      const unhandled: never = why;
      throw new Error(`unhandled refusal ${JSON.stringify(unhandled)}`);
    }
  }
}

/** A request's JSON object body, or `null` if it isn't one. An empty body is `{}` when `optional`. */
async function readBody(request: Request, optional = false): Promise<object | null> {
  const text = await request.text();
  if (optional && text.trim() === "") {
    return {};
  }
  try {
    const value: unknown = JSON.parse(text);
    return typeof value === "object" && value !== null && !Array.isArray(value) ? value : null;
  } catch {
    return null;
  }
}

/** A body's `days` until a key expires: {@link MAX_KEY_DAYS} if it gives none, or `null` if it's out of range. */
function parseDays(body: object | null): number | null {
  const days: unknown = body === null ? undefined : Reflect.get(body, "days");
  if (days === undefined) {
    return MAX_KEY_DAYS;
  }
  return typeof days === "number" && Number.isInteger(days) && days >= 1 && days <= MAX_KEY_DAYS ? days : null;
}

/** A Grant as the listing shows it: everything but its key, which only Sessions need, and the name its MCP client gave, if it did. */
function listed(grant: GrantView, clientName: string | null): Omit<GrantView, "key"> & { readonly clientName: string | null } {
  return {
    id: grant.id,
    principal: grant.principal,
    client: grant.client,
    kind: grant.kind,
    clientName,
    clientUrl: grant.clientUrl,
    redirectHost: grant.redirectHost,
    device: grant.device,
    resource: grant.resource,
    created: grant.created,
    expires: grant.expires,
  };
}

/** Revokes `chosen`, then closes the Sessions they opened, on every Volume at once. */
/**
 * Revokes Grants. Each Volume first records their keys, refusing new
 * Sessions with them from then on, and closes the Sessions they opened,
 * and any others of `of`'s, whose Grants may have expired (ADR 0041);
 * only then are the Grants revoked. A failure before that leaves every
 * Grant in place, and one after leaves the rest, so retrying the request
 * finds whatever is left, and no Session can open with the keys meanwhile.
 */
async function revoke(
  chosen: readonly GrantView[],
  of: SessionsOf | null,
  volumes: readonly AdminVolume[],
  grants: GrantStore,
): Promise<RevocationReport> {
  const keys = chosen.map((g) => g.key);
  const closed = keys.length === 0 && of === null ? [] : await Promise.all(volumes.map((v) => v.closeSessions(keys, of)));
  for (const grant of chosen) {
    await grants.revoke(grant);
  }
  return { revoked: chosen.length, sessionsClosed: closed.reduce((a, b) => a + b, 0) };
}

/** Asks each Volume's object for its key's state, all at once. */
async function masterKeyReport(volumes: readonly AdminVolume[]): Promise<MasterKeyReport> {
  const lines = await Promise.all(
    volumes.map(async (v): Promise<VolumeKeyReport> => {
      try {
        return { volume: v.id, ...(await v.keyStatus()) };
      } catch (err) {
        // The object couldn't be reached, so which key wraps it is unknown.
        return { volume: v.id, state: "error", master: "", error: err instanceof Error ? err.message : String(err) };
      }
    }),
  );
  return { volumes: lines, remaining: lines.filter((l) => l.state === "error").length };
}
