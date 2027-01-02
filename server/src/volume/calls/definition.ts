import type { Role } from "../../config";
import type { ClientMessage, Reply } from "../../gen/flarefs/v1/flarefs_pb";
import type { CallCase } from "../../tracing";
import type { Attachment } from "../attachment";
import type { VolumeObject } from "../object";
import type { ByteLimit } from "./bytes";

/** A call, as a decoded ClientMessage carries it. */
export type AnyCall = Exclude<ClientMessage["call"], { case: undefined }>;

/** What the call `C` carries. */
export type CallValue<C extends CallCase> = Extract<AnyCall, { case: C }>["value"];

/** Where a call came from, and the Volume it's made on. */
export interface ConnectionContext {
  readonly object: VolumeObject;
  readonly ws: WebSocket;
  /** The call's ID, for its Reply. */
  readonly id: bigint;
  readonly attachment: Attachment;
}

/** As {@link ConnectionContext}, for a call made in a Session. */
export interface SessionContext extends ConnectionContext {
  readonly sql: SqlStorage;
  readonly session: string;
  /** The Principal's role, or `null` if the object can't tell. */
  readonly role: Role | null;
  /** When the call is made, in nanoseconds. */
  readonly now: bigint;
}

/**
 * How a call is answered. A Reply is for the caller to send. A promise
 * settles once the call has been answered, or its WebSocket closed, without
 * the caller. A `Refusal` thrown in a Session refuses the call.
 */
type Answering<C extends CallCase> =
  | {
      /** In one transaction, which `answer` runs inside, so a refusal part-way leaves nothing behind. */
      readonly runs: "in a transaction";
      readonly answer: (context: SessionContext, value: CallValue<C>) => Reply;
    }
  | {
      /** In one transaction that `answer` makes itself, as it also has work to do outside it. */
      readonly runs: "its own transaction";
      readonly answer: (context: SessionContext, value: CallValue<C>) => Reply | Promise<void>;
    }
  | {
      /** On the connection, whose Session it starts or renews, so it makes what transactions it needs. */
      readonly runs: "on the connection";
      readonly answer: (context: ConnectionContext, value: CallValue<C>) => Reply | Promise<void>;
    };

/**
 * What the call `C` does, and what has to be known of it to take it. Two
 * things about some calls are kept with the checks that use them: which are
 * let past without a Session, or with an expired sign-in, in `barredCall`,
 * and the limits on lists, and what too long a call is refused with, in
 * `limits.ts`.
 */
export type CallDefinition<C extends CallCase> = Answering<C> & {
  /**
   * The least {@link Role} it needs (ADR 0053): always the same, or by what
   * it asks for. Whatever changes the Volume, or reads Generation history or
   * deleted files, needs an Editor.
   */
  readonly needs: Role | ((value: CallValue<C>) => Role);
  /** The most bytes a message with it may have, checked before it's decoded. */
  readonly bytes: ByteLimit;
  /**
   * Whether it can add a name to a folder or take one from it, so its Reply
   * gives the folders it changed. A Release can: it can remove a file Delete
   * pending.
   */
  readonly movesNames: boolean;
};

/** Every call, by its case. */
export type CallTable = { readonly [C in CallCase]: CallDefinition<C> };
