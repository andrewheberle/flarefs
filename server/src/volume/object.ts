import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { DurableObject } from "cloudflare:workers";
import {
  ChangeKind,
  type ChangeSchema,
  ClientMessageSchema,
  Code,
  EntrySchema,
  type GetExtentsResultSchema,
  type Open,
  ReplySchema,
  Role as RoleMessage,
  ServerMessageSchema,
  type ClientMessage,
  type Commit,
  type Entry as EntryMessage,
  type HistoricGeneration as HistoricGenerationMessage,
  DeletedFileSchema,
  type DeletedFile,
  HistoricGenerationSchema,
  type Hello,
  Kind,
  type Reply,
  type RenewResultSchema,
  type Restore,
  type RestoreFolder,
} from "../gen/flarefs/v1/flarefs_pb";
import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Principal } from "../auth";
import { ConfigError, oauthSettings, parseSessionGrace, parseVolumes, roleOf, type Role } from "../config";
import { GRANT_IDLE_TTL_S, authenticateToken } from "../oauth";
import { holderOf, issueChunkPass, parseChunkPassKey } from "../pass";
import { changesBetween, changesSince, lastSeq, latestSeq, reachesBack, type Change } from "./changes";
import { chunkCipher, type ChunkCipher, type VolumeKey } from "./cipher";
import { isChunkHash, markLost, repairChunk, storeChunk, type Repaired, type UploadAnswer } from "./chunks";
import {
  MAX_EXTENTS,
  awaitedChunks,
  carriedBy,
  checkCommit,
  commit,
  createFile,
  currentOf,
  deletedFiles,
  download,
  generations,
  extentsSince,
  getExtentsSince,
  getKeptExtents,
  missingChunks,
  restore,
  givenBy,
  type CommitRequest,
  type ContentSince,
  type ExtentsSince,
  type Download,
} from "./content";
import { deviceKey, isDeviceId } from "./devices";
import { EXPORT_LIMITS, exportPage, type ExportFrom, type ExportLimits, type Exported } from "./export";
import {
  TUNNEL_CLEAR_NS,
  TUNNEL_KEPT_NS,
  byFields,
  clearTunnels,
  hasTunnels,
  sessionBy,
  tunnelsClearNs,
  type Deleted,
  type HistoricGeneration,
  type Made,
} from "./history";
import { incarnation, sameIncarnation } from "./incarnation";
import { LIMITS, marking, nextRunAt, runBatch, startRun, type Limits, type Mark } from "./gc";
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
import { MIGRATION_LIMITS, endPass, migrateBatch, needsPass, passInProgress, startPass, type MigrationLimits } from "./migrate";
import { MOVE_LIMITS, endMove, moveBatch, moveInProgress, needsMove, startMove, type MoveLimits } from "./move";
import { MIGRATIONS, migrate } from "./schema";
import {
  SettingsError,
  changedFields,
  deleteSettings,
  hasSettings,
  devicesSeen,
  helloSettings,
  putSettings,
  readSettings,
  viewOf,
  type DeviceSeen,
  type SettingsView,
} from "./settings";
import { holders, otherHasHandle } from "./handles";
import {
  closeSession,
  endGraces,
  graceSession,
  graceSessionsExcept,
  isValidMachine,
  nextGraceEnd,
  openSession,
  resumeSession,
  confirmResume,
  storedSession,
} from "./sessions";
import { Refusal } from "./refusal";
import {
  checkMarker,
  finishRollback,
  finishedAs,
  holds,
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
import { usedSpace, withinSize } from "./usage";
import type { PageSweep } from "./pages";
import { SERVICE_PREFIX, authenticateServiceKey, isServiceKey, revocationKeysOf } from "../service";
import { annotate, type CallCase } from "../tracing";
import { oversized, type Oversized } from "./limits";
import { NEEDS, needs } from "./roles";
import { DELETE, READ, WRITE, effectiveAccess, toBits } from "./share";
import {
  MAX_LOST_PUSHED,
  SWEEP_LIMITS,
  listingFor,
  lostChunks,
  lostPage,
  sweepBatch,
  type Listing,
  type LostPosition,
  type RunReport,
  type SweepLimits,
} from "./sweep";
import {
  entryById,
  lookup,
  entriesById,
  folderEntry,
  open,
  posixRename,
  readDir,
  release,
  rename,
  setDelete,
  restoreFolder,
  type FolderToRestore,
  setInfo,
  unlink,
  type Entry,
  type OpenResult,
} from "./volume";

/** The only protocol version this server speaks. */
export const PROTOCOL_VERSION = 1;

/**
 * How long the object holds a Commit for its chunks before refusing it
 * (ADR 0021): longer than the client's 30 s of retrying a chunk's upload.
 */
export const COMMIT_HOLD_MS = 60_000;

/**
 * The most extents the object holds across all its held Commits: one
 * Commit's most. Each costs about 150 bytes while held, and the object has
 * 128 MB. A Commit that would hold more is answered at once instead.
 */
export const MAX_HELD_EXTENTS = MAX_EXTENTS;

/** How long after a call starts a garbage collection run its first batch runs. */
export const GC_START_MS = 1000;

/**
 * The pause between a garbage collection run's batches, in which the
 * object answers calls.
 */
export const GC_BATCH_GAP_MS = 50;

/** How long after a failed garbage collection batch it's tried again. */
export const GC_RETRY_MS = 60_000;

/**
 * How long a dropped Session keeps its Handles, for its client to resume it
 * (ADR 0040): the client's ~10 s to notice a silent drop and its default
 * 30 s of reconnecting, with room for a Wi-Fi roam or a VPN re-dial.
 * `FLAREFS_SESSION_GRACE` shortens it, for tests.
 */
export const SESSION_GRACE_MS = 90_000;

/**
 * How long after a file leaves a name the alarm clears the old records of
 * names left, if none does sooner: when {@link tunnelsClearNs} has it due,
 * had this been the oldest.
 */
export const TUNNEL_CLEAR_MS = Number((TUNNEL_KEPT_NS + TUNNEL_CLEAR_NS) / 1_000_000n);

/** The close code a client sends when it's done with its Session, at unmount: it ends the Session at once. */
export const NORMAL_CLOSE = 1000;

/** How long after a Rollback has set the object to go back it restarts itself, if the Worker hasn't restarted it. */
export const ROLLBACK_RESTART_MS = 10_000;

/** How many bytes a resume secret has (ADR 0040). */
export const RESUME_SECRET_BYTES = 32;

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

/**
 * The close code for a Session whose sign-in has ended: its token expired
 * and its client doesn't renew, or a Renew was refused (ADR 0041). 1008
 * means the sign-in was revoked.
 */
export const EXPIRED_CLOSE = 4401;

/**
 * The close code for a WebSocket whose Principal is on neither of the
 * Volume's lists, `users` and `viewers`, in the object's own config (ADR
 * 0041): "service restart", after which a client reconnects. The object can
 * have an older config than the Worker for some minutes after a deploy, so
 * the reconnect lets the Worker's lists decide.
 */
export const RECONNECT_CLOSE = 1012;

/**
 * The close code for a message over its limit whose ID can't be read, so no
 * Reply could say which call it refuses: "message too big". FlareFS's own
 * clients write the ID first, so never get it.
 */
export const TOO_BIG_CLOSE = 1009;

/**
 * The most changes a Renew pushes to catch its Session up (ADR 0041). Past
 * it, the reply sets `caches_stale` instead, and the client clears its
 * caches, so a Session expired over a busy weekend costs no more rows read.
 */
export const MAX_CATCH_UP = 10_000;

/**
 * The most changes a Hello catches its client up on (ADR 0048). Past it, the
 * HelloResult sets `caches_stale` instead, and the client clears its caches:
 * listing the few folders in use again is then cheaper.
 */
export const MAX_HELLO_CATCH_UP = 50_000;

/**
 * The most changes read with one query to catch a client up, and at a Hello
 * the most sent in one message, between which the object takes other calls
 * (ADR 0048).
 */
export const CATCH_UP_SLICE = 1_000;

/**
 * How long a revoked Grant's key is kept: past the hour its last access
 * token can live, with a margin for clocks.
 */
const REVOKED_KEEP_MS = 2 * 60 * 60 * 1000;

/**
 * What the object keeps on each WebSocket. It's kept with the WebSocket, so
 * it survives the object hibernating.
 */
/** Who the Worker trusted an upload from: by a Chunk pass or a bearer token. */
export interface Uploader {
  readonly principal: string;
  readonly grant: string | null;
  readonly device: string | null;
}

/** Whose Sessions to close, whether or not a Grant still names them: a Principal's, or a Device's (ADR 0041). */
export type SessionsOf = { readonly kind: "principal"; readonly principal: string } | { readonly kind: "device"; readonly device: string };

interface Attachment {
  readonly principal: string;
  readonly volumeLabel: string;
  /**
   * The Volume size in bytes (ADR 0037), as the Worker's config gave it when
   * the WebSocket opened, or `null` for an unlimited Volume. A deploy that
   * changes it reaches each Session as it reconnects.
   */
  readonly size: number | null;
  /**
   * The {@link Role} the Worker let the Principal in with, or `null` if it
   * didn't say. Only {@link VolumeObject.roleNow} reads it, for a Principal
   * the object's own config doesn't list yet.
   */
  readonly admittedAs: Role | null;
  /** Set by a successful Hello. */
  readonly session: string | null;
  /** The Grant's own key, if the Session was opened with an OAuth token, so revoking it closes the Session. */
  readonly grant: string | null;
  /**
   * The Device the Grant or service account is tied to, which the Hello
   * must name, unless {@link tool}, and whose revocation closes the Session.
   */
  readonly device: string | null;
  /** Whether the Worker holds the Session for one MCP tool call, so its Hello names no Device ({@link TOOL_HEADER}). */
  readonly tool: boolean;
  /**
   * When the OAuth token that opened the WebSocket expires, in milliseconds
   * since the epoch. The first call or push after it closes the WebSocket,
   * so an identity provider's refusal to renew it ends the Session (ADR 0034),
   * unless {@link renews}.
   */
  readonly expires: number | null;
  /**
   * Whether the Session's Hello set `renews_sign_in` (ADR 0041). Once it
   * has expired, its calls are then refused with CODE_SIGN_IN_EXPIRED and
   * pushes to it withheld, until a Renew, rather than the WebSocket closed.
   */
  readonly renews: boolean;
  /**
   * For an expired Session that renews, the change sequence after which
   * pushes were withheld, or `null` if none were. A Renew pushes the
   * changes after it.
   */
  readonly withheldSince: number | null;
  /**
   * Set when the Session was resumed on this WebSocket (ADR 0040), until its
   * first message, which shows its client got the HelloResult and its new
   * secret: the previous secret, kept for a client whose HelloResult was
   * lost, then stops resuming it.
   */
  readonly unconfirmed: boolean;
}

/** A Commit held until the chunks it names are recorded (ADR 0021). */
interface HeldCommit {
  readonly ws: WebSocket;
  /** The call's ID, for its Reply. */
  readonly id: bigint;
  readonly session: string;
  readonly request: CommitRequest;
  /** What it counts towards {@link MAX_HELD_EXTENTS}: the extents and splices it carries, or the chunks it waits for if they're more. */
  readonly charge: number;
  /** The chunks it still waits for, as lowercase hex. */
  readonly waiting: Set<string>;
  readonly timer: ReturnType<typeof setTimeout>;
  /**
   * Settles the webSocketMessage call that holds it, with the code the
   * Commit was refused with, if it was, for that call's span: another call
   * lands or refuses it.
   */
  readonly settle: (refused: Code | null) => void;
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
  /** The Commits waiting for their chunks, in the order they arrived. */
  private readonly held = new Set<HeldCommit>();
  /**
   * Each WebSocket's Renew in progress, which its later messages wait for
   * (ADR 0041). It settles once the Session is renewed or ended.
   */
  private readonly renewing = new Map<WebSocket, Promise<void>>();

  /** The WebSockets {@link sendBack} has closed, whose messages already on their way go unanswered. */
  private readonly sentBack = new WeakSet<WebSocket>();

  /**
   * The held Commits waiting for each chunk (lowercase hex), in the order
   * they arrived, so an upload visits only those waiting for it.
   */
  private readonly waiters = new Map<string, HeldCommit[]>();

  /** What {@link roles} last read from the config, and the setting it read. */
  private rolesRead: { readonly setting: unknown; readonly roles: Roles } | null = null;

  /** The held Commits' {@link HeldCommit.charge}s between them. */
  private heldExtents = 0;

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
  private alarms: Promise<void> = Promise.resolve();

  /**
   * Whether an alarm is known to be pending that clears the records of names
   * files left (history.ts), so {@link push} needn't check for one after
   * every rename and delete. `false` after a restart, though one may be.
   */
  private clearing = false;

  /**
   * When those records are next due to be cleared, in milliseconds since the
   * epoch, as last read from them, so that a garbage collection run's many
   * alarms don't each read them all. `null` if it hasn't been read since the
   * object started, or there were none.
   */
  private clearAt: number | null = null;

  /**
   * The garbage collection run's set of referenced chunks for its current
   * slice, which only memory holds (gc.ts). `null` between runs, and after a
   * restart or a failed batch, when the run starts its slice again.
   */
  private gcMark: Mark | null = null;

  /**
   * The names the garbage collection run's listing expects in R2 for its
   * current slice, which only memory holds (sweep.ts). Uploads add the names
   * they record. `null` when the run isn't listing, and after a restart or
   * a failed batch, when the listing starts its slice again.
   */
  private gcListing: Listing | null = null;

  /** The run's set of the extent pages Generations name (ADR 0039), while it collects the rest. Lost on a restart, which starts that again. */
  private gcPages: PageSweep | null = null;

  /**
   * The Used space as the Sessions were last told it, or as it was when
   * the object woke, so {@link push} tells them only of a change. Every
   * change to it is followed by a push, so a wake loses none.
   */
  private toldUsed: number;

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
        this.sendBack(ws, attachment);
      } else if (attachment?.session != null) {
        live.add(attachment.session);
      }
    }
    const since = lastSeq(ctx.storage.sql);
    ctx.storage.transactionSync(() => graceSessionsExcept(ctx.storage.sql, live, Date.now() + this.graceMs, nowNs()));
    // Their Handles going can remove files that were waiting for them.
    this.push(since, null);
    const graceEnd = nextGraceEnd(ctx.storage.sql);
    if (graceEnd !== null) {
      void ctx.blockConcurrencyWhile(() => this.wake(graceEnd));
    }
  }

  /**
   * Has the alarm go off by `atMs`: sets it there, unless it's already set
   * sooner, so no task's wake-up postpones another's. Garbage collection,
   * migration passes, graces and clearing the records of names files left
   * share the one alarm, and {@link alarm} does whatever is due. An alarm
   * already past is still pending, and goes off soon, setting the next: so it
   * stays, as moving it would postpone what's due. While {@link alarm} runs,
   * `getAlarm()` returns `null`, so its own wake-ups set the next.
   */
  private wake(atMs: number): Promise<void> {
    const next = this.alarms.then(async () => {
      const current = await this.ctx.storage.getAlarm();
      if (current === null || atMs < current) {
        await this.ctx.storage.setAlarm(atMs);
      }
    });
    this.alarms = next.catch(() => undefined);
    return next;
  }

  /**
   * After a resume ends a grace: moves the alarm to the next grace's end or
   * clearing of names left, or deletes it, if nothing else needs it, so a
   * reconnect within its grace costs no alarm. A garbage collection run or
   * migration pass in progress keeps the alarm as it is.
   */
  private settleAlarm(): Promise<void> {
    const next = this.alarms.then(async () => {
      const { sql } = this.ctx.storage;
      if (batchesPending(sql)) {
        return;
      }
      this.clearAt ??= toMs(tunnelsClearNs(sql));
      this.clearing = this.clearAt !== null;
      const due = [nextGraceEnd(sql), this.clearAt].filter((at) => at !== null);
      await (due.length === 0 ? this.ctx.storage.deleteAlarm() : this.ctx.storage.setAlarm(Math.min(...due)));
    });
    this.alarms = next.catch(() => undefined);
    return next;
  }

  /** Accepts a Session's WebSocket, which the Worker has already authenticated. */
  override fetch(request: Request): Response {
    if (this.rollingBack !== null) {
      return new Response("The Volume is being rolled back: try again", { status: 503 });
    }
    this.collect();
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
   * Every WebSocket message is one binary {@link ClientMessage}. A Commit
   * held for its chunks is answered when it lands or is refused, and until
   * then this call stays in progress, so the object can't hibernate and lose
   * it. The object answers the Session's other calls meanwhile.
   */
  override async webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): Promise<void> {
    this.collect();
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
      this.shut(ws, attachment, EXPIRED_CLOSE, "the sign-in's token expired: reconnect with a renewed one");
      return;
    }
    if (attachment?.session != null && attachment.unconfirmed) {
      // Its client has the new secret, so the one it resumed with goes.
      confirmResume(this.ctx.storage.sql, attachment.session);
      ws.serializeAttachment({ ...attachment, unconfirmed: false } satisfies Attachment);
    }
    const since = lastSeq(this.ctx.storage.sql);
    const answer = this.answer(ws, message);
    if (answer instanceof Promise) {
      await answer;
      return;
    }
    annotateRefusal(answer);
    if (NAMING_CALLS.has(answer.result.case)) {
      answer.folders = changedFolders(this.ctx.storage.sql, since);
    }
    ws.send(toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "reply", value: answer } })));
    this.push(since, readAttachment(ws)?.session ?? null);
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
    this.collect();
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
      this.recorded(hash);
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
    this.collect();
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
      this.recorded(hash);
    }
    return repaired;
  }

  /** The Volume's keys, for a repair, once any Rollback is finished. */
  private async repairKeys(): Promise<VolumeKeys> {
    this.collect();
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
  private refuseWhileRollingBack(): void {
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
    this.collect();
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
    this.collect();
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
  private volumeKeys(): Promise<VolumeKeys> {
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
    this.collect();
    return Number.isSafeInteger(id) && id > 0 ? download(this.ctx.storage.sql, id) : null;
  }

  /**
   * Returns a page of the export a Backup reads (ADR 0028, export.ts), with
   * the Volume's key as it's stored. Called over RPC by the Worker's backup
   * route, which seals the records.
   */
  async exportPage(from: ExportFrom): Promise<VolumeExport> {
    this.collect();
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

  /**
   * Does whatever the one alarm is due for. It ends the Sessions whose grace
   * has ended (ADR 0040), and clears the old records of names files left
   * (history.ts), then runs the next batch of the garbage collection
   * run in progress (ADR 0022), its mark's (gc.ts) or a later phase's
   * (sweep.ts), or logs what the run found and did once it's finished. A
   * finished run is followed by a pass moving extent lists stored in the
   * old format (move.ts), then one migrating chunks stored in plaintext
   * (migrate.ts), if the Volume has any. It then sets the alarm
   * for the earliest of the next batch, the next grace's end and the next
   * clearing, or leaves none pending. It catches its own errors and tries a
   * failed batch of the run again a minute later, rather than relying on the
   * alarm's limited retries. A batch may run early, when a grace ends first:
   * that's harmless.
   */
  override async alarm(): Promise<void> {
    const { sql } = this.ctx.storage;
    this.endGraces();
    if (this.clearAt === null || Date.now() >= this.clearAt) {
      try {
        this.clearAt = toMs(this.ctx.storage.transactionSync(() => clearTunnels(sql, nowNs())));
      } catch (err) {
        // Tried again later, so it holds up nothing else the alarm is due for.
        this.clearAt = Date.now() + GC_RETRY_MS;
        console.error({ message: "clearing names left", error: err instanceof Error ? err.message : String(err) });
      }
    }
    // Before anything is awaited, so a call in the meantime that leaves the first name sets an alarm itself.
    this.clearing = this.clearAt !== null;
    const collectAt = await this.collectBatch();
    const graceEnd = nextGraceEnd(sql);
    for (const at of [collectAt, graceEnd, this.clearAt]) {
      if (at !== null) {
        await this.wake(at);
      }
    }
  }

  /** Ends the Sessions whose grace has ended (ADR 0040), and pushes what their Handles going changed. */
  private endGraces(): void {
    const { sql } = this.ctx.storage;
    const since = lastSeq(sql);
    const ended = this.ctx.storage.transactionSync(() => endGraces(sql, Date.now(), nowNs()));
    if (ended.length > 0) {
      this.push(since, null);
    }
  }

  /**
   * Runs garbage collection's next batch, or that of a pass moving extent
   * lists or migrating chunks, if one is in progress.
   *
   * @returns When the next batch is due, in milliseconds since the epoch, or `null` if none is.
   */
  private async collectBatch(): Promise<number | null> {
    const { sql } = this.ctx.storage;
    let report: RunReport | undefined;
    try {
      if (nextRunAt(sql) !== null) {
        if (moveInProgress(sql)) {
          annotate({ phase: "move extents" });
          return this.moveBatch();
        }
        if (passInProgress(sql)) {
          annotate({ phase: "migrate chunks" });
          return await this.migrationBatch();
        }
        annotate({ phase: "none" });
        return null; // Otherwise no run in progress: an alarm for a grace, or left over from before.
      }
      if (marking(sql)) {
        annotate({ phase: "mark" });
        this.gcMark = this.ctx.storage.transactionSync(() => runBatch(sql, this.gcMark, nowNs(), this.gcLimits)).mark;
      } else {
        annotate({ phase: "sweep" });
        report = await this.sweepBatch();
      }
    } catch (err) {
      this.gcMark = null;
      this.gcListing = null;
      this.gcPages = null;
      console.error({ message: "garbage collection batch", error: err instanceof Error ? err.message : String(err) });
      return Date.now() + GC_RETRY_MS;
    }
    if (report === undefined) {
      return Date.now() + GC_BATCH_GAP_MS;
    }
    console.log({ message: "garbage collection", volume: this.ctx.id.name ?? this.ctx.id.toString(), ...report });
    this.pushLost(report);
    const { run } = report;
    this.ctx.storage.transactionSync(() => {
      if (needsMove(sql)) {
        startMove(sql, run, nowNs());
      }
      if (needsPass(sql)) {
        startPass(sql, run, nowNs());
      }
    });
    return batchesPending(sql) ? Date.now() + GC_BATCH_GAP_MS : null;
  }

  /**
   * Runs the next batch of the pass moving extent lists, and logs what the
   * pass did and what's left once it's finished. A batch that fails ends the
   * pass, which the next run's pass takes up again.
   *
   * @returns When the next batch is due, this pass's or that of one
   * migrating chunks, in milliseconds since the epoch, or `null` if none is.
   */
  private moveBatch(): number | null {
    const { sql } = this.ctx.storage;
    const volume = this.ctx.id.name ?? this.ctx.id.toString();
    try {
      const report = this.ctx.storage.transactionSync(() => moveBatch(sql, nowNs(), this.moveLimits));
      if (report !== null) {
        console.log({ message: "extent list migration", volume, ...report });
      }
    } catch (err) {
      this.ctx.storage.transactionSync(() => {
        endMove(sql);
      });
      console.error({ message: "extent list migration batch", volume, error: err instanceof Error ? err.message : String(err) });
    }
    return batchesPending(sql) ? Date.now() + GC_BATCH_GAP_MS : null;
  }

  /**
   * Runs the next batch of the run in progress after its mark, holding its
   * {@link Listing} while it does, and returns the run's report if the batch
   * finished it.
   */
  private async sweepBatch(): Promise<RunReport | undefined> {
    const volume = this.ctx.id.name;
    if (volume === undefined) {
      throw new Error("the object wasn't given its Volume's ID as its name");
    }
    const held = holds(await this.settle(), nowNs());
    this.gcListing = listingFor(this.ctx.storage.sql, this.gcListing);
    const { report, listing, pages } = await sweepBatch(
      { bucket: this.env.CHUNKS, cipher: async () => (await this.volumeKeys()).cipher, volume, held },
      this.ctx.storage,
      this.gcListing,
      nowNs,
      this.sweepLimits,
      this.gcPages,
    );
    this.gcListing = listing;
    this.gcPages = pages;
    return report;
  }

  /**
   * Runs the next batch of the migration pass in progress, then schedules
   * the batch after it, or logs what the pass did and what's left once
   * it's finished. A batch that fails ends the pass, which the next run's
   * pass takes up again, rather than keep the object awake retrying.
   *
   * @returns When the next batch is due, in milliseconds since the epoch, or `null` if the pass is over.
   */
  private async migrationBatch(): Promise<number | null> {
    const { sql } = this.ctx.storage;
    const volume = this.ctx.id.name;
    try {
      if (volume === undefined) {
        throw new Error("the object wasn't given its Volume's ID as its name");
      }
      const { cipher } = await this.volumeKeys();
      const report = await migrateBatch({ bucket: this.env.CHUNKS, cipher, volume }, this.ctx.storage, nowNs, this.migrationLimits);
      if (report === null) {
        return Date.now() + GC_BATCH_GAP_MS;
      }
      console.log({ message: "chunk migration", volume, ...report });
    } catch (err) {
      this.ctx.storage.transactionSync(() => {
        endPass(sql);
      });
      console.error({ message: "chunk migration batch", volume, error: err instanceof Error ? err.message : String(err) });
    }
    return null;
  }

  /**
   * Starts a garbage collection run if the last finished more than a day
   * ago, with its first batch in an alarm a second away (ADR 0022). Every
   * call checks, so a Volume nobody uses isn't collected, and a run starts
   * only while the object is awake.
   */
  private collect(): void {
    const { sql } = this.ctx.storage;
    const due = nextRunAt(sql);
    const now = nowNs();
    if (due === null || now < due) {
      return;
    }
    this.ctx.storage.transactionSync(() => {
      startRun(sql, now);
    });
    void this.wake(Date.now() + GC_START_MS);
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
        this.shut(ws, attachment, 1008, "the sign-in was revoked");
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
  private settle(): Promise<Marker | null> {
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
  private logUnsettled(err: unknown): void {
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
  private roles(): Roles | null {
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
  private roleNow(attachment: Attachment): Role | null {
    const roles = this.roles();
    return roles === null ? null : (roles(attachment.principal) ?? attachment.admittedAs ?? "editor");
  }

  /**
   * Detaches a WebSocket's Session, if it has one, and closes it with
   * {@link RECONNECT_CLOSE}, for its client to reconnect through the Worker.
   * The caller puts the Session into its grace: with {@link drop}, before
   * this, or with the constructor's own sweep.
   */
  private sendBack(ws: WebSocket, attachment: Attachment): void {
    console.warn({ message: "closed a WebSocket whose Principal is on neither the Volume's users list nor its viewers", principal: attachment.principal, device: attachment.device });
    this.sentBack.add(ws);
    ws.serializeAttachment({ ...attachment, session: null } satisfies Attachment);
    try {
      ws.close(RECONNECT_CLOSE, "the Volume's users may have changed: reconnect");
    } catch {
      // Already closing.
    }
  }

  /** Ends a WebSocket's Session, if it has one, and closes it with `code`. */
  private shut(ws: WebSocket, attachment: Attachment, code: number, reason: string): void {
    this.renewing.delete(ws);
    // Detached first, so the push that ending it makes doesn't reach it,
    // nor try to end it again.
    ws.serializeAttachment({ ...attachment, session: null } satisfies Attachment);
    this.endSession(attachment.session);
    try {
      ws.close(code, reason);
    } catch {
      // Already closing.
    }
  }

  /**
   * Ends the WebSocket's Session, if it had one, when its client closed it
   * with {@link NORMAL_CLOSE}, or else puts it into its grace ({@link drop}).
   */
  override webSocketClose(ws: WebSocket, code: number): void {
    try {
      // 4401 says the sign-in has ended, as when the object sends it: nothing
      // will resume the Session.
      this.drop(ws, code === NORMAL_CLOSE || code === EXPIRED_CLOSE);
    } finally {
      answerClose(ws, code);
    }
  }

  /** Puts the WebSocket's Session, if it had one, into its grace ({@link drop}). */
  override webSocketError(ws: WebSocket): void {
    this.drop(ws, false);
  }

  /**
   * Deals with a WebSocket that has gone. Its Session, if it had one, ends at
   * once if `done`, or if it's a tool call's, which closes cleanly (ADR
   * 0035). Otherwise its connection dropped, and it keeps its Handles for
   * {@link graceMs} for its client to resume it (ADR 0040), if it holds any.
   */
  private drop(ws: WebSocket, done: boolean): void {
    const attachment = readAttachment(ws);
    const session = attachment?.session ?? null;
    if (attachment === null || session === null) {
      return;
    }
    if (done || attachment.tool) {
      this.endSession(session);
      return;
    }
    this.unholdSession(session);
    const { sql } = this.ctx.storage;
    const since = lastSeq(sql);
    const until = Date.now() + this.graceMs;
    const graced = this.ctx.storage.transactionSync(() => graceSession(sql, session, until, nowNs()));
    // Ended, if it held no Handles, which can remove files waiting for them.
    this.push(since, session);
    if (graced) {
      void this.wake(until);
    }
  }

  /**
   * Un-holds Session `session`'s held Commits (ADR 0021), when it ends or
   * its connection goes: their replies have nowhere to go, and the client
   * commits again once it has reconnected.
   */
  private unholdSession(session: string): void {
    for (const held of [...this.held].filter((h) => h.session === session)) {
      this.unhold(held);
      held.settle(null);
    }
  }

  /** Ends Session `session`, if there's one, and pushes what its Handles going changed. */
  private endSession(session: string | null): void {
    if (session !== null) {
      this.unholdSession(session);
      const { sql } = this.ctx.storage;
      const since = lastSeq(sql);
      this.ctx.storage.transactionSync(() => {
        closeSession(sql, session, nowNs());
      });
      // Its Handles going can remove files that were waiting for them.
      this.push(since, session);
    }
  }

  /**
   * Sends the changes after `since` to every Session's WebSocket except
   * `except`'s, in one Changes message, each with the file's entry as it is
   * now where {@link pushedEntry} gives one. It reaches hibernating
   * WebSockets too, since getWebSockets() lists them. If the Used space
   * has changed, it first tells every Session, `except`'s too
   * ({@link pushUsage}).
   */
  private push(since: number, except: string | null): void {
    const sql = this.ctx.storage.sql;
    // Before the Used space is read, as ending them can release Handles
    // that free space.
    this.shutExpired(except);
    this.pushUsage();
    const changes = changesSince(sql, since);
    if (changes.length === 0) {
      return;
    }
    if (!this.clearing && changes.some(({ kind }) => LEAVES_NAME.has(kind))) {
      this.clearing = true;
      this.wake(Date.now() + TUNNEL_CLEAR_MS).catch((err: unknown) => {
        // The next name left tries again.
        this.clearing = false;
        console.error({ message: "scheduling the clearing of names left", error: err instanceof Error ? err.message : String(err) });
      });
    }
    const message = changesMessage(changeMessages(sql, changes));
    for (const ws of this.ctx.getWebSockets()) {
      const attachment = readAttachment(ws);
      const session = attachment?.session;
      if (attachment === null || session == null || session === except) {
        continue;
      }
      if (expired(attachment)) {
        if (!attachment.renews) {
          this.shut(ws, attachment, EXPIRED_CLOSE, "the sign-in's token expired: reconnect with a renewed one");
        } else {
          // Withheld until it renews (ADR 0041), from the first change, as
          // `since` is 0 once trimming has emptied the log. The earliest
          // boundary wins: ending another Session above pushes its own
          // changes first, in a push nested in this one, which sets a later
          // boundary than this push's.
          const boundary = (changes[0]?.seq ?? since + 1) - 1;
          if (attachment.withheldSince === null || boundary < attachment.withheldSince) {
            ws.serializeAttachment({ ...attachment, withheldSince: boundary } satisfies Attachment);
          }
        }
        continue;
      }
      try {
        ws.send(message);
      } catch {
        // The WebSocket is closing; its close handler ends its Session.
      }
    }
  }

  /**
   * Ends the Sessions whose token has expired, but `except`'s, which the
   * caller is already ending, and those that renew (ADR 0041), unless their
   * Grant must have expired unused ({@link abandoned}). A push is the first
   * after expiry for every Session it would reach, so each ends then, as
   * {@link expired} says.
   */
  private shutExpired(except: string | null): void {
    const due = this.ctx.getWebSockets().flatMap((ws) => {
      const attachment = readAttachment(ws);
      return attachment?.session != null && attachment.session !== except && expired(attachment) && (!attachment.renews || abandoned(attachment))
        ? [{ ws, attachment }]
        : [];
    });
    for (const { ws, attachment } of due) {
      // An earlier one's push may have ended it already.
      const current = readAttachment(ws) ?? attachment;
      if (current.session !== null) {
        this.shut(ws, current, EXPIRED_CLOSE, "the sign-in's token expired: reconnect with a renewed one");
      }
    }
  }

  /**
   * Sends every Session a Usage message if the Used space has changed since
   * they were last told (ADR 0037), each with its own Volume size, as a
   * Session opened before a deploy keeps the size it had.
   */
  private pushUsage(): void {
    const used = usedSpace(this.ctx.storage.sql);
    if (used === this.toldUsed) {
      return;
    }
    this.toldUsed = used;
    for (const ws of this.ctx.getWebSockets()) {
      const attachment = readAttachment(ws);
      if (attachment?.session == null || expired(attachment)) {
        continue;
      }
      try {
        ws.send(
          toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "usage", value: usage(attachment.size, used) } })),
        );
      } catch {
        // The WebSocket is closing; its close handler ends its Session.
      }
    }
  }

  /**
   * Sends every Editor's Session the chunks that are lost after a garbage
   * collection run, so a client that holds any uploads them (ADR 0030). A
   * Viewer's isn't sent them, as it can't upload one, and with an earlier
   * Generation's hash could read it once another client has (ADR 0053).
   * Nothing is sent if none are, nor if more are than {@link MAX_LOST_PUSHED}, when the
   * Volume needs a restore from a Backup instead, which it logs. Nothing
   * records which Sessions were sent the list: the next run sends it again.
   */
  private pushLost(report: RunReport): void {
    if (report.lost === 0) {
      return;
    }
    const volume = this.ctx.id.name ?? this.ctx.id.toString();
    const hashes = lostChunks(this.ctx.storage.sql);
    if (hashes === null) {
      console.error({
        message: "too many chunks are lost to heal from clients: restore them from a Backup",
        volume,
        lost: report.lost,
        limit: MAX_LOST_PUSHED,
      });
      return;
    }
    if (hashes.length === 0) {
      return;
    }
    const message = toBinary(
      ServerMessageSchema,
      create(ServerMessageSchema, { kind: { case: "lostChunks", value: { hashes } } }),
    );
    let sessions = 0;
    for (const ws of this.ctx.getWebSockets()) {
      const attachment = readAttachment(ws);
      if (attachment?.session == null || expired(attachment) || this.roleNow(attachment) !== "editor") {
        continue;
      }
      try {
        ws.send(message);
        sessions++;
      } catch {
        // The WebSocket is closing; its close handler ends its Session.
      }
    }
    console.log({ message: "asked Sessions to upload lost chunks", volume, chunks: hashes.length, sessions });
  }

  /**
   * Holds the Commit `request` until its chunks are recorded, unless it
   * names none the Volume lacks, it names one the Volume lacks that isn't
   * among the chunks uploaded alongside it ({@link awaitedChunks}), or
   * holding it would pass {@link VolumeObject.maxHeldExtents}. Either way
   * it's first checked as far as nothing the Volume does can change.
   *
   * @returns a promise that settles once the Commit has been answered or
   * dropped, or `null` if it isn't held, so it's to be answered at once.
   * @throws {@link Refusal} if the Commit is malformed.
   */
  private hold(ws: WebSocket, id: bigint, request: CommitRequest): Promise<void> | null {
    checkCommit(request);
    const waiting = awaitedChunks(this.ctx.storage.sql, request);
    // A whole list names every chunk it waits for, but a delta can wait for
    // lost chunks its base holds, which it doesn't carry.
    const charge = Math.max(carriedBy(request), waiting.size);
    if (waiting.size === 0 || this.heldExtents + charge > this.maxHeldExtents) {
      return null;
    }
    // Set now, not when the wait ends: the call's span lasts as long as it does.
    annotate({ chunks: waiting.size });
    const settled = new Promise<Code | null>((settle) => {
      const held: HeldCommit = {
        ws,
        id,
        session: request.session,
        request,
        waiting,
        charge,
        settle,
        timer: setTimeout(() => {
          this.expire(held);
        }, this.holdMs),
      };
      this.held.add(held);
      this.heldExtents += charge;
      for (const hash of waiting) {
        const list = this.waiters.get(hash);
        if (list === undefined) {
          this.waiters.set(hash, [held]);
        } else {
          list.push(held);
        }
      }
    });
    return settled.then((refused) => {
      if (refused !== null) {
        annotate({ refusal: refused });
      }
    });
  }

  /**
   * Lands each held Commit that was waiting only for the chunk `hash`, in
   * the order they arrived.
   */
  private recorded(hash: string): void {
    const list = this.waiters.get(hash);
    if (list === undefined) {
      return;
    }
    this.waiters.delete(hash);
    for (const held of list) {
      held.waiting.delete(hash);
      if (held.waiting.size === 0) {
        this.land(held);
      }
    }
  }

  /**
   * Runs a held Commit whose chunks are all recorded, exactly as an unheld
   * one, answers it, and pushes its change to the other Sessions.
   */
  private land(held: HeldCommit): void {
    this.unhold(held);
    let refused: Code | null = null;
    try {
      refused = this.landUnheld(held);
    } finally {
      held.settle(refused);
    }
  }

  /** {@link land}, once `held` is no longer held. Returns the code the Commit was refused with, or `null`. */
  private landUnheld(held: HeldCommit): Code | null {
    // A Commit held past its Session's token lands no more than a new call would.
    const attachment = readAttachment(held.ws);
    if (attachment !== null && expired(attachment)) {
      if (attachment.renews) {
        sendReply(held.ws, refusal(held.id, Code.SIGN_IN_EXPIRED, SIGN_IN_EXPIRED_DETAIL));
        return Code.SIGN_IN_EXPIRED;
      }
      this.shut(held.ws, attachment, EXPIRED_CLOSE, "the sign-in's token expired: reconnect with a renewed one");
      return null;
    }
    // Nor does one whose Principal has been made a Viewer meanwhile.
    const role = attachment === null ? null : this.roleNow(attachment);
    if (role !== "editor") {
      sendReply(held.ws, refusal(held.id, Code.ACCESS_DENIED, editorOnly(role)));
      return Code.ACCESS_DENIED;
    }
    const { sql } = this.ctx.storage;
    const since = lastSeq(sql);
    let reply: Reply;
    let refused: Code | null = null;
    try {
      const entry = this.ctx.storage.transactionSync(() => withinSize(sql, attachment?.size ?? null, () => commit(sql, held.request, nowNs())));
      this.gcMark?.note(givenBy(held.request));
      reply = create(ReplySchema, { id: held.id, result: { case: "commit", value: toMessage(entry) } });
    } catch (err) {
      if (!(err instanceof Refusal)) {
        // There's no code for the object's own failure. Closing the
        // WebSocket ends the Session, and the client commits again.
        console.error({ message: "landing a held Commit", error: err instanceof Error ? err.message : String(err) });
        held.ws.close(1011, "the Commit failed");
        return null;
      }
      refused = err.code;
      reply = refusal(held.id, err.code, err.message);
    }
    sendReply(held.ws, reply);
    this.push(since, held.session);
    return refused;
  }

  /** Refuses a held Commit whose chunks haven't all arrived in time. */
  private expire(held: HeldCommit): void {
    this.unhold(held);
    sendReply(
      held.ws,
      refusal(
        held.id,
        Code.MISSING_CHUNK,
        `the Volume lacks ${String(held.waiting.size)} of the chunks after holding the Commit ${String(this.holdMs / 1000)} s for them`,
      ),
    );
    held.settle(Code.MISSING_CHUNK);
  }

  /** Stops holding `held`. The caller settles the call that holds it. */
  private unhold(held: HeldCommit): void {
    if (!this.held.delete(held)) {
      return;
    }
    clearTimeout(held.timer);
    this.heldExtents -= held.charge;
    for (const hash of held.waiting) {
      const list = this.waiters.get(hash)?.filter((h) => h !== held) ?? [];
      if (list.length === 0) {
        this.waiters.delete(hash);
      } else {
        this.waiters.set(hash, list);
      }
    }
  }

  private answer(ws: WebSocket, message: string | ArrayBuffer): Reply | Promise<void> {
    if (typeof message === "string") {
      return refusal(0n, Code.BAD_MESSAGE, "messages must be binary");
    }
    const attachment = readAttachment(ws);
    if (attachment === null) {
      // Only fetch() accepts WebSockets, and it always attaches one.
      throw new Error("a WebSocket without an attachment");
    }
    const role = attachment.session === null ? null : this.roleNow(attachment);
    const bytes = new Uint8Array(message);
    let read: ReadMessage;
    try {
      read = readMessage(bytes, role === "editor" && !expired(attachment));
    } catch (err) {
      return refusal(0n, Code.BAD_MESSAGE, `undecodable message: ${String(err)}`);
    }
    if (read.kind === "oversized") {
      return refuseOversized(ws, read.over, attachment, role);
    }
    const { call } = read;
    const c = call.call;
    if (c.case !== undefined) {
      annotate({ call: c.case });
    }
    if (c.case === undefined) {
      return refusal(call.id, Code.BAD_MESSAGE, "the message carries no call");
    }
    // Before a Commit is held, or anything is changed or logged (ADR 0053).
    const barred = barredCall(c.case, needs(c), attachment, role);
    if (barred !== null) {
      return refusal(call.id, barred.code, barred.message);
    }
    if (c.case === "hello") {
      return this.hello(ws, call.id, c.value, attachment);
    }
    if (attachment.session === null) {
      // barredCall has refused every other call by now, which TypeScript can't tell.
      return refusal(call.id, Code.NO_SESSION, NO_SESSION_DETAIL);
    }
    if (c.case === "renew") {
      return this.renew(ws, call.id, c.value.credential);
    }
    const { id } = call;
    const { session } = attachment;
    const { sql } = this.ctx.storage;
    const now = nowNs();
    try {
      if (c.case === "commit" && c.value.awaitChunks) {
        const held = this.hold(ws, id, commitRequest(c.value, session));
        if (held !== null) {
          return held;
        }
      }
      if (c.case === "restore") {
        return this.restore(id, c.value, attachment, session, now);
      }
      if (c.case === "restoreFolder") {
        return this.restoreFolder(id, c.value, attachment, session, now);
      }
      // Each call is one transaction, so a refusal part-way leaves nothing behind.
      return this.ctx.storage.transactionSync((): Reply => {
        switch (c.case) {
          case "lookup": {
            const result = lookup(sql, c.value.path);
            return create(ReplySchema, {
              id,
              result: {
                case: "lookup",
                value: { entry: toMessage(result.entry), folders: result.folders.map(BigInt) },
              },
            });
          }
          case "readDir": {
            const entries = readDir(sql, toId(c.value.folder));
            return create(ReplySchema, {
              id,
              result: { case: "readDir", value: { entries: entries.map(toMessage) } },
            });
          }
          case "open": {
            const { path, disposition, want, attributes, posix } = c.value;
            const result = open(
              sql,
              {
                session,
                path,
                disposition,
                want,
                attributes,
                access: toBits(c.value.access),
                share: toBits(c.value.share),
                posix,
                existingOnly: role !== "editor",
              },
              now,
            );
            return create(ReplySchema, {
              id,
              result: {
                case: "open",
                value: {
                  entry: toMessage(result.entry),
                  created: result.created,
                  handle: BigInt(result.handle),
                  extents: openedExtents(sql, c.value, result),
                },
              },
            });
          }
          case "setInfo": {
            const { attributes, createdNs, writtenNs, changedNs } = c.value;
            const entry = setInfo(
              sql,
              { id: toId(c.value.id), attributes, createdNs, writtenNs, changedNs },
              now,
            );
            return create(ReplySchema, { id, result: { case: "setInfo", value: toMessage(entry) } });
          }
          case "release": {
            // No Handle has an ID beyond a safe number, and releasing one
            // that doesn't exist does nothing.
            if (c.value.handle <= BigInt(Number.MAX_SAFE_INTEGER)) {
              release(sql, session, Number(c.value.handle), now);
            }
            return create(ReplySchema, { id, result: { case: "release", value: {} } });
          }
          case "setDelete": {
            const entry = setDelete(
              sql,
              {
                session,
                id: toId(c.value.id),
                handle: toHandle(c.value.handle),
                deletePending: c.value.deletePending,
              },
              now,
            );
            // While it's marked no other Session can open it, so the answer
            // holds until this Session unmarks it or releases its last Handle.
            return create(ReplySchema, {
              id,
              result: { case: "setDelete", value: toMessage(entry) },
              soleHolder: entry.deletePending && !otherHasHandle(sql, session, entry.id),
            });
          }
          case "rename": {
            const { moved, replaced } = rename(
              sql,
              {
                session,
                id: toId(c.value.id),
                handle: toHandle(c.value.handle),
                to: c.value.to,
                replace: c.value.replace,
              },
              now,
            );
            return create(ReplySchema, {
              id,
              result: { case: "rename", value: toMessage(moved) },
              removed: BigInt(replaced ?? 0),
            });
          }
          case "posixRename": {
            const { moved, replaced } = posixRename(
              sql,
              {
                session,
                folder: toId(c.value.folder),
                name: c.value.name,
                toFolder: toId(c.value.toFolder),
                toName: c.value.toName,
              },
              now,
            );
            return create(ReplySchema, {
              id,
              result: { case: "posixRename", value: toMessage(moved) },
              removed: BigInt(replaced ?? 0),
            });
          }
          case "unlink": {
            const removed = unlink(
              sql,
              {
                session,
                folder: toId(c.value.folder),
                name: c.value.name,
                isFolder: c.value.isFolder,
              },
              now,
            );
            return create(ReplySchema, { id, result: { case: "unlink", value: {} }, removed: BigInt(removed) });
          }
          case "getExtents": {
            const content: ContentSince =
              c.value.fromGeneration === 0n && c.value.fromId === 0n
                ? getExtentsSince(sql, toId(c.value.id), toCount(c.value.sinceGeneration, "Generation"))
                : {
                    kind: "whole",
                    ...getKeptExtents(sql, toId(c.value.id), toId(c.value.fromId), toCount(c.value.fromGeneration, "Generation")),
                  };
            return create(ReplySchema, {
              id,
              result: {
                case: "getExtents",
                value: {
                  ...listFields(content),
                  // Only an Editor is told who saved a file (ADR 0053).
                  ...(role === "editor" ? madeFields(content.made) : {}),
                },
              },
            });
          }
          case "missingChunks": {
            const missing = missingChunks(sql, c.value.hashes);
            return create(ReplySchema, { id, result: { case: "missingChunks", value: { missing } } });
          }
          case "commit": {
            const request = commitRequest(c.value, session);
            const entry = withinSize(sql, attachment.size, () => commit(sql, request, now));
            this.gcMark?.note(givenBy(request));
            return create(ReplySchema, { id, result: { case: "commit", value: toMessage(entry) } });
          }
          case "createFile": {
            const { path, extents, writtenNs, changedNs, createdNs } = c.value;
            const request = { session, path, size: toCount(c.value.size, "size"), extents, writtenNs, changedNs, createdNs };
            const entry = withinSize(sql, attachment.size, () => createFile(sql, request, now));
            this.gcMark?.note(extents);
            return create(ReplySchema, { id, result: { case: "createFile", value: toMessage(entry) } });
          }
          case "listGenerations": {
            const kept = generations(sql, toId(c.value.id));
            const current = currentOf(sql, toId(c.value.id));
            return create(ReplySchema, {
              id,
              result: {
                case: "listGenerations",
                value: {
                  generations: kept.map(toGenerationMessage),
                  ...(current === null ? {} : { current: toGenerationMessage(current) }),
                },
              },
            });
          }
          case "listDeleted": {
            const page = deletedFiles(sql, {
              prefix: c.value.path,
              limit: c.value.limit,
              afterDeletedNs: c.value.afterDeletedNs,
              afterId: toCount(c.value.afterId, "ID"),
              folders: c.value.folders,
            });
            return create(ReplySchema, {
              id,
              result: {
                case: "listDeleted",
                value: {
                  files: page.files.map(toDeletedMessage),
                  more: page.more,
                },
              },
            });
          }
          case "listHolders": {
            const file = entryById(sql, toId(c.value.id));
            return create(ReplySchema, {
              id,
              result: {
                case: "listHolders",
                value: {
                  holders: holders(sql, file.id).map((h) => ({
                    principal: h.principal,
                    machine: h.machine,
                    access: fromBits(h.access),
                    share: fromBits(h.share),
                  })),
                },
              },
            });
          }
          default: {
            const unhandled: never = c;
            return refusal(id, Code.UNIMPLEMENTED, `unhandled call ${String(unhandled)}`);
          }
        }
      });
    } catch (err) {
      if (err instanceof Refusal) {
        return refusal(id, err.code, err.message);
      }
      throw err;
    }
  }

  /**
   * Makes a kept Generation a file's next one, in one transaction, and logs
   * who restored what once it's done. The line gives the file's ID and only
   * the extension of its name, as logs can be exported and kept elsewhere.
   */
  private restore(id: bigint, call: Restore, attachment: Attachment, session: string, now: bigint): Reply {
    const { sql } = this.ctx.storage;
    const request = {
      session,
      id: toId(call.id),
      handle: toHandle(call.handle),
      baseGeneration: toCount(call.baseGeneration, "base Generation"),
      historyId: toId(call.historyId),
      fromId: toId(call.fromId),
      fromGeneration: toCount(call.fromGeneration, "Generation"),
      created: call.created,
    };
    // Unlike a Commit's, its chunks need no note for a mark in progress: the
    // history it came from still references them, and only a run's last
    // phase expires history.
    const { entry, into, superseded, machine } = this.ctx.storage.transactionSync(() =>
      withinSize(sql, attachment.size, () => restore(sql, request, now)),
    );
    console.log({
      message: "restored a Generation",
      volume: this.ctx.id.name ?? this.ctx.id.toString(),
      principal: attachment.principal,
      device: attachment.device,
      machine,
      into,
      file: entry.id,
      generation: entry.generation,
      superseded,
      from: `${String(request.fromId)}:${String(request.fromGeneration)}`,
      extension: loggedExtension(entry.name),
    });
    return create(ReplySchema, { id, result: { case: "restore", value: toMessage(entry) } });
  }

  /**
   * Makes a deleted folder again, or the folders missing from a path, in
   * one transaction, and logs who restored each whose delete was recorded
   * once it's done. The lines give the folders' IDs, and nothing of their
   * names, as {@link restore}'s doesn't. `asked` is whether it's the folder
   * the call named, rather than one on the way to what's being restored.
   */
  private restoreFolder(id: bigint, call: RestoreFolder, attachment: Attachment, session: string, now: bigint): Reply {
    const { sql } = this.ctx.storage;
    const deleted = toId(call.id);
    if (deleted !== 0 && call.path.length > 0) {
      throw new Refusal(Code.INVALID_ARGUMENT, "give a deleted folder's ID or a path, not both");
    }
    const folder: FolderToRestore = deleted === 0 ? { kind: "missing", path: call.path } : { kind: "deleted", id: deleted };
    const made = this.ctx.storage.transactionSync(() => restoreFolder(sql, session, folder, now));
    for (const { entry, from } of made) {
      if (from !== null) {
        console.log({
          message: "restored a folder",
          volume: this.ctx.id.name ?? this.ctx.id.toString(),
          principal: attachment.principal,
          device: attachment.device,
          machine: sessionBy(sql, session).machine,
          folder: entry.id,
          from,
          asked: from === deleted,
        });
      }
    }
    return create(ReplySchema, {
      id,
      result: {
        case: "restoreFolder",
        value: { folders: made.map(({ entry, from }) => ({ entry: toMessage(entry), recorded: from !== null })) },
      },
    });
  }

  /**
   * Starts the WebSocket's Session. A Hello that carries a device ID is
   * answered with the Device's cache key (ADR 0024), which needs the
   * Volume's key, so it's answered once that's to hand, and this returns
   * the promise of sending it. If the key can't be had, the WebSocket is
   * closed, so the client tries again rather than mount without one.
   */
  private hello(ws: WebSocket, id: bigint, hello: Hello, attachment: Attachment): Reply | Promise<void> {
    if (attachment.session !== null) {
      return refusal(id, Code.SESSION_EXISTS, "this WebSocket already has a Session");
    }
    if (hello.protocolVersion !== PROTOCOL_VERSION) {
      return refusal(
        id,
        Code.UNSUPPORTED_PROTOCOL,
        `the server speaks protocol version ${String(PROTOCOL_VERSION)}, not ${String(hello.protocolVersion)}`,
      );
    }
    if (!isValidMachine(hello.machine)) {
      return refusal(id, Code.INVALID_ARGUMENT, "the machine name must be 1-255 characters, with no control characters, line or paragraph separators, or direction controls");
    }
    const { deviceId } = hello;
    // A tool call's Session isn't a Device (ADR 0035), so gets no cache key.
    if (attachment.tool && deviceId !== "") {
      return refusal(id, Code.INVALID_ARGUMENT, "a tool call's Session names no Device");
    }
    // A `flarefs login` Grant works only on the Device that signed in (ADR 0034),
    // and a service account's key only on the account's Device (ADR 0036).
    if (attachment.device !== null && !attachment.tool && deviceId !== attachment.device) {
      return refusal(
        id,
        Code.ACCESS_DENIED,
        attachment.principal.startsWith(SERVICE_PREFIX)
          ? "this service account's key works only as the Device it names: give it in FLAREFS_SERVICE_KEY or with --service-key-file, not as a token"
          : "this sign-in belongs to another Device: run flarefs login on this one",
      );
    }
    // A sign-in tied to no Device, such as the web app's, names none: it
    // would otherwise be given any Device's cache key and settings.
    if (attachment.device === null && deviceId !== "") {
      return refusal(id, Code.ACCESS_DENIED, "this sign-in isn't tied to a Device, so its Hello can't name one");
    }
    if (deviceId !== "" && !isDeviceId(deviceId)) {
      return refusal(id, Code.INVALID_ARGUMENT, "the device ID must be 32 lowercase hex characters");
    }
    const { resume } = hello;
    return (async (): Promise<void> => {
      // Storage that has just gone back has an old Incarnation, and lacks
      // the sign-ins revoked since.
      try {
        await this.settle();
      } catch (err) {
        this.logUnsettled(err);
        ws.close(1011, "the server couldn't check whether the Volume was rolled back; try again");
        return;
      }
      if (revocationKeysOf(attachment.principal, attachment.grant, attachment.device).some((key) => revoked(this.ctx.storage.sql, key))) {
        this.shut(ws, attachment, 1008, "the sign-in was revoked");
        return;
      }
      let cacheKey = new Uint8Array(0);
      if (deviceId !== "") {
        try {
          const { key } = await this.volumeKeys();
          cacheKey = await deviceKey(this.ctx.storage.sql, key, deviceId, nowNs(), () => {
            this.refuseWhileRollingBack();
          });
        } catch (err) {
          console.error({ message: "a Device's cache key", error: err instanceof Error ? err.message : String(err) });
          ws.close(1011, "the server couldn't give the Device its cache key; try again");
          return;
        }
      }
      // A tool call's Session closes cleanly, so it can't be resumed.
      const secret = attachment.tool ? null : crypto.getRandomValues(new Uint8Array(RESUME_SECRET_BYTES));
      const secretHash = secret === null ? null : await crypto.subtle.digest("SHA-256", secret);
      const offered: OfferedResume | null =
        resume === undefined || attachment.tool
          ? null
          : {
              session: resume.session,
              incarnation: resume.incarnation,
              secretHash: await crypto.subtle.digest("SHA-256", resume.secret),
              // A Handle beyond a safe integer isn't one the server gave.
              keep: new Set(resume.handles.filter((h) => h <= BigInt(Number.MAX_SAFE_INTEGER)).map(Number)),
            };
      // The client may have gone while this awaited: a Session for a closed
      // WebSocket would never be ended by webSocketClose.
      if (ws.readyState !== WebSocket.READY_STATE_OPEN) {
        return;
      }
      // Another Hello on this WebSocket may have started a Session while this one awaited.
      const current = readAttachment(ws) ?? attachment;
      const chunkPass = await this.chunkPass(current);
      if (ws.readyState !== WebSocket.READY_STATE_OPEN) {
        return;
      }
      const catchUp = await this.catchUpAhead(ws, hello);
      if (ws.readyState !== WebSocket.READY_STATE_OPEN) {
        return;
      }
      // From here to the reply nothing awaits, so no change falls between
      // the catch-up's end and the first push (ADR 0048).
      const reply = this.startSession(ws, id, hello, readAttachment(ws) ?? current, cacheKey, { secret, secretHash, offered }, chunkPass, catchUp);
      annotateRefusal(reply);
      ws.send(toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "reply", value: reply } })));
    })();
  }

  /**
   * Answers a Renew (ADR 0041): checks `credential` as the Worker checks
   * one at an upgrade, reading KV rather than the isolate's cache, then
   * renews the Session through {@link renewSession}. The WebSocket's later
   * messages wait until it's done. If the credential can't be checked, the
   * WebSocket is closed with 1011, and the client reconnects.
   *
   * For a credential that could renew it, it also checks the Principal is on
   * one of the Volume's lists, by the object's own config. If they aren't, the
   * Session's connection is ended with {@link RECONNECT_CLOSE}, and it gets a grace, so a client the
   * Worker still lets in resumes it with its Handles. If the config can't be
   * read, the Session stays as it is, not renewed.
   */
  private renew(ws: WebSocket, id: bigint, credential: string): Promise<void> {
    const work = (async (): Promise<void> => {
      let principal: Principal | null;
      try {
        principal = await this.authenticate(credential);
      } catch (err) {
        console.error({ message: "checking a Renew's credential", error: err instanceof Error ? err.message : String(err) });
        ws.close(1011, "the server couldn't check the sign-in; try again");
        return;
      }
      // The WebSocket may have closed, or its Session ended, while this awaited.
      const attachment = readAttachment(ws);
      const session = attachment?.session;
      if (ws.readyState !== WebSocket.READY_STATE_OPEN || attachment === null || session == null) {
        return;
      }
      if (renewRefusal(this.ctx.storage.sql, attachment, principal) === null) {
        const roles = this.roles();
        if (roles === null) {
          sendReply(ws, refusal(id, Code.SIGN_IN_EXPIRED, "the server couldn't check the Volume's lists of users: renew the sign-in again later"));
          return;
        }
        if (roles(attachment.principal) === null) {
          this.drop(ws, false);
          this.sendBack(ws, attachment);
          return;
        }
      }
      const result = this.renewSession(session, principal);
      if (result !== null) {
        const renewed = readAttachment(ws);
        const chunkPass = renewed === null ? "" : await this.chunkPass(renewed);
        sendReply(ws, create(ReplySchema, { id, result: { case: "renew", value: { ...result, chunkPass } } }));
      }
    })();
    const turn: Promise<void> = work.finally(() => {
      if (this.renewing.get(ws) === turn) {
        this.renewing.delete(ws);
      }
    });
    this.renewing.set(ws, turn);
    return turn;
  }

  /**
   * The Chunk pass for a Session signed in as `attachment` says (ADR 0046),
   * or `""` if it gets none: on a deployment without
   * `FLAREFS_CHUNK_PASS_KEY`, or for a sign-in {@link holderOf} gives none.
   * A key that isn't valid is logged, and issues none.
   */
  private async chunkPass(attachment: Attachment): Promise<string> {
    let secret: string | null;
    try {
      secret = parseChunkPassKey(Reflect.get(this.env, "FLAREFS_CHUNK_PASS_KEY"));
    } catch (err) {
      console.error({ message: "issuing no Chunk passes", error: err instanceof Error ? err.message : String(err) });
      return "";
    }
    const volume = this.ctx.id.name;
    const holder = secret === null || volume === undefined ? null : holderOf(volume, attachment);
    return secret === null || holder === null ? "" : issueChunkPass(secret, holder);
  }

  /**
   * Checks a Renew's credential: a service account's key with the `client`
   * scope, or an OAuth access token for native clients, read from KV.
   *
   * @returns its Principal, or `null` if it isn't valid.
   */
  private async authenticate(credential: string): Promise<Principal | null> {
    if (isServiceKey(credential)) {
      return authenticateServiceKey(credential, this.env.OAUTH_KV, "client", true);
    }
    const config = oauthSettings((name) => Reflect.get(this.env, name));
    return config === null ? null : authenticateToken(credential, this.env, config, true);
  }

  /**
   * Renews Session `session`'s sign-in in place (ADR 0041) with
   * `principal`, a credential already checked: `null` if it wasn't valid.
   * It must be for the Session's Principal and Device, and, for a token,
   * its Grant, and none of them revoked. The Session's expiry moves to the
   * credential's, and it's pushed the changes withheld while it was expired,
   * up to {@link MAX_CATCH_UP}. Otherwise the WebSocket is closed with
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
      this.shut(ws, attachment, EXPIRED_CLOSE, `the sign-in has ended: ${reason}`);
      return null;
    }
    ws.serializeAttachment({
      ...attachment,
      // A service account's renewed key has a Session key of its own, which revoking it closes.
      grant: principal.grant ?? null,
      expires: principal.expires ?? null,
      withheldSince: null,
    } satisfies Attachment);
    const caughtUp = attachment.withheldSince === null || this.catchUp(ws, attachment.withheldSince);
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

  /**
   * Pushes `ws` the changes after `since`, withheld while its Session was
   * expired.
   *
   * @returns whether it could: `false` if the `changes` log no longer
   * reaches back to them, or there are more than {@link MAX_CATCH_UP}.
   */
  private catchUp(ws: WebSocket, since: number): boolean {
    const { sql } = this.ctx.storage;
    // The log's sequence numbers count up by one, so the gap gives how many
    // there are without reading them.
    const last = latestSeq(sql);
    if (last <= since) {
      return true;
    }
    if (last - since > MAX_CATCH_UP) {
      return false;
    }
    // All read before any is sent, as a trimmed one means none is. One
    // message, as the Session is already live.
    const changes: ChangeMessage[] = [];
    for (let at = since; at < last; at += CATCH_UP_SLICE) {
      const slice = changesBetween(sql, at, Math.min(at + CATCH_UP_SLICE, last));
      if (slice === null) {
        return false;
      }
      changes.push(...changeMessages(sql, slice));
    }
    sendChanges(ws, changes);
    return true;
  }

  /**
   * Sends `ws` the changes after its Hello's `since_seq` (ADR 0048), but for
   * the last {@link CATCH_UP_SLICE} at most, which {@link finishCatchUp}
   * sends as the Session starts. It takes other calls between slices, and
   * changes they make are in a later slice. Whether the client can catch up
   * is decided before any is sent, but for the log being trimmed meanwhile.
   * It stops if the WebSocket closes, or is closed as its token expires
   * ({@link mayCatchUp}).
   */
  private async catchUpAhead(ws: WebSocket, hello: Hello): Promise<HelloCatchUp> {
    const { sql } = this.ctx.storage;
    if (hello.sinceSeq === undefined) {
      return { kind: "none" };
    }
    const last = latestSeq(sql);
    // Past the log's end, it's from a Volume whose storage has gone back.
    // Up to there, it's a safe integer, as the log's own are.
    if (hello.sinceSeq > BigInt(last) || !sameIncarnation(hello.incarnation, incarnation(sql))) {
      return { kind: "stale" };
    }
    let at = Number(hello.sinceSeq);
    if (!this.mayCatchUp(ws)) {
      return { kind: "sent", seq: at };
    }
    if (last - at > MAX_HELLO_CATCH_UP || (last > at && !reachesBack(sql, at))) {
      return { kind: "stale" };
    }
    while (latestSeq(sql) - at > CATCH_UP_SLICE) {
      if (!sendSlice(sql, ws, at, at + CATCH_UP_SLICE)) {
        return { kind: "stale" };
      }
      at += CATCH_UP_SLICE;
      await this.letOthersIn();
      if (!this.mayCatchUp(ws)) {
        break;
      }
    }
    return { kind: "sent", seq: at };
  }

  /**
   * Whether `ws` can be sent changes ahead of its Session: it's still open,
   * and its sign-in's token hasn't expired since its Hello came. If it has,
   * the WebSocket is closed as for a Hello that comes after expiry, and the
   * client reconnects with a renewed token. That goes for a client that
   * renews too: with no Session yet, there's nothing to withhold changes for.
   */
  private mayCatchUp(ws: WebSocket): boolean {
    const attachment = readAttachment(ws);
    if (attachment !== null && expired(attachment)) {
      this.shut(ws, attachment, EXPIRED_CLOSE, "the sign-in's token expired: reconnect with a renewed one");
      return false;
    }
    return ws.readyState === WebSocket.READY_STATE_OPEN;
  }

  /**
   * Sends `ws` the changes {@link catchUpAhead} left, without awaiting. There
   * can be more than one slice of them, as resuming the Session can remove
   * files.
   *
   * @returns whether the client has been sent every change, or `false` if its caches are stale.
   */
  private finishCatchUp(ws: WebSocket, catchUp: HelloCatchUp): boolean {
    if (catchUp.kind !== "sent") {
      return catchUp.kind === "none";
    }
    const { sql } = this.ctx.storage;
    const last = latestSeq(sql);
    for (let at = catchUp.seq; at < last; at += CATCH_UP_SLICE) {
      if (!sendSlice(sql, ws, at, Math.min(at + CATCH_UP_SLICE, last))) {
        return false;
      }
    }
    return true;
  }

  /**
   * Resumes the Session the Hello offered, or records a new one, attaches it
   * to the WebSocket, sends what's left of its client's catch-up, and answers
   * the Hello.
   */
  private startSession(
    ws: WebSocket,
    id: bigint,
    hello: Hello,
    attachment: Attachment,
    cacheKey: Uint8Array,
    resume: HelloResume,
    chunkPass: string,
    catchUp: HelloCatchUp,
  ): Reply {
    if (attachment.session !== null) {
      return refusal(id, Code.SESSION_EXISTS, "this WebSocket already has a Session");
    }
    const device = hello.deviceId === "" ? null : hello.deviceId;
    const resumed = resume.offered === null ? null : this.resume(resume.offered, attachment.principal, device, resume.secretHash);
    const session =
      resumed ??
      openSession(this.ctx.storage.sql, {
        principal: attachment.principal,
        machine: hello.machine,
        device,
        resumeHash: resume.secretHash,
      });
    const updated: Attachment = { ...attachment, session, renews: hello.renewsSignIn, unconfirmed: resumed !== null };
    ws.serializeAttachment(updated);
    // After the resume, as releasing the Handles the client no longer lists
    // can itself remove files, which the Session isn't pushed.
    const caughtUp = this.finishCatchUp(ws, catchUp);
    return create(ReplySchema, {
      id,
      result: {
        case: "hello",
        value: {
          session,
          volumeLabel: attachment.volumeLabel,
          holdsCommits: true,
          acceptsDeltas: true,
          acceptsCommitAttributes: true,
          cacheKey,
          ...usage(attachment.size, usedSpace(this.ctx.storage.sql)),
          ...(attachment.expires === null ? {} : { expiresMs: BigInt(attachment.expires) }),
          resumeSecret: resume.secret ?? new Uint8Array(0),
          resumed: resumed !== null,
          incarnation: incarnation(this.ctx.storage.sql),
          chunkPass,
          deviceSettings: helloSettings(this.ctx.storage.sql, device),
          seq: BigInt(latestSeq(this.ctx.storage.sql)),
          cachesStale: !caughtUp,
          role: toRoleMessage(this.roleNow(updated)),
        },
      },
    });
  }

  /**
   * Resumes the Session `offered` names (ADR 0040), if it's still there, its
   * secret matches, and it's `principal`'s, on `device` if it had one. Its
   * Grant may differ, after a sign-in again or a renewal: the WebSocket's
   * attachment, from the new upgrade, is what counts from now on. A
   * WebSocket of the Session's that the object still thinks open, as after a
   * half-open drop it hasn't noticed, is detached and closed. The Session's
   * Handles not in `offered.keep` are released, which can remove files
   * waiting for them, and that's pushed. A Session from before a Rollback
   * isn't resumed, though the storage may hold it as it once was: the Handles
   * its client holds aren't the ones stored (ADR 0027).
   *
   * @returns The Session's ID, or `null` if it can't be resumed, when it keeps any grace it has.
   */
  private resume(offered: OfferedResume, principal: string, device: string | null, secretHash: ArrayBuffer | null): string | null {
    const { sql } = this.ctx.storage;
    if (offered.incarnation.length > 0 && !sameIncarnation(offered.incarnation, incarnation(sql))) {
      return null;
    }
    const stored = storedSession(sql, offered.session);
    // The secret the last HelloResult gave, or, if that HelloResult was
    // lost, the one its client used to resume and still holds.
    const matches = (hash: ArrayBuffer | null): boolean => hash !== null && crypto.subtle.timingSafeEqual(hash, offered.secretHash);
    if (
      stored === null ||
      !(matches(stored.resumeHash) || matches(stored.previousHash)) ||
      stored.principal !== principal ||
      (stored.device !== null && stored.device !== device) ||
      (stored.graceUntil !== null && stored.graceUntil <= Date.now())
    ) {
      return null;
    }
    for (const other of this.ctx.getWebSockets()) {
      const attachment = readAttachment(other);
      if (attachment?.session !== offered.session) {
        continue;
      }
      // Detached first, so its close doesn't end the Session.
      this.renewing.delete(other);
      other.serializeAttachment({ ...attachment, session: null } satisfies Attachment);
      try {
        other.close(NORMAL_CLOSE, "the Session was resumed on another connection");
      } catch {
        // Already closing.
      }
    }
    this.unholdSession(offered.session);
    const since = lastSeq(sql);
    this.ctx.storage.transactionSync(() => {
      resumeSession(sql, offered.session, offered.keep, secretHash, offered.secretHash, nowNs());
    });
    this.push(since, offered.session);
    void this.settleAlarm();
    return offered.session;
  }
}

