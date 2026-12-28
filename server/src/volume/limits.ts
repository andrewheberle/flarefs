import { ScalarType, type DescField, type DescMessage } from "@bufbuild/protobuf";
import { BinaryReader, WireType } from "@bufbuild/protobuf/wire";
import {
  ClientMessageSchema,
  Code,
  CommitSchema,
  CreateFileSchema,
  DeltaSchema,
  ListDeletedSchema,
  LookupSchema,
  MissingChunksSchema,
  OpenSchema,
  RenameSchema,
  RestoreFolderSchema,
  ResumeSchema,
  SpliceSchema,
} from "../gen/flarefs/v1/flarefs_pb";
import type { CallCase } from "../tracing";
import { MAX_CHUNK_LENGTH } from "./chunks";
import { MAX_EXTENTS } from "./content";
import { MAX_PATH_LENGTH } from "./names";

/**
 * How large a message from a client may be, checked on its bytes before
 * anything is built from them. A decoded message takes many times the memory
 * of its bytes when its items are small, a WebSocket message can be 32 MiB,
 * and the Volume's object has 128 MB.
 */

/** The most Handles a resume may list: far more than a client holds. */
export const MAX_RESUME_HANDLES = 100_000;

/** Why a message is refused before it's decoded. */
export interface Oversized {
  /** The message's ID, or `null` if it isn't near the call it's refused for. */
  readonly id: bigint | null;
  /** The call it's refused for, or `null` if none is near its start. */
  readonly call: CallCase | null;
  /** The code and detail for a sender who may make the call. */
  readonly code: Code;
  readonly detail: string;
}

/** The bytes `value` takes as a varint. */
function varintBytes(value: number): number {
  let bytes = 1;
  for (let rest = value; rest >= 0x80; rest = Math.floor(rest / 0x80)) {
    bytes++;
  }
  return bytes;
}

/** The bytes a field of up to `max` takes, with its tag. */
const varintField = (max: number): number => 1 + varintBytes(max);

/** The bytes a field with `length` bytes of content takes, with its tag and length. */
const lengthField = (length: number): number => 1 + varintBytes(length) + length;

/** The most bytes a Handle takes in a resume, whose list is packed: a uint64's most. */
const HANDLE_BYTES = 10;
const HASH_BYTES = lengthField(32);
const EXTENT_BYTES = lengthField(HASH_BYTES + varintField(MAX_CHUNK_LENGTH));

/** The most bytes a Hello's fields other than its Handles take, with room to spare. */
const HELLO_OTHER_BYTES = 4 * 1024;

/**
 * The most bytes a call that carries no long list takes, and those a long
 * list's call takes besides it. The longest path, of {@link MAX_PATH_LENGTH},
 * takes about 98 KB in UTF-8.
 */
export const SMALL_CALL_BYTES = 128 * 1024;

/** The most bytes a Hello takes, whoever sends it. */
export const HELLO_BYTES = MAX_RESUME_HANDLES * HANDLE_BYTES + HELLO_OTHER_BYTES;

/**
 * The most bytes each call with a long list takes, from an Editor. The rest
 * take {@link SMALL_CALL_BYTES}. A Commit's delta takes no more than its whole
 * list would, or the client sends the list.
 */
const LONG_CALL_BYTES: Partial<Record<CallCase, number>> = {
  commit: MAX_EXTENTS * (EXTENT_BYTES + HASH_BYTES) + SMALL_CALL_BYTES,
  createFile: MAX_EXTENTS * EXTENT_BYTES + SMALL_CALL_BYTES,
  missingChunks: MAX_EXTENTS * HASH_BYTES + SMALL_CALL_BYTES,
};

/**
 * The most bytes a message with a `call` may have. `editing` is whether its
 * sender is an Editor with a Session whose sign-in hasn't expired.
 */
export function byteLimit(call: CallCase, editing: boolean): number {
  if (call === "hello") {
    return HELLO_BYTES;
  }
  return (editing ? LONG_CALL_BYTES[call] : undefined) ?? SMALL_CALL_BYTES;
}

