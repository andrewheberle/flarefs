import { env } from "cloudflare:workers";
import { createExecutionContext, evictDurableObject, runInDurableObject, waitOnExecutionContext } from "cloudflare:test";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Disposition, type HelloResult, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { setSessionHeaders } from "../src/mcp/session";
import type { VolumeObject } from "../src/volume/object";
import { markerKey } from "../src/volume/rollback";
import worker from "../src/worker";
import { TEST_PRINCIPAL, connect, restoreObjectVolumes, setObjectVolumes, type TestClient } from "./client";
import { TEST_ADMIN_TOKEN } from "./token";

/**
 * Rollbacks that fail to begin, one after another (ADR 0027): A once its
 * marker is in R2, then B between its note and its marker. The storage never
 * goes back, so the object's next wake has nothing to finish.
 *
 * Each failure is faked at the one step it names, by {@link failRestore},
 * {@link failPut} and {@link failSync}. The rest is real, the restart included.
 */

type Stub = DurableObjectStub<VolumeObject>;

/** A new Volume's ID, which the object's own config lists: one it doesn't has its WebSockets closed at each wake (ADR 0041). */
function newVolume(): string {
  const id = `two-failed-${crypto.randomUUID()}`;
  setObjectVolumes([{ id, label: "Rollback", users: ["*", "svc:dev"] }]);
  return id;
}

const IncomingRequest = Request<unknown, IncomingRequestCfProperties>;

/** A new stub each time, as a restart breaks those from before it. */
function stubOf(id: string): Stub {
  return env.VOLUMES.get(env.VOLUMES.idFromName(id));
}