/** A Session a Hello offered to resume (ADR 0040). */
interface OfferedResume {
  readonly session: string;
  /** The Incarnation the client knows the Volume by, or empty if it knows none. */
  readonly incarnation: Uint8Array;
  /** The SHA-256 of the secret the Hello gave. */
  readonly secretHash: ArrayBuffer;
  /** The Handles the client still holds. */
  readonly keep: ReadonlySet<number>;
}

/**
 * How far a Hello's catch-up has got before its Session starts (ADR 0048):
 * `none` if it asked for none, `stale` if the client can't be caught up, or
 * `sent` with every change up to `seq` sent.
 */
type HelloCatchUp = { readonly kind: "none" } | { readonly kind: "stale" } | { readonly kind: "sent"; readonly seq: number };

/** What a Hello gives {@link VolumeObject.startSession} for resuming. */
interface HelloResume {
  /** The new resume secret for the HelloResult, or `null` for a Session that can't be resumed. */
  readonly secret: Uint8Array | null;
  /** Its SHA-256, to record. */
  readonly secretHash: ArrayBuffer | null;
  readonly offered: OfferedResume | null;
}

/**
 * Decodes a {@link ClientMessage}, dropping fields this server doesn't know:
 * it never sends a client's message on, and a held Commit keeps its extents
 * for up to {@link COMMIT_HOLD_MS}, so unknown fields on them would cost
 * memory {@link MAX_HELD_EXTENTS} doesn't count.
 *
 * @throws Error if `bytes` isn't a ClientMessage.
 */
