import { create, toBinary } from "@bufbuild/protobuf";
import { env } from "cloudflare:workers";
import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ClientMessageSchema, Code, Disposition, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import type { Principal } from "../src/auth";
import { setSessionHeaders } from "../src/mcp/session";
import { EXPIRED_CLOSE, MAX_RESUME_HANDLES, RESUME_SECRET_BYTES, SESSION_GRACE_MS, TUNNEL_CLEAR_MS, type VolumeObject } from "../src/volume/object";
import { RUN_INTERVAL_NS } from "../src/volume/gc";
import { runAlarm } from "./alarm";
import { TEST_PRINCIPAL, connect, type Call, type TestClient } from "./client";

/** A dropped Session keeps its Handles for a grace, and its client can resume it (ADR 0040). */

afterEach(() => {
  vi.useRealTimers();
});

interface Volume {
  readonly stub: DurableObjectStub<VolumeObject>;
  /** Opens a WebSocket to the Volume, as `principal`, or the tests' Principal. */
  connect(principal?: Principal, tool?: boolean): Promise<TestClient>;
}

/** A Volume of the test's own, so no other test's Sessions or alarms are in it. */
function volume(): Volume {
  const id = `grace-${crypto.randomUUID()}`;
  const stub = env.VOLUMES.get(env.VOLUMES.idFromName(id));
  return {
    stub,
    connect: (principal = { name: TEST_PRINCIPAL }, tool = false) =>
      connect({}, (request) => {
        const headers = new Headers(request.headers);
        setSessionHeaders(headers, principal, { label: "Grace" }, tool);
        return stub.fetch(new Request(request, { headers }));
      }),
  };
}

interface Started {
  readonly client: TestClient;
  readonly session: string;
  readonly secret: Uint8Array;
  readonly resumed: boolean;
}

interface Resume {
  readonly session: string;
  readonly secret: Uint8Array;
  readonly handles?: readonly bigint[];
}

function helloWith(resume?: Resume, deviceId = ""): Call {
  return {
    case: "hello",
    value: {
      protocolVersion: 1,
      machine: "laptop",
      deviceId,
      ...(resume === undefined ? {} : { resume: { session: resume.session, secret: resume.secret, handles: [...(resume.handles ?? [])] } }),
    },
  };
}

/** Opens a Session on `v`, resuming `resume` if it's given. */
async function start(v: Volume, resume?: Resume, opts: { principal?: Principal; deviceId?: string } = {}): Promise<Started> {
  // A Hello names a Device only for a sign-in tied to it.
  const principal = opts.deviceId === undefined ? opts.principal : { ...(opts.principal ?? { name: TEST_PRINCIPAL }), device: opts.deviceId };
  const client = await v.connect(principal);
  const reply = await client.call(helloWith(resume, opts.deviceId));
  if (reply.result.case !== "hello") {
    throw new Error(`expected a HelloResult, got ${JSON.stringify(reply.result.value)}`);
  }
  const { session, resumeSecret, resumed } = reply.result.value;
  return { client, session, secret: resumeSecret, resumed };
}

function codeOf(reply: Reply): Code | "ok" {
  return reply.result.case === "error" ? reply.result.value.code : "ok";
}

interface Opened {
  readonly id: bigint;
  readonly handle: bigint;
}

/** Opens `name` in the root, creating it if need be, for writing and deleting, sharing reads only, as Office opens a document. */
async function openDoc(client: TestClient, name: string): Promise<Opened> {
  const reply = await client.call({
    case: "open",
    value: { path: [name], disposition: Disposition.OPEN_IF, access: { read: true, write: true, delete: true }, share: { read: true } },
  });
  if (reply.result.case !== "open") {
    throw new Error(`opening ${name}: ${JSON.stringify(reply.result.value)}`);
  }
  return { id: reply.result.value.entry?.id ?? 0n, handle: reply.result.value.handle };
}

interface Row {
  readonly connected: number;
  readonly graceUntil: number | null;
}

