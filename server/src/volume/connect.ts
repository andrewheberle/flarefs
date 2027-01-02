import { create, toBinary } from "@bufbuild/protobuf";
import type { Principal } from "../auth";
import { oauthSettings } from "../config";
import { Code, type Hello, type Reply, ReplySchema, ServerMessageSchema } from "../gen/flarefs/v1/flarefs_pb";
import { authenticateToken } from "../oauth";
import { holderOf, issueChunkPass, parseChunkPassKey } from "../pass";
import { authenticateServiceKey, isServiceKey, revocationKeysOf, SERVICE_PREFIX } from "../service";
import { type Attachment, expired, readAttachment } from "./attachment";
import { nowNs } from "./background";
import { changesBetween, lastSeq, latestSeq, reachesBack } from "./changes";
import { deviceKey, isDeviceId } from "./devices";
import { incarnation, sameIncarnation } from "./incarnation";
import type { VolumeObject } from "./object";
import { type ChangeMessage, changeMessages, push, sendChanges, sendSlice, usage } from "./push";
import { annotateRefusal, refusal, sendReply, toRoleMessage } from "./reply";
import { closeSession, graceSession, isValidMachine, openSession, resumeSession, storedSession } from "./sessions";
import { helloSettings } from "./settings";
import { usedSpace } from "./usage";

/** The only protocol version this server speaks. */
export const PROTOCOL_VERSION = 1;

/** The close code a client sends when it's done with its Session, at unmount: it ends the Session at once. */
export const NORMAL_CLOSE = 1000;

/** How many bytes a resume secret has (ADR 0040). */
export const RESUME_SECRET_BYTES = 32;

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
export const REVOKED_KEEP_MS = 2 * 60 * 60 * 1000;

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

/** What a Hello gives {@link startSession} for resuming. */
interface HelloResume {
  /** The new resume secret for the HelloResult, or `null` for a Session that can't be resumed. */
  readonly secret: Uint8Array | null;
  /** Its SHA-256, to record. */
  readonly secretHash: ArrayBuffer | null;
  readonly offered: OfferedResume | null;
}

/**
 * Starts the WebSocket's Session. A Hello that carries a device ID is
 * answered with the Device's cache key (ADR 0024), which needs the
 * Volume's key, so it's answered once that's to hand, and this returns
 * the promise of sending it. If the key can't be had, the WebSocket is
 * closed, so the client tries again rather than mount without one.
 */
export function hello(object: VolumeObject, ws: WebSocket, id: bigint, hello: Hello, attachment: Attachment): Reply | Promise<void> {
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
      await object.settle();
    } catch (err) {
      object.logUnsettled(err);
      ws.close(1011, "the server couldn't check whether the Volume was rolled back; try again");
      return;
    }
    if (revocationKeysOf(attachment.principal, attachment.grant, attachment.device).some((key) => revoked(object.ctx.storage.sql, key))) {
      shut(object, ws, attachment, 1008, "the sign-in was revoked");
      return;
    }
    let cacheKey = new Uint8Array(0);
    if (deviceId !== "") {
      try {
        const { key } = await object.volumeKeys();
        cacheKey = await deviceKey(object.ctx.storage.sql, key, deviceId, nowNs(), () => {
          object.refuseWhileRollingBack();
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
    const chunkPass = await chunkPassFor(object, current);
    if (ws.readyState !== WebSocket.READY_STATE_OPEN) {
      return;
    }
    const catchUp = await catchUpAhead(object, ws, hello);
    if (ws.readyState !== WebSocket.READY_STATE_OPEN) {
      return;
    }
    // From here to the reply nothing awaits, so no change falls between
    // the catch-up's end and the first push (ADR 0048).
    const reply = startSession(object, ws, id, hello, readAttachment(ws) ?? current, cacheKey, { secret, secretHash, offered }, chunkPass, catchUp);
    annotateRefusal(reply);
    ws.send(toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "reply", value: reply } })));
  })();
}