export function decodeClientMessage(bytes: Uint8Array): ClientMessage {
  return fromBinary(ClientMessageSchema, bytes, { readUnknownFields: false });
}

/** A client's message as {@link readMessage} reads it. */
type ReadMessage = { readonly kind: "decoded"; readonly call: ClientMessage } | { readonly kind: "oversized"; readonly over: Oversized };

/**
 * Decodes a {@link ClientMessage} if it's within the limits for its sender,
 * as {@link oversized} says.
 *
 * @throws Error if `bytes` isn't a ClientMessage.
 */
function readMessage(bytes: Uint8Array, editing: boolean): ReadMessage {
  const over = oversized(bytes, editing);
  return over === null ? { kind: "decoded", call: decodeClientMessage(bytes) } : { kind: "oversized", over };
}

/**
 * Converts a Commit from the wire into what {@link commit} takes.
 *
 * @throws {@link Refusal} if an ID or count is out of range.
 */
function commitRequest(call: Commit, session: string): CommitRequest {
  const { writtenNs, changedNs, createdNs, attributes } = call;
  return {
    session,
    id: toId(call.id),
    handle: toHandle(call.handle),
    baseGeneration: toCount(call.baseGeneration, "base Generation"),
    size: toCount(call.size, "size"),
    // As decoded: copying them would cost memory a large file can't spare
    // (the Volume object has 128 MB).
    extents: call.extents,
    ...(call.delta === undefined ? {} : { delta: call.delta }),
    // Only a held Commit's are read (ADR 0022).
    uploading: call.awaitChunks ? call.uploading : [],
    writtenNs,
    changedNs,
    createdNs,
    attributes,
  };
}

