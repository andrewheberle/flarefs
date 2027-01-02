import { create } from "@bufbuild/protobuf";
import { Code, type Reply, ReplySchema } from "../gen/flarefs/v1/flarefs_pb";
import { annotate } from "../tracing";
import { nowNs } from "./alarms";
import { readAttachment } from "./attachment";
import { annotateRefusal, barredCall, editorOnly, refusal, sendReply } from "./calls";
import { lastSeq } from "./changes";
import { shutIfExpired } from "./connect";
import { awaitedChunks, carriedBy, checkCommit, commit, type CommitRequest, givenBy } from "./content";
import type { Left } from "./held";
import type { VolumeObject } from "./object";
import { push, toMessage } from "./push";
import { Refusal } from "./refusal";
import { withinSize } from "./usage";

/** A Commit as its call gave it. */
interface CommitCall {
  readonly ws: WebSocket;
  /** The call's ID, for its Reply. */
  readonly id: bigint;
  readonly request: CommitRequest;
}

/**
 * Runs a Commit whose sign-in and Role have been checked, in one
 * transaction: the one way a Commit lands, held or not. Nothing awaits
 * between the Commit and its note for a garbage collection run in progress,
 * which would otherwise miss its chunks, and could delete them (ADR 0022).
 *
 * @param size - The Volume size its Session has, or `null` for an unlimited Volume.
 * @returns its Reply, which refuses it if the Volume's rules do.
 */
export function applyCommit(object: VolumeObject, id: bigint, request: CommitRequest, size: number | null): Reply {
  const { sql } = object.ctx.storage;
  try {
    const entry = object.ctx.storage.transactionSync(() => {
      const committed = withinSize(sql, size, () => commit(sql, request, nowNs()));
      object.gcMark?.note(givenBy(request));
      return committed;
    });
    return create(ReplySchema, { id, result: { case: "commit", value: toMessage(entry) } });
  } catch (err) {
    if (err instanceof Refusal) {
      return refusal(id, err.code, err.message);
    }
    throw err;
  }
}

/**
 * Holds a Commit until its chunks are recorded, unless it names none the
 * Volume lacks, it names one the Volume lacks that isn't among the chunks
 * uploaded alongside it ({@link awaitedChunks}), or the queue has no room
 * for it. Either way it's first checked as far as nothing the Volume does
 * can change.
 *
 * @returns a promise that settles once the Commit has been answered or
 * dropped, or `null` if it isn't held, so it's to be answered at once.
 * @throws {@link Refusal} if the Commit is malformed.
 */
export function holdCommit(object: VolumeObject, call: CommitCall): Promise<void> | null {
  const { request } = call;
  checkCommit(request);
  const waiting = awaitedChunks(object.ctx.storage.sql, request);
  const chunks = waiting.size;
  const { promise, resolve } = Promise.withResolvers<Reply | null>();
  const held = object.held.hold({
    session: request.session,
    waiting,
    carries: carriedBy(request),
    left: (how) => {
      let reply: Reply | null = null;
      try {
        reply = answerHeld(object, call, how);
      } finally {
        resolve(reply);
      }
    },
  });
  if (!held) {
    return null;
  }
  // Set now, not when the wait ends: the call's span lasts as long as it does.
  annotate({ chunks });
  // Here, as another call lands or refuses it, and has a span of its own.
  return promise.then((reply) => {
    if (reply !== null) {
      annotateRefusal(reply);
    }
  });
}

/** Refuses a held Commit with `code`, and returns the Reply it sent. */
function refuse({ ws, id }: CommitCall, code: Code, detail: string): Reply {
  const reply = refusal(id, code, detail);
  sendReply(ws, reply);
  return reply;
}

/** Answers a held Commit as it leaves the queue. Returns the Reply it was sent, or `null` if it got none. */
function answerHeld(object: VolumeObject, call: CommitCall, how: Left): Reply | null {
  switch (how.kind) {
    case "ready":
      return landHeld(object, call);
    case "expired":
      return refuse(
        call,
        Code.MISSING_CHUNK,
        `the Volume lacks ${String(how.lacking)} of the chunks after holding the Commit ${String(object.held.holdMs / 1000)} s for them`,
      );
    case "dropped":
      return null;
    default:
      return how satisfies never;
  }
}

/**
 * Lands a held Commit whose chunks are all recorded: checks its sign-in and
 * Role again, as either may have changed since it was held, runs it, answers
 * it, and pushes its change to the other Sessions.
 */
function landHeld(object: VolumeObject, call: CommitCall): Reply | null {
  const { ws, id, request } = call;
  const attachment = readAttachment(ws);
  if (attachment === null) {
    return refuse(call, Code.ACCESS_DENIED, editorOnly(null));
  }
  if (shutIfExpired(object, ws, attachment)) {
    return null;
  }
  const barred = barredCall("commit", "editor", attachment, object.roleNow(attachment));
  if (barred !== null) {
    return refuse(call, barred.code, barred.message);
  }
  const since = lastSeq(object.ctx.storage.sql);
  let reply: Reply;
  try {
    reply = applyCommit(object, id, request, attachment.size);
  } catch (err) {
    // There's no code for the object's own failure. Closing the
    // WebSocket ends the Session, and the client commits again.
    console.error({ message: "landing a held Commit", error: err instanceof Error ? err.message : String(err) });
    ws.close(1011, "the Commit failed");
    return null;
  }
  sendReply(ws, reply);
  push(object, since, request.session);
  return reply;
}