/** Session `session`'s row, or `null` if it has ended. */
function row(v: Volume, session: string): Promise<Row | null> {
  return runInDurableObject(v.stub, (_, state) => {
    const r = state.storage.sql
      .exec<{ connected: number; grace_until: number | null }>("SELECT connected, grace_until FROM sessions WHERE session = ?", session)
      .toArray()[0];
    return r === undefined ? null : { connected: r.connected, graceUntil: r.grace_until };
  });
}

/** How many Handles Session `session` holds. */
function handleCount(v: Volume, session: string): Promise<number> {
  return runInDurableObject(v.stub, (_, state) =>
    state.storage.sql.exec<{ n: number }>("SELECT COUNT(*) AS n FROM handles WHERE session = ?", session).one().n,
  );
}

function alarm(v: Volume): Promise<number | null> {
  return runInDurableObject(v.stub, (_, state) => state.storage.getAlarm());
}

/** Waits for Session `session` to be in its grace, once its WebSocket's close has reached the object. */
async function inGrace(v: Volume, session: string): Promise<Row> {
  let found: Row | null = null;
  await vi.waitFor(async () => {
    found = await row(v, session);
    expect(found?.connected).toBe(0);
  });
  // Set by the wait above.
  return found as unknown as Row;
}

/** What another Session may do to file `name`, which a Session holds open for writing. */
async function tries(other: TestClient, name: string): Promise<Record<string, Code | "ok">> {
  const spare = `spare-${crypto.randomUUID()}`;
  // So renaming it onto the file is a real test.
  expect(codeOf(await other.call({ case: "open", value: { path: [spare], disposition: Disposition.OPEN_IF, posix: true } }))).toBe("ok");
  return {
    write: codeOf(await other.call({ case: "open", value: { path: [name], disposition: Disposition.OPEN, access: { write: true }, share: { read: true, write: true, delete: true } } })),
    unlink: codeOf(await other.call({ case: "unlink", value: { folder: 1n, name } })),
    renameOnto: codeOf(await other.call({ case: "posixRename", value: { folder: 1n, name: spare, toFolder: 1n, toName: name } })),
  };
}

describe("a dropped Session", () => {
  it("keeps its Handles through its grace, refusing other Sessions as if it were connected", async () => {
    const v = volume();
    const a = await start(v);
    const b = await start(v);
    await openDoc(a.client, "connected.docx");
    await openDoc(a.client, "dropped.docx");
    const whileConnected = await tries(b.client, "connected.docx");
    const before = Date.now();
    a.client.drop();
    const grace = await inGrace(v, a.session);
    expect(grace.graceUntil).toBeGreaterThanOrEqual(before + SESSION_GRACE_MS);
    expect(await alarm(v)).toBe(grace.graceUntil);
    expect(await handleCount(v, a.session)).toBe(2);
    const refused = { write: Code.SHARING_VIOLATION, unlink: Code.SHARING_VIOLATION, renameOnto: Code.SHARING_VIOLATION };
    expect(whileConnected).toEqual(refused);
    expect(await tries(b.client, "dropped.docx")).toEqual(refused);
    b.client.close();
  });

  it("is ended by the alarm at the end of its grace, releasing its Handles and pushing what that changed", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const v = volume();
    const a = await start(v);
    const b = await start(v);
    const doc = await openDoc(a.client, "doc.docx");
    // Waiting for its last Handle to go.
    expect(codeOf(await a.client.call({ case: "setDelete", value: { id: doc.id, handle: doc.handle, deletePending: true } }))).toBe("ok");
    a.client.drop();
    const grace = await inGrace(v, a.session);
    // Only what the alarm pushes counts: the open and the setDelete pushed the file too.
    const pushedBefore = b.client.pushed.length;
    vi.setSystemTime((grace.graceUntil ?? 0) + 1);
    expect(await runAlarm(v.stub)).toBe(true);
    expect(await row(v, a.session)).toBeNull();
    expect(await handleCount(v, a.session)).toBe(0);
    expect(codeOf(await b.client.call({ case: "lookup", value: { path: ["doc.docx"] } }))).toBe(Code.NOT_FOUND);
    expect(b.client.pushed.slice(pushedBefore).map((c) => c.id)).toContain(doc.id);
    // The next is only to clear the record of the name it left.
    expect(await alarm(v)).toBeGreaterThan(Date.now() + SESSION_GRACE_MS);
    b.client.close();
  });

  it("without Handles ends at once, costing no alarm", async () => {
    const v = volume();
    const a = await start(v);
    a.client.drop();
    await vi.waitFor(async () => {
      expect(await row(v, a.session)).toBeNull();
    });
    expect(await alarm(v)).toBeNull();
  });

  it("of a tool call ends at once (ADR 0035)", async () => {
    const v = volume();
    const client = await v.connect({ name: TEST_PRINCIPAL }, true);
    const reply = await client.call(helloWith());
    if (reply.result.case !== "hello") {
      throw new Error("no HelloResult");
    }
    expect(reply.result.value.resumeSecret).toHaveLength(0);
    const { session } = reply.result.value;
    await openDoc(client, "tool.txt");
    client.drop();
    await vi.waitFor(async () => {
      expect(await row(v, session)).toBeNull();
    });
  });
});

