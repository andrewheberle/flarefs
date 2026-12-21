import { tracing } from "cloudflare:workers";
import { ClientMessageSchema, CodeSchema, type ClientMessage, type Code } from "./gen/flarefs/v1/flarefs_pb";

/**
 * The Worker's additions to its traces: what a span's automatic attributes
 * don't say, and spans for the waits that have none. It's the one module
 * that uses `tracing`, and takes only the names and attributes below, so
 * nothing private has a way in: no file name, chunk hash, token or Principal.
 * Error text can hold those, so a span is never given any.
 *
 * Traces are billed by volume, and a span costs about 25 times an
 * attribute, so prefer {@link annotate} to {@link traced}. Neither can time
 * SQLite: the runtime's clock moves only with I/O, which SQL does none of.
 */

/** The kind of call a client's message carries. */
export type CallCase = NonNullable<ClientMessage["call"]["case"]>;

/** What a garbage collection alarm's batch did, or `none` if it had none to run. */
export type AlarmPhase = "mark" | "sweep" | "move extents" | "migrate chunks" | "none";

/** The spans the Worker makes itself. */
export type SpanName = "chunk body read" | "commit wait for chunks";

/** What a span can be given. Each is recorded under its name with `flarefs.` before it. */
export interface SpanFacts {
  /** The call a WebSocket message carries, recorded by its name in the proto, as the client's spans have it. */
  readonly call?: CallCase;
  /** Why the call was refused, recorded by the code's name in the proto, as the client's spans have it. */
  readonly refusal?: Code;
  /** The length of a chunk's content. */
  readonly bytes?: number;
  /** How many chunks a held Commit waits for. */
  readonly chunks?: number;
  /** What let a chunk request in: a Chunk pass (ADR 0046), or its bearer token, a service account's key included. */
  readonly auth?: "pass" | "token";
  /** Whether a chunk came from the edge cache. */
  readonly cache?: "hit" | "miss";
  /** What storing a chunk did. */
  readonly result?: "created" | "existed" | "deleting" | "revoked";
  /** What an alarm's batch did. */
  readonly phase?: AlarmPhase;
}

/** Each call's name in the proto, such as `read_dir`, by its case. */
const CALL_NAMES: ReadonlyMap<string, string> = new Map(ClientMessageSchema.fields.map((f) => [f.localName, f.name]));

/** The attributes that record `facts`. */
export function attributesOf({ call, refusal, bytes, chunks, auth, cache, result, phase }: SpanFacts): Record<string, string | number | undefined> {
  return {
    "flarefs.call": call === undefined ? undefined : CALL_NAMES.get(call),
    "flarefs.refusal": refusal === undefined ? undefined : CodeSchema.value[refusal].name,
    "flarefs.bytes": bytes,
    "flarefs.chunks": chunks,
    "flarefs.auth": auth,
    "flarefs.cache": cache,
    "flarefs.result": result,
    "flarefs.phase": phase,
  };
}

/**
 * Adds `facts` to the span the caller runs in: its request's, message's or
 * RPC call's, unless it's inside {@link traced}. Does nothing if there's none.
 */
export function annotate(facts: SpanFacts): void {
  tracing.getActiveSpan()?.setAttributes(attributesOf(facts));
}

/** Runs `work` in a span of its own, which ends once what it returns has settled. */
export function traced<T>(name: SpanName, facts: SpanFacts, work: () => T): T {
  return tracing.enterSpan(name, (span) => {
    span.setAttributes(attributesOf(facts));
    return work();
  });
}