/** The most items a message may list in the fields that share the limit, over all the times they're given. */
interface ListLimit {
  readonly max: number;
  readonly code: Code;
  readonly detail: string;
}

const listLimit = (max: number, code: Code, detail: string): ListLimit => ({ max, code, detail });

/**
 * What a call says of a file's content: its extents, or a delta's splices and
 * the extents they insert. They're counted together, as a call that filled
 * each would take several times the memory of the largest one a client sends.
 * The client sends the whole list once a delta's would be as many, and the
 * one more is for a delta that puts the most extents in one splice.
 */
const CONTENT = listLimit(MAX_EXTENTS + 1, Code.INVALID_ARGUMENT, `a file has at most ${String(MAX_EXTENTS)} extents, and a delta no more splices and extents than that`);

/** Hashes on their own, counted together for the same reason. */
const HASHES = listLimit(MAX_EXTENTS, Code.INVALID_ARGUMENT, `a call lists at most ${String(MAX_EXTENTS)} hashes`);

/** Each name in a path has a character and a separator at least. */
const PATH = listLimit(Math.ceil(MAX_PATH_LENGTH / 2), Code.INVALID_NAME, `a path can't be longer than ${String(MAX_PATH_LENGTH)} characters`);

/** The calls that are little but names, so one that's too long has names that are. */
const NAMES_ONLY: ReadonlySet<CallCase> = new Set(["lookup", "open", "rename", "posixRename", "unlink", "listDeleted", "restoreFolder"]);

/**
 * The limit of every list a client's message can hold. One that isn't here
 * makes {@link planOf} throw, so a list added to the schema has to be given a
 * limit.
 */
const LISTS: ReadonlyMap<DescField, ListLimit> = new Map([
  [ResumeSchema.field.handles, listLimit(MAX_RESUME_HANDLES, Code.INVALID_ARGUMENT, `a resume lists at most ${String(MAX_RESUME_HANDLES)} Handles`)],
  [CommitSchema.field.extents, CONTENT],
  [CommitSchema.field.uploading, HASHES],
  [DeltaSchema.field.splices, CONTENT],
  [SpliceSchema.field.insert, CONTENT],
  [CreateFileSchema.field.extents, CONTENT],
  [MissingChunksSchema.field.hashes, HASHES],
  [LookupSchema.field.path, PATH],
  [OpenSchema.field.path, PATH],
  [CreateFileSchema.field.path, PATH],
  [RenameSchema.field.to, PATH],
  [ListDeletedSchema.field.path, PATH],
  [RestoreFolderSchema.field.path, PATH],
]);

/** How to walk a field's bytes. */
interface FieldPlan {
  readonly wire: WireType;
  /** Set for a field that holds a message. */
  readonly message: MessagePlan | null;
  /** Set for a list. */
  readonly limit: ListLimit | null;
}

/** How to walk a message's bytes: its fields, by number. */
type MessagePlan = readonly (FieldPlan | undefined)[];

/** The {@link MessagePlan} of `desc`. No client message holds itself, so this ends. */
function planOf(desc: DescMessage): MessagePlan {
  const plan: (FieldPlan | undefined)[] = [];
  for (const field of desc.fields) {
    const limit = LISTS.get(field) ?? null;
    if ((field.fieldKind === "list" && limit === null) || field.fieldKind === "map") {
      throw new Error(`${field.toString()} has no limit on how many items it holds`);
    }
    plan[field.number] = { wire: wireOf(field), message: field.message === undefined ? null : planOf(field.message), limit };
  }
  return plan;
}