describe("a Session that ends at once, Handles and all", () => {
  it("is one whose client closed it with 1000, as at unmount", async () => {
    const v = volume();
    const a = await start(v);
    await openDoc(a.client, "doc.docx");
    a.client.close();
    await vi.waitFor(async () => {
      expect(await row(v, a.session)).toBeNull();
    });
    expect(await alarm(v)).toBeNull();
  });

  it("is one closed with 4401, as its sign-in has ended (ADR 0041)", async () => {
    const v = volume();
    const a = await start(v, undefined, { principal: { name: TEST_PRINCIPAL, expires: Date.now() + 60_000 } });
    await openDoc(a.client, "doc.docx");
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() + 120_000 });
    // Never answered: the object closes the WebSocket instead.
    void a.client.call({ case: "lookup", value: { path: ["doc.docx"] } });
    expect(await a.client.closed).toBe(EXPIRED_CLOSE);
    expect(await row(v, a.session)).toBeNull();
  });

  it("is one whose client closed it with 4401", async () => {
    const v = volume();
    const a = await start(v);
    await openDoc(a.client, "doc.docx");
    a.client.closeWith(EXPIRED_CLOSE);
    await vi.waitFor(async () => {
      expect(await row(v, a.session)).toBeNull();
    });
    expect(await alarm(v)).toBeNull();
  });

  it("is one whose sign-in was revoked", async () => {
    const v = volume();
    const a = await start(v, undefined, { principal: { name: TEST_PRINCIPAL, grant: "grant-revoked" } });
    await openDoc(a.client, "doc.docx");
    expect(await v.stub.closeSessions(["grant-revoked"])).toBe(1);
    expect(await a.client.closed).toBe(1008);
    expect(await row(v, a.session)).toBeNull();
  });
});

