import { create, toBinary } from "@bufbuild/protobuf";
import { DurableObject } from "cloudflare:workers";
import { ServerMessageSchema, type RenewResultSchema } from "../gen/flarefs/v1/flarefs_pb";
import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Principal } from "../auth";
import { ConfigError, parseSessionGrace, parseVolumes, roleOf, type Role } from "../config";
import { lastSeq } from "./changes";
import { chunkCipher, type ChunkCipher, type VolumeKey } from "./cipher";
import { isChunkHash, markLost, repairChunk, storeChunk, type Repaired, type UploadAnswer } from "./chunks";
import { download, type Download } from "./content";
import { EXPORT_LIMITS, exportPage, type ExportFrom, type ExportLimits, type Exported } from "./export";
import { hasTunnels, tunnelsClearNs } from "./history";
import { LIMITS, type Limits, type Mark } from "./gc";
import {
  PREVIOUS_MASTER_KEY_BINDING,
  readMasterKey,
  readPreviousMasterKey,
  volumeKey,
  wrappedVolumeKey,
  wrappingMasterId,
  type KeyStatus,
  type MasterKeys,
  type WrappedVolumeKey,
} from "./keys";
import { MIGRATION_LIMITS, type MigrationLimits } from "./migrate";
import { MOVE_LIMITS, type MoveLimits } from "./move";
import { MIGRATIONS, migrate } from "./schema";
import {
  SettingsError,
  changedFields,
  deleteSettings,
  hasSettings,
  devicesSeen,
  putSettings,
  readSettings,
  viewOf,
  type DeviceSeen,
  type SettingsView,
} from "./settings";
import { graceSessionsExcept, nextGraceEnd, confirmResume } from "./sessions";
import {
  checkMarker,
  finishRollback,
  finishedAs,
  newAttempt,
  newMarker,
  noteAttempt,
  pointInTime,
  readMarker,
  unfinished,
  writeMarker,
  type Begun,
  type Marker,
  type Recovery,
  type RollbackTarget,
} from "./rollback";
import { usedSpace } from "./usage";
import type { PageSweep } from "./pages";
import { revocationKeysOf } from "../service";
import { annotate } from "../tracing";
import { SWEEP_LIMITS, lostPage, type Listing, type LostPosition, type SweepLimits } from "./sweep";
import { batchesPending, collect, GC_START_MS, nowNs, runAlarm, toMs, wake } from "./alarms";
import { type Attachment, expired, isOf, parseExpiry, parseRole, parseSize, readAttachment, type SessionsOf } from "./attachment";
import { annotateRefusal, answerCall, NAMING_CALLS, toRoleMessage } from "./calls";
import { answerClose, catchUp, drop, EXPIRED_CLOSE, NORMAL_CLOSE, renewRefusal, revoked, REVOKED_KEEP_MS, sendBack, shut } from "./connect";
import { COMMIT_HOLD_MS, type HeldCommit, MAX_HELD_EXTENTS, recorded } from "./held";
import { changedFolders, push, usage } from "./push";

/**
 * How long a dropped Session keeps its Handles, for its client to resume it
 * (ADR 0040): the client's ~10 s to notice a silent drop and its default
 * 30 s of reconnecting, with room for a Wi-Fi roam or a VPN re-dial.
 * `FLAREFS_SESSION_GRACE` shortens it, for tests.
 */
export const SESSION_GRACE_MS = 90_000;

/** How long after a Rollback has set the object to go back it restarts itself, if the Worker hasn't restarted it. */
export const ROLLBACK_RESTART_MS = 10_000;

export { GC_RETRY_MS, GC_START_MS, TUNNEL_CLEAR_MS } from "./alarms";
export type { SessionsOf } from "./attachment";
export { TOO_BIG_CLOSE, decodeClientMessage } from "./calls";
export { CATCH_UP_SLICE, EXPIRED_CLOSE, MAX_CATCH_UP, MAX_HELLO_CATCH_UP, PROTOCOL_VERSION, RECONNECT_CLOSE, RESUME_SECRET_BYTES } from "./connect";
export { COMMIT_HOLD_MS, MAX_HELD_EXTENTS } from "./held";
export { MAX_RESUME_HANDLES } from "./limits";

/** Headers the Worker sets on the upgrade request it forwards. Clients can't set them. */
export const PRINCIPAL_HEADER = "X-FlareFS-Principal";
export const VOLUME_LABEL_HEADER = "X-FlareFS-Volume-Label";
/** The Volume size in bytes (ADR 0037), as decimal digits; absent for an unlimited Volume. */
export const VOLUME_SIZE_HEADER = "X-FlareFS-Volume-Size";
/**
 * The {@link Role} the Worker's config gives the Principal (ADR 0053), which
 * counts only while the object's own config doesn't list them.
 */
export const ROLE_HEADER = "X-FlareFS-Role";
/** The Grant's own key, for a Session opened with an OAuth token (ADR 0034). */
export const GRANT_HEADER = "X-FlareFS-Grant";
/** The Device a `flarefs login` Grant is tied to, which the Session's Hello must name. */
export const DEVICE_HEADER = "X-FlareFS-Device";
/** When the OAuth token that opened the Session expires, in milliseconds since the epoch. */
export const EXPIRES_HEADER = "X-FlareFS-Expires";
/**
 * Present, as "1", on a Session the Worker holds for one MCP tool call (ADR
 * 0035). It isn't a Device, so its Hello names none, even for a Principal
 * that has one, whose Device still fences the Session against revocation.
 */
export const TOOL_HEADER = "X-FlareFS-Tool";

