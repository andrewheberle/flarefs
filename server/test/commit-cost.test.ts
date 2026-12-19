import { createHash } from "node:crypto";
import { create, toBinary } from "@bufbuild/protobuf";
import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ClientMessageSchema, Disposition } from "../src/gen/flarefs/v1/flarefs_pb";
import { recordChunk } from "../src/volume/chunks";
import type { Extent, Splice } from "../src/volume/extents";
import { connect, hello, toVolume, type Call } from "./client";

/**
 * What a Commit of a large file costs the Volume's object (#372), as
 * budgets: a change that moves a figure updates it here, and in the
 * README's Estimated running cost, which is worked out from them.
 */

/** A 5 GiB file's extents, near enough, at the 256 KiB average chunk (ADR 0016). */
const EXTENTS = 20_000;
const CHUNK_LENGTH = 256 * 1024;
const NOW = 1_800_000_000_000_000_000n;

/** The SHA-256 of `n`: as random as a chunk's, as where pages end depends on it (ADR 0039). */
function hashOf(n: number): Uint8Array {
  return new Uint8Array(createHash("sha256").update(String(n)).digest());
}

function extentOf(n: number): Extent {
  return { sha256: hashOf(n), length: CHUNK_LENGTH };
}

/** A Commit as the client sends one alongside its uploads (ADR 0021), of `extents` whole, or as the `splices` that make them. */
function commitCall(
  file: { readonly id: bigint; readonly handle: bigint },
  baseGeneration: bigint,
  extents: readonly Extent[],
  uploading: readonly Extent[],
  splices?: readonly Splice[],
): Call {
  return {
    case: "commit",
    value: {
      id: file.id,
      handle: file.handle,
      baseGeneration,
      size: BigInt(extents.length * CHUNK_LENGTH),
      ...(splices === undefined
        ? { extents: [...extents] }
        : { delta: { splices: splices.map((s) => ({ ...s, insert: [...s.insert] })), extents: extents.length } }),
      writtenNs: NOW,
      changedNs: NOW,
      awaitChunks: uploading.length > 0,
      uploading: uploading.map((e) => e.sha256),
    },
  };
}

/** What one Commit cost. */
interface Cost {
  /** By every statement the call runs, the checks before it and the push after it included. */
  readonly rowsRead: number;
  readonly rowsWritten: number;
  /** Of the Volume's extent pages and their indexes after it, its earlier Generation's included. */
  readonly pageBytes: number;
  /** Of the encoded ClientMessage. */
  readonly messageBytes: number;
}

/**
 * Commits a file of {@link EXTENTS} extents to a new Volume, then Commits
 * it again as `change` makes it, with one new chunk, and returns what the
 * second Commit cost, sent whole or as the splices `delta` gives. The new chunk is recorded before the Commit arrives,
 * so the cost of its upload isn't counted.
 */
async function costOf(
  change: (extents: readonly Extent[], added: Extent) => Extent[],
  delta?: (added: Extent) => Splice[],
): Promise<Cost> {
  const volume = `cost-${crypto.randomUUID()}`;
  const stub = env.VOLUMES.get(env.VOLUMES.idFromName(volume));
  const client = await connect({}, toVolume(volume));
  await client.call(hello());
  const base = Array.from({ length: EXTENTS }, (_, n) => extentOf(n));
  const added = extentOf(EXTENTS);
  await runInDurableObject(stub, (_, { storage }) => {
    for (const { sha256, length } of [...base, added]) {
      recordChunk(storage.sql, sha256.toHex(), length, NOW, true);
    }
  });
  const opened = await client.call({
    case: "open",
    value: {
      path: ["archive.pst"],
      disposition: Disposition.CREATE,
      access: { read: true, write: true },
      share: { read: true, write: true, delete: true },
    },
  });
  if (opened.result.case !== "open") {
    throw new Error(`expected open, got ${String(opened.result.case)}`);
  }
  const file = { id: opened.result.value.entry?.id ?? 0n, handle: opened.result.value.handle };
  const first = await client.call(commitCall(file, 0n, base, []));
  expect(first.result).toMatchObject({ case: "commit", value: { generation: 1n } });

  const call = commitCall(file, 1n, change(base, added), [added], delta?.(added));
  const cursors: SqlStorageCursor<Record<string, SqlStorageValue>>[] = [];
  await runInDurableObject(stub, (_, { storage }) => {
    const { sql } = storage;
    const exec = sql.exec.bind(sql);
    vi.spyOn(sql, "exec").mockImplementation((query: string, ...bindings: unknown[]) => {
      const cursor = exec(query, ...bindings);
      cursors.push(cursor);
      return cursor;
    });
  });
  const second = await client.call(call);
  vi.restoreAllMocks();
  expect(second.result).toMatchObject({ case: "commit", value: { generation: 2n } });

  const pageBytes = await runInDurableObject(
    stub,
    (_, { storage }) =>
      storage.sql
        .exec<{ n: number }>(
          "SELECT (SELECT SUM(LENGTH(extents)) FROM generations) + (SELECT SUM(LENGTH(extents)) FROM pages) AS n",
        )
        .one().n,
  );
  client.close();
  return {
    // Read once the call is done, as a cursor's counts grow while it's read.
    rowsRead: cursors.reduce((n, c) => n + c.rowsRead, 0),
    rowsWritten: cursors.reduce((n, c) => n + c.rowsWritten, 0),
    pageBytes,
    messageBytes: toBinary(ClientMessageSchema, create(ClientMessageSchema, { id: 4n, call })).byteLength,
  };
}

describe("a Commit of a 5 GiB file", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it.each<{
    name: string;
    change: (extents: readonly Extent[], added: Extent) => Extent[];
    delta?: (added: Extent) => Splice[];
    budget: Cost;
  }>([
    {
      name: "one extent changed mid-file",
      change: (extents, added) => extents.with(EXTENTS / 2, added),
      budget: { rowsRead: 68, rowsWritten: 7, pageBytes: 787_428, messageBytes: 800_074 },
    },
    {
      name: "one extent appended",
      change: (extents, added) => [...extents, added],
      budget: { rowsRead: 69, rowsWritten: 8, pageBytes: 739_116, messageBytes: 800_114 },
    },
    {
      name: "one extent changed mid-file, sent as a delta",
      change: (extents, added) => extents.with(EXTENTS / 2, added),
      delta: (added) => [{ at: EXTENTS / 2, remove: 1, insert: [added] }],
      budget: { rowsRead: 31, rowsWritten: 7, pageBytes: 787_428, messageBytes: 125 },
    },
    {
      name: "one extent appended, sent as a delta",
      change: (extents, added) => [...extents, added],
      delta: (added) => [{ at: EXTENTS, remove: 0, insert: [added] }],
      budget: { rowsRead: 32, rowsWritten: 8, pageBytes: 739_116, messageBytes: 124 },
    },
  ])("costs its budget with $name", async ({ change, delta, budget }) => {
    expect(await costOf(change, delta)).toEqual(budget);
  });
});