describe("resuming a Session", () => {
  it("keeps its ID and the Handles listed, and releases the others, removing a file waiting for them", async () => {
    const v = volume();
    const a = await start(v);
    const b = await start(v);
    const kept = await openDoc(a.client, "kept.docx");
    const closed = await openDoc(a.client, "closed.docx");
    expect(codeOf(await a.client.call({ case: "setDelete", value: { id: closed.id, handle: closed.handle, deletePending: true } }))).toBe("ok");
    a.client.drop();
    await inGrace(v, a.session);
    const pushedBefore = b.client.pushed.length;

    const again = await start(v, { session: a.session, secret: a.secret, handles: [kept.handle] });
    expect(again.resumed).toBe(true);
    expect(again.session).toBe(a.session);
    expect(await row(v, a.session)).toEqual({ connected: 1, graceUntil: null });
    expect(await handleCount(v, a.session)).toBe(1);
    expect(codeOf(await b.client.call({ case: "lookup", value: { path: ["closed.docx"] } }))).toBe(Code.NOT_FOUND);
    expect(b.client.pushed.slice(pushedBefore).map((c) => c.id)).toContain(closed.id);
    // Its kept Handle is still its own, and still the file's writer.
    expect((await tries(b.client, "kept.docx")).write).toBe(Code.SHARING_VIOLATION);
    expect(codeOf(await again.client.call({ case: "release", value: { handle: kept.handle } }))).toBe("ok");
    // Nothing else needs the alarm but the name the removed file left.
    const next = await alarm(v);
    expect(next).toBeGreaterThan(Date.now() + SESSION_GRACE_MS);
    expect(next).toBeLessThanOrEqual(Date.now() + TUNNEL_CLEAR_MS);
    again.client.close();
    b.client.close();
  });

  it("gives a new secret, so once it's used, the one before can't resume it again", async () => {
    const v = volume();
    const a = await start(v);
    expect(a.secret).toHaveLength(RESUME_SECRET_BYTES);
    const doc = await openDoc(a.client, "doc.docx");
    a.client.drop();
    await inGrace(v, a.session);
    const again = await start(v, { session: a.session, secret: a.secret, handles: [doc.handle] });
    expect(again.resumed).toBe(true);
    expect(again.secret).toHaveLength(RESUME_SECRET_BYTES);
    expect(again.secret).not.toEqual(a.secret);
    again.client.drop();
    await inGrace(v, a.session);
    const third = await start(v, { session: a.session, secret: again.secret, handles: [doc.handle] });
    expect(third.resumed).toBe(true);
    third.client.drop();
    await inGrace(v, a.session);
    const stale = await start(v, { session: a.session, secret: a.secret, handles: [doc.handle] });
    expect(stale.resumed).toBe(false);
    stale.client.close();
  });

  it("can be tried again with the same secret if its HelloResult was lost", async () => {
    const v = volume();
    const a = await start(v);
    const doc = await openDoc(a.client, "doc.docx");
    a.client.drop();
    await inGrace(v, a.session);
    // Resumed, but the connection drops before its HelloResult arrives, so
    // the client still holds the secret it used.
    const lost = await start(v, { session: a.session, secret: a.secret, handles: [doc.handle] });
    expect(lost.resumed).toBe(true);
    lost.client.drop();
    await inGrace(v, a.session);
    const retry = await start(v, { session: a.session, secret: a.secret, handles: [doc.handle] });
    expect(retry.resumed).toBe(true);
    expect(retry.session).toBe(a.session);
    expect(await handleCount(v, a.session)).toBe(1);
    retry.client.close();
  });

  it("still forgets the secret it was resumed with if a renewal through the Worker comes before its first call", async () => {
    const v = volume();
    const a = await start(v);
    const doc = await openDoc(a.client, "doc.docx");
    a.client.drop();
    await inGrace(v, a.session);
    const resumed = await start(v, { session: a.session, secret: a.secret, handles: [doc.handle] });
    expect(resumed.resumed).toBe(true);
    // As the web app renews (ADR 0041), before the client's first message.
    expect(await v.stub.renewSession(a.session, { name: TEST_PRINCIPAL })).not.toBeNull();
    expect(codeOf(await resumed.client.call({ case: "lookup", value: { path: ["doc.docx"] } }))).toBe("ok");
    resumed.client.drop();
    await inGrace(v, a.session);
    const replay = await start(v, { session: a.session, secret: a.secret, handles: [doc.handle] });
    expect(replay.resumed).toBe(false);
    replay.client.close();
  });

  it("forgets the secret it was resumed with once its client makes a call with the new one", async () => {
    const v = volume();
    const a = await start(v);
    const doc = await openDoc(a.client, "doc.docx");
    a.client.drop();
    await inGrace(v, a.session);
    const resumed = await start(v, { session: a.session, secret: a.secret, handles: [doc.handle] });
    expect(resumed.resumed).toBe(true);
    // Its HelloResult arrived: the client calls on.
    expect(codeOf(await resumed.client.call({ case: "lookup", value: { path: ["doc.docx"] } }))).toBe("ok");
    resumed.client.drop();
    await inGrace(v, a.session);
    const replay = await start(v, { session: a.session, secret: a.secret, handles: [doc.handle] });
    expect(replay.resumed).toBe(false);
    replay.client.close();
    const again = await start(v, { session: a.session, secret: resumed.secret, handles: [doc.handle] });
    expect(again.resumed).toBe(true);
    again.client.close();
  });

  it("is allowed with another Grant of the same Principal, as after a sign-in again", async () => {
    const v = volume();
    const a = await start(v, undefined, { principal: { name: TEST_PRINCIPAL, grant: "grant-old" } });
    const doc = await openDoc(a.client, "doc.docx");
    a.client.drop();
    await inGrace(v, a.session);
    const again = await start(v, { session: a.session, secret: a.secret, handles: [doc.handle] }, { principal: { name: TEST_PRINCIPAL, grant: "grant-new" } });
    expect(again.resumed).toBe(true);
    // The new Grant is the one whose revocation closes it.
    expect(await v.stub.closeSessions(["grant-old"])).toBe(0);
    expect(await v.stub.closeSessions(["grant-new"])).toBe(1);
  });

  type Spoil = "secret" | "principal" | "session" | "grace" | "device";
  it.each<{ name: string; spoil: Spoil }>([
    { name: "a wrong secret", spoil: "secret" },
    { name: "another Principal", spoil: "principal" },
    { name: "an unknown Session", spoil: "session" },
    { name: "a Session past its grace", spoil: "grace" },
    { name: "another Device", spoil: "device" },
  ])("starts a new Session instead, for $name, leaving the old one its grace", async ({ spoil }) => {
    const v = volume();
    const device = "0".repeat(32);
    const a = await start(v, undefined, { deviceId: device });
    const doc = await openDoc(a.client, "doc.docx");
    a.client.drop();
    const grace = await inGrace(v, a.session);
    if (spoil === "grace") {
      vi.useFakeTimers({ toFake: ["Date"], now: (grace.graceUntil ?? 0) + 1 });
    }
    const secret = spoil === "secret" ? new Uint8Array(RESUME_SECRET_BYTES) : a.secret;
    const session = spoil === "session" ? crypto.randomUUID() : a.session;
    const principal = { name: spoil === "principal" ? "someone@example.com" : TEST_PRINCIPAL };
    const deviceId = spoil === "device" ? "1".repeat(32) : device;
    const again = await start(v, { session, secret, handles: [doc.handle] }, { principal, deviceId });
    expect(again.resumed).toBe(false);
    expect(again.session).not.toBe(a.session);
    expect(await row(v, a.session)).toEqual(grace);
    expect(await handleCount(v, a.session)).toBe(1);
    again.client.close();
  });

  it("detaches and closes a WebSocket the object still thinks open, whose close then doesn't end it", async () => {
    const v = volume();
    const a = await start(v);
    const doc = await openDoc(a.client, "doc.docx");
    // The client has given up on its connection, which hasn't closed.
    const again = await start(v, { session: a.session, secret: a.secret, handles: [doc.handle] });
    expect(again.resumed).toBe(true);
    expect(await a.client.closed).toBe(1000);
    expect(await row(v, a.session)).toEqual({ connected: 1, graceUntil: null });
    expect(await handleCount(v, a.session)).toBe(1);
    expect(codeOf(await again.client.call({ case: "lookup", value: { path: ["doc.docx"] } }))).toBe("ok");
    again.client.close();
  });

  it.each([
    { name: "is refused once the Session has been resumed", resumes: true, want: "gone" },
    // Which is why the web app resumes even without a Handle (ADR 0050).
    { name: "takes effect if it hasn't", resumes: false, want: "ok" },
  ] as const)("a call left on the old connection $name", async ({ resumes, want }) => {
    const v = volume();
    // Without a Handle, as an upload's Session is while it creates a file.
    const a = await start(v);
    const old = await runInDurableObject(v.stub, (_, state) => state.getWebSockets());
    const again = await start(v, resumes ? { session: a.session, secret: a.secret } : undefined);
    expect(again.resumed).toBe(resumes);
    const late = create(ClientMessageSchema, { id: 9n, call: { case: "createFile", value: { path: ["late.txt"] } } });
    await runInDurableObject(v.stub, async (instance) => {
      for (const ws of old) {
        // The refusal can't be sent on a connection the resume closed.
        await instance.webSocketMessage(ws, toBinary(ClientMessageSchema, late).slice().buffer).catch(() => undefined);
      }
    });
    const found = codeOf(await again.client.call({ case: "lookup", value: { path: ["late.txt"] } }));
    expect(found).toBe(want === "gone" ? Code.NOT_FOUND : "ok");
    again.client.close();
    a.client.close();
  });

  it("refuses a resume listing too many Handles", async () => {
    const v = volume();
    const client = await v.connect();
    const reply = await client.call(
      helloWith({ session: crypto.randomUUID(), secret: new Uint8Array(RESUME_SECRET_BYTES), handles: Array.from({ length: MAX_RESUME_HANDLES + 1 }, (_, i) => BigInt(i + 1)) }),
    );
    expect(codeOf(reply)).toBe(Code.INVALID_ARGUMENT);
    client.close();
  });
});