/** Records why `reply` refuses its call, if it does, on the call's span. */
function annotateRefusal(reply: Reply): void {
  if (reply.result.case === "error") {
    annotate({ refusal: reply.result.value.code });
  }
}

/** Sends `reply` on `ws`, unless the WebSocket is closing. */
function sendReply(ws: WebSocket, reply: Reply): void {
  try {
    ws.send(toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "reply", value: reply } })));
  } catch {
    // The WebSocket is closing; its close handler ends its Session.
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

/** The detail of a call refused as it needs an Editor and the Principal's role is `role`, `null` if the object can't tell. */
function editorOnly(role: "viewer" | null): string {
  return role === null
    ? "the server can't read its config, so can't tell whether you may do this: try again later"
    : "you're a Viewer of this Volume, so you can only read its current content";
}

/** `role` as it's sent, unspecified if the object can't tell. */
function toRoleMessage(role: Role | null): RoleMessage {
  switch (role) {
    case "editor":
      return RoleMessage.EDITOR;
    case "viewer":
      return RoleMessage.VIEWER;
    case null:
      return RoleMessage.UNSPECIFIED;
    default:
      return role satisfies never;
  }
}

/** The detail of a call refused with CODE_NO_SESSION. */
const NO_SESSION_DETAIL = "the Session's first call must be Hello";

/** The detail of a call refused with CODE_SIGN_IN_EXPIRED. */
const SIGN_IN_EXPIRED_DETAIL = "the sign-in's token has expired: renew it, then send the call again";

/**
 * Why a `call` that needs the role `need` is refused whatever it asks for,
 * from a WebSocket with `attachment` whose Principal's role is `role`, or
 * `null` if it isn't.
 */
function barredCall(call: CallCase, need: Role, attachment: Attachment, role: Role | null): Refusal | null {
  if (call === "hello") {
    return attachment.session === null ? null : new Refusal(Code.SESSION_EXISTS, "this WebSocket already has a Session");
  }
  if (attachment.session === null) {
    return new Refusal(Code.NO_SESSION, NO_SESSION_DETAIL);
  }
  if (call === "renew") {
    return null;
  }
  // Only a Session that renews gets here expired (ADR 0041). A Release is
  // answered all the same: it only gives up the Session's own Handle, and
  // refused, it would leave a closed file locked once the Session renews.
  if (expired(attachment) && call !== "release") {
    return new Refusal(Code.SIGN_IN_EXPIRED, SIGN_IN_EXPIRED_DETAIL);
  }
  return role !== "editor" && need === "editor" ? new Refusal(Code.ACCESS_DENIED, editorOnly(role)) : null;
}

/**
 * Refuses a message over its limit, which wasn't decoded: as its call is
 * refused from this sender whatever its size, or else for its size. If its ID
 * can't be read, it closes the WebSocket instead, with
 * {@link TOO_BIG_CLOSE}.
 */
function refuseOversized(ws: WebSocket, { id, call, code, detail }: Oversized, attachment: Attachment, role: Role | null): Reply | Promise<void> {
  if (call !== null) {
    annotate({ call });
  }
  if (id === null) {
    ws.close(TOO_BIG_CLOSE, detail);
    return Promise.resolve();
  }
  // What an Open or a GetExtents needs depends on what it asks for, which
  // hasn't been read, so its size is what it's refused for.
  const barred = call === null ? null : barredCall(call, NEEDS[call] === "editor" ? "editor" : "viewer", attachment, role);
  return refusal(id, barred?.code ?? code, barred?.message ?? detail);
}

/**
 * Why a Renew with `principal` can't renew a Session with `attachment`
 * (ADR 0041), or `null` if it can.
 */
function renewRefusal(sql: SqlStorage, attachment: Attachment, principal: Principal | null): string | null {
  if (principal === null) {
    return "the credential isn't valid";
  }
  // Checked again here, as the credential's check read KV, and one that
  // expired meanwhile mustn't catch up.
  if (principal.expires !== undefined && principal.expires <= Date.now()) {
    return "the credential has expired";
  }
  if (principal.name !== attachment.principal) {
    return "the credential is for another Principal";
  }
  if ((principal.device ?? null) !== attachment.device) {
    return "the credential is for another Device";
  }
  // A token must be for the Session's Grant. A service account's renewed
  // key has a Session key of its own, so only its account and Device count.
  if (!principal.name.startsWith(SERVICE_PREFIX) && (principal.grant ?? null) !== attachment.grant) {
    return "the token is for another Grant";
  }
  if (revocationKeysOf(principal.name, principal.grant ?? null, principal.device ?? null).some((key) => revoked(sql, key))) {
    return "the sign-in was revoked";
  }
  return null;
}

/** A change as it's sent. */
type ChangeMessage = MessageInitShape<typeof ChangeSchema>;

/**
 * `changes` as they're sent, each with the file's entry as it is now where
 * {@link pushedEntry} gives one, and its folder's where {@link pushedFolder}
 * does. The entries and folders are read with one query.
 */
function changeMessages(sql: SqlStorage, changes: readonly Change[]): ChangeMessage[] {
  const entries = entriesById(
    sql,
    changes.flatMap((c) => [...(WITH_ENTRY.has(c.kind) ? [c.ino] : []), ...(IN_FOLDER.has(c.kind) && c.parent !== 0 ? [c.parent] : [])]),
  );
  return changes.map((c) => ({
    seq: BigInt(c.seq),
    id: BigInt(c.ino),
    parent: BigInt(c.parent),
    kind: c.kind,
    entry: pushedEntry(c, entries),
    folder: pushedFolder(c, entries),
  }));
}

/** The Changes message for `changes`. */
function changesMessage(changes: ChangeMessage[]): Uint8Array {
  return toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "changes", value: { changes } } }));
}

