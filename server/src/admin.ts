import { authenticate } from "./auth";
import type { GrantStore, GrantView } from "./oauth";
import type { KeyStatus } from "./volume/keys";

/** The operator's routes: `/v1/admin/...`, on the native hostname (ADR 0027). */
export const ADMIN_PREFIX = "/v1/admin/";

/** The master key report, which re-wraps as it goes (#189). */
const MASTER_KEYS_PATH = `${ADMIN_PREFIX}master-keys`;

/** Listing and revoking Grants (ADR 0034). */
const GRANTS_PATH = `${ADMIN_PREFIX}grants`;

/** A Device ID: 32 lowercase hex characters (ADR 0024). */
const DEVICE_ID = /^[0-9a-f]{32}$/;

/** A Volume the admin routes can reach. */
export interface AdminVolume {
  readonly id: string;
  /** Asks the Volume's object which master key wraps its key, re-wrapping it if needed. */
  readonly keyStatus: () => Promise<KeyStatus>;
  /** Records these Grants' keys as revoked, refusing Sessions with them, and closes those open, returning how many. */
  readonly closeSessions: (keys: readonly string[]) => Promise<number>;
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
 * email) or `device` (a Device ID). `DELETE` on the same route revokes
 * them: one, given `principal` and `grant`; all of a Principal's, given
 * `principal`; or all made on a Device, given `device`. Revoking first
 * has every Volume refuse new Sessions with the Grants and close those they
 * opened, then revokes the Grants, and logs one line.
 * Without the OAuth server, the route doesn't exist.
 */
export async function serveAdmin(
  request: Request,
  adminToken: string | null,
  volumes: readonly AdminVolume[],
  grants: GrantStore | null = null,
): Promise<Response> {
  if (adminToken === null) {
    return new Response("Not found", { status: 404 });
  }
  if ((await authenticate(request, adminToken)) === null) {
    return new Response("Unauthorized", { status: 401, headers: { "WWW-Authenticate": 'Bearer realm="flarefs-admin"' } });
  }
  const { pathname } = new URL(request.url);
  if (pathname === GRANTS_PATH && grants !== null) {
    return serveGrants(request, volumes, grants);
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
    return Response.json({ grants: chosen.map(listed) }, { headers: { "Cache-Control": "no-store" } });
  }
  const report = await revoke(chosen, volumes, grants);
  console.log({ message: "revoked Grants", principal, device, grant, ...report });
  return Response.json(report, { headers: { "Cache-Control": "no-store" } });
}

/** A Grant as the listing shows it: everything but its key, which only Sessions need. */
function listed(grant: GrantView): Omit<GrantView, "key"> {
  return {
    id: grant.id,
    principal: grant.principal,
    client: grant.client,
    device: grant.device,
    resource: grant.resource,
    created: grant.created,
    expires: grant.expires,
  };
}

/** Revokes `chosen`, then closes the Sessions they opened, on every Volume at once. */
/**
 * Revokes Grants. Each Volume first records their keys, refusing new
 * Sessions with them from then on, and closes the Sessions they opened;
 * only then are the Grants revoked. A failure before that leaves every
 * Grant in place, and one after leaves the rest, so retrying the request
 * finds whatever is left, and no Session can open with the keys meanwhile.
 */
async function revoke(chosen: readonly GrantView[], volumes: readonly AdminVolume[], grants: GrantStore): Promise<RevocationReport> {
  const keys = chosen.map((g) => g.key);
  const closed = keys.length === 0 ? [] : await Promise.all(volumes.map((v) => v.closeSessions(keys)));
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
