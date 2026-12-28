import { create, toBinary } from "@bufbuild/protobuf";
import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { ClientMessageSchema } from "../src/gen/flarefs/v1/flarefs_pb";
import type { Call } from "./client";
import { callOf, RowCounter } from "./rows";

/** Runs `fn` in the object of a new Volume that has a table of 5 rows, and a counter that hasn't started. */
function inVolume(fn: (counter: RowCounter, ctx: DurableObjectState) => void | Promise<void>): Promise<void> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, async (_, ctx) => {
    ctx.storage.sql.exec("CREATE TABLE five (n INTEGER PRIMARY KEY)");
    ctx.storage.sql.exec("INSERT INTO five VALUES (1), (2), (3), (4), (5)");
    await fn(new RowCounter(), ctx);
  });
}

/** {@link inVolume}, with the object started and its rows counted from then on. */
function counted(fn: (counter: RowCounter, sql: SqlStorage) => void | Promise<void>): Promise<void> {
  return inVolume((counter, ctx) => {
    counter.starting(ctx);
    counter.started();
    return fn(counter, ctx.storage.sql);
  });
}

describe("RowCounter", () => {
  it("counts the rows a call reads and writes, by kind of call", async () => {
    await counted((counter, sql) => {
      counter.during("lookup", () => sql.exec("SELECT n FROM five").toArray());
      counter.during("commit", () => sql.exec("INSERT INTO five VALUES (6)"));
      expect(counter.totals()).toMatchObject({ calls: { lookup: { read: 5, written: 0 }, commit: { written: 1 } }, apart: {} });
    });
  });

  it("counts rows read after the statement ran, and after a wait", async () => {
    await counted(async (counter, sql) => {
      await counter.during("lookup", async () => {
        await Promise.resolve();
        const rows = sql.exec("SELECT n FROM five");
        for (const row of rows) {
          expect(row).toBeDefined();
        }
      });
      expect(counter.totals().calls).toEqual({ lookup: { read: 5, written: 0 } });
    });
  });

  it("keeps work outside a call apart, and calls it isn't told of under other", async () => {
    await counted((counter, sql) => {
      counter.apart("alarm", () => sql.exec("SELECT n FROM five").toArray());
      sql.exec("SELECT n FROM five LIMIT 2").toArray();
      expect(counter.totals()).toEqual({ calls: { other: { read: 2, written: 0 } }, apart: { alarm: { read: 5, written: 0 } } });
    });
  });
});

describe("RowCounter, as an object starts", () => {
  it("keeps its constructor's work apart, and what it has the object wait for", async () => {
    await inVolume(async (counter, ctx) => {
      const { sql } = ctx.storage;
      counter.starting(ctx);
      sql.exec("SELECT n FROM five").toArray();
      const waited = ctx.blockConcurrencyWhile(async () => {
        await Promise.resolve();
        sql.exec("SELECT n FROM five LIMIT 2").toArray();
      });
      counter.started();
      await waited;
      expect(counter.totals()).toEqual({ calls: {}, apart: { start: { read: 7, written: 0 } } });
    });
  });
});

describe("callOf", () => {
  const encode = (call: Call): ArrayBuffer => new Uint8Array(toBinary(ClientMessageSchema, create(ClientMessageSchema, { id: 7n, call }))).buffer;

  it.each<[string, string | ArrayBuffer]>([
    ["read_dir", encode({ case: "readDir", value: { folder: 1n } })],
    ["commit", encode({ case: "commit", value: { id: 1n, handle: 2n } })],
    ["other", encode({ case: undefined })],
    ["other", new Uint8Array([0xff]).buffer],
    ["other", "text"],
  ])("names a call as the client's metrics do: %s", (want, message) => {
    expect(callOf(message)).toBe(want);
  });
});
