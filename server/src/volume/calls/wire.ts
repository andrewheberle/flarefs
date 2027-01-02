import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, type GetExtentsResultSchema } from "../../gen/flarefs/v1/flarefs_pb";
import type { ExtentsSince } from "../content";
import { Refusal } from "../refusal";

/** Conversions between the wire and the Volume's rules that more than one file of calls needs. */

/**
 * Converts an ID from the wire. One beyond what a number holds safely can't
 * name anything, since IDs count up from 1.
 */
export function toId(id: bigint): number {
  if (id > BigInt(Number.MAX_SAFE_INTEGER)) {
    throw new Refusal(Code.NOT_FOUND, `no file or folder has ID ${id.toString()}`);
  }
  return Number(id);
}

/** Converts a Handle ID from the wire, as {@link toId} does a file's. */
export function toHandle(handle: bigint): number {
  if (handle > BigInt(Number.MAX_SAFE_INTEGER)) {
    throw new Refusal(Code.NO_HANDLE, `no Handle has ID ${handle.toString()}`);
  }
  return Number(handle);
}

/**
 * Converts a Generation or a size from the wire. Neither gets beyond what a
 * number holds safely: a Volume would run out of storage first.
 */
export function toCount(value: bigint, what: string): number {
  if (value > BigInt(Number.MAX_SAFE_INTEGER)) {
    throw new Refusal(Code.INVALID_ARGUMENT, `the ${what} ${value.toString()} is out of range`);
  }
  return Number(value);
}

/** The fields of a GetExtentsResult that hold a file's extents, whole or as a delta. */
export function listFields(content: ExtentsSince): MessageInitShape<typeof GetExtentsResultSchema> {
  const fields = { generation: BigInt(content.generation), size: BigInt(content.size) };
  if (content.kind === "whole") {
    return { ...fields, extents: content.extents };
  }
  const { splices, extents } = content.delta;
  return { ...fields, delta: { splices: splices.map((splice) => ({ ...splice, insert: [...splice.insert] })), extents } };
}
