import { env } from "cloudflare:workers";
import { createExecutionContext, runInDurableObject, waitOnExecutionContext } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { serveAdmin, type AdminVolume, type RollbackReport, type RollbackSteps } from "../src/admin";
import { Disposition, type HelloResult, type Resume } from "../src/gen/flarefs/v1/flarefs_pb";
import { setSessionHeaders } from "../src/mcp/session";
import { ChunkState } from "../src/volume/chunks";
import { GRACE_NS, MARGIN_NS } from "../src/volume/gc";
import type { VolumeObject } from "../src/volume/object";
import { carriedRows, deletionHeld, finishRollback, noteAttempt, type Begun, type CarriedRows } from "../src/volume/rollback";
import { GRANT_HEADER, RESTART_CLOSE } from "../src/volume/object";
import worker from "../src/worker";
import { TEST_PRINCIPAL, connect, type TestClient } from "./client";
import { devAuth } from "./key";
import { RETIRED_TOKEN, TEST_ADMIN_TOKEN } from "./token";

/**
 * The operator's Rollback (ADR 0027). workerd has no point-in-time recovery
 * locally, so {@link fakeRecovery} stands in for it: it copies every table,
 * and puts the copy back as the object restarts.
 */

type Stub = DurableObjectStub<VolumeObject>;

const IncomingRequest = Request<unknown, IncomingRequestCfProperties>;

function fresh(): { id: string; stub: Stub } {
  const id = `rollback-${crypto.randomUUID()}`;
  return { id, stub: stubOf(id) };
}

/** A new stub of Volume `id`'s object, as a restart breaks those from before it. */
function stubOf(id: string): Stub {
  return env.VOLUMES.get(env.VOLUMES.idFromName(id));
}

/** Where the fake keeps its copies: tables of their own, which a restore leaves alone. */
const COPY = "copy_";

function tables(sql: SqlStorage): string[] {
  return sql
    .exec<{ name: string }>("SELECT name FROM sqlite_master WHERE type = 'table'")
    .toArray()
    .map((row) => row.name)
    .filter((name) => !name.startsWith("_cf") && !name.startsWith("sqlite_") && !name.startsWith(COPY));
}

/** Copies the storage as it is, as the bookmark `bookmark`. */
function copy(sql: SqlStorage, bookmark: string): void {
  for (const table of tables(sql)) {
    sql.exec(`CREATE TABLE "${COPY}${bookmark}_${table}" AS SELECT * FROM "${table}"`);
  }
}

function putBack(storage: DurableObjectStorage, bookmark: string): void {
  const { sql } = storage;
  storage.transactionSync(() => {
    sql.exec("PRAGMA defer_foreign_keys = ON");
    for (const table of tables(sql)) {
      sql.exec(`DELETE FROM "${table}"`);
      sql.exec(`INSERT INTO "${table}" SELECT * FROM "${COPY}${bookmark}_${table}"`);
    }
  });
}

/** Gives `stub`'s running instance a recovery that knows the bookmarks {@link bookmarkNow} made. */
async function fakeRecovery(stub: Stub, byTime?: { ms: number; bookmark: string }): Promise<void> {
  await runInDurableObject(stub, (instance: VolumeObject, state) => {
    const { storage } = state;
    let armed: { bookmark: string; undo: string } | null = null;
    instance.recovery = {
      bookmarkAt: (ms) => (ms === byTime?.ms ? Promise.resolve(byTime.bookmark) : Promise.reject(new Error("no bookmark for the time"))),
      restoreOnRestart(bookmark) {
        if (storage.sql.exec("SELECT 1 FROM sqlite_master WHERE name = ?", `${COPY}${bookmark}_gc`).toArray().length === 0) {
          return Promise.reject(new Error("no such bookmark"));
        }
        const undo = `b${crypto.randomUUID().replaceAll("-", "")}`;
        armed = { bookmark, undo };
        return Promise.resolve(undo);
      },
      async restart() {
        if (armed !== null) {
          copy(storage.sql, armed.undo);
          putBack(storage, armed.bookmark);
        }
        await storage.sync();
        state.abort("restarting for a Rollback");
      },
    };
  });
}

