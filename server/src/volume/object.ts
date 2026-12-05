import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { DurableObject } from "cloudflare:workers";
import {
  ClientMessageSchema,
  Code,
  EntrySchema,
  type Access,
  ReplySchema,
  ServerMessageSchema,
  type ClientMessage,
  type Entry as EntryMessage,
  type Hello,
  type Reply,
} from "../gen/flarefs/v1/flarefs_pb";
import { changesSince, lastSeq } from "./changes";
import { storeChunk } from "./chunks";
import { commit, getExtents, missingChunks } from "./content";
import { MIGRATIONS, migrate } from "./schema";
import { closeSession, closeSessionsExcept, isValidMachine, openSession } from "./sessions";
import { Refusal } from "./refusal";
import { DELETE, READ, WRITE } from "./share";
import {
  lookup,
  open,
  posixRename,
  readDir,
  release,
  rename,
  setDelete,
  setInfo,
  unlink,
  type Entry,
} from "./volume";

/** The only protocol version this server speaks. */
export const PROTOCOL_VERSION = 1;

/** Headers the Worker sets on the upgrade request it forwards. Clients can't set them. */
export const PRINCIPAL_HEADER = "X-FlareFS-Principal";
export const VOLUME_LABEL_HEADER = "X-FlareFS-Volume-Label";

/**
 * What the object keeps on each WebSocket. It's kept with the WebSocket, so
 * it survives the object hibernating.
 */
interface Attachment {
  readonly principal: string;
  readonly volumeLabel: string;
  /** Set by a successful Hello. */
  readonly session: string | null;
}

/**
 * The Durable Object holding one Volume (ADR 0001). It accepts each Session's
 * WebSocket, answers the calls on it, and pushes each change to the other
 * Sessions. It stays thin: the file-system rules live in plain modules that
 * take its SQLite storage.
 */
export class VolumeObject extends DurableObject<Env> {
  constructor(ctx: DurableObjectState, env: Env) {
    super(ctx, env);
    migrate(ctx.storage, MIGRATIONS);
    // A Session whose WebSocket has gone without a close reaching us (a crash
    // or a deploy) would otherwise keep its row, and later its Handles.
    const live = new Set<string>();
    for (const ws of ctx.getWebSockets()) {
      const session = readAttachment(ws)?.session;
      if (session != null) {
        live.add(session);
      }
    }
    const since = lastSeq(ctx.storage.sql);
    ctx.storage.transactionSync(() => closeSessionsExcept(ctx.storage.sql, live, nowNs()));
    // Their Handles going can remove files that were waiting for them.
    this.push(since, null);
  }