/** Who the Worker trusted an upload from: by a Chunk pass or a bearer token. */
export interface Uploader {
  readonly principal: string;
  readonly grant: string | null;
  readonly device: string | null;
}

/** A page of a Volume's export, and the key its records are to be sealed with. */
export interface VolumeExport {
  readonly key: WrappedVolumeKey;
  readonly exported: Exported;
}

/** A page of a Volume's lost chunks, for a repair from a Backup (ADR 0030). */
export interface LostPage {
  /** The ID of the Volume's key. */
  readonly keyId: string;
  /** Their SHA-256s, in lowercase hex. */
  readonly chunks: readonly string[];
  /** Where the next page starts, or `null` on the last. */
  readonly next: LostPosition | null;
}

/** The Volume's key as the object holds it once it has read it (ADR 0023). */
interface VolumeKeys {
  readonly key: VolumeKey;
  readonly cipher: ChunkCipher;
  /** The ID of the master key that wraps it. */
  readonly master: string;
  /** The ID of the master key it was re-wrapped from as it was read, or `null`. */
  readonly rewrappedFrom: string | null;
}

/**
 * The Durable Object holding one Volume (ADR 0001). It accepts each Session's
 * WebSocket, answers the calls on it, and pushes each change to the other
 * Sessions. It stays thin: the file-system rules live in plain modules that
 * take its SQLite storage.
 */
export class VolumeObject extends DurableObject<Env> {
  // Protected in DurableObject: the files that hold the object's parts read them too.
  declare readonly ctx: DurableObjectState<object>;
  declare readonly env: Env;

  /** The Commits waiting for their chunks, in the order they arrived. */
  readonly held = new Set<HeldCommit>();
  /**
   * Each WebSocket's Renew in progress, which its later messages wait for
   * (ADR 0041). It settles once the Session is renewed or ended.
   */
  readonly renewing = new Map<WebSocket, Promise<void>>();

  /** The WebSockets {@link sendBack} has closed, whose messages already on their way go unanswered. */
  readonly sentBack = new WeakSet<WebSocket>();

  /**
   * The held Commits waiting for each chunk (lowercase hex), in the order
   * they arrived, so an upload visits only those waiting for it.
   */
  readonly waiters = new Map<string, HeldCommit[]>();

  /** What {@link roles} last read from the config, and the setting it read. */
  private rolesRead: { readonly setting: unknown; readonly roles: Roles } | null = null;

  /** The held Commits' {@link HeldCommit.charge}s between them. */
  heldExtents = 0;

  /**
   * The Volume's key and its cipher, from the first call that needed them
   * since the object woke, so the master key is read once a wake (ADR
   * 0023). `null` until then, and again after a failure, so the next call
   * tries afresh.
   */
  private keys: Promise<VolumeKeys> | null = null;

  /** How long a Commit is held: {@link COMMIT_HOLD_MS}. Tests shorten it. */
  holdMs = COMMIT_HOLD_MS;

  /** The most extents held at once: {@link MAX_HELD_EXTENTS}. Tests lower it. */
  maxHeldExtents = MAX_HELD_EXTENTS;

  /** How much a garbage collection batch may do: {@link LIMITS}. Tests lower them. */
  gcLimits: Limits = LIMITS;

  /** How much a batch after a run's mark may do: {@link SWEEP_LIMITS}. Tests lower them. */
  sweepLimits: SweepLimits = SWEEP_LIMITS;

  /** How much a page of an export holds: {@link EXPORT_LIMITS}. Tests lower them. */
  exportLimits: ExportLimits = EXPORT_LIMITS;

  /** How much a migration pass may do: {@link MIGRATION_LIMITS}. Tests lower them. */
  migrationLimits: MigrationLimits = MIGRATION_LIMITS;

  /** How much a pass moving extent lists may do: {@link MOVE_LIMITS}. Tests lower them. */
  moveLimits: MoveLimits = MOVE_LIMITS;

  /**
   * Waits between the slices of a Hello's catch-up (ADR 0048), so the object
   * takes other calls. It's a timer, as they'd wait for a microtask. Tests
   * replace it.
   */
  letOthersIn = (): Promise<void> => new Promise((resolve) => setTimeout(resolve, 0));

  /** How long a dropped Session keeps its Handles: {@link SESSION_GRACE_MS}, or `FLAREFS_SESSION_GRACE`. Tests shorten it. */
  graceMs = SESSION_GRACE_MS;

  /** The object's point-in-time recovery, for a Rollback (ADR 0027). Tests fake it, as workerd has none locally. */
  recovery: Recovery;

  /** The Rollback that has begun, whose restart takes this instance's storage back, or `null`. */
  private rollingBack: string | null = null;

  /** How soon the object restarts itself for a Rollback: {@link ROLLBACK_RESTART_MS}. Tests shorten it. */
  rollbackRestartMs = ROLLBACK_RESTART_MS;

  /**
   * The last Rollback's marker, read once since the object woke, with the
   * Rollback finished if it hadn't been ({@link settle}). `null` until it's
   * needed, and again after a failure.
   */
  private settled: Promise<Marker | null> | null = null;

  /** The alarm changes in progress, one after another, so each reads what the last set. */
  alarms: Promise<void> = Promise.resolve();

  /**
   * Whether an alarm is known to be pending that clears the records of names
   * files left (history.ts), so {@link push} needn't check for one after
   * every rename and delete. `false` after a restart, though one may be.
   */
  clearing = false;

