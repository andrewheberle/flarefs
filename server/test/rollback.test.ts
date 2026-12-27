import { env } from "cloudflare:workers";
import { createExecutionContext, runInDurableObject, waitOnExecutionContext } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { serveAdmin, type AdminVolume, type RollbackReport, type RollbackSteps } from "../src/admin";
import { Disposition, type HelloResult, type Resume } from "../src/gen/flarefs/v1/flarefs_pb";
import { setSessionHeaders } from "../src/mcp/session";
import { chunkCipher } from "../src/volume/cipher";
import { ChunkState, recordChunk, sealedChunkKey } from "../src/volume/chunks";
import { GRACE_NS, MARGIN_NS } from "../src/volume/gc";
import type { VolumeObject } from "../src/volume/object";
import { putSettings } from "../src/volume/settings";
import { finishRollback, finishedAs, holds, markerKey, newMarker, noteAttempt, readMarker, writeMarker, type Begun } from "../src/volume/rollback";
import { GRANT_HEADER } from "../src/volume/object";
import worker from "../src/worker";
import { runAlarm } from "./alarm";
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
    setSessionHeaders(headers, { name: TEST_PRINCIPAL, ...(deviceId === undefined ? {} : { device: deviceId }) }, { label: "Rollback" }, false);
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

  it("refuses a day its month doesn't have, rather than take it for one in the next", async () => {
    const response = await send(rollbackRequest("dev", { time: "2026-11-31T00:00:00Z" }), "dev");
    expect(response.status).toBe(400);
    expect(await response.text()).toContain("must be a date and time");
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

  const begun: Begun = { attempt: "a", bookmark: "then", undo: "undo" };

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
      lost: {
        page: () => Promise.reject(new Error("unused")),
        repair: () => Promise.reject(new Error("unused")),
        keys: { current: () => Promise.reject(new Error("unused")), refresh: () => Promise.reject(new Error("unused")) },
      },
      settings: {
        put: () => Promise.reject(new Error("unused")),
        remove: () => Promise.reject(new Error("unused")),
        read: () => Promise.reject(new Error("unused")),
        devices: () => Promise.reject(new Error("unused")),
      },
    };
  }

  it("goes back to a time 29 days ago, within the 30 days the docs promise", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const ms = Date.now() - 29 * 24 * 60 * 60 * 1000;
    const begin = vi.fn<RollbackSteps["begin"]>(() => Promise.resolve(begun));
    const response = await serveAdmin(rollbackRequest("dev", { time: new Date(ms).toISOString() }), TEST_ADMIN_TOKEN, [volumeWith({ begin })]);
    expect(response.status).toBe(200);
    expect(begin).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ ms }));
  });

  it("tries the second step again, and restarts again an object that hadn't gone back", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const restarts: string[] = [];
    const tried: string[] = [];
    const answers = [(): Promise<string | null> => Promise.reject(new Error("unreachable")), () => Promise.resolve(null), () => Promise.resolve("0f")];
    const volume = volumeWith({
      restart: (attempt) => {
        restarts.push(attempt);
        return Promise.reject(new Error("restarting for a Rollback"));
      },
      finish: (attempt) => {
        tried.push(attempt);
        return (answers.shift() ?? ((): Promise<null> => Promise.resolve(null)))();
      },
    });
    const response = await serveAdmin(rollbackRequest("dev", { bookmark: "then" }), TEST_ADMIN_TOKEN, [volume]);
    expect(response.status).toBe(200);
    expect(tried).toEqual(["a", "a", "a"]);
    expect(restarts).toEqual(["a", "a"]);
  });

  it("gives the undo bookmark, and logs it, when the second step keeps failing", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const volume = volumeWith({ finish: () => Promise.reject(new Error("unreachable")) });
    const response = await serveAdmin(rollbackRequest("dev", { bookmark: "then" }), TEST_ADMIN_TOKEN, [volume]);
    expect(response.status).toBe(500);
    expect(await response.json()).toMatchObject({ volume: "dev", undo: "undo", error: expect.stringContaining("unreachable") as unknown });
    expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "a Rollback isn't confirmed", undo: "undo" }));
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

  it("takes Device settings back with the rest, rather than carry them across (ADR 0029)", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    const deviceId = newDevice();
    const before = { endpoint: "https://old.example.com", headers: { Authorization: "Basic old" } };
    await runInDurableObject(stubOf(id), (_, { storage }) => {
      putSettings(storage.sql, null, before);
    });
    const then = await bookmarkNow(stubOf(id));
    await runInDurableObject(stubOf(id), (_, { storage }) => {
      putSettings(storage.sql, null, { endpoint: "https://new.example.com", headers: { Authorization: "Basic new" } });
      putSettings(storage.sql, deviceId, { logs: true });
    });
    await fakeRecovery(stubOf(id));
    await rollBack(id, { bookmark: then });
    const telemetry = (await hello(stubOf(id), { deviceId })).result.deviceSettings?.telemetry;
    expect(telemetry?.endpoint).toBe(before.endpoint);
    expect(telemetry?.headers).toEqual(before.headers);
    expect(telemetry?.logs).toBeUndefined();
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
      // A report that it re-wrapped the key would go with the storage.
      await expect(instance.keyStatus()).rejects.toThrow("being rolled back");
      // So would a change to Device settings, after the operator was told it was made.
      expect(() => instance.putDeviceSettings(null, { logs: true })).toThrow("being rolled back");
      expect(() => instance.deleteDeviceSettings(null)).toThrow("being rolled back");
      await expect(instance.beginRollback({ kind: "bookmark", bookmark: then })).rejects.toThrow("another Rollback");
    });
  });

  /** Begins a Rollback to `then` and restarts the object, but never finishes it, as when the Worker stops. */
  async function leaveUnfinished(id: string, then: string): Promise<Begun> {
    await fakeRecovery(stubOf(id));
    const begun = await stubOf(id).beginRollback({ kind: "bookmark", bookmark: then });
    await stubOf(id).restartForRollback(begun.attempt).catch(() => undefined);
    return begun;
  }

  it("finishes by itself before a Session opens, when the route never does", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    const old = await hello(stubOf(id));
    const then = await bookmarkNow(stubOf(id));
    const deviceId = newDevice();
    const { cacheKey } = (await hello(stubOf(id), { deviceId })).result;
    const { attempt } = await leaveUnfinished(id, then);
    const { result } = await hello(stubOf(id), { deviceId });
    expect(result.cacheKey).toEqual(cacheKey);
    expect(result.incarnation).not.toEqual(old.result.incarnation);
    // The route finds it done, with the same Incarnation.
    expect(await stubOf(id).completeRollback(attempt)).toBe(hex(result.incarnation));
  });

  it("makes no second key for a Volume whose storage went back to before its first", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    const then = await bookmarkNow(stubOf(id));
    const key = await stubOf(id).chunkKey();
    await leaveUnfinished(id, then);
    expect(await stubOf(id).chunkKey()).toEqual(key);
  });

  it("refuses a Grant revoked since at its Hello, when the route hasn't finished", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    (await hello(stubOf(id))).client.close();
    const then = await bookmarkNow(stubOf(id));
    await stubOf(id).closeSessions(["g1"]);
    await leaveUnfinished(id, then);
    // The upgrade is let in, as the restored storage doesn't know.
    const client = await connect({}, (request) => {
      const headers = new Headers(request.headers);
      setSessionHeaders(headers, { name: TEST_PRINCIPAL }, { label: "Rollback" }, false);
      headers.set(GRANT_HEADER, "g1");
      return stubOf(id).fetch(new Request(request, { headers }));
    });
    void client.call({ case: "hello", value: { protocolVersion: 1, machine: "laptop" } });
    expect(await client.closed).toBe(1008);
  });

  it("refuses an upload from a Grant revoked since, when the route hasn't finished", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    (await hello(stubOf(id))).client.close();
    const then = await bookmarkNow(stubOf(id));
    await stubOf(id).closeSessions(["g1"]);
    await leaveUnfinished(id, then);
    // A Chunk pass from g1 outlives its revocation (ADR 0046), so only the object stands in the way.
    const body = new TextEncoder().encode("written after the revocation");
    const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", body)).toHex();
    expect(await stubOf(id).storeSealedChunk(id, hash, body.slice().buffer, "0".repeat(32), { principal: TEST_PRINCIPAL, grant: "g1", device: null })).toBe("revoked");
    expect(await env.CHUNKS.list({ prefix: `${id}/` }).then((l) => l.objects.length)).toBe(0);
  });

  it("deletes no chunk after the restore, even before it has finished", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    const hash = "ab".repeat(32);
    await stubOf(id).chunkKey();
    const key = await runInDurableObject(stubOf(id), async (instance: VolumeObject, { storage }) => {
      const cipher = await chunkCipher(await instance.chunkKey());
      // Condemned long ago, with a run about to delete it.
      recordChunk(storage.sql, hash, 1, 1n, true);
      storage.sql.exec("UPDATE chunks SET state = ?, condemned_ns = 1", ChunkState.CONDEMNED);
      storage.sql.exec("UPDATE gc SET started_ns = CAST(? AS INTEGER), phase = 1", (BigInt(Date.now()) * 1_000_000n).toString());
      return sealedChunkKey(id, await cipher.name(hash));
    });
    await env.CHUNKS.put(key, "x");
    const then = await bookmarkNow(stubOf(id));
    await leaveUnfinished(id, then);
    // Wakes the object, which schedules the run's next batch.
    await runInDurableObject(stubOf(id), () => undefined);
    for (let i = 0; i < 10 && (await runAlarm(stubOf(id))); i++);
    expect(await runInDurableObject(stubOf(id), (_, { storage }) => storage.sql.exec("SELECT started_ns FROM gc").one().started_ns)).toBeNull();
    expect(await env.CHUNKS.head(key)).not.toBeNull();
  });

  it("finishes before another begins, whose route is then the only one to succeed", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    const then = await bookmarkNow(stubOf(id));
    const deviceId = newDevice();
    const { cacheKey } = (await hello(stubOf(id), { deviceId })).result;
    const first = await leaveUnfinished(id, then);
    await fakeRecovery(stubOf(id));
    const second = await stubOf(id).beginRollback({ kind: "bookmark", bookmark: then });
    // The first route can't restart the object for its own Rollback now.
    await stubOf(id).restartForRollback(first.attempt);
    await stubOf(id).restartForRollback(second.attempt).catch(() => undefined);
    expect(await stubOf(id).completeRollback(first.attempt)).toBeNull();
    expect(await stubOf(id).completeRollback(second.attempt)).toMatch(/^[0-9a-f]{32}$/);
    expect((await hello(stubOf(id), { deviceId })).result.cacheKey).toEqual(cacheKey);
  });

  it("restarts by itself when the Worker never restarts it", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { id } = fresh();
    await create((await hello(stubOf(id))).client, "before.txt");
    const then = await bookmarkNow(stubOf(id));
    await create((await hello(stubOf(id))).client, "after.txt");
    await fakeRecovery(stubOf(id));
    await runInDurableObject(stubOf(id), (instance: VolumeObject) => {
      instance.rollbackRestartMs = 10;
    });
    await stubOf(id).beginRollback({ kind: "bookmark", bookmark: then });
    await vi.waitFor(async () => {
      expect(await names(stubOf(id))).toEqual(["before.txt"]);
    });
  });

  it("opens no Session while it can't tell whether the Volume went back", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const { id, stub } = fresh();
    await env.CHUNKS.put(markerKey(id), "{}");
    const client = await connect({}, (request) => {
      const headers = new Headers(request.headers);
      setSessionHeaders(headers, { name: TEST_PRINCIPAL }, { label: "Rollback" }, false);
      return stub.fetch(new Request(request, { headers }));
    });
    void client.call({ case: "hello", value: { protocolVersion: 1, machine: "laptop" } });
    expect(await client.closed).toBe(1011);
  });
});