/** Sends `ws` a Changes message for `changes`, if there are any. */
function sendChanges(ws: WebSocket, changes: ChangeMessage[]): void {
  if (changes.length === 0) {
    return;
  }
  try {
    ws.send(changesMessage(changes));
  } catch {
    // The WebSocket is closing; its close handler ends its Session.
  }
}

/** Sends `ws` the changes after `seq` up to `to`, or returns `false` if the log no longer holds them all. */
function sendSlice(sql: SqlStorage, ws: WebSocket, seq: number, to: number): boolean {
  const changes = changesBetween(sql, seq, to);
  if (changes === null) {
    return false;
  }
  sendChanges(ws, changeMessages(sql, changes));
  return true;
}

/**
 * Answers a client's close frame, which had `code`: 1005 if it had none, and
 * 1006 if the connection dropped without one. The runtime is documented to do
 * this itself, but it doesn't for a WebSocket that can hibernate
 * (https://github.com/cloudflare/workerd/issues/8426), and the client then
 * waits for several seconds before it gives up.
 */
function answerClose(ws: WebSocket, code: number): void {
  try {
    if (code === 1005) {
      ws.close();
    } else {
      ws.close(code);
    }
  } catch {
    // It can't be answered: it dropped, or has closed already.
  }
}

/** Reads a WebSocket's {@link Attachment}, or `null` if it has none or it's malformed. */
function readAttachment(ws: WebSocket): Attachment | null {
  const value: unknown = ws.deserializeAttachment();
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const principal: unknown = Reflect.get(value, "principal");
  const volumeLabel: unknown = Reflect.get(value, "volumeLabel");
  // WebSockets accepted before Volume sizes existed have none: unlimited.
  const size: unknown = Reflect.get(value, "size") ?? null;
  // WebSockets accepted before roles existed have none, nor does one from an older Worker.
  const admittedAs = parseRole(Reflect.get(value, "admittedAs"));
  const session: unknown = Reflect.get(value, "session");
  // WebSockets accepted before Grants existed have none of these.
  const grant: unknown = Reflect.get(value, "grant") ?? null;
  const device: unknown = Reflect.get(value, "device") ?? null;
  // WebSockets accepted before tool Sessions were marked have none.
  const tool: unknown = Reflect.get(value, "tool") ?? false;
  const expires: unknown = Reflect.get(value, "expires") ?? null;
  // WebSockets accepted before Sessions renewed have neither.
  const renews: unknown = Reflect.get(value, "renews") ?? false;
  const withheldSince: unknown = Reflect.get(value, "withheldSince") ?? null;
  // WebSockets accepted before Sessions resumed have none.
  const unconfirmed: unknown = Reflect.get(value, "unconfirmed") ?? false;
  if (
    typeof principal !== "string" ||
    typeof volumeLabel !== "string" ||
    (size !== null && (typeof size !== "number" || !Number.isSafeInteger(size) || size < 1)) ||
    (session !== null && typeof session !== "string") ||
    (grant !== null && typeof grant !== "string") ||
    (device !== null && typeof device !== "string") ||
    typeof tool !== "boolean" ||
    (expires !== null && typeof expires !== "number") ||
    typeof renews !== "boolean" ||
    (withheldSince !== null && typeof withheldSince !== "number") ||
    typeof unconfirmed !== "boolean"
  ) {
    return null;
  }
  return { principal, volumeLabel, size, admittedAs, session, grant, device, tool, expires, renews, withheldSince, unconfirmed };
}