  /** Accepts a Session's WebSocket, which the Worker has already authenticated. */
  override fetch(request: Request): Response {
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return new Response("Expected a WebSocket upgrade", { status: 426 });
    }
    const principal = request.headers.get(PRINCIPAL_HEADER);
    const volumeLabel = request.headers.get(VOLUME_LABEL_HEADER);
    if (principal === null || volumeLabel === null) {
      return new Response("Missing the Worker's headers", { status: 400 });
    }
    const { 0: client, 1: server } = new WebSocketPair();
    this.ctx.acceptWebSocket(server);
    const attachment: Attachment = { principal, volumeLabel, session: null };
    server.serializeAttachment(attachment);
    return new Response(null, { status: 101, webSocket: client });
  }

  /**
   * Answers one call, then pushes the changes it made to the other Sessions.
   * Every WebSocket message is one binary {@link ClientMessage}.
   */
  override webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): void {
    const since = lastSeq(this.ctx.storage.sql);
    ws.send(
      toBinary(
        ServerMessageSchema,
        create(ServerMessageSchema, { kind: { case: "reply", value: this.answer(ws, message) } }),
      ),
    );
    this.push(since, readAttachment(ws)?.session ?? null);
  }

  /**
   * Puts the chunk `hash` (lowercase hex) of the Volume `volume` to R2 unless
   * it's there, and records it (ADR 0013, ADR 0020). Called over RPC by the
   * Worker, which has checked the body's length and hash. The object takes
   * other calls while it awaits R2.
   *
   * @returns whether this call created the chunk in R2.
   */
  async storeChunk(volume: string, hash: string, body: ArrayBuffer): Promise<boolean> {
    return storeChunk(this.env.CHUNKS, this.ctx.storage.sql, volume, hash, body, nowNs);
  }

  /** Ends the WebSocket's Session, if it had one. */
  override webSocketClose(ws: WebSocket): void {
    this.end(ws);
  }

  /** Ends the WebSocket's Session, if it had one. */
  override webSocketError(ws: WebSocket): void {
    this.end(ws);
  }

  private end(ws: WebSocket): void {
    const session = readAttachment(ws)?.session;
    if (session != null) {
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
   * `except`'s, in one Changes message. It reaches hibernating
   * WebSockets too, since getWebSockets() lists them.
   */
  private push(since: number, except: string | null): void {
    const changes = changesSince(this.ctx.storage.sql, since);
    if (changes.length === 0) {
      return;
    }
    const message = toBinary(
      ServerMessageSchema,
      create(ServerMessageSchema, {
        kind: {
          case: "changes",
          value: {
            changes: changes.map((c) => ({
              seq: BigInt(c.seq),
              id: BigInt(c.ino),
              parent: BigInt(c.parent),
              kind: c.kind,
            })),
          },
        },
      }),
    );
    for (const ws of this.ctx.getWebSockets()) {
      const session = readAttachment(ws)?.session;
      if (session == null || session === except) {
        continue;
      }
      try {
        ws.send(message);
      } catch {
        // The WebSocket is closing; its close handler ends its Session.
      }
    }
  }

  private answer(ws: WebSocket, message: string | ArrayBuffer): Reply {
    if (typeof message === "string") {
      return refusal(0n, Code.BAD_MESSAGE, "messages must be binary");
    }
    let call: ClientMessage;
    try {
      call = fromBinary(ClientMessageSchema, new Uint8Array(message));
    } catch (err) {
      return refusal(0n, Code.BAD_MESSAGE, `undecodable message: ${String(err)}`);
    }
    const attachment = readAttachment(ws);
    if (attachment === null) {
      // Only fetch() accepts WebSockets, and it always attaches one.
      throw new Error("a WebSocket without an attachment");
    }
    const c = call.call;
    if (c.case === "hello") {
      return this.hello(ws, call.id, c.value, attachment);
    }
    if (c.case === undefined) {
      return refusal(call.id, Code.BAD_MESSAGE, "the message carries no call");
    }
    if (attachment.session === null) {
      return refusal(call.id, Code.NO_SESSION, "the Session's first call must be Hello");
    }
    const { id } = call;
    const { session } = attachment;
    const { sql } = this.ctx.storage;
    const now = nowNs();
    try {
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
            return create(ReplySchema, { id, result: { case: "setDelete", value: toMessage(entry) } });
          }
          case "rename": {
            const entry = rename(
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
            return create(ReplySchema, { id, result: { case: "rename", value: toMessage(entry) } });
          }
          case "posixRename": {
            const entry = posixRename(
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
              result: { case: "posixRename", value: toMessage(entry) },
            });
          }
          case "unlink": {
            unlink(
              sql,
              {
                session,
                folder: toId(c.value.folder),
                name: c.value.name,
                isFolder: c.value.isFolder,
              },
              now,
            );
            return create(ReplySchema, { id, result: { case: "unlink", value: {} } });
          }
          case "getExtents": {
            const content = getExtents(sql, toId(c.value.id));
            return create(ReplySchema, {
              id,
              result: {
                case: "getExtents",
                value: {
                  generation: BigInt(content.generation),
                  size: BigInt(content.size),
                  extents: content.extents,
                },
              },
            });
          }
          case "missingChunks": {
            const missing = missingChunks(sql, c.value.hashes);
            return create(ReplySchema, { id, result: { case: "missingChunks", value: { missing } } });
          }
          case "commit": {
            const { writtenNs, changedNs, createdNs } = c.value;
            const entry = commit(
              sql,
              {
                session,
                id: toId(c.value.id),
                handle: toHandle(c.value.handle),
                baseGeneration: toCount(c.value.baseGeneration, "base Generation"),
                size: toCount(c.value.size, "size"),
                // As decoded: copying them would cost memory a large file
                // can't spare (the Volume object has 128 MB).
                extents: c.value.extents,
                writtenNs,
                changedNs,
                createdNs,
              },
              now,
            );
            return create(ReplySchema, { id, result: { case: "commit", value: toMessage(entry) } });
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

  private hello(ws: WebSocket, id: bigint, hello: Hello, attachment: Attachment): Reply {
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
      return refusal(id, Code.INVALID_ARGUMENT, "the machine name must be 1–255 characters, with no control characters");
    }
    const session = openSession(this.ctx.storage.sql, {
      principal: attachment.principal,
      machine: hello.machine,
    });
    const updated: Attachment = { ...attachment, session };
    ws.serializeAttachment(updated);
    return create(ReplySchema, {
      id,
      result: { case: "hello", value: { session, volumeLabel: attachment.volumeLabel } },
    });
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
  const session: unknown = Reflect.get(value, "session");
  if (
    typeof principal !== "string" ||
    typeof volumeLabel !== "string" ||
    (session !== null && typeof session !== "string")
  ) {
    return null;
  }
  return { principal, volumeLabel, session };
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

/** The time now, in nanoseconds since the Unix epoch. */
function nowNs(): bigint {
  return BigInt(Date.now()) * 1_000_000n;
}

/** Converts an {@link Access} to share.ts's bits. Unset is none. */
function toBits(access: Access | undefined): number {
  return (
    (access?.read === true ? READ : 0) |
    (access?.write === true ? WRITE : 0) |
    (access?.delete === true ? DELETE : 0)
  );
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
