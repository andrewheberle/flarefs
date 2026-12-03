import { describe, expect, it } from "vitest";
import { Disposition } from "../src/gen/flarefs/v1/flarefs_pb";
import {
  ALL,
  DELETE,
  READ,
  WRITE,
  conflicts,
  effectiveAccess,
  registers,
  type ShareAccess,
} from "../src/volume/share";

/**
 * Whether Windows lets `wanted` open a file `existing` already has open, worked
 * out as the kernel's IoCheckShareAccess does: from the counts that
 * IoSetShareAccess recorded for the existing open.
 */
function windowsAllows(existing: ShareAccess, wanted: ShareAccess): boolean {
  const has = (mask: number, bit: number): number => ((mask & bit) !== 0 ? 1 : 0);
  // An open asking for none of read, write and delete isn't recorded.
  const recorded = (existing.access & ALL) !== 0;
  const openCount = recorded ? 1 : 0;
  const readers = recorded ? has(existing.access, READ) : 0;
  const writers = recorded ? has(existing.access, WRITE) : 0;
  const deleters = recorded ? has(existing.access, DELETE) : 0;
  const sharedRead = recorded ? has(existing.share, READ) : 0;
  const sharedWrite = recorded ? has(existing.share, WRITE) : 0;
  const sharedDelete = recorded ? has(existing.share, DELETE) : 0;

  const read = has(wanted.access, READ);
  const write = has(wanted.access, WRITE);
  const del = has(wanted.access, DELETE);
  if (read === 0 && write === 0 && del === 0) {
    return true;
  }
  if (
    (read === 1 && sharedRead < openCount) ||
    (write === 1 && sharedWrite < openCount) ||
    (del === 1 && sharedDelete < openCount) ||
    (readers !== 0 && has(wanted.share, READ) === 0) ||
    (writers !== 0 && has(wanted.share, WRITE) === 0) ||
    (deleters !== 0 && has(wanted.share, DELETE) === 0)
  ) {
    return false;
  }
  return true;
}

const MASKS = [0, 1, 2, 3, 4, 5, 6, 7];
const COMBINATIONS = MASKS.flatMap((access) => MASKS.map((share) => ({ access, share })));

function describeOpen(open: ShareAccess): string {
  const bits = (mask: number): string =>
    ["r", "w", "d"].map((c, i) => ((mask & (1 << i)) !== 0 ? c : "-")).join("");
  return `access ${bits(open.access)} share ${bits(open.share)}`;
}

describe("conflicts", () => {
  it.each(
    COMBINATIONS.flatMap((existing) =>
      COMBINATIONS.map((wanted) => ({
        existing,
        wanted,
        name: `${describeOpen(existing)} then ${describeOpen(wanted)}`,
      })),
    ),
  )("$name", ({ existing, wanted }) => {
    expect(conflicts(existing, wanted)).toBe(!windowsAllows(existing, wanted));
  });

  it.each([
    {
      name: "a second editor is refused while Office has a document open",
      existing: { access: READ | WRITE, share: READ },
      wanted: { access: READ | WRITE, share: READ },
      conflict: true,
    },
    {
      name: "a reader that shares write can read a document Office has open",
      existing: { access: READ | WRITE, share: READ },
      wanted: { access: READ, share: READ | WRITE },
      conflict: false,
    },
    {
      name: "a reader that denies write can't open a document being edited",
      existing: { access: READ | WRITE, share: READ },
      wanted: { access: READ, share: READ },
      conflict: true,
    },
    {
      name: "Linux can't delete a document Office has open",
      existing: { access: READ | WRITE, share: READ },
      wanted: { access: DELETE, share: ALL },
      conflict: true,
    },
    {
      name: "two Linux opens never conflict",
      existing: { access: ALL, share: ALL },
      wanted: { access: ALL, share: ALL },
      conflict: false,
    },
  ])("$name", ({ existing, wanted, conflict }) => {
    expect(conflicts(existing, wanted)).toBe(conflict);
    expect(windowsAllows(existing, wanted)).toBe(!conflict);
  });
});

describe("effectiveAccess", () => {
  it.each([
    { disposition: Disposition.OPEN, access: READ, want: READ },
    { disposition: Disposition.CREATE, access: READ, want: READ },
    { disposition: Disposition.OPEN_IF, access: 0, want: 0 },
    { disposition: Disposition.OVERWRITE, access: READ, want: READ | WRITE },
    { disposition: Disposition.OVERWRITE_IF, access: 0, want: WRITE },
    { disposition: Disposition.SUPERSEDE, access: READ, want: READ | DELETE },
    { disposition: Disposition.OPEN, access: 0xff, want: ALL },
  ])("asks $disposition with $access for $want", ({ disposition, access, want }) => {
    expect(effectiveAccess(access, disposition)).toBe(want);
  });
});

describe("registers", () => {
  it.each([
    { name: "no access", open: { access: 0, share: 0 }, registers: false },
    { name: "read sharing everything", open: { access: READ, share: ALL }, registers: false },
    { name: "read denying delete", open: { access: READ, share: READ | WRITE }, registers: true },
    { name: "write sharing everything", open: { access: WRITE, share: ALL }, registers: true },
    { name: "delete sharing everything", open: { access: DELETE, share: ALL }, registers: true },
  ])("$name: $registers", ({ open, registers: expected }) => {
    expect(registers(open)).toBe(expected);
  });
});