/**
 * Reads the Worker's {@link VOLUME_SIZE_HEADER}: `null` if it's absent, for
 * an unlimited Volume, or `undefined` if it isn't a whole number of bytes.
 */
function parseSize(header: string | null): number | null | undefined {
  if (header === null) {
    return null;
  }
  const size = /^[0-9]+$/.test(header) ? Number(header) : Number.NaN;
  return Number.isSafeInteger(size) && size > 0 ? size : undefined;
}

/** Reads a {@link Role}, as the Worker's {@link ROLE_HEADER} or an attachment gives it, or `null` if there's none. */
function parseRole(value: unknown): Role | null {
  return value === "editor" || value === "viewer" ? value : null;
}

/** The Usage fields for a Session whose Volume size is `size`, with `used` bytes used. */
function usage(size: number | null, used: number): { size?: bigint; used: bigint } {
  return size === null ? { used: BigInt(used) } : { size: BigInt(size), used: BigInt(used) };
}

/** Whether `attachment`'s Session is one of `of`'s. A service account's never is. */
function isOf(attachment: Attachment, of: SessionsOf): boolean {
  if (attachment.principal.startsWith(SERVICE_PREFIX)) {
    return false;
  }
  switch (of.kind) {
    case "principal":
      return attachment.principal === of.principal;
    case "device":
      return attachment.device === of.device;
    default:
      return of satisfies never;
  }
}

