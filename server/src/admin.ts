import { authenticate } from "./auth";
import type { KeyStatus } from "./volume/keys";

/** The operator's routes: `/v1/admin/...`, on the native hostname (ADR 0027). */
export const ADMIN_PREFIX = "/v1/admin/";

/** The master key report, which re-wraps as it goes (#189). */
const MASTER_KEYS_PATH = `${ADMIN_PREFIX}master-keys`;

/** A Volume the admin routes can reach. */
export interface AdminVolume {
  readonly id: string;
  /** Asks the Volume's object which master key wraps its key, re-wrapping it if needed. */
  readonly keyStatus: () => Promise<KeyStatus>;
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

/**
 * Answers an operator's request, authenticated by `adminToken` rather than
 * clients' token. With no admin token set, the routes don't exist.
 *
 * `POST /v1/admin/master-keys` wakes every configured Volume's object, which
 * re-wraps its key if the previous master key wraps it (#189), and answers
 * with each Volume's state and how many still need attention. It logs one
 * line with the counts.
 */
export async function serveAdmin(
  request: Request,
  adminToken: string | null,
  volumes: readonly AdminVolume[],
): Promise<Response> {
  if (adminToken === null) {
    return new Response("Not found", { status: 404 });
  }
  if ((await authenticate(request, adminToken)) === null) {
    return new Response("Unauthorized", { status: 401, headers: { "WWW-Authenticate": 'Bearer realm="flarefs-admin"' } });
  }
  if (new URL(request.url).pathname !== MASTER_KEYS_PATH) {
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