  /**
   * When those records are next due to be cleared, in milliseconds since the
   * epoch, as last read from them, so that a garbage collection run's many
   * alarms don't each read them all. `null` if it hasn't been read since the
   * object started, or there were none.
   */
  clearAt: number | null = null;

  /**
   * The garbage collection run's set of referenced chunks for its current
   * slice, which only memory holds (gc.ts). `null` between runs, and after a
   * restart or a failed batch, when the run starts its slice again.
   */
  gcMark: Mark | null = null;

  /**
   * The names the garbage collection run's listing expects in R2 for its
   * current slice, which only memory holds (sweep.ts). Uploads add the names
   * they record. `null` when the run isn't listing, and after a restart or
   * a failed batch, when the listing starts its slice again.
   */
  gcListing: Listing | null = null;

  /** The run's set of the extent pages Generations name (ADR 0039), while it collects the rest. Lost on a restart, which starts that again. */
  gcPages: PageSweep | null = null;

  /**
   * The Used space as the Sessions were last told it, or as it was when
   * the object woke, so {@link push} tells them only of a change. Every
   * change to it is followed by a push, so a wake loses none.
   */
  toldUsed: number;

  constructor(ctx: DurableObjectState, env: Env) {
    super(ctx, env);
    this.recovery = pointInTime(ctx);
    migrate(ctx.storage, MIGRATIONS);
    const grace = parseSessionGrace(Reflect.get(env, "FLAREFS_SESSION_GRACE"));
    if (grace !== undefined) {
      this.graceMs = grace * 1000;
    }
    this.toldUsed = usedSpace(ctx.storage.sql);
    const batches = batchesPending(ctx.storage.sql);
    if (batches || hasTunnels(ctx.storage.sql)) {
      // A run or migration pass in progress has an alarm pending, and so do
      // records of names files left, unless the object stopped before
      // scheduling it, or the records are from before alarms cleared them.
      void ctx.blockConcurrencyWhile(async () => {
        if ((await ctx.storage.getAlarm()) === null) {
          // When the oldest record is due, at once if that has passed. The run's alarm clears them too.
          const clearAt = batches ? null : toMs(tunnelsClearNs(ctx.storage.sql));
          await ctx.storage.setAlarm(clearAt ?? Date.now() + GC_START_MS);
        }
      });
    }
    // A Session whose WebSocket has gone without a close reaching us (a crash
    // or a deploy) gets a grace, as after a drop, so a deploy keeps every
    // open document's lock for its client to resume (ADR 0040). So does one
    // whose Principal is on neither of the Volume's lists (ADR 0041), as a
    // deploy that changes them needn't close its WebSocket.
    const live = new Set<string>();
    const sockets = ctx.getWebSockets();
    const roles = sockets.length === 0 ? null : this.roles();
    for (const ws of sockets) {
      const attachment = readAttachment(ws);
      if (attachment !== null && roles !== null && roles(attachment.principal) === null) {
        sendBack(this, ws, attachment);
      } else if (attachment?.session != null) {
        live.add(attachment.session);
      }
    }
    const since = lastSeq(ctx.storage.sql);
    ctx.storage.transactionSync(() => graceSessionsExcept(ctx.storage.sql, live, Date.now() + this.graceMs, nowNs()));
    // Their Handles going can remove files that were waiting for them.
    push(this, since, null);
    const graceEnd = nextGraceEnd(ctx.storage.sql);
    if (graceEnd !== null) {
      void ctx.blockConcurrencyWhile(() => wake(this, graceEnd));
    }
  }