/** Bookmarks the storage as it is now. */
async function bookmarkNow(stub: Stub): Promise<string> {
  const bookmark = `b${crypto.randomUUID().replaceAll("-", "")}`;
  await runInDurableObject(stub, (_, { storage }) => {
    copy(storage.sql, bookmark);
  });
  return bookmark;
}

/** Sends a request to the Worker, configured to serve Volume `id`. */
async function send(request: Request, id: string): Promise<Response> {
  const ctx = createExecutionContext();
  const environment = { ...env, FLAREFS_VOLUMES: [{ id, label: "Rollback", users: ["svc:dev"] }] };
  // The generated type has wrangler.jsonc's own Volumes as literals.
  const response = await worker.fetch(new IncomingRequest(request), environment as unknown as Env, ctx);
  await waitOnExecutionContext(ctx);
  return response;
}

function rollbackRequest(id: string, body: unknown, headers: Record<string, string> = { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` }): Request {
  return new Request(`https://flarefs.test/v1/admin/volumes/${id}/rollback`, { method: "POST", headers, body: JSON.stringify(body) });
}

/** Rolls Volume `id` back through the Worker's route. */
async function rollBack(id: string, body: unknown): Promise<RollbackReport> {
  const response = await send(rollbackRequest(id, body), id);
  expect(response.status).toBe(200);
  return response.json<RollbackReport>();
}

interface HelloOptions {
  readonly deviceId?: string;
  readonly grant?: string;
  readonly resume?: Pick<Resume, "session" | "secret" | "handles">;
}

/** Opens a Session on `stub`. */
async function hello(stub: Stub, { deviceId, grant, resume }: HelloOptions = {}): Promise<{ client: TestClient; result: HelloResult }> {
  const client = await connect({}, (request) => {
    const headers = new Headers(request.headers);
    setSessionHeaders(headers, { name: TEST_PRINCIPAL }, { label: "Rollback" }, false);
    if (grant !== undefined) {
      headers.set(GRANT_HEADER, grant);
    }
    return stub.fetch(new Request(request, { headers }));
  });
  const reply = await client.call({
    case: "hello",
    value: { protocolVersion: 1, machine: "laptop", ...(deviceId === undefined ? {} : { deviceId }), ...(resume === undefined ? {} : { resume }) },
  });
  if (reply.result.case !== "hello") {
    throw new Error(`expected a HelloResult, got ${JSON.stringify(reply.result.value)}`);
  }
  return { client, result: reply.result.value };
}

/** Creates the file `name` in the Volume's root, and returns its Handle. */
async function create(client: TestClient, name: string): Promise<bigint> {
  const reply = await client.call({
    case: "open",
    value: { path: [name], disposition: Disposition.OPEN_IF, access: { read: true, write: true }, share: { read: true } },
  });
  if (reply.result.case !== "open") {
    throw new Error("the open was refused");
  }
  return reply.result.value.handle;
}

function names(stub: Stub): Promise<string[]> {
  return runInDurableObject(stub, (_, { storage }) =>
    storage.sql.exec<{ name: string }>("SELECT name FROM dirents ORDER BY name").toArray().map((row) => row.name),
  );
}

const hex = (bytes: Uint8Array): string => Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");

const newDevice = (): string => hex(crypto.getRandomValues(new Uint8Array(16)));

afterEach(() => {
  vi.restoreAllMocks();
});

describe("the Rollback route", () => {
  const path = (id: string): string => `https://flarefs.test/v1/admin/volumes/${id}/rollback`;

  it("refuses a missing or wrong admin token, and clients' credentials", async () => {
    const headers: Record<string, string>[] = [
      {},
      { Authorization: "Bearer not-the-admin-token-0123456789abcdef" },
      { Authorization: `Bearer ${RETIRED_TOKEN}` },
      await devAuth(),
    ];
    for (const h of headers) {
      expect((await send(rollbackRequest("dev", { time: new Date().toISOString() }, h), "dev")).status).toBe(401);
    }
  });

  it("answers 404 for a Volume the Worker doesn't serve, and 405 for a GET", async () => {
    expect((await send(rollbackRequest("other", { bookmark: "b" }), "dev")).status).toBe(404);
    const get = await send(new Request(path("dev"), { headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }), "dev");
    expect(get.status).toBe(405);
  });

  it.each<{ name: string; body: unknown }>([
    { name: "nothing to go back to", body: {} },
    { name: "a body that isn't an object", body: [] },
    { name: "both a time and a bookmark", body: { time: "2026-12-01T00:00:00Z", bookmark: "b" } },
    { name: "a time without a zone", body: { time: "2026-12-01T00:00:00" } },
    { name: "a time that isn't one", body: { time: "2026-13-41T00:00:00Z" } },
    { name: "a time to come", body: { time: new Date(Date.now() + 60_000).toISOString() } },
    { name: "a time over 30 days ago", body: { time: new Date(Date.now() - 31 * 24 * 60 * 60 * 1000).toISOString() } },
    { name: "a malformed bookmark", body: { bookmark: "no spaces" } },
  ])("refuses $name", async ({ body }) => {
    expect((await send(rollbackRequest("dev", body), "dev")).status).toBe(400);
  });

  it("says so when the Volume can't go back there, and leaves it as it was", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const { id, stub } = fresh();
    const { client, result } = await hello(stub);
    await fakeRecovery(stub);
    const response = await send(rollbackRequest(id, { bookmark: "unknown" }), id);
    expect(response.status).toBe(502);
    expect(await response.json()).toEqual({ volume: id, error: expect.stringContaining("no such bookmark") as unknown });
    // The Session goes on, and others open.
    await create(client, "after.txt");
    expect((await hello(stub)).result.incarnation).toEqual(result.incarnation);
  });

  const begun: Begun = { attempt: "a", bookmark: "then", undo: "undo", carried: { volumeKey: null, deviceKeys: [], revokedGrants: [] } };

  function volumeWith(steps: Partial<RollbackSteps>): AdminVolume {
    return {
      id: "dev",
      keyStatus: () => Promise.reject(new Error("unused")),
      closeSessions: () => Promise.reject(new Error("unused")),
      rollback: {
        begin: () => Promise.resolve(begun),
        restart: () => Promise.reject(new Error("restarting for a Rollback")),
        finish: () => Promise.resolve("0f"),
        ...steps,
      },
    };
  }

  it("tries the second step again with the same rows, and restarts again an object that hadn't gone back", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    let restarts = 0;
    const tried: [string, CarriedRows][] = [];
    const answers = [(): Promise<string | null> => Promise.reject(new Error("unreachable")), () => Promise.resolve(null), () => Promise.resolve("0f")];
    const volume = volumeWith({
      restart: () => {
        restarts++;
        return Promise.reject(new Error("restarting for a Rollback"));
      },
      finish: (attempt, carried) => {
        tried.push([attempt, carried]);
        return (answers.shift() ?? ((): Promise<null> => Promise.resolve(null)))();
      },
    });
    const response = await serveAdmin(rollbackRequest("dev", { bookmark: "then" }), TEST_ADMIN_TOKEN, [volume]);
    expect(response.status).toBe(200);
    expect(tried).toEqual(Array.from({ length: 3 }, () => ["a", begun.carried]));
    expect(restarts).toBe(2);
  });

  it("gives the undo bookmark, and logs it, when the second step keeps failing", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const volume = volumeWith({ finish: () => Promise.reject(new Error("unreachable")) });
    const response = await serveAdmin(rollbackRequest("dev", { bookmark: "then" }), TEST_ADMIN_TOKEN, [volume]);
    expect(response.status).toBe(500);
    expect(await response.json()).toMatchObject({ volume: "dev", undo: "undo", error: expect.stringContaining("unreachable") as unknown });
    expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "a Rollback didn't finish", undo: "undo" }));
  });
});