/**
 * Resumes the Session the Hello offered, or records a new one, attaches it
 * to the WebSocket, sends what's left of its client's catch-up, and answers
 * the Hello.
 */
function startSession(
  object: VolumeObject,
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
  const resumed = resume.offered === null ? null : resumeOffered(object, resume.offered, attachment.principal, device, resume.secretHash);
  const session =
    resumed ??
    openSession(object.ctx.storage.sql, {
      principal: attachment.principal,
      machine: hello.machine,
      device,
      resumeHash: resume.secretHash,
    });
  const updated: Attachment = { ...attachment, session, renews: hello.renewsSignIn, unconfirmed: resumed !== null };
  ws.serializeAttachment(updated);
  // After the resume, as releasing the Handles the client no longer lists
  // can itself remove files, which the Session isn't pushed.
  const caughtUp = finishCatchUp(object, ws, catchUp);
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
        ...usage(attachment.size, usedSpace(object.ctx.storage.sql)),
        ...(attachment.expires === null ? {} : { expiresMs: BigInt(attachment.expires) }),
        resumeSecret: resume.secret ?? new Uint8Array(0),
        resumed: resumed !== null,
        incarnation: incarnation(object.ctx.storage.sql),
        chunkPass,
        deviceSettings: helloSettings(object.ctx.storage.sql, device),
        seq: BigInt(latestSeq(object.ctx.storage.sql)),
        cachesStale: !caughtUp,
        role: toRoleMessage(object.roleNow(updated)),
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
function resumeOffered(object: VolumeObject, offered: OfferedResume, principal: string, device: string | null, secretHash: ArrayBuffer | null): string | null {
  const { sql } = object.ctx.storage;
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
  for (const other of object.ctx.getWebSockets()) {
    const attachment = readAttachment(other);
    if (attachment?.session !== offered.session) {
      continue;
    }
    // Detached first, so its close doesn't end the Session.
    object.renewing.delete(other);
    other.serializeAttachment({ ...attachment, session: null } satisfies Attachment);
    try {
      other.close(NORMAL_CLOSE, "the Session was resumed on another connection");
    } catch {
      // Already closing.
    }
  }
  object.held.drop(offered.session);
  const since = lastSeq(sql);
  object.ctx.storage.transactionSync(() => {
    resumeSession(sql, offered.session, offered.keep, secretHash, offered.secretHash, nowNs());
  });
  push(object, since, offered.session);
  void object.background.graceEnded();
  return offered.session;
}

/**
 * Answers a Renew (ADR 0041): checks `credential` as the Worker checks
 * one at an upgrade, reading KV rather than the isolate's cache, then
 * renews the Session through {@link VolumeObject.renewSession}. The WebSocket's later
 * messages wait until it's done. If the credential can't be checked, the
 * WebSocket is closed with 1011, and the client reconnects.
 *
 * For a credential that could renew it, it also checks the Principal is on
 * one of the Volume's lists, by the object's own config. If they aren't, the
 * Session's connection is ended with {@link RECONNECT_CLOSE}, and it gets a grace, so a client the
 * Worker still lets in resumes it with its Handles. If the config can't be
 * read, the Session stays as it is, not renewed.
 */
export function renew(object: VolumeObject, ws: WebSocket, id: bigint, credential: string): Promise<void> {
  const work = (async (): Promise<void> => {
    let principal: Principal | null;
    try {
      principal = await authenticate(object, credential);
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
    if (renewRefusal(object.ctx.storage.sql, attachment, principal) === null) {
      const roles = object.roles();
      if (roles === null) {
        sendReply(ws, refusal(id, Code.SIGN_IN_EXPIRED, "the server couldn't check the Volume's lists of users: renew the sign-in again later"));
        return;
      }
      if (roles(attachment.principal) === null) {
        drop(object, ws, false);
        sendBack(object, ws, attachment);
        return;
      }
    }
    const result = object.renewSession(session, principal);
    if (result !== null) {
      const renewed = readAttachment(ws);
      const chunkPass = renewed === null ? "" : await chunkPassFor(object, renewed);
      sendReply(ws, create(ReplySchema, { id, result: { case: "renew", value: { ...result, chunkPass } } }));
    }
  })();
  const turn: Promise<void> = work.finally(() => {
    if (object.renewing.get(ws) === turn) {
      object.renewing.delete(ws);
    }
  });
  object.renewing.set(ws, turn);
  return turn;
}

/**
 * The Chunk pass for a Session signed in as `attachment` says (ADR 0046),
 * or `""` if it gets none: on a deployment without
 * `FLAREFS_CHUNK_PASS_KEY`, or for a sign-in {@link holderOf} gives none.
 * A key that isn't valid is logged, and issues none.
 */
async function chunkPassFor(object: VolumeObject, attachment: Attachment): Promise<string> {
  let secret: string | null;
  try {
    secret = parseChunkPassKey(Reflect.get(object.env, "FLAREFS_CHUNK_PASS_KEY"));
  } catch (err) {
    console.error({ message: "issuing no Chunk passes", error: err instanceof Error ? err.message : String(err) });
    return "";
  }
  const volume = object.ctx.id.name;
  const holder = secret === null || volume === undefined ? null : holderOf(volume, attachment);
  return secret === null || holder === null ? "" : issueChunkPass(secret, holder);
}

/**
 * Checks a Renew's credential: a service account's key with the `client`
 * scope, or an OAuth access token for native clients, read from KV.
 *
 * @returns its Principal, or `null` if it isn't valid.
 */
async function authenticate(object: VolumeObject, credential: string): Promise<Principal | null> {
  if (isServiceKey(credential)) {
    return authenticateServiceKey(credential, object.env.OAUTH_KV, "client", true);
  }
  const config = oauthSettings((name) => Reflect.get(object.env, name));
  return config === null ? null : authenticateToken(credential, object.env, config, true);
}

/**
 * Why a Renew with `principal` can't renew a Session with `attachment`
 * (ADR 0041), or `null` if it can.
 */
export function renewRefusal(sql: SqlStorage, attachment: Attachment, principal: Principal | null): string | null {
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

/** Whether an operator has revoked the Grant whose key is `key`, within {@link REVOKED_KEEP_MS}. */
export function revoked(sql: SqlStorage, key: string): boolean {
  return sql.exec("SELECT 1 FROM revoked_grants WHERE grant_key = ? AND until_ms > ?", key, Date.now()).toArray().length > 0;
}

/**
 * Pushes `ws` the changes after `since`, withheld while its Session was
 * expired.
 *
 * @returns whether it could: `false` if the `changes` log no longer
 * reaches back to them, or there are more than {@link MAX_CATCH_UP}.
 */
export function catchUp(object: VolumeObject, ws: WebSocket, since: number): boolean {
  const { sql } = object.ctx.storage;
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
async function catchUpAhead(object: VolumeObject, ws: WebSocket, hello: Hello): Promise<HelloCatchUp> {
  const { sql } = object.ctx.storage;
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
  if (!mayCatchUp(object, ws)) {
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
    await object.letOthersIn();
    if (!mayCatchUp(object, ws)) {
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
function mayCatchUp(object: VolumeObject, ws: WebSocket): boolean {
  const attachment = readAttachment(ws);
  if (attachment !== null && expired(attachment)) {
    shut(object, ws, attachment, EXPIRED_CLOSE, "the sign-in's token expired: reconnect with a renewed one");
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
function finishCatchUp(object: VolumeObject, ws: WebSocket, catchUp: HelloCatchUp): boolean {
  if (catchUp.kind !== "sent") {
    return catchUp.kind === "none";
  }
  const { sql } = object.ctx.storage;
  const last = latestSeq(sql);
  for (let at = catchUp.seq; at < last; at += CATCH_UP_SLICE) {
    if (!sendSlice(sql, ws, at, Math.min(at + CATCH_UP_SLICE, last))) {
      return false;
    }
  }
  return true;
}

/**
 * Detaches a WebSocket's Session, if it has one, and closes it with
 * {@link RECONNECT_CLOSE}, for its client to reconnect through the Worker.
 * The caller puts the Session into its grace: with {@link drop}, before
 * this, or with the constructor's own sweep.
 */
export function sendBack(object: VolumeObject, ws: WebSocket, attachment: Attachment): void {
  console.warn({ message: "closed a WebSocket whose Principal is on neither the Volume's users list nor its viewers", principal: attachment.principal, device: attachment.device });
  object.sentBack.add(ws);
  ws.serializeAttachment({ ...attachment, session: null } satisfies Attachment);
  try {
    ws.close(RECONNECT_CLOSE, "the Volume's users may have changed: reconnect");
  } catch {
    // Already closing.
  }
}

/** Ends a WebSocket's Session, if it has one, and closes it with `code`. */
export function shut(object: VolumeObject, ws: WebSocket, attachment: Attachment, code: number, reason: string): void {
  object.renewing.delete(ws);
  // Detached first, so the push that ending it makes doesn't reach it,
  // nor try to end it again.
  ws.serializeAttachment({ ...attachment, session: null } satisfies Attachment);
  endSession(object, attachment.session);
  try {
    ws.close(code, reason);
  } catch {
    // Already closing.
  }
}

/**
 * Ends the Session of a WebSocket whose token has expired, and closes it with
 * {@link EXPIRED_CLOSE}, unless its client renews (ADR 0041).
 *
 * @returns whether it did, so the call at hand is neither run nor answered.
 */
export function shutIfExpired(object: VolumeObject, ws: WebSocket, attachment: Attachment): boolean {
  if (!expired(attachment) || attachment.renews) {
    return false;
  }
  shut(object, ws, attachment, EXPIRED_CLOSE, "the sign-in's token expired: reconnect with a renewed one");
  return true;
}

/**
 * Deals with a WebSocket that has gone. Its Session, if it had one, ends at
 * once if `done`, or if it's a tool call's, which closes cleanly (ADR
 * 0035). Otherwise its connection dropped, and it keeps its Handles for
 * {@link VolumeObject.graceMs} for its client to resume it (ADR 0040), if it holds any.
 */
export function drop(object: VolumeObject, ws: WebSocket, done: boolean): void {
  const attachment = readAttachment(ws);
  const session = attachment?.session ?? null;
  if (attachment === null || session === null) {
    return;
  }
  if (done || attachment.tool) {
    endSession(object, session);
    return;
  }
  object.held.drop(session);
  const { sql } = object.ctx.storage;
  const since = lastSeq(sql);
  const until = Date.now() + object.graceMs;
  const graced = object.ctx.storage.transactionSync(() => graceSession(sql, session, until, nowNs()));
  // Ended, if it held no Handles, which can remove files waiting for them.
  push(object, since, session);
  if (graced) {
    void object.background.graceStarted(until);
  }
}

/** Ends Session `session`, if there's one, and pushes what its Handles going changed. */
function endSession(object: VolumeObject, session: string | null): void {
  if (session !== null) {
    object.held.drop(session);
    const { sql } = object.ctx.storage;
    const since = lastSeq(sql);
    object.ctx.storage.transactionSync(() => {
      closeSession(sql, session, nowNs());
    });
    // Its Handles going can remove files that were waiting for them.
    push(object, since, session);
  }
}

/**
 * Answers a client's close frame, which had `code`: 1005 if it had none, and
 * 1006 if the connection dropped without one. The runtime is documented to do
 * this itself, but it doesn't for a WebSocket that can hibernate
 * (https://github.com/cloudflare/workerd/issues/8426), and the client then
 * waits for several seconds before it gives up.
 */
export function answerClose(ws: WebSocket, code: number): void {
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