describe("the object starting", () => {
  it("gives a grace to the Sessions whose WebSocket has gone, and the alarm ends them after it", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const v = volume();
    const a = await start(v);
    await openDoc(a.client, "doc.docx");
    // Its WebSocket goes without a close reaching the object, as at a deploy.
    await runInDurableObject(v.stub, (_, state) => {
      state.storage.sql.exec("INSERT INTO sessions (session, principal, machine, connected) VALUES ('gone', 'p', 'm', 1)");
      state.storage.sql.exec("UPDATE handles SET session = 'gone' WHERE session = ?", a.session);
    });
    a.client.close();
    await vi.waitFor(async () => {
      expect(await row(v, a.session)).toBeNull();
    });
    await evictDurableObject(v.stub);
    const grace = await row(v, "gone");
    expect(grace?.connected).toBe(0);
    expect(await alarm(v)).toBe(grace?.graceUntil);
    vi.setSystemTime((grace?.graceUntil ?? 0) + 1);
    expect(await runAlarm(v.stub)).toBe(true);
    expect(await row(v, "gone")).toBeNull();
    expect(await handleCount(v, "gone")).toBe(0);
  });
});

describe("the alarm that clears the records of names left (#896)", () => {
  const MINUTE_MS = 60_000;

  /** The names the Volume has a record of a file leaving. */
  function left(v: Volume): Promise<string[]> {
    return runInDurableObject(v.stub, (_, state) =>
      state.storage.sql.exec<{ name: string }>("SELECT name_key AS name FROM tunnels ORDER BY left_ns").toArray().map((r) => r.name),
    );
  }

  /** Creates `name` in `v`, in its Session `s`, and deletes it. */
  async function leave(v: Volume, s: Started, name: string): Promise<void> {
    const doc = await openDoc(s.client, name);
    expect(codeOf(await s.client.call({ case: "release", value: { handle: doc.handle } }))).toBe("ok");
    expect(codeOf(await s.client.call({ case: "unlink", value: { folder: 1n, name } }))).toBe("ok");
    // The object pushes, and sets the alarm, after it replies.
    await vi.waitFor(async () => {
      expect(await alarm(v)).not.toBeNull();
    });
  }

  it("keeps each for an hour, clears them at most once an hour, and leaves none pending on a quiet Volume", async () => {
    const began = Date.now();
    vi.useFakeTimers({ toFake: ["Date"], now: began });
    const v = volume();
    const s = await start(v);
    await leave(v, s, "a");
    expect(await alarm(v)).toBe(began + 120 * MINUTE_MS);
    vi.setSystemTime(began + 30 * MINUTE_MS);
    await leave(v, s, "b");
    vi.setSystemTime(began + 90 * MINUTE_MS);
    await leave(v, s, "c");
    // Neither moved it.
    expect(await alarm(v)).toBe(began + 120 * MINUTE_MS);
    expect(await left(v)).toEqual(["A", "B", "C"]);

    vi.setSystemTime(began + 120 * MINUTE_MS);
    expect(await runAlarm(v.stub)).toBe(true);
    expect(await left(v)).toEqual(["C"]);
    expect(await alarm(v)).toBe(began + 210 * MINUTE_MS);
    // One for something else before then doesn't clear them, or move the next.
    vi.setSystemTime(began + 160 * MINUTE_MS);
    expect(await runAlarm(v.stub)).toBe(true);
    expect(await left(v)).toEqual(["C"]);
    expect(await alarm(v)).toBe(began + 210 * MINUTE_MS);
    vi.setSystemTime(began + 210 * MINUTE_MS);
    expect(await runAlarm(v.stub)).toBe(true);
    expect(await left(v)).toEqual([]);
    expect(await alarm(v)).toBeNull();

    // The next name left sets it again.
    await leave(v, s, "d");
    expect(await alarm(v)).toBe(began + 330 * MINUTE_MS);
    s.client.close();
  });

  it("is kept when a resume ends a grace that was due first", async () => {
    const began = Date.now();
    vi.useFakeTimers({ toFake: ["Date"], now: began });
    const v = volume();
    const s = await start(v);
    await leave(v, s, "a");
    const doc = await openDoc(s.client, "doc.docx");
    s.client.drop();
    const grace = await inGrace(v, s.session);
    await vi.waitFor(async () => {
      expect(await alarm(v)).toBe(grace.graceUntil);
    });
    const again = await start(v, { session: s.session, secret: s.secret, handles: [doc.handle] });
    expect(again.resumed).toBe(true);
    await vi.waitFor(async () => {
      expect(await alarm(v)).toBe(began + 120 * MINUTE_MS);
    });
    again.client.close();
  });

  it("is set as the object starts, for records left without one, by the age of the oldest", async () => {
    const MINUTE_NS = 60_000_000_000n;
    const v = volume();
    const now = Date.now();
    await runInDurableObject(v.stub, (_, state) => {
      const at = (minutes: bigint): string => (BigInt(now) * 1_000_000n - minutes * MINUTE_NS).toString();
      state.storage.sql.exec(
        `INSERT INTO tunnels (parent, name_key, lineage, left_ns, ino)
         VALUES (1, 'NEW', 7, CAST(? AS INTEGER), 7), (1, 'AGED', 8, CAST(? AS INTEGER), 8)`,
        at(5n),
        at(59n),
      );
    });
    expect(await alarm(v)).toBeNull();
    await evictDurableObject(v.stub);
    expect(await alarm(v)).toBe(now + 61 * MINUTE_MS);
  });

  it("clears records already past due soon after the object starts", async () => {
    const v = volume();
    await runInDurableObject(v.stub, (_, state) => {
      state.storage.sql.exec("INSERT INTO tunnels (parent, name_key, lineage, left_ns, ino) VALUES (1, 'OLD', 7, 1, 7)");
    });
    await evictDurableObject(v.stub);
    // The alarm goes off by itself.
    await vi.waitFor(async () => {
      expect(await left(v)).toEqual([]);
      expect(await alarm(v)).toBeNull();
    });
  });

  it("is tried again at the next name left, if setting it failed", async () => {
    const v = volume();
    const s = await start(v);
    const failed = await runInDurableObject(v.stub, (_, { storage }) => {
      vi.spyOn(storage, "setAlarm").mockRejectedValueOnce(new Error("no alarm"));
      return storage.getAlarm();
    });
    expect(failed).toBeNull();
    for (const name of ["a", "b"]) {
      const doc = await openDoc(s.client, name);
      expect(codeOf(await s.client.call({ case: "release", value: { handle: doc.handle } }))).toBe("ok");
      expect(codeOf(await s.client.call({ case: "unlink", value: { folder: 1n, name } }))).toBe("ok");
    }
    await vi.waitFor(async () => {
      expect(await alarm(v)).not.toBeNull();
    });
    s.client.close();
  });

  it("is set for a minute later if the clearing fails, rather than the alarm failing", async () => {
    const began = Date.now();
    vi.useFakeTimers({ toFake: ["Date"], now: began });
    const v = volume();
    const s = await start(v);
    await leave(v, s, "a");
    vi.setSystemTime(began + 120 * MINUTE_MS);
    const restore = await runInDurableObject(v.stub, (_, { storage: { sql } }) => {
      const exec = sql.exec.bind(sql);
      const spy = vi.spyOn(sql, "exec").mockImplementation((query: string, ...bindings: unknown[]) => {
        if (query.startsWith("DELETE FROM tunnels")) {
          throw new Error("no clearing");
        }
        return exec(query, ...bindings);
      });
      return () => { spy.mockRestore(); };
    });
    expect(await runAlarm(v.stub)).toBe(true);
    expect(await alarm(v)).toBe(began + 121 * MINUTE_MS);
    restore();
    vi.setSystemTime(began + 121 * MINUTE_MS);
    expect(await runAlarm(v.stub)).toBe(true);
    expect(await left(v)).toEqual([]);
    expect(await alarm(v)).toBeNull();
    s.client.close();
  });
});