/** The wire type of `field`, or of each item of a list that isn't packed. */
function wireOf(field: DescField): WireType {
  if (field.message !== undefined) {
    return WireType.LengthDelimited;
  }
  const { scalar } = field;
  switch (scalar) {
    case ScalarType.STRING:
    case ScalarType.BYTES:
      return WireType.LengthDelimited;
    case ScalarType.FIXED64:
    case ScalarType.SFIXED64:
    case ScalarType.DOUBLE:
      return WireType.Bit64;
    case ScalarType.FIXED32:
    case ScalarType.SFIXED32:
    case ScalarType.FLOAT:
      return WireType.Bit32;
    case ScalarType.BOOL:
    case ScalarType.INT32:
    case ScalarType.INT64:
    case ScalarType.SINT32:
    case ScalarType.SINT64:
    case ScalarType.UINT32:
    case ScalarType.UINT64:
    case undefined: // An enum.
      return WireType.Varint;
    default:
      return scalar satisfies never;
  }
}

/** The kind of call each of ClientMessage's fields holds, by number. */
const CALLS: ReadonlyMap<number, CallCase> = new Map(
  // The oneof's field names are its cases.
  ClientMessageSchema.oneofs.flatMap((oneof) => oneof.fields.map((field) => [field.number, field.localName as CallCase])),
);

const ID = ClientMessageSchema.field.id.number;

const CLIENT_MESSAGE = planOf(ClientMessageSchema);

/** The wire types, by the value a tag has for each. */
const WIRE_TYPES: readonly WireType[] = [WireType.Varint, WireType.Bit64, WireType.LengthDelimited, WireType.StartGroup, WireType.EndGroup, WireType.Bit32];

/** The wire type in `tag`. */
function wireIn(tag: number): WireType {
  const wire = WIRE_TYPES[tag & 7];
  if (wire === undefined) {
    throw new Error(`there's no wire type ${String(tag & 7)}`);
  }
  return wire;
}

/**
 * How many fields of a message are looked at for what every encoder writes
 * first: the call, in one larger than {@link SMALL_CALL_BYTES}, and after a
 * refused call, the ID.
 */
const FIELDS_SEARCHED = 8;

/**
 * Checks the size of a client's message, and of each list in it, from its
 * bytes alone. `editing` is as {@link byteLimit} has it.
 *
 * A message can give several calls, of which the decoder keeps the last. So
 * each has to allow the whole message's size, and what they list is counted
 * together.
 *
 * @returns why it's refused, or `null` if it can be decoded.
 * @throws Error if `bytes` isn't a ClientMessage.
 */
export function oversized(bytes: Uint8Array, editing: boolean): Oversized | null {
  const walker = new Walker(bytes);
  let id: bigint | null = null;
  let called = false;
  for (let fields = 0; walker.pos < bytes.length; fields++) {
    if (!called && fields >= FIELDS_SEARCHED && bytes.length > SMALL_CALL_BYTES) {
      // Which limit it has isn't known, and finding out could take a walk of all of it.
      return { id, call: null, code: Code.BAD_MESSAGE, detail: `the message is ${String(bytes.length)} bytes, with no call near its start` };
    }
    const tag = walker.tag();
    const number = tag >>> 3;
    const wire = wireIn(tag);
    if (number === ID && wire === WireType.Varint) {
      id = walker.id();
      continue;
    }
    const call = CALLS.get(number);
    called ||= call !== undefined;
    const start = walker.pos;
    const over = (call === undefined ? null : lengthRefusal(bytes.length, call, editing)) ?? walker.field(CLIENT_MESSAGE[number], number, wire, bytes.length);
    if (call !== undefined && over !== null) {
      return { id: id ?? walker.idAfterCall(start), call, code: over.code, detail: over.detail };
    }
  }
  return null;
}

/** Why a message of `length` bytes can't give a `call`, or `null` if it can. */
function lengthRefusal(length: number, call: CallCase, editing: boolean): Pick<Oversized, "code" | "detail"> | null {
  const limit = byteLimit(call, editing);
  return length <= limit
    ? null
    : { code: NAMES_ONLY.has(call) ? Code.INVALID_NAME : Code.INVALID_ARGUMENT, detail: `the message is ${String(length)} bytes, and can be at most ${String(limit)} with this call` };
}

/**
 * Walks a message's bytes as the decoder does, counting what it lists
 * without building it. The decoder reads a field as its schema says whatever
 * its wire type, and lets one run past the end of the message it's in. Either
 * would have it read the bytes otherwise than this does, so both throw here.
 */