  /** Accepts a Session's WebSocket, which the Worker has already authenticated. */
  override fetch(request: Request): Response {
    if (this.rollingBack !== null) {
      return new Response("The Volume is being rolled back: try again", { status: 503 });
    }
    collect(this);
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return new Response("Expected a WebSocket upgrade", { status: 426 });
    }
    const principal = request.headers.get(PRINCIPAL_HEADER);
    const volumeLabel = request.headers.get(VOLUME_LABEL_HEADER);
    if (principal === null || volumeLabel === null) {
      return new Response("Missing the Worker's headers", { status: 400 });
    }
    const size = parseSize(request.headers.get(VOLUME_SIZE_HEADER));
    if (size === undefined) {
      return new Response("A malformed Volume size", { status: 400 });
    }
    // KV may still show a revoked Grant's token, or service account's key, for a while; this doesn't.
    const grant = request.headers.get(GRANT_HEADER);
    if (revocationKeysOf(principal, grant, request.headers.get(DEVICE_HEADER)).some((key) => revoked(this.ctx.storage.sql, key))) {
      return new Response("The sign-in was revoked", { status: 401 });
    }
    const { 0: client, 1: server } = new WebSocketPair();
    this.ctx.acceptWebSocket(server);
    const attachment: Attachment = {
      principal,
      volumeLabel,
      size,
      admittedAs: parseRole(request.headers.get(ROLE_HEADER)),
      session: null,
      grant: request.headers.get(GRANT_HEADER),
      device: request.headers.get(DEVICE_HEADER),
      tool: request.headers.get(TOOL_HEADER) === "1",
      expires: parseExpiry(request.headers.get(EXPIRES_HEADER)),
      renews: false,
      withheldSince: null,
      unconfirmed: false,
    };
    server.serializeAttachment(attachment);
    return new Response(null, { status: 101, webSocket: client });
  }

  /**
   * Answers one call, then pushes the changes it made to the other Sessions.
   * Every WebSocket message is one binary `ClientMessage`. A Commit
   * held for its chunks is answered when it lands or is refused, and until
   * then this call stays in progress, so the object can't hibernate and lose
   * it. The object answers the Session's other calls meanwhile.
   */
  override async webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): Promise<void> {
    collect(this);
    // A Renew is answered after reading KV, which lets the WebSocket's next
    // messages in: they wait for it, in the order they came, so a call the
    // client sent just behind a Renew finds the Session renewed (ADR 0041).
    for (let ahead = this.renewing.get(ws); ahead !== undefined; ahead = this.renewing.get(ws)) {
      await ahead;
    }
    if (this.sentBack.has(ws)) {
      // Closed as the object woke for this message, or just ahead of it.
      return;
    }
    const attachment = readAttachment(ws);
    if (attachment !== null && expired(attachment) && !attachment.renews) {
      shut(this, ws, attachment, EXPIRED_CLOSE, "the sign-in's token expired: reconnect with a renewed one");
      return;
    }
    if (attachment?.session != null && attachment.unconfirmed) {
      // Its client has the new secret, so the one it resumed with goes.
      confirmResume(this.ctx.storage.sql, attachment.session);
      ws.serializeAttachment({ ...attachment, unconfirmed: false } satisfies Attachment);
    }
    const since = lastSeq(this.ctx.storage.sql);
    const answer = answerCall(this, ws, message);
    if (answer instanceof Promise) {
      await answer;
      return;
    }
    annotateRefusal(answer);
    if (NAMING_CALLS.has(answer.result.case)) {
      answer.folders = changedFolders(this.ctx.storage.sql, since);
    }
    ws.send(toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "reply", value: answer } })));
    push(this, since, readAttachment(ws)?.session ?? null);
  }

  /**
   * Puts the chunk `hash` (lowercase hex) of the Volume `volume` to R2 unless
   * it's there, and records it (ADR 0013, ADR 0020). Called over RPC by the
   * Worker, which has checked the content's length and hash, and `sealed` it
   * under the key `keyId` (ADR 0023). An isolate can hold a key from before a
   * point-in-time restore gave the Volume a new one, so a chunk sealed under
   * any other key than the Volume's is refused. The object takes
   * other calls while it awaits R2. A chunk recorded, or revived from
   * condemned, lands the held Commits waiting only for it. An upload from a
   * sign-in this object has recorded as revoked is refused (ADR 0046).
   *
   * It was `storeChunk` while the object did the sealing. The name changed
   * with what it takes, as a Worker and an object can run different versions
   * during a deploy: the call then fails, and the client tries again, where
   * an older object would have sealed the sealed chunk again.
   *
   * @returns what this call did: see {@link UploadAnswer}.
   */
  async storeSealedChunk(volume: string, hash: string, sealed: ArrayBuffer, keyId: string, uploader: Uploader): Promise<UploadAnswer> {
    // A Chunk pass outlives a revocation, which KV may also be slow to
    // show; the object's record of revoked keys isn't (ADR 0046), once an
    // unfinished Rollback has put back the revocations it carried.
    await this.settle();
    if (revocationKeysOf(uploader.principal, uploader.grant, uploader.device).some((key) => revoked(this.ctx.storage.sql, key))) {
      annotate({ result: "revoked" });
      return "revoked";
    }
    collect(this);
    const { key, cipher } = await this.volumeKeys();
    if (key.id !== keyId) {
      annotate({ result: "stale key" });
      return "stale key";
    }
    const stored = await storeChunk(
      this.env.CHUNKS,
      this.ctx.storage.sql,
      cipher,
      volume,
      hash,
      sealed,
      nowNs,
      (name) => {
        this.gcListing?.note(name);
      },
    );
    annotate({ result: stored });
    if (stored !== "deleting") {
      recorded(this, hash);
    }
    return stored;
  }

  /**
   * Marks the chunk `hash` (lowercase hex) lost, if it's live (ADR 0030).
   * Called over RPC by the Worker when a download found the chunk's object
   * missing from R2, or failing its integrity check, under the Volume's
   * current key as well as the one it had. Writes the row only if it wasn't
   * lost already. The next upload of the chunk stores it afresh. `began`
   * is when the download began, in milliseconds since the epoch on the
   * Worker's clock: a chunk an upload stored since, or in that millisecond,
   * is left as it is, as the download may have looked before its object was
   * written.
   */
  chunkLost(hash: string, began: number): void {
    collect(this);
    if (!isChunkHash(hash) || !Number.isSafeInteger(began) || began < 0) {
      return;
    }
    if (markLost(this.ctx.storage.sql, hash, nowNs(), BigInt(began) * 1_000_000n)) {
      // The chunk's hash stays out of the log, as it would confirm a known file.
      console.error({ message: "a chunk was found lost", volume: this.ctx.id.name });
    }
  }

  /**
   * Returns a page of the Volume's lost chunks (ADR 0030), and the ID of its
   * key. Called over RPC by the Worker's admin route, which names them.
   */
  async lostChunks(after: LostPosition | null): Promise<LostPage> {
    const { key } = await this.repairKeys();
    return { keyId: key.id, ...lostPage(this.ctx.storage.sql, after) };
  }

  /**
   * Puts the lost chunk `hash` (lowercase hex) back from a Backup, as it's
   * `sealed` there (ADR 0030): see {@link repairChunk}. Called over RPC by the
   * Worker's admin route, which has opened it under the key `keyId` and
   * checked its hash. Like an upload, it lands the held Commits waiting only
   * for the chunk.
   */
  async repairChunk(volume: string, hash: string, sealed: ArrayBuffer, keyId: string): Promise<Repaired> {
    const { key, cipher } = await this.repairKeys();
    if (key.id !== keyId) {
      throw new Error("the chunk was checked under another key than the Volume's");
    }
    const repaired = await repairChunk(this.env.CHUNKS, this.ctx.storage.sql, cipher, volume, hash, sealed, nowNs, (name) => {
      this.gcListing?.note(name);
    });
    if (repaired === "repaired") {
      recorded(this, hash);
    }
    return repaired;
  }

  /** The Volume's keys, for a repair, once any Rollback is finished. */
  private async repairKeys(): Promise<VolumeKeys> {
    collect(this);
    await this.settle();
    const keys = await this.volumeKeys();
    if (this.rollingBack !== null) {
      throw new Error("the Volume is being rolled back: try again");
    }
    return keys;
  }

  /**
   * Replaces the Device settings of `device`, or the Volume's own if it's
   * `null` (ADR 0029), with `settings` from the operator, validated first.
   * Called over RPC by the Worker's admin route.
   *
   * Refused while a Rollback is pending, as the restore would undo it.
   *
   * @returns The set as the route shows it, the fields that changed and whether the set is new, or why `settings` or `device` was refused.
   */
  putDeviceSettings(device: string | null, settings: unknown): SettingsChange {
    this.refuseWhileRollingBack();
    const { sql } = this.ctx.storage;
    try {
      return this.ctx.storage.transactionSync(() => {
        const created = !hasSettings(sql, device);
        const before = readSettingsOrNone(sql, device);
        const after = putSettings(sql, device, settings);
        return { kind: "put", view: viewOf(after), changed: changedFields(before, after), created };
      });
    } catch (err) {
      if (err instanceof SettingsError) {
        return { kind: "invalid", error: err.message };
      }
      throw err;
    }
  }

  /**
   * Removes the Device settings of `device`, or the Volume's own if it's
   * `null` (ADR 0029). Called over RPC by the Worker's admin route.
   *
   * Refused while a Rollback is pending, as the restore would undo it.
   *
   * @returns Whether there was a set to remove, and the fields it had.
   */
  deleteDeviceSettings(device: string | null): SettingsRemoval {
    this.refuseWhileRollingBack();
    const { sql } = this.ctx.storage;
    return this.ctx.storage.transactionSync(() => {
      const before = readSettingsOrNone(sql, device);
      const removed = deleteSettings(sql, device);
      return { removed, changed: changedFields(before, null) };
    });
  }

  /** Throws if a Rollback is pending, for a change the restore would lose. */
  refuseWhileRollingBack(): void {
    if (this.rollingBack !== null) {
      throw new Error("the Volume is being rolled back: try again");
    }
  }

  /**
   * The Device settings of `device`, or the Volume's own if it's `null`
   * (ADR 0029), with header values hidden, or `null` if there are none.
   * Called over RPC by the Worker's admin route.
   */
  deviceSettings(device: string | null): SettingsView | null {
    const settings = readSettings(this.ctx.storage.sql, device);
    return settings === null ? null : viewOf(settings);
  }

  /** The Devices the Volume has seen or has settings for (ADR 0029). Called over RPC by the Worker's admin route. */
  devicesSeen(): DeviceSeen[] {
    return devicesSeen(this.ctx.storage.sql);
  }

  /**
   * Returns the Volume's key, creating it if the Volume has none, for the
   * Worker to open the chunks it downloads (ADR 0023). Called over RPC by
   * the Worker, once an isolate, and again when a chunk can't be found or
   * opened under the key it has. The key stays within Cloudflare.
   */
  async chunkKey(): Promise<VolumeKey> {
    collect(this);
    return (await this.volumeKeys()).key;
  }

  /**
   * Reports which master key wraps the Volume's key, re-wrapping it first if
   * the previous master key does (#189), so the operator's rotation report
   * finishes a rotation for a Volume nobody is using. A Volume with no key
   * yet is left without one. Called over RPC by the Worker's admin route.
   */
  async keyStatus(): Promise<KeyStatus> {
    this.refuseWhileRollingBack();
    collect(this);
    try {
      await this.settle();
    } catch (err) {
      this.logUnsettled(err);
      throw err;
    }
    const wrapping = wrappingMasterId(this.ctx.storage.sql);
    if (wrapping === null) {
      return { state: "none" };
    }
    // A re-wrap is reported by the call that read the keys, so a second
    // report says there was nothing left to do. The object logs each one.
    const loaded = this.keys !== null;
    let keys: VolumeKeys;
    try {
      keys = await this.volumeKeys();
    } catch (err) {
      return { state: "error", master: wrapping, error: err instanceof Error ? err.message : String(err) };
    }
    // A Rollback may have begun while this awaited, with the old wrapping in its marker.
    this.refuseWhileRollingBack();
    return { state: "current", master: keys.master, rewrappedFrom: loaded ? null : keys.rewrappedFrom };
  }

  /**
   * The Volume's key and its cipher, read or created the first time a call
   * needs them since the object woke. A key the previous master key wraps is
   * re-wrapped with the current one on the way (#189). The previous master
   * key is read only then.
   *
   * No key is created while a Rollback is pending, as the restore would lose
   * it: the caller's client tries again. One that's stored is still read.
   */
  volumeKeys(): Promise<VolumeKeys> {
    this.keys ??= (async () => {
      if (wrappingMasterId(this.ctx.storage.sql) === null) {
        // A Rollback to before the Volume had a key brings its key with it.
        await this.settle();
      }
      const masters = await this.masterKeys();
      const { current } = masters;
      const { key, rewrappedFrom } = await volumeKey(this.ctx.storage.sql, masters, nowNs(), () => {
        this.refuseWhileRollingBack();
      });
      if (rewrappedFrom !== null) {
        console.log({ message: "re-wrapped the Volume's key", from: rewrappedFrom, to: current.id });
      }
      return { key, cipher: await chunkCipher(key), master: current.id, rewrappedFrom };
    })();
    const keys = this.keys;
    keys.catch(() => {
      if (this.keys === keys) {
        this.keys = null;
      }
    });
    return keys;
  }

  /** Reads the current master key, and the previous one when it's asked for. */
  private async masterKeys(): Promise<MasterKeys> {
    const current = await readMasterKey(this.env.FLAREFS_MASTER_KEY);
    return { current, previous: () => readPreviousMasterKey(Reflect.get(this.env, PREVIOUS_MASTER_KEY_BINDING)) };
  }

  /**
   * Returns file `id`'s name and current content for the web's download
   * route, or `null` if it isn't a file that can be listed: see
   * {@link download}. Called over RPC by the Worker.
   */
  download(id: number): Download | null {
    collect(this);
    return Number.isSafeInteger(id) && id > 0 ? download(this.ctx.storage.sql, id) : null;
  }

  /**
   * Returns a page of the export a Backup reads (ADR 0028, export.ts), with
   * the Volume's key as it's stored. Called over RPC by the Worker's backup
   * route, which seals the records.
   */
  async exportPage(from: ExportFrom): Promise<VolumeExport> {
    collect(this);
    // The storage may have gone back, and have yet to take its new Incarnation.
    await this.settle();
    await this.volumeKeys(); // Makes the key, if the Volume has none.
    if (this.rollingBack !== null) {
      throw new Error("the Volume is being rolled back: try again");
    }
    const { sql } = this.ctx.storage;
    const key = wrappedVolumeKey(sql);
    if (key === null) {
      throw new Error("the Volume has no key");
    }
    const exported = exportPage(sql, from, nowNs(), this.exportLimits);
    if (exported.kind === "page" && exported.leftOut !== null) {
      console.warn({ message: "left names out of a Backup", volume: this.ctx.id.name, ...exported.leftOut });
    }
    return { key, exported };
  }

  /** Does whatever the one alarm is due for: see {@link runAlarm}. */
  override alarm(): Promise<void> {
    return runAlarm(this);
  }

  /**
   * Closes the Sessions opened with any of the Grants `keys`, which an
   * operator has revoked (ADR 0034), or with a service account's key or any
   * key of its account (ADR 0036): a WebSocket outlives the token that
   * opened it. It first records the keys, so no Session opens with them
   * afterwards, whatever KV still shows. Called over RPC by the Worker.
   *
   * Given `of`, it also closes that Principal's or Device's Sessions, as one
   * that renews can outlive its Grant (ADR 0041), and records their Grants'
   * keys too, in case KV's listing only missed a new Grant. It leaves service
   * accounts' Sessions, whose keys are revoked by a route of their own.
   *
   * @returns How many Sessions it closed. A WebSocket that hasn't said Hello is closed too, but isn't one yet.
   * @throws Error if a Rollback has begun, as the keys would be lost with the storage.
   */
  closeSessions(keys: readonly string[], of: SessionsOf | null = null): number {
    if (this.rollingBack !== null) {
      throw new Error("the Volume is being rolled back: try again");
    }
    const { sql } = this.ctx.storage;
    const now = Date.now();
    const recorded = new Set(keys);
    const due = this.ctx.getWebSockets().filter((ws) => {
      const attachment = readAttachment(ws);
      if (attachment === null) {
        return false;
      }
      if (of !== null && isOf(attachment, of)) {
        if (attachment.grant !== null) {
          recorded.add(attachment.grant);
        }
        return true;
      }
      return revocationKeysOf(attachment.principal, attachment.grant, attachment.device).some((key) => keys.includes(key));
    });
    this.ctx.storage.transactionSync(() => {
      sql.exec("DELETE FROM revoked_grants WHERE until_ms <= ?", now);
      for (const key of recorded) {
        sql.exec("INSERT OR REPLACE INTO revoked_grants (grant_key, until_ms) VALUES (?, ?)", key, now + REVOKED_KEEP_MS);
      }
    });
    // Counted first, as closing them detaches their Sessions.
    const sessions = new Set(due.flatMap((ws) => readAttachment(ws)?.session ?? []));
    for (const ws of due) {
      // Read again, as an earlier one's push may have changed it.
      const attachment = readAttachment(ws);
      if (attachment !== null) {
        shut(this, ws, attachment, 1008, "the sign-in was revoked");
      }
    }
    return sessions.size;
  }

  /**
   * Reads the last Rollback's marker from R2, once since the object woke,
   * and finishes that Rollback if this storage went back for it and nothing
   * has (ADR 0027). Whatever the restored storage would get wrong waits for
   * this: opening a Session, making the Volume's key and deleting chunks.
   * A marker that fails {@link checkMarker} changes nothing, and keeps them
   * waiting until the operator deals with it (docs/operating.md).
   *
   * @returns The marker, or `null` if the Volume was never rolled back.
   * @throws Error if R2 fails, or the marker can't be applied, so the caller can't go on.
   */
  settle(): Promise<Marker | null> {
    this.settled ??= (async () => {
      const volume = this.ctx.id.name;
      if (volume === undefined) {
        return null; // The Worker names every Volume's object.
      }
      const marker = await readMarker(this.env.CHUNKS, volume);
      const { sql } = this.ctx.storage;
      if (marker !== null && unfinished(sql, marker)) {
        await checkMarker(sql, volume, marker, () => this.masterKeys());
        if (finishRollback(this.ctx.storage, marker, nowNs())) {
          this.keys = null;
          this.toldUsed = usedSpace(sql);
          console.log({ message: "gave a rolled back Volume its new Incarnation", volume, incarnation: finishedAs(sql, marker.attempt) });
        }
      }
      return marker;
    })();
    const settled = this.settled;
    settled.catch(() => {
      if (this.settled === settled) {
        this.settled = null;
      }
    });
    return settled;
  }

  /** Logs why {@link settle} failed, for a caller whose own caller doesn't. */
  logUnsettled(err: unknown): void {
    console.error({ message: "checking for a Rollback", volume: this.ctx.id.name, error: err instanceof Error ? err.message : String(err) });
  }

  /**
   * A Rollback's first step (ADR 0027): leaves its marker in R2, and has the
   * object's next restart bring its storage back to `target`. The caller then
   * calls {@link restartForRollback}; if it never does, the object restarts
   * itself after {@link rollbackRestartMs}. It logs the undo bookmark, in
   * case the route never answers. Called over RPC by the Worker's admin route.
   *
   * @throws Error if the target is out of the recovery's reach, the master key can't be read, R2 fails, or another Rollback has begun.
   */
  async beginRollback(target: RollbackTarget): Promise<Begun> {
    if (this.rollingBack !== null) {
      throw new Error("another Rollback of the Volume has begun");
    }
    const volume = this.ctx.id.name;
    if (volume === undefined) {
      throw new Error("the object wasn't given its Volume's ID as its name");
    }
    const { sql } = this.ctx.storage;
    this.rollingBack = newAttempt(sql, Date.now());
    try {
      const { current } = await this.masterKeys(); // Signs the marker.
      // The last Rollback's marker is about to be replaced, so it has to have finished.
      await this.settle();
      // Named afresh, to be newer than one that finished just now.
      const attempt = newAttempt(sql, Date.now());
      this.rollingBack = attempt;
      const bookmark = target.kind === "time" ? await this.recovery.bookmarkAt(target.ms) : target.bookmark;
      // Noted for certain before the marker's there, which would otherwise
      // take this storage for storage that had gone back.
      noteAttempt(sql, attempt);
      await this.ctx.storage.sync();
      await writeMarker(this.env.CHUNKS, volume, newMarker(sql, attempt, nowNs()), current);
      const undo = await this.recovery.restoreOnRestart(bookmark);
      console.log({ message: "rolling back a Volume", volume, bookmark, undo });
      setTimeout(() => void this.recovery.restart(), this.rollbackRestartMs);
      return { attempt, bookmark, undo };
    } catch (err) {
      this.rollingBack = null;
      throw err;
    }
  }

  /**
   * Restarts the object, if {@link beginRollback} has set it to go back for
   * `attempt`, which fails the call. An object that has restarted since is
   * left alone. Called over RPC by the Worker's admin route.
   */
  async restartForRollback(attempt: string): Promise<void> {
    if (this.rollingBack === attempt) {
      await this.recovery.restart();
    }
  }

  /**
   * Finishes the Rollback `attempt` on the restarted object, unless it has
   * already finished itself ({@link settle}). Called over RPC by the
   * Worker's admin route, again if a call fails.
   *
   * @returns The new Incarnation in hex, or `null` if the storage hasn't gone back for it.
   */
  async completeRollback(attempt: string): Promise<string | null> {
    await this.settle();
    return finishedAs(this.ctx.storage.sql, attempt);
  }

  /**
   * The role each Principal has on this Volume by the object's own config
   * (ADR 0053), as the Worker works it out at an upgrade. A deploy that
   * changes the config restarts the object with the new one, so it's parsed
   * once for each setting.
   *
   * @returns what gives a Principal's role, or `null` if the object can't
   * tell, which is logged, as its config can't be read.
   */
  roles(): Roles | null {
    const setting: unknown = Reflect.get(this.env, "FLAREFS_VOLUMES");
    if (this.rolesRead !== null && this.rolesRead.setting === setting) {
      return this.rolesRead.roles;
    }
    const id = this.ctx.id.name;
    try {
      if (id === undefined) {
        throw new ConfigError("the object wasn't given its Volume's ID as its name");
      }
      const volume = parseVolumes(setting).find((v) => v.id === id);
      const roles: Roles = (principal) => (volume === undefined ? null : roleOf(volume, principal));
      this.rolesRead = { setting, roles };
      return roles;
    } catch (err) {
      if (err instanceof ConfigError) {
        console.error({ message: "can't check a Volume's users and viewers lists: bad configuration", error: err.message });
        return null;
      }
      throw err;
    }
  }

  /**
   * The role `attachment`'s Principal has now (ADR 0053), or `null` if the
   * object can't read its config, when nothing that needs an Editor is to be
   * let through. The object's own config decides. The Worker can have a newer
   * one for some minutes after a deploy, and let in someone this one doesn't
   * list. The object then goes by the Worker's word, as it does for letting
   * them in at all, until it wakes with the newer config. A Worker from before
   * there were roles sends none, and lets in only Editors.
   */
  roleNow(attachment: Attachment): Role | null {
    const roles = this.roles();
    return roles === null ? null : (roles(attachment.principal) ?? attachment.admittedAs ?? "editor");
  }

  /**
   * Ends the WebSocket's Session, if it had one, when its client closed it
   * with {@link NORMAL_CLOSE}, or else puts it into its grace ({@link drop}).
   */
  override webSocketClose(ws: WebSocket, code: number): void {
    try {
      // 4401 says the sign-in has ended, as when the object sends it: nothing
      // will resume the Session.
      drop(this, ws, code === NORMAL_CLOSE || code === EXPIRED_CLOSE);
    } finally {
      answerClose(ws, code);
    }
  }

  /** Puts the WebSocket's Session, if it had one, into its grace ({@link drop}). */
  override webSocketError(ws: WebSocket): void {
    drop(this, ws, false);
  }

  /**
   * Renews Session `session`'s sign-in in place (ADR 0041) with
   * `principal`, a credential already checked: `null` if it wasn't valid.
   * It must be for the Session's Principal and Device, and, for a token,
   * its Grant, and none of them revoked. The Session's expiry moves to the
   * credential's, and it's pushed the changes withheld while it was expired,
   * up to `MAX_CATCH_UP`. Otherwise the WebSocket is closed with
   * {@link EXPIRED_CLOSE} and the Session ended at once, releasing its
   * Handles.
   *
   * @returns what to answer, or `null` if it was refused, or there's no such Session.
   */
  renewSession(session: string, principal: Principal | null): MessageInitShape<typeof RenewResultSchema> | null {
    const ws = this.ctx.getWebSockets().find((w) => readAttachment(w)?.session === session);
    const attachment = ws === undefined ? null : readAttachment(ws);
    if (ws === undefined || attachment === null) {
      return null;
    }
    const refused = renewRefusal(this.ctx.storage.sql, attachment, principal);
    if (refused !== null || principal === null) {
      const reason = refused ?? "the credential isn't valid";
      console.warn({ message: "refused to renew a Session's sign-in", principal: attachment.principal, device: attachment.device, reason });
      shut(this, ws, attachment, EXPIRED_CLOSE, `the sign-in has ended: ${reason}`);
      return null;
    }
    ws.serializeAttachment({
      ...attachment,
      // A service account's renewed key has a Session key of its own, which revoking it closes.
      grant: principal.grant ?? null,
      expires: principal.expires ?? null,
      withheldSince: null,
    } satisfies Attachment);
    const caughtUp = attachment.withheldSince === null || catchUp(this, ws, attachment.withheldSince);
    return {
      ...(principal.expires === undefined ? {} : { expiresMs: BigInt(principal.expires) }),
      usage: usage(attachment.size, usedSpace(this.ctx.storage.sql)),
      cachesStale: !caughtUp,
      role: toRoleMessage(this.roleNow(attachment)),
    };
  }

  /**
   * Renews the web app's Session `session` for `principal`, whom the Worker
   * authenticated by the browser's cookies (ADR 0041, #417). The Session must
   * be `principal`'s, from the same Grant: another's, or one that doesn't
   * exist, is `unknown` and left as it is, so no one can end a Session that
   * isn't theirs. Otherwise it's renewed as {@link renewSession} renews it,
   * which closes it with {@link EXPIRED_CLOSE} if it's refused.
   */
  renewWebSession(session: string, principal: Principal): WebRenewal {
    const attachment = this.ctx
      .getWebSockets()
      .map((w) => readAttachment(w))
      .find((a) => a?.session === session);
    if (attachment?.principal !== principal.name || attachment.grant === null || attachment.grant !== (principal.grant ?? null)) {
      return { kind: "unknown" };
    }
    const result = this.renewSession(session, principal);
    if (result === null) {
      return { kind: "refused" };
    }
    return {
      kind: "renewed",
      expiresMs: result.expiresMs === undefined ? null : Number(result.expiresMs),
      cachesStale: result.cachesStale === true,
      role: this.roleNow(attachment),
    };
  }
}