describe("a Rollback", () => {
  it("takes the Volume back to a time with a new Incarnation, logs one line, and can be undone", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    const { client, result } = await hello(stubOf(id));
    await create(client, "before.txt");
    const ms = Date.now() - 1000;
    const then = await bookmarkNow(stubOf(id));
    await create(client, "after.txt");
    await fakeRecovery(stubOf(id), { ms, bookmark: then });

    const report = await rollBack(id, { time: new Date(ms).toISOString() });
    expect(report).toEqual({
      volume: id,
      time: new Date(ms).toISOString(),
      bookmark: then,
      undo: expect.stringMatching(/^b/) as unknown,
      incarnation: expect.stringMatching(/^[0-9a-f]{32}$/) as unknown,
    });
    expect(await names(stubOf(id))).toEqual(["before.txt"]);
    const back = await hello(stubOf(id));
    expect(hex(back.result.incarnation)).toBe(report.incarnation);
    expect(back.result.incarnation).not.toEqual(result.incarnation);
    const lines = log.mock.calls.map(([line]) => line as unknown).filter((line) => (line as { message?: string }).message === "rolled back a Volume");
    expect(lines).toEqual([{ message: "rolled back a Volume", ...report }]);

    await fakeRecovery(stubOf(id));
    const undone = await rollBack(id, { bookmark: report.undo });
    expect(undone.time).toBeNull();
    expect(await names(stubOf(id))).toEqual(["after.txt", "before.txt"]);
    expect([report.incarnation, hex(result.incarnation)]).not.toContain(undone.incarnation);
    expect(hex((await hello(stubOf(id))).result.incarnation)).toBe(undone.incarnation);
  });

  it("keeps the cache key of a Device first seen since, and the Volume's own key", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    // Before the Volume has a key at all.
    const then = await bookmarkNow(stubOf(id));
    const deviceId = newDevice();
    const { result } = await hello(stubOf(id), { deviceId });
    const key = await stubOf(id).chunkKey();
    await fakeRecovery(stubOf(id));
    const { undo } = await rollBack(id, { bookmark: then });
    expect((await hello(stubOf(id), { deviceId })).result.cacheKey).toEqual(result.cacheKey);
    expect(await stubOf(id).chunkKey()).toEqual(key);

    await fakeRecovery(stubOf(id));
    await rollBack(id, { bookmark: undo });
    expect((await hello(stubOf(id), { deviceId })).result.cacheKey).toEqual(result.cacheKey);
  });

  it("still refuses a Grant revoked since", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    (await hello(stubOf(id), { grant: "g1" })).client.close();
    const then = await bookmarkNow(stubOf(id));
    await stubOf(id).closeSessions(["g1"]);
    await fakeRecovery(stubOf(id));
    await rollBack(id, { bookmark: then });
    await expect(hello(stubOf(id), { grant: "g1" })).rejects.toThrow("HTTP 401");
  });

  it("ends the Sessions and Handles it brought back, so a client that gives no Incarnation can't resume one", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    const { client, result } = await hello(stubOf(id));
    const handle = await create(client, "doc.docx");
    const then = await bookmarkNow(stubOf(id));
    await fakeRecovery(stubOf(id));
    await rollBack(id, { bookmark: then });
    const left = await runInDurableObject(stubOf(id), (_, { storage }) =>
      storage.sql.exec("SELECT session FROM sessions UNION ALL SELECT session FROM handles").toArray().length,
    );
    expect(left).toBe(0);
    const again = await hello(stubOf(id), { resume: { session: result.session, secret: result.resumeSecret, handles: [handle] } });
    expect(again.result.resumed).toBe(false);
    expect(again.result.session).not.toBe(result.session);
  });

  it("refuses Sessions and revocations once it has begun, which the restore would lose", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { stub } = fresh();
    await hello(stub);
    const then = await bookmarkNow(stub);
    await fakeRecovery(stub);
    await stub.beginRollback({ kind: "bookmark", bookmark: then });
    await expect(hello(stub)).rejects.toThrow("HTTP 503");
    await runInDurableObject(stub, async (instance: VolumeObject) => {
      expect(() => instance.closeSessions(["g1"])).toThrow("being rolled back");
      await expect(instance.beginRollback({ kind: "bookmark", bookmark: then })).rejects.toThrow("another Rollback");
    });
  });

  it("closes a WebSocket that connected before the second step, whose client saw the old Incarnation", async () => {
    const { stub } = fresh();
    const { client } = await hello(stub);
    const value = await stub.finishRollback("a", { volumeKey: null, deviceKeys: [], revokedGrants: [] });
    expect(value).toMatch(/^[0-9a-f]{32}$/);
    expect(await client.closed).toBe(RESTART_CLOSE);
  });
});