/** Asks the Worker's route for a Rollback, and expects it to say that it didn't begin, because of `why`. */
async function failToBegin(id: string, why: string): Promise<void> {
  const ctx = createExecutionContext();
  const request = new IncomingRequest(`https://flarefs.test/v1/admin/volumes/${id}/rollback`, {
    method: "POST",
    headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` },
    body: JSON.stringify({ bookmark: "then" }),
  });
  const environment = { ...env, FLAREFS_VOLUMES: [{ id, label: "Rollback", users: ["svc:dev"] }] };
  // The generated type has wrangler.jsonc's own Volumes as literals.
  const response = await worker.fetch(request, environment as unknown as Env, ctx);
  await waitOnExecutionContext(ctx);
  expect(response.status).toBe(502);
  expect(await response.json()).toEqual({ volume: id, error: expect.stringContaining(why) as unknown });
}

/** Has the running instance's `restoreOnRestart` fail, as for a bookmark the storage doesn't have. Any restart it's asked for fails the test. */
async function failRestore(id: string): Promise<void> {
  await runInDurableObject(stubOf(id), (instance: VolumeObject) => {
    instance.recovery = {
      bookmarkAt: () => Promise.reject(new Error("unused")),
      restoreOnRestart: () => Promise.reject(new Error("restore refused")),
      restart: () => Promise.reject(new Error("unused")),
    };
  });
}

/** Changes the bindings the running instance reads, until it restarts. */
async function rebind(id: string, bindings: Record<string, unknown>): Promise<void> {
  await runInDurableObject(stubOf(id), (instance: VolumeObject) => {
    Reflect.set(instance, "env", { ...env, ...bindings });
  });
}

/** Has the running instance's `put` to R2 do `put` instead. Its other calls to R2 are real. */
function replacePut(id: string, put: (key: string, value: string) => Promise<never>): Promise<void> {
  return rebind(id, { CHUNKS: { put, get: (key: string) => env.CHUNKS.get(key) } });
}

/** Has the running instance's `put` to R2 fail, after it has written the object if `lands`. */
function failPut(id: string, lands: boolean): Promise<void> {
  return replacePut(id, async (key, value) => {
    if (lands) {
      await env.CHUNKS.put(key, value);
    }
    throw new Error("R2 failed");
  });
}

/** Has the running instance's next `storage.sync` fail. The writes before it are kept. */
async function failSync(id: string): Promise<void> {
  await runInDurableObject(stubOf(id), (_, { storage }) => {
    vi.spyOn(storage, "sync").mockImplementationOnce(() => Promise.reject(new Error("sync failed")));
  });
}

/** Evicts the object, as when it's idle: its WebSockets hibernate. Checks that the next call gets another instance. */
async function restart(id: string): Promise<void> {
  await runInDurableObject(stubOf(id), (instance: VolumeObject) => {
    Reflect.set(instance, "testTag", true);
  });
  await evictDurableObject(stubOf(id));
  expect(await runInDurableObject(stubOf(id), (instance: VolumeObject) => Reflect.get(instance, "testTag") as unknown)).toBeUndefined();
}

async function hello(id: string): Promise<{ client: TestClient; result: HelloResult }> {
  const client = await connect({}, (request) => {
    const headers = new Headers(request.headers);
    setSessionHeaders(headers, { name: TEST_PRINCIPAL }, { label: "Rollback" }, false);
    return stubOf(id).fetch(new Request(request, { headers }));
  });
  const answered = client.call({ case: "hello", value: { protocolVersion: 1, machine: "laptop" } });
  const reply = await Promise.race([answered, client.closed]);
  if (typeof reply === "number" || reply.result.case !== "hello") {
    throw new Error(`no HelloResult: ${typeof reply === "number" ? `closed with ${String(reply)}` : String(reply.result.case)}`);
  }
  return { client, result: reply.result.value };
}

function open(client: TestClient, name: string): Promise<Reply> {
  return client.call({
    case: "open",
    value: { path: [name], disposition: Disposition.OPEN_IF, access: { read: true, write: true }, share: { read: true } },
  });
}

interface State {
  readonly incarnation: string;
  readonly sessions: unknown[];
  readonly handles: unknown[];
  readonly names: unknown[];
  readonly begun: string[];
  readonly finished: string | null;
}

function stateOf(id: string): Promise<State> {
  return runInDurableObject(stubOf(id), (_, { storage: { sql } }) => ({
    incarnation: sql.exec<{ v: string }>("SELECT hex(value) AS v FROM incarnation").one().v,
    sessions: sql.exec("SELECT session FROM sessions ORDER BY session").toArray(),
    handles: sql.exec("SELECT session, handle FROM handles ORDER BY handle").toArray(),
    names: sql.exec("SELECT name FROM dirents ORDER BY name").toArray(),
    begun: sql.exec<{ attempt: string }>("SELECT attempt FROM rollbacks_begun ORDER BY attempt").toArray().map((row) => row.attempt),
    finished: sql.exec<{ finished: string | null }>("SELECT finished FROM rollback").one().finished,
  }));
}

async function markerAttempt(id: string): Promise<string> {
  const stored = await env.CHUNKS.get(markerKey(id));
  if (stored === null) {
    throw new Error("the Volume has no marker");
  }
  return (await stored.json<{ attempt: string }>()).attempt;
}

/** A Volume with a Session that holds a Handle on `before.txt`. */
async function volume(): Promise<{ id: string; client: TestClient; result: HelloResult }> {
  const id = newVolume();
  const { client, result } = await hello(id);
  expect((await open(client, "before.txt")).result.case).toBe("open");
  return { id, client, result };
}

/** Rollback A: its note and its marker are written, then `restoreOnRestart` fails. */
async function failA(id: string): Promise<string> {
  await failRestore(id);
  await failToBegin(id, "restore refused");
  const a = await markerAttempt(id);
  expect(await stateOf(id)).toMatchObject({ begun: [a], finished: null });
  return a;
}

/** Expects the object's next wake to change nothing, and the Volume to serve its old Session and a new one. */
async function expectNothingFinished(id: string, client: TestClient, result: HelloResult): Promise<void> {
  const before = await stateOf(id);
  await restart(id);
  expect(await stateOf(id)).toEqual(before);
  const again = await hello(id); // Its Hello is what reads the marker.
  const after = await stateOf(id);
  expect.soft(after.finished, "the last Rollback to finish").toBeNull();
  expect.soft(after.begun, "the Rollbacks begun").toEqual(before.begun);
  expect.soft(after.incarnation, "the Incarnation").toBe(before.incarnation);
  expect.soft(again.result.incarnation, "the Incarnation a client is told").toEqual(result.incarnation);
  expect.soft(after.sessions, "the Sessions").toEqual(expect.arrayContaining(before.sessions));
  expect.soft(after.handles, "the Handles").toEqual(before.handles);
  expect.soft((await open(client, "old-session.txt")).result.case, "the old Session's open").toBe("open");
  expect.soft((await open(again.client, "new-session.txt")).result.case, "a new Session's open").toBe("open");
}

beforeEach(() => {
  vi.spyOn(console, "log").mockImplementation(() => undefined);
  vi.spyOn(console, "error").mockImplementation(() => undefined);
});

afterEach(() => {
  vi.restoreAllMocks();
  restoreObjectVolumes();
});

describe("after Rollbacks that failed to begin, the next wake finishes nothing", () => {
  it("when A's restore failed", async () => {
    const { id, client, result } = await volume();
    await failA(id);
    await expectNothingFinished(id, client, result);
  });

  it("when A's restore failed, then B's marker write, though the marker landed", async () => {
    const { id, client, result } = await volume();
    const a = await failA(id);
    await failPut(id, true);
    await failToBegin(id, "R2 failed");
    expect(await markerAttempt(id)).not.toBe(a);
    await expectNothingFinished(id, client, result);
  });

  it("when the first one's marker write failed", async () => {
    const { id, client, result } = await volume();
    await failPut(id, false);
    await failToBegin(id, "R2 failed");
    expect(await env.CHUNKS.head(markerKey(id))).toBeNull();
    await expectNothingFinished(id, client, result);
  });

  it("when A's restore failed, then B's marker write", async () => {
    const { id, client, result } = await volume();
    const a = await failA(id);
    await failPut(id, false);
    await failToBegin(id, "R2 failed");
    expect(await markerAttempt(id)).toBe(a);
    await expectNothingFinished(id, client, result);
  });

  it("when A's restore failed, then B's storage.sync", async () => {
    const { id, client, result } = await volume();
    const a = await failA(id);
    await failSync(id);
    await failToBegin(id, "sync failed");
    expect(await markerAttempt(id)).toBe(a);
    await expectNothingFinished(id, client, result);
  });

  it("when A's restore failed, then the object stopped before B's marker was written", async () => {
    const { id, result } = await volume();
    const a = await failA(id);
    const before = await stateOf(id);
    // The write is only held, so that the object stops during it.
    let writing = false;
    await replacePut(id, () => {
      writing = true;
      return new Promise<never>(() => undefined);
    });
    const b = stubOf(id).beginRollback({ kind: "bookmark", bookmark: "then" }).then(() => "began", () => "stopped");
    await vi.waitFor(() => {
      expect(writing).toBe(true);
    });
    await runInDurableObject(stubOf(id), (_, state) => {
      state.abort("a crash or a deploy");
    }).catch(() => undefined);
    expect(await b).toBe("stopped");
    expect(await markerAttempt(id)).toBe(a);
    // The old WebSocket closed, so its Session is in its grace, and keeps its Handle.
    expect(await stateOf(id)).toMatchObject({ sessions: before.sessions, handles: before.handles });
    const again = await hello(id);
    const after = await stateOf(id);
    expect.soft(after.finished).toBeNull();
    expect.soft(again.result.incarnation).toEqual(result.incarnation);
    expect.soft(after.sessions).toEqual(expect.arrayContaining(before.sessions));
    expect.soft(after.handles).toEqual(before.handles);
  });
});