class Walker {
  private readonly reader: BinaryReader;
  private readonly counts = new Map<ListLimit, number>();

  constructor(private readonly bytes: Uint8Array) {
    this.reader = new BinaryReader(bytes);
  }

  get pos(): number {
    return this.reader.pos;
  }

  private set pos(pos: number) {
    this.reader.pos = pos;
  }

  /** Reads a field's tag: its number, and in the lowest 3 bits its wire type, for {@link wireIn}. As the reader's tag does, without the array it makes of each. */
  tag(): number {
    return this.reader.uint32();
  }

  /** Reads the message's ID. */
  id(): bigint {
    // A string only where there's no BigInt.
    return BigInt(this.reader.uint64());
  }

  /** The message's ID, if it's among the few fields after the call whose content is at `start`. */
  idAfterCall(start: number): bigint | null {
    const { length } = this.bytes;
    this.pos = start;
    this.pos = this.contentEnd(length);
    for (let fields = 0; fields < FIELDS_SEARCHED && this.pos < length; fields++) {
      const tag = this.tag();
      const number = tag >>> 3;
      const wire = wireIn(tag);
      if (number === ID && wire === WireType.Varint) {
        return this.id();
      }
      this.skip(number, wire, length);
    }
    return null;
  }

  /**
   * Walks the content of field `number`, which `plan` describes if the schema
   * has it, in a message that ends at `end`.
   *
   * @returns the limit that what it lists passes, or `null`.
   */
  field(plan: FieldPlan | undefined, number: number, wire: WireType, end: number): ListLimit | null {
    if (plan === undefined) {
      this.skip(number, wire, end);
      return null;
    }
    const { limit, message } = plan;
    const packed = limit !== null && wire === WireType.LengthDelimited && plan.wire === WireType.Varint;
    if (wire !== plan.wire && !packed) {
      throw new Error(`field ${String(number)} has wire type ${String(wire)}`);
    }
    if (limit !== null) {
      const count = (this.counts.get(limit) ?? 0) + (packed ? this.packedItems(end) : 1);
      if (count > limit.max) {
        return limit;
      }
      this.counts.set(limit, count);
    }
    if (message === null) {
      this.skip(number, wire, end);
      return null;
    }
    const messageEnd = this.contentEnd(end);
    while (this.pos < messageEnd) {
      const tag = this.tag();
      const over = this.field(message[tag >>> 3], tag >>> 3, wireIn(tag), messageEnd);
      if (over !== null) {
        return over;
      }
    }
    return null;
  }

  /** How many varints the packed list that comes next holds, without moving past it. */
  private packedItems(end: number): number {
    const start = this.pos;
    const listEnd = this.contentEnd(end);
    let items = 0;
    let last = 0;
    for (let i = this.pos; i < listEnd; i++) {
      last = this.bytes[i] ?? 0;
      if (last < 0x80) {
        items++;
      }
    }
    if (last >= 0x80) {
      throw new Error("a packed list ends partway through an item");
    }
    this.pos = start;
    return items;
  }

  /** Moves past a field's content, in a message that ends at `end`. */
  private skip(number: number, wire: WireType, end: number): void {
    // The first two are as the reader's skip has them, without the view it makes of each.
    if (wire === WireType.LengthDelimited) {
      this.pos = this.contentEnd(end);
      return;
    }
    if (wire === WireType.Varint) {
      let pos = this.pos;
      while ((this.bytes[pos++] ?? 0) >= 0x80);
      this.pos = pos;
    } else {
      this.reader.skip(wire, number);
    }
    if (this.pos > end) {
      throw new RangeError("a field runs past the end of its message");
    }
  }

  /** Reads a content's length, and returns where it ends, in a message that ends at `end`. */
  private contentEnd(end: number): number {
    const length = this.reader.uint32();
    if (this.pos + length > end) {
      throw new RangeError("a field runs past the end of its message");
    }
    return this.pos + length;
  }
}