describe("a Rollback's second step", () => {
  const NONE: CarriedRows = { volumeKey: null, deviceKeys: [], revokedGrants: [] };

  /** Runs `body` in a new Volume's storage. */
  function inStorage<T>(body: (storage: DurableObjectStorage) => T): Promise<T> {
    return runInDurableObject(fresh().stub, (_, { storage }) => body(storage));
  }

  const bytes = (n: number): ArrayBuffer => new Uint8Array([n]).buffer;

  it("does nothing to storage that hasn't gone back, and runs once", async () => {
    await inStorage((storage) => {
      noteAttempt(storage.sql, "a");
      expect(finishRollback(storage, "a", NONE, null, 1n)).toBeNull();
      noteAttempt(storage.sql, "before");
      const first = finishRollback(storage, "a", NONE, null, 1n);
      expect(first).toMatch(/^[0-9a-f]{32}$/);
      expect(finishRollback(storage, "a", NONE, null, 1n)).toBe(first);
    });
  });

  it.each([
    { name: "a rotation since", restored: "old", carried: "new", current: "new", kept: "new" },
    { name: "an undo of a Rollback that never finished", restored: "new", carried: "old", current: "new", kept: "new" },
    { name: "a current master key that can't be read", restored: "old", carried: "new", current: null, kept: "new" },
  ])("keeps the Volume key's right wrapping after $name", async ({ restored, carried, current, kept }) => {
    await inStorage((storage) => {
      const { sql } = storage;
      sql.exec("INSERT INTO volume_key (only, key_id, wrapped, master_id, created_ns) VALUES (1, 'k', x'01', ?, 5)", restored);
      const volumeKey = { key_id: "k", wrapped: bytes(2), master_id: carried, created: "5" };
      finishRollback(storage, "a", { ...NONE, volumeKey }, current, 1n);
      expect(carriedRows(sql).volumeKey?.master_id).toBe(kept);
    });
  });

  it("doesn't replace the Volume's keys with ones made by storage that had gone back without them", async () => {
    await inStorage((storage) => {
      const { sql } = storage;
      sql.exec("INSERT INTO volume_key (only, key_id, wrapped, master_id, created_ns) VALUES (1, 'first', x'01', 'm', 5)");
      sql.exec("INSERT INTO device_keys (device, volume_key_id, wrapped, created_ns) VALUES ('d1', 'first', x'01', 6)");
      const carried: CarriedRows = {
        ...NONE,
        volumeKey: { key_id: "second", wrapped: bytes(2), master_id: "m", created: "9" },
        deviceKeys: ["d1", "d2"].map((device) => ({ device, volume_key_id: "second", wrapped: bytes(2), created: "9" })),
      };
      finishRollback(storage, "a", carried, "m", 1n);
      const rows = carriedRows(sql);
      expect(rows.volumeKey?.key_id).toBe("first");
      expect(rows.deviceKeys.map((r) => [r.device, r.volume_key_id])).toEqual([["d1", "first"]]);
    });
  });

  it("holds deletion for the undo's 30 days and the margin, and stops what was being deleted", async () => {
    await inStorage((storage) => {
      const { sql } = storage;
      const now = 1_000_000_000_000n;
      expect(deletionHeld(sql, now)).toBe(false);
      sql.exec("INSERT INTO chunks (hash, len, first_seen, encrypted, state) VALUES (x'01', 1, 1, 1, ?)", ChunkState.DELETING);
      sql.exec("INSERT INTO sweeping (name) VALUES ('n')");
      finishRollback(storage, "a", NONE, null, now);
      expect(sql.exec("SELECT state FROM chunks").one().state).toBe(ChunkState.CONDEMNED);
      expect(sql.exec("SELECT name FROM sweeping").toArray()).toEqual([]);
      const end = now + GRACE_NS + MARGIN_NS;
      expect([deletionHeld(sql, end - 1n), deletionHeld(sql, end)]).toEqual([true, false]);
    });
  });
});