describe("a Rollback's second step", () => {
  /** Runs `body` in a new Volume's storage. */
  function inStorage<T>(body: (storage: DurableObjectStorage) => T): Promise<T> {
    return runInDurableObject(fresh().stub, (_, { storage }) => body(storage));
  }

  it("does nothing to storage that hasn't gone back, and runs once", async () => {
    await inStorage((storage) => {
      const marker = newMarker(storage.sql, "a", 1n);
      noteAttempt(storage.sql, "a");
      expect(finishRollback(storage, marker, 1n)).toBe(false);
      expect(finishedAs(storage.sql, "a")).toBeNull();
      noteAttempt(storage.sql, "before");
      expect(finishRollback(storage, marker, 1n)).toBe(true);
      const value = finishedAs(storage.sql, "a");
      expect(value).toMatch(/^[0-9a-f]{32}$/);
      expect(finishRollback(storage, marker, 1n)).toBe(false);
      expect(finishedAs(storage.sql, "a")).toBe(value);
    });
  });

  it("keeps the Volume key's newer wrapping, from a rotation since", async () => {
    await inStorage((storage) => {
      const { sql } = storage;
      sql.exec("INSERT INTO volume_key (only, key_id, wrapped, master_id, created_ns) VALUES (1, 'k', x'02', 'new', 5)");
      const marker = newMarker(sql, "a", 1n);
      sql.exec("UPDATE volume_key SET wrapped = x'01', master_id = 'old'");
      finishRollback(storage, marker, 1n);
      expect(sql.exec("SELECT hex(wrapped) AS wrapped, master_id FROM volume_key").one()).toEqual({ wrapped: "02", master_id: "new" });
    });
  });

  it("stops what the restored storage was deleting", async () => {
    await inStorage((storage) => {
      const { sql } = storage;
      sql.exec("INSERT INTO chunks (hash, len, first_seen, encrypted, state) VALUES (x'01', 1, 1, 1, ?)", ChunkState.DELETING);
      sql.exec("INSERT INTO sweeping (name) VALUES ('n')");
      finishRollback(storage, newMarker(sql, "a", 1n), 1n);
      expect(sql.exec("SELECT state FROM chunks").one().state).toBe(ChunkState.CONDEMNED);
      expect(sql.exec("SELECT name FROM sweeping").toArray()).toEqual([]);
    });
  });
});

