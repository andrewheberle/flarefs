import { MAX_CHUNK_LENGTH } from "../chunks";

/** The most Handles a resume may list: far more than a client holds. */
export const MAX_RESUME_HANDLES = 100_000;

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

/** The most bytes a hash takes in a list of them. */
export const HASH_BYTES = lengthField(32);

/** The most bytes an extent takes in a list of them. */
export const EXTENT_BYTES = lengthField(HASH_BYTES + varintField(MAX_CHUNK_LENGTH));

/** The most bytes a Hello's fields other than its Handles take, with room to spare. */
const HELLO_OTHER_BYTES = 4 * 1024;

/**
 * The most bytes a call that carries no long list takes, and those a long
 * list's call takes besides it. The longest path, of `MAX_PATH_LENGTH`,
 * takes about 98 KB in UTF-8.
 */
export const SMALL_CALL_BYTES = 128 * 1024;

/** The most bytes a Hello takes, whoever sends it. */
export const HELLO_BYTES = MAX_RESUME_HANDLES * HANDLE_BYTES + HELLO_OTHER_BYTES;

/** The most bytes a message with a call may have, by who sends it. */
export interface ByteLimit {
  /** From an Editor with a Session whose sign-in hasn't expired. */
  readonly editing: number;
  /** From anyone else. */
  readonly otherwise: number;
}

/** The limit of a call that takes at most `bytes`, whoever sends it. */
export const fromAnyone = (bytes: number): ByteLimit => ({ editing: bytes, otherwise: bytes });

/** The limit of a call that carries no long list. */
export const SMALL_CALL: ByteLimit = fromAnyone(SMALL_CALL_BYTES);

/** The limit of a call whose long list takes at most `bytes`, which only an Editor has a use for. */
export const longFromEditor = (bytes: number): ByteLimit => ({ editing: bytes + SMALL_CALL_BYTES, otherwise: SMALL_CALL_BYTES });