/** Whether an operator has revoked the Grant whose key is `key`, within {@link REVOKED_KEEP_MS}. */
function revoked(sql: SqlStorage, key: string): boolean {
  return sql.exec("SELECT 1 FROM revoked_grants WHERE grant_key = ? AND until_ms > ?", key, Date.now()).toArray().length > 0;
}

/** Whether the token that opened a WebSocket has expired. */
function expired(attachment: Attachment): boolean {
  return attachment.expires !== null && Date.now() >= attachment.expires;
}

/**
 * Whether a Session that renews has been expired so long that it can't
 * renew: {@link GRANT_IDLE_TTL_S} past its token's expiry, its Grant has gone
 * unused that long since its last refresh, and has expired. Nothing could
 * revoke it then, as the Grant is gone, so a push ends it (ADR 0041).
 */
function abandoned(attachment: Attachment): boolean {
  return attachment.expires !== null && Date.now() >= attachment.expires + GRANT_IDLE_TTL_S * 1000;
}

/** Reads the Worker's expiry header: milliseconds since the epoch, or `null` for a token that doesn't expire. */
function parseExpiry(value: string | null): number | null {
  const n = value === null ? NaN : Number(value);
  return Number.isSafeInteger(n) && n > 0 ? n : null;
}

/**
 * Real extensions, in lower case and without their dot, that the first of
 * {@link loggedExtension}'s rules hides: those in mime-db 1.54.0 and
 * shared-mime-info 2.4, and VS Code's code-workspace. The client's
 * `namedExtensions`, in client/internal/tracing/tracing.go, is the same
 * list, so change both together.
 */