/** What {@link VolumeObject.renewWebSession} did. */
export type WebRenewal =
  | {
      readonly kind: "renewed";
      /** When the Session's sign-in now expires, in milliseconds since the epoch, or `null` if it doesn't. */
      readonly expiresMs: number | null;
      /** Whether the changes withheld while it was expired couldn't all be pushed, so the app must reload what it shows. */
      readonly cachesStale: boolean;
      /** The Principal's role now (ADR 0053), or `null` if the object can't tell. */
      readonly role: Role | null;
    }
  /** No such Session, or another Principal's or Grant's: nothing was done. */
  | { readonly kind: "unknown" }
  /** The renewal was refused, and the Session closed with {@link EXPIRED_CLOSE}. */
  | { readonly kind: "refused" };

/** Gives a Principal's {@link Role} on the Volume by one reading of the config, or `null` if it lists them nowhere. */
type Roles = (principal: string) => Role | null;

/** What putting a set of Device settings did: see {@link VolumeObject.putDeviceSettings}. */
export type SettingsChange =
  | { readonly kind: "put"; readonly view: SettingsView; readonly changed: readonly string[]; readonly created: boolean }
  | { readonly kind: "invalid"; readonly error: string };

/** What {@link VolumeObject.deleteDeviceSettings} removed: whether there was a set, and the fields it had. */
export interface SettingsRemoval {
  readonly removed: boolean;
  readonly changed: readonly string[];
}

/**
 * The stored set of `device`, or `null` if there's none or it isn't valid,
 * as one about to be replaced or removed may not be.
 */
function readSettingsOrNone(sql: SqlStorage, device: string | null): ReturnType<typeof readSettings> {
  try {
    return readSettings(sql, device);
  } catch (err) {
    if (err instanceof SettingsError) {
      return null;
    }
    throw err;
  }
}