describe("a Rollback's marker", () => {
  it("is read back as written, and holds deletion for the undo's 30 days and the margin", async () => {
    const now = 1_000_000_000_000n;
    const row = { wrapped: "0102", created: "1766000000000000001" };
    const marker = {
      attempt: "a",
      keepUntil: now + GRACE_NS + MARGIN_NS,
      carried: {
        volumeKey: { ...row, keyId: "k", masterId: "m" },
        deviceKeys: [{ ...row, device: "d", volumeKeyId: "k" }],
        revokedGrants: [{ grant: "g", until: 5 }],
      },
    };
    await writeMarker(env.CHUNKS, "marker-test", marker);
    expect(await readMarker(env.CHUNKS, "marker-test")).toEqual(marker);
    expect(await readMarker(env.CHUNKS, "marker-none")).toBeNull();
    expect([holds(null, now), holds(marker, marker.keepUntil - 1n), holds(marker, marker.keepUntil)]).toEqual([false, true, false]);
  });

  it.each([
    { name: "no rows", text: '{"attempt": "a", "keepUntil": "1"}' },
    { name: "a key that isn't hex", text: '{"attempt": "a", "keepUntil": "1", "carried": {"volumeKey": {"keyId": "k", "wrapped": "zz", "masterId": "m", "created": "1"}, "deviceKeys": [], "revokedGrants": []}}' },
    { name: "a malformed Device", text: '{"attempt": "a", "keepUntil": "1", "carried": {"volumeKey": null, "deviceKeys": [{}], "revokedGrants": []}}' },
  ])("is refused with $name", async ({ text }) => {
    await env.CHUNKS.put(markerKey("marker-bad"), text);
    await expect(readMarker(env.CHUNKS, "marker-bad")).rejects.toThrow("malformed");
  });
});