const NAMED_EXTENSIONS: ReadonlySet<string> = new Set([
  "appinstaller",
  "application",
  "atomdeleted",
  "c++",
  "code-workspace",
  "disposition-notification",
  "fe_launch",
  "flatpakrepo",
  "h++",
  "json-patch",
  "mp+",
  "n-gage",
  "raw-disk-image",
  "sfd-hdstx",
  "vbox-extpack",
  "webmanifest",
  "x_b",
  "x_t",
]);

/**
 * What may follow an extension that passes {@link loggedExtension}'s first
 * rule: SQLite's working files, editors' backups and LibreOffice's lock
 * file. The client's `extensionSuffixes` is the same list.
 */
const EXTENSION_SUFFIXES: readonly string[] = ["-wal", "-shm", "-journal", "~", "#"];

/** 1 to 10 ASCII lower-case letters and digits. */
const PLAIN_EXTENSION = /^[a-z0-9]{1,10}$/;

/**
 * What a log line gives of a file's name: its extension in lower case, as
 * "*.docx", or "*" for a name without one. Only an ending that's clearly an
 * extension counts, so that the rest of an ordinary name, as in "Dr. Smith
 * payroll", stays out of the logs. What follows the last dot, where that
 * isn't the name's first character, as in ".profile", is an extension if
 * it's all ASCII and, ignoring case:
 *
 * 1. 1 to 10 letters and digits, as "docx" or "gz"
 * 2. in {@link NAMED_EXTENSIONS}, as "webmanifest" or "c++"
 * 3. one that passes 1, then "-wal", "-shm" or "-journal", as "sqlite-wal"
 * 4. one that passes 1, then a single "~" or "#", as "docx~"
 *
 * A short part of a name, as in "payroll.smith", still passes. The client's
 * `ext`, in client/internal/tracing/tracing.go, keeps the same rule, so
 * change both together.
 */
export function loggedExtension(name: string): string {
  const dot = name.lastIndexOf(".");
  if (dot <= 0) {
    return "*";
  }
  const ending = name.slice(dot + 1);
  // Checked before lower-casing, which would turn the Kelvin sign into an
  // ASCII k.
  for (let i = 0; i < ending.length; i++) {
    if (ending.charCodeAt(i) > 0x7f) {
      return "*";
    }
  }
  const lower = ending.toLowerCase();
  return isExtension(lower) ? `*.${lower}` : "*";
}

/**
 * Whether `ending`, in ASCII lower case and without its dot, is an
 * extension by {@link loggedExtension}'s rules.
 */
function isExtension(ending: string): boolean {
  return (
    PLAIN_EXTENSION.test(ending) ||
    NAMED_EXTENSIONS.has(ending) ||
    EXTENSION_SUFFIXES.some((suffix) => ending.endsWith(suffix) && PLAIN_EXTENSION.test(ending.slice(0, -suffix.length)))
  );
}

/** Converts a deleted file or folder to its message. */
function toDeletedMessage(d: Deleted): DeletedFile {
  return create(DeletedFileSchema, {
    id: BigInt(d.id),
    path: [...d.path],
    deletedNs: d.deletedNs,
    ...(d.kind === "folder"
      ? { folder: { attributes: d.attributes, createdNs: d.createdNs, writtenNs: d.writtenNs } }
      : { newest: toGenerationMessage(d.newest) }),
    ...byFields(d.deletedBy),
  });
}

/** Converts a Generation a history keeps to its message. */
function toGenerationMessage(g: HistoricGeneration): HistoricGenerationMessage {
  return create(HistoricGenerationSchema, {
    id: BigInt(g.id),
    generation: BigInt(g.generation),
    size: BigInt(g.size),
    createdNs: g.createdNs,
    writtenNs: g.writtenNs,
    changedNs: g.changedNs,
    supersededNs: g.supersededNs,
    ...byFields({ principal: g.principal, device: g.device, machine: g.machine }),
    ...(g.becameNs === null ? {} : { becameNs: g.becameNs }),
    name: g.name,
  });
}


/** The fields of a GetExtentsResult that hold a file's extents, whole or as a delta. */
function listFields(content: ExtentsSince): MessageInitShape<typeof GetExtentsResultSchema> {
  const fields = { generation: BigInt(content.generation), size: BigInt(content.size) };
  if (content.kind === "whole") {
    return { ...fields, extents: content.extents };
  }
  const { splices, extents } = content.delta;
  return { ...fields, delta: { splices: splices.map((splice) => ({ ...splice, insert: [...splice.insert] })), extents } };
}

/**
 * The extents to give with an Open's `result`, in the same transaction, or
 * `undefined` for none: the call doesn't ask for them, asks neither to read
 * nor to write, or didn't open a file that was there as it was.
 */
function openedExtents(sql: SqlStorage, call: Open, { entry, created }: OpenResult): MessageInitShape<typeof GetExtentsResultSchema> | undefined {
  const { extentsSince: since, disposition } = call;
  // Only an overwrite or a supersede implies access that wasn't asked for.
  const overwrote = effectiveAccess(0, disposition) !== 0;
  if (since === undefined || created || overwrote || entry.kind !== Kind.FILE || (toBits(call.access) & (READ | WRITE)) === 0) {
    return undefined;
  }
  return listFields(extentsSince(sql, entry, toCount(since, "Generation")));
}

/** The fields of a GetExtentsResult that say when its Generation became the file's content, and who made it. */
function madeFields(made: Made): { becameNs?: bigint; principal?: string; device?: string; machine?: string } {
  return { ...(made.becameNs === null ? {} : { becameNs: made.becameNs }), ...byFields(made.by) };
}

/**
 * Converts an ID from the wire. One beyond what a number holds safely can't
 * name anything, since IDs count up from 1.
 */
function toId(id: bigint): number {
  if (id > BigInt(Number.MAX_SAFE_INTEGER)) {
    throw new Refusal(Code.NOT_FOUND, `no file or folder has ID ${id.toString()}`);
  }
  return Number(id);
}

/** Converts a Handle ID from the wire, as {@link toId} does a file's. */
function toHandle(handle: bigint): number {
  if (handle > BigInt(Number.MAX_SAFE_INTEGER)) {
    throw new Refusal(Code.NO_HANDLE, `no Handle has ID ${handle.toString()}`);
  }
  return Number(handle);
}

/**
 * Converts a Generation or a size from the wire. Neither gets beyond what a
 * number holds safely: a Volume would run out of storage first.
 */
function toCount(value: bigint, what: string): number {
  if (value > BigInt(Number.MAX_SAFE_INTEGER)) {
    throw new Refusal(Code.INVALID_ARGUMENT, `the ${what} ${value.toString()} is out of range`);
  }
  return Number(value);
}

/** Reports whether a garbage collection run, or a pass moving extent lists or migrating chunks, is in progress, which its alarms drive. */
function batchesPending(sql: SqlStorage): boolean {
  return nextRunAt(sql) === null || moveInProgress(sql) || passInProgress(sql);
}

/** The first millisecond since the Unix epoch at or after `ns`, or `null` for `null`. */
function toMs(ns: bigint | null): number | null {
  return ns === null ? null : Number((ns + 999_999n) / 1_000_000n);
}

/** The time now, in nanoseconds since the Unix epoch. */
function nowNs(): bigint {
  return BigInt(Date.now()) * 1_000_000n;
}

/** The Access message for `bits`, the inverse of {@link toBits}. */
function fromBits(bits: number): { read: boolean; write: boolean; delete: boolean } {
  return { read: (bits & READ) !== 0, write: (bits & WRITE) !== 0, delete: (bits & DELETE) !== 0 };
}

/** The kinds of change in which a file leaves its name, which `tunnels` records (history.ts). A folder's are the same, and only cost an alarm that finds nothing. */
const LEAVES_NAME: ReadonlySet<ChangeKind> = new Set([ChangeKind.RENAMED_FROM, ChangeKind.UNLINKED]);

/** The kinds of change pushed with the file's entry, when it still has a name. */
const WITH_ENTRY: ReadonlySet<ChangeKind> = new Set([
  ChangeKind.CREATED,
  ChangeKind.INFO,
  ChangeKind.RENAMED_TO,
  ChangeKind.CONTENT,
]);

/**
 * The entry to push with a change: the file as it is now, so other Sessions
 * can update their caches rather than ask again. There's none for a removal,
 * or for a file without a name by now. `entries` holds those read for this
 * push.
 */
function pushedEntry(change: Change, entries: ReadonlyMap<number, Entry>): EntryMessage | undefined {
  const entry = WITH_ENTRY.has(change.kind) ? entries.get(change.ino) : undefined;
  return entry === undefined || entry.name === "" ? undefined : toMessage(entry);
}

/**
 * The replies to calls that can add a name to a folder or take one from
 * it: a Release can remove a file Delete pending. Others, such as a
 * Commit, read nothing back for {@link changedFolders}.
 */
const NAMING_CALLS: ReadonlySet<Reply["result"]["case"]> = new Set([
  "open",
  "createFile",
  "unlink",
  "rename",
  "posixRename",
  "release",
  "restoreFolder",
]);

/** The kinds of change that add a name to their folder or take one from it, which moves its times. */
const IN_FOLDER: ReadonlySet<ChangeKind> = new Set([
  ChangeKind.CREATED,
  ChangeKind.RENAMED_FROM,
  ChangeKind.RENAMED_TO,
  ChangeKind.UNLINKED,
]);

/**
 * The folder to push with a change that added a name to it or took one
 * from it, as it is now (#406). `entries` holds those read for this push.
 */
function pushedFolder(change: Change, entries: ReadonlyMap<number, Entry>): EntryMessage | undefined {
  const folder = IN_FOLDER.has(change.kind) ? entries.get(change.parent) : undefined;
  return folder?.kind === Kind.FOLDER ? toMessage(folder) : undefined;
}

/**
 * The folders the changes after `since` added a name to or took one from,
 * as they are now, for the reply to the call that made them: the Session
 * isn't pushed its own changes (#406). A call that changed nothing reads
 * no rows.
 */
function changedFolders(sql: SqlStorage, since: number): EntryMessage[] {
  if (lastSeq(sql) === since) {
    return [];
  }
  const parents = new Set(changesSince(sql, since).flatMap((c) => (IN_FOLDER.has(c.kind) && c.parent !== 0 ? [c.parent] : [])));
  return [...parents].flatMap((parent) => {
    const folder = folderEntry(sql, parent);
    return folder === null ? [] : [toMessage(folder)];
  });
}

function toMessage(entry: Entry): EntryMessage {
  return create(EntrySchema, {
    id: BigInt(entry.id),
    parent: BigInt(entry.parent),
    name: entry.name,
    kind: entry.kind,
    size: BigInt(entry.size),
    generation: BigInt(entry.generation),
    attributes: entry.attributes,
    createdNs: entry.createdNs,
    writtenNs: entry.writtenNs,
    changedNs: entry.changedNs,
    deletePending: entry.deletePending,
  });
}

function refusal(id: bigint, code: Code, detail: string): Reply {
  return create(ReplySchema, { id, result: { case: "error", value: { code, detail } } });
}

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