describe("the alarm, shared with garbage collection", () => {
  /** Has the Volume's next call start a garbage collection run, its first batch a second away. */
  async function startRun(v: Volume): Promise<void> {
    await runInDurableObject(v.stub, (_, state) => {
      state.storage.sql.exec("UPDATE gc SET finished_ns = CAST(? AS INTEGER)", (BigInt(Date.now()) * 1_000_000n - RUN_INTERVAL_NS - 1n).toString());
    });
    await v.stub.download(1);
  }

  function running(v: Volume): Promise<boolean> {
    return runInDurableObject(v.stub, (_, state) => state.storage.sql.exec<{ started: number | null }>("SELECT started_ns AS started FROM gc").one().started !== null);
  }

  it("ends a grace due before a run's batch, then runs the run", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const v = volume();
    await runInDurableObject(v.stub, (instance) => {
      instance.graceMs = 900; // Before the run's first batch, a second away.
    });
    const a = await start(v);
    await openDoc(a.client, "doc.docx");
    a.client.drop();
    const grace = await inGrace(v, a.session);
    await startRun(v);
    expect(await running(v)).toBe(true);
    expect(await alarm(v)).toBe(grace.graceUntil);
    vi.setSystemTime((grace.graceUntil ?? 0) + 1);
    // The grace, then the run's batches. The alarm can also go off by itself,
    // as it's on the real clock, and then there's none to run for a moment.
    await vi.waitFor(async () => {
      await runAlarm(v.stub);
      expect(await running(v)).toBe(false);
    });
    expect(await row(v, a.session)).toBeNull();
  });

  it("keeps an alarm that's due but hasn't gone off, rather than move it to a later grace's end", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const v = volume();
    const a = await start(v);
    const b = await start(v);
    await openDoc(a.client, "a.docx");
    await openDoc(b.client, "b.docx");
    a.client.drop();
    const graceA = await inGrace(v, a.session);
    expect(await alarm(v)).toBe(graceA.graceUntil);
    // a's grace has ended, but the alarm hasn't gone off yet when b drops.
    vi.setSystemTime((graceA.graceUntil ?? 0) + 1);
    b.client.drop();
    const graceB = await inGrace(v, b.session);
    expect(await alarm(v)).toBe(graceA.graceUntil);
    expect(await runAlarm(v.stub)).toBe(true);
    expect(await row(v, a.session)).toBeNull();
    expect(await alarm(v)).toBe(graceB.graceUntil);
  });

  it("runs a run whose batch is due first, keeping the grace's alarm for after it", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const v = volume();
    await startRun(v);
    const runAt = await alarm(v);
    const a = await start(v);
    await openDoc(a.client, "doc.docx");
    a.client.drop();
    const grace = await inGrace(v, a.session);
    expect(await alarm(v)).toBe(runAt);
    while (await running(v)) {
      expect(await runAlarm(v.stub)).toBe(true);
    }
    expect(await row(v, a.session)).toEqual(grace);
    expect(await alarm(v)).toBe(grace.graceUntil);
    vi.setSystemTime((grace.graceUntil ?? 0) + 1);
    expect(await runAlarm(v.stub)).toBe(true);
    expect(await row(v, a.session)).toBeNull();
    expect(await alarm(v)).toBeNull();
  });
});
