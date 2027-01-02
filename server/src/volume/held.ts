import { create } from "@bufbuild/protobuf";
import { Code, type Reply, ReplySchema } from "../gen/flarefs/v1/flarefs_pb";
import { annotate } from "../tracing";
import { nowNs } from "./alarms";
import { expired, readAttachment } from "./attachment";
import { editorOnly, refusal, sendReply, SIGN_IN_EXPIRED_DETAIL } from "./calls";
import { lastSeq } from "./changes";
import { EXPIRED_CLOSE, shut } from "./connect";
import { awaitedChunks, carriedBy, checkCommit, commit, type CommitRequest, givenBy, MAX_EXTENTS } from "./content";
import type { VolumeObject } from "./object";
import { push, toMessage } from "./push";
import { Refusal } from "./refusal";
import { withinSize } from "./usage";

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

/** A Commit held until the chunks it names are recorded (ADR 0021). */
export interface HeldCommit {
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
export function hold(object: VolumeObject, ws: WebSocket, id: bigint, request: CommitRequest): Promise<void> | null {
  checkCommit(request);
  const waiting = awaitedChunks(object.ctx.storage.sql, request);
  // A whole list names every chunk it waits for, but a delta can wait for
  // lost chunks its base holds, which it doesn't carry.
  const charge = Math.max(carriedBy(request), waiting.size);
  if (waiting.size === 0 || object.heldExtents + charge > object.maxHeldExtents) {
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
        expire(object, held);
      }, object.holdMs),
    };
    object.held.add(held);
    object.heldExtents += charge;
    for (const hash of waiting) {
      const list = object.waiters.get(hash);
      if (list === undefined) {
        object.waiters.set(hash, [held]);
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
export function recorded(object: VolumeObject, hash: string): void {
  const list = object.waiters.get(hash);
  if (list === undefined) {
    return;
  }
  object.waiters.delete(hash);
  for (const held of list) {
    held.waiting.delete(hash);
    if (held.waiting.size === 0) {
      land(object, held);
    }
  }
}

/**
 * Runs a held Commit whose chunks are all recorded, exactly as an unheld
 * one, answers it, and pushes its change to the other Sessions.
 */
function land(object: VolumeObject, held: HeldCommit): void {
  unhold(object, held);
  let refused: Code | null = null;
  try {
    refused = landUnheld(object, held);
  } finally {
    held.settle(refused);
  }
}

/** {@link land}, once `held` is no longer held. Returns the code the Commit was refused with, or `null`. */
function landUnheld(object: VolumeObject, held: HeldCommit): Code | null {
  // A Commit held past its Session's token lands no more than a new call would.
  const attachment = readAttachment(held.ws);
  if (attachment !== null && expired(attachment)) {
    if (attachment.renews) {
      sendReply(held.ws, refusal(held.id, Code.SIGN_IN_EXPIRED, SIGN_IN_EXPIRED_DETAIL));
      return Code.SIGN_IN_EXPIRED;
    }
    shut(object, held.ws, attachment, EXPIRED_CLOSE, "the sign-in's token expired: reconnect with a renewed one");
    return null;
  }
  // Nor does one whose Principal has been made a Viewer meanwhile.
  const role = attachment === null ? null : object.roleNow(attachment);
  if (role !== "editor") {
    sendReply(held.ws, refusal(held.id, Code.ACCESS_DENIED, editorOnly(role)));
    return Code.ACCESS_DENIED;
  }
  const { sql } = object.ctx.storage;
  const since = lastSeq(sql);
  let reply: Reply;
  let refused: Code | null = null;
  try {
    const entry = object.ctx.storage.transactionSync(() => withinSize(sql, attachment?.size ?? null, () => commit(sql, held.request, nowNs())));
    object.gcMark?.note(givenBy(held.request));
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
  push(object, since, held.session);
  return refused;
}

/** Refuses a held Commit whose chunks haven't all arrived in time. */
function expire(object: VolumeObject, held: HeldCommit): void {
  unhold(object, held);
  sendReply(
    held.ws,
    refusal(
      held.id,
      Code.MISSING_CHUNK,
      `the Volume lacks ${String(held.waiting.size)} of the chunks after holding the Commit ${String(object.holdMs / 1000)} s for them`,
    ),
  );
  held.settle(Code.MISSING_CHUNK);
}

/** Stops holding `held`. The caller settles the call that holds it. */
function unhold(object: VolumeObject, held: HeldCommit): void {
  if (!object.held.delete(held)) {
    return;
  }
  clearTimeout(held.timer);
  object.heldExtents -= held.charge;
  for (const hash of held.waiting) {
    const list = object.waiters.get(hash)?.filter((h) => h !== held) ?? [];
    if (list.length === 0) {
      object.waiters.delete(hash);
    } else {
      object.waiters.set(hash, list);
    }
  }
}

/**
 * Un-holds Session `session`'s held Commits (ADR 0021), when it ends or
 * its connection goes: their replies have nowhere to go, and the client
 * commits again once it has reconnected.
 */
export function unholdSession(object: VolumeObject, session: string): void {
  for (const held of [...object.held].filter((h) => h.session === session)) {
    unhold(object, held);
    held.settle(null);
  }
}
