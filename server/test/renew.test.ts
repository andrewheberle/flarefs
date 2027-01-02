import { create as message, toBinary } from "@bufbuild/protobuf";
import { env } from "cloudflare:workers";
import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { ChangeKind, ClientMessageSchema, Code, Disposition, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { EXPIRED_CLOSE, MAX_CATCH_UP, type VolumeObject } from "../src/volume/object";
import { connect, hello, type Call, type TestClient } from "./client";
import { cliClient, oauthEnv, refresh, signInCli, standInForProvider, type Provider, type Tokens } from "./oidc";
import { send } from "./web";

/** The Volume the tests' Sessions open: dev, which Alice may use. */
const dev = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

/** An access token's lifetime, past which the tests move the clock. */
const HOUR_MS = 60 * 60 * 1000;

let provider: Provider;

beforeAll(async () => {
  provider = await standInForProvider();
});

afterEach(() => {
  vi.useRealTimers();
});

/** A Device of the test's own, so its Grant is too. */
function newDevice(): string {
  return crypto.randomUUID().replaceAll("-", "");
}

/** Alice's `flarefs login` tokens on `device`, and their client's ID, for refreshing them. */
async function signIn(device: string, email = "alice@example.com"): Promise<{ tokens: Tokens; clientId: string }> {
  const tokens = await signInCli(provider, device, { email });
  return { tokens, clientId: (await cliClient(device)).clientId };
}

/** The tokens a refresh of `tokens` gives. */
async function refreshed(clientId: string, tokens: Tokens): Promise<Tokens> {
  const response = await refresh(clientId, tokens.refresh_token);
  expect(response.status).toBe(200);
  return response.json<Tokens>();
}

/** Opens a Session on the dev Volume with `tokens`, through the Worker, as a client that renews. */
async function mount(tokens: Tokens, device: string, renews = true): Promise<TestClient> {
  const client = await connect({ Authorization: `Bearer ${tokens.access_token}` }, (request) => send(request, oauthEnv()));
  const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "renewing", deviceId: device, renewsSignIn: renews } });
  expect(reply.result.case).toBe("hello");
  return client;
}

/** A Session from the tests' Principal, whose sign-in never expires, to make changes. */
async function other(): Promise<TestClient> {
  const client = await connect();
  await client.call(hello("other"));
  return client;
}

function codeOf(reply: Reply): Code | "ok" {
  return reply.result.case === "error" ? reply.result.value.code : "ok";
}

/** Creates a file named `name` through `client`, open for read, write and delete, and returns its ID and Handle. */
async function create(client: TestClient, name: string): Promise<{ id: bigint; handle: bigint }> {
  const reply = await client.call({
    case: "open",
    value: { path: [name], disposition: Disposition.CREATE, access: { read: true, write: true, delete: true }, share: { read: true, write: true, delete: true } },
  });
  if (reply.result.case !== "open") {
    throw new Error(`creating ${name}: ${JSON.stringify(reply.result)}`);
  }
  return { id: reply.result.value.entry?.id ?? 0n, handle: reply.result.value.handle };
}

/** Moves the clock past the hour an access token lasts. */
function expire(): void {
  vi.setSystemTime(Date.now() + HOUR_MS + 1000);
}

/** The attachments of the dev Volume's WebSockets that have a Session. */
function attachments(): Promise<Record<string, unknown>[]> {
  return runInDurableObject(dev(), (_, state) =>
    state.getWebSockets().flatMap((ws) => {
      const a: unknown = ws.deserializeAttachment();
      return typeof a === "object" && a !== null && Reflect.get(a, "session") !== null ? [a as Record<string, unknown>] : [];
    }),
  );
}

/** Changes `device`'s Session's attachment in the dev Volume, as a test of what the Worker can't produce. */
function alter(device: string, change: Record<string, unknown>): Promise<void> {
  return runInDurableObject(dev(), (_, state) => {
    for (const ws of state.getWebSockets()) {
      const a: unknown = ws.deserializeAttachment();
      if (typeof a === "object" && a !== null && Reflect.get(a, "device") === device) {
        ws.serializeAttachment({ ...a, ...change });
      }
    }
  });
}

describe("renewing a Session's sign-in (ADR 0041)", () => {
  it("moves the expiry in place, keeping the Session and its Handles, and pushes what it withheld", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens, clientId } = await signIn(device);
    const a = await mount(tokens, device);
    const held = await create(a, `held-${device}`);
    const b = await other();
    expire();

    const made = await create(b, `made-${device}`);
    expect(a.pushed.some((c) => c.id === made.id)).toBe(false);
    const refused = await a.call({ case: "lookup", value: { path: [`made-${device}`] } });
    expect(refused.result).toMatchObject({ case: "error", value: { code: Code.SIGN_IN_EXPIRED } });
    const attachment = (await attachments()).find((x) => x.device === device);
    expect(attachment?.renews).toBe(true);
    expect(typeof attachment?.withheldSince).toBe("number");

    const renewed = await refreshed(clientId, tokens);
    const reply = await a.call({ case: "renew", value: { credential: renewed.access_token } });
    if (reply.result.case !== "renew") {
      throw new Error(`expected a RenewResult, got ${JSON.stringify(reply.result)}`);
    }
    expect(reply.result.value.cachesStale).toBe(false);
    expect(Number(reply.result.value.expiresMs)).toBeGreaterThan(Date.now());
    expect(reply.result.value.usage).toBeDefined();
    // Pushed before the reply.
    expect(a.pushed).toContainEqual(expect.objectContaining({ id: made.id, kind: ChangeKind.CREATED }));
    // The Handle from before the expiry still works.
    expect(codeOf(await a.call({ case: "release", value: { handle: held.handle } }))).toBe("ok");
    a.close();
    b.close();
  });

  it("withholds pushes across the object's hibernation, and catches up after it", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens, clientId } = await signIn(device);
    const a = await mount(tokens, device);
    const b = await other();
    expire();
    const made = await create(b, `hibernated-${device}`);
    await evictDurableObject(dev());
    const reply = await a.call({ case: "renew", value: { credential: (await refreshed(clientId, tokens)).access_token } });
    expect(reply.result).toMatchObject({ case: "renew", value: { cachesStale: false } });
    expect(a.pushed).toContainEqual(expect.objectContaining({ id: made.id, kind: ChangeKind.CREATED }));
    a.close();
    b.close();
  });

  it("answers a call sent just behind a Renew, without waiting for its reply, as renewed", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens, clientId } = await signIn(device);
    const a = await mount(tokens, device);
    expire();
    const renewed = await refreshed(clientId, tokens);
    const [renew, lookup] = await Promise.all([
      a.call({ case: "renew", value: { credential: renewed.access_token } }),
      a.call({ case: "lookup", value: { path: [] } }),
    ]);
    expect(renew.result.case).toBe("renew");
    expect(lookup.result.case).toBe("lookup");
    a.close();
  });

  it("refuses an expired Session's calls without applying them, and keeps it open", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens } = await signIn(device);
    const a = await mount(tokens, device);
    expire();
    const name = `refused-${device}`;
    const opened = await a.call({ case: "open", value: { path: [name], disposition: Disposition.CREATE, access: { read: true, write: true } } });
    expect(opened.result).toMatchObject({ case: "error", value: { code: Code.SIGN_IN_EXPIRED } });
    const b = await other();
    expect(codeOf(await b.call({ case: "lookup", value: { path: [name] } }))).toBe(Code.NOT_FOUND);
    // Still open a while later.
    vi.setSystemTime(Date.now() + 24 * HOUR_MS);
    expect(codeOf(await a.call({ case: "lookup", value: { path: [] } }))).toBe(Code.SIGN_IN_EXPIRED);
    expect(await attachments()).toContainEqual(expect.objectContaining({ device }));
    a.close();
    b.close();
  });

  it.each([
    { name: "a token that isn't valid", credential: () => Promise.resolve("not-a-token"), change: {} },
    { name: "another Principal's token", credential: async () => (await signIn(newDevice(), "bob@example.com")).tokens.access_token, change: {} },
    { name: "another Device's token", credential: async () => (await signIn(newDevice())).tokens.access_token, change: {} },
    { name: "a token for another Grant", credential: null, change: { grant: "another-grant" } },
  ])("refuses $name, closing with 4401 and releasing the Handles at once", async ({ credential, change }) => {
    const device = newDevice();
    const { tokens, clientId } = await signIn(device);
    const a = await mount(tokens, device);
    const name = `pending-${device}`;
    const file = await create(a, name);
    // Delete pending, so it goes with the Session's last Handle on it.
    expect(codeOf(await a.call({ case: "setDelete", value: { id: file.id, handle: file.handle, deletePending: true } }))).toBe("ok");
    const b = await other();
    await alter(device, change);
    const offered = credential === null ? (await refreshed(clientId, tokens)).access_token : await credential();
    void a.call({ case: "renew", value: { credential: offered } });
    expect(await a.closed).toBe(EXPIRED_CLOSE);
    await vi.waitFor(() => {
      expect(b.pushed).toContainEqual(expect.objectContaining({ id: file.id }));
    });
    expect(codeOf(await b.call({ case: "lookup", value: { path: [name] } }))).toBe(Code.NOT_FOUND);
    expect(await attachments()).not.toContainEqual(expect.objectContaining({ device }));
    b.close();
  });

  it("answers an expired Session's Release, so a file it closes isn't left locked", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens } = await signIn(device);
    const a = await mount(tokens, device);
    const name = `released-${device}`;
    const held = await create(a, name);
    const b = await other();
    expire();

    expect(codeOf(await a.call({ case: "release", value: { handle: held.handle } }))).toBe("ok");
    // Released: another Session may now open it for writing (ADR 0043).
    const opened = await b.call({
      case: "open",
      value: { path: [name], disposition: Disposition.OPEN_IF, access: { read: true, write: true }, share: { read: true, write: true, delete: true } },
    });
    expect(codeOf(opened)).toBe("ok");
    // Other calls are still refused until it renews.
    expect(codeOf(await a.call({ case: "lookup", value: { path: [name] } }))).toBe(Code.SIGN_IN_EXPIRED);
    a.close();
    b.close();
  });

  it("refuses a token whose Grant the Volume has recorded as revoked", async () => {
    const device = newDevice();
    const { tokens, clientId } = await signIn(device);
    const a = await mount(tokens, device);
    const [attachment] = (await attachments()).filter((x) => x.device === device);
    await runInDurableObject(dev(), (_, state) => {
      state.storage.sql.exec("INSERT INTO revoked_grants (grant_key, until_ms) VALUES (?, ?)", String(attachment?.grant), Date.now() + HOUR_MS);
    });
    void a.call({ case: "renew", value: { credential: (await refreshed(clientId, tokens)).access_token } });
    expect(await a.closed).toBe(EXPIRED_CLOSE);
  });

  it("sets caches_stale, pushing nothing, when the changes log no longer reaches back", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens, clientId } = await signIn(device);
    const a = await mount(tokens, device);
    const b = await other();
    expire();
    const made = await create(b, `trimmed-${device}`);
    await runInDurableObject(dev(), (_, state) => {
      state.storage.sql.exec("DELETE FROM changes");
    });
    const reply = await a.call({ case: "renew", value: { credential: (await refreshed(clientId, tokens)).access_token } });
    expect(reply.result).toMatchObject({ case: "renew", value: { cachesStale: true } });
    expect(a.pushed.some((c) => c.id === made.id)).toBe(false);
    a.close();
    b.close();
  });

  it("catches up when trimming had emptied the changes log before the Session expired", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens, clientId } = await signIn(device);
    const a = await mount(tokens, device);
    const b = await other();
    await create(b, `before-trim-${device}`);
    await runInDurableObject(dev(), (_, state) => {
      state.storage.sql.exec("DELETE FROM changes");
    });
    expire();
    const made = await create(b, `after-trim-${device}`);
    const reply = await a.call({ case: "renew", value: { credential: (await refreshed(clientId, tokens)).access_token } });
    expect(reply.result).toMatchObject({ case: "renew", value: { cachesStale: false } });
    expect(a.pushed).toContainEqual(expect.objectContaining({ id: made.id, kind: ChangeKind.CREATED }));
    a.close();
    b.close();
  });

  it(`sets caches_stale, pushing nothing, past ${String(MAX_CATCH_UP)} withheld changes`, async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens, clientId } = await signIn(device);
    const a = await mount(tokens, device);
    const b = await other();
    expire();
    await create(b, `first-${device}`);
    // As if MAX_CATCH_UP more changes had come since.
    await runInDurableObject(dev(), (_, state) => {
      state.storage.sql.exec("UPDATE sqlite_sequence SET seq = seq + ? WHERE name = 'changes'", MAX_CATCH_UP);
    });
    const made = await create(b, `last-${device}`);
    const reply = await a.call({ case: "renew", value: { credential: (await refreshed(clientId, tokens)).access_token } });
    expect(reply.result).toMatchObject({ case: "renew", value: { cachesStale: true } });
    expect(a.pushed.some((c) => c.id === made.id)).toBe(false);
    a.close();
    b.close();
  });

  it("withholds from the earliest change when ending another expired Session pushes first", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens, clientId } = await signIn(device);
    const a = await mount(tokens, device);
    const legacy = newDevice();
    const b = await mount((await signIn(legacy)).tokens, legacy, false);
    const pending = await create(b, `pending-${legacy}`);
    expect(codeOf(await b.call({ case: "setDelete", value: { id: pending.id, handle: pending.handle, deletePending: true } }))).toBe("ok");
    const c = await other();
    expire();

    // C's create is pushed, and ending B, which doesn't renew, first
    // removes its Delete pending file in a push nested inside that one.
    const made = await create(c, `made-${device}`);
    expect(await b.closed).toBe(EXPIRED_CLOSE);

    const renewed = await refreshed(clientId, tokens);
    const reply = await a.call({ case: "renew", value: { credential: renewed.access_token } });
    if (reply.result.case !== "renew") {
      throw new Error(`expected a RenewResult, got ${JSON.stringify(reply.result)}`);
    }
    expect(reply.result.value.cachesStale).toBe(false);
    expect(a.pushed).toContainEqual(expect.objectContaining({ id: made.id, kind: ChangeKind.CREATED }));
    a.close();
    c.close();
  });

  it("refuses a credential that expired while it was being checked, catching up nothing", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens } = await signIn(device);
    const a = await mount(tokens, device);
    const b = await other();
    expire();
    const made = await create(b, `made-${device}`);
    const attachment = (await attachments()).find((x) => x.device === device);
    // As the check of a credential read just before its expiry returns it:
    // for this Session's Principal, Grant and Device, but expired.
    const answer = await runInDurableObject(dev(), (instance: VolumeObject) =>
      instance.renewSession(String(attachment?.session), {
        name: String(attachment?.principal),
        grant: String(attachment?.grant),
        device,
        expires: Date.now() - 1,
      }),
    );
    expect(answer).toBeNull();
    expect(await a.closed).toBe(EXPIRED_CLOSE);
    expect(a.pushed).not.toContainEqual(expect.objectContaining({ id: made.id }));
    b.close();
  });

  it("ends a Session that renews once its Grant must have expired unused, at the next push", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens } = await signIn(device);
    const a = await mount(tokens, device);
    await create(a, `held-${device}`);
    const b = await other();
    const DAY_MS = 24 * HOUR_MS;

    // 29 days after the token expired, the Grant may still renew it.
    vi.setSystemTime(Date.now() + HOUR_MS + 29 * DAY_MS);
    await create(b, `early-${device}`);
    expect(await attachments()).toContainEqual(expect.objectContaining({ device }));

    // Past 30, it can't, and its Handles go, freeing the file.
    vi.setSystemTime(Date.now() + DAY_MS + 1000);
    await create(b, `late-${device}`);
    expect(await a.closed).toBe(EXPIRED_CLOSE);
    expect(await attachments()).not.toContainEqual(expect.objectContaining({ device }));
    const opened = await b.call({ case: "open", value: { path: [`held-${device}`], disposition: Disposition.OPEN, access: { read: true, write: true }, share: { read: true, write: true } } });
    expect(opened.result.case).toBe("open");
    b.close();
  });

  it("closes a Session that doesn't renew at its first call after expiry, as before", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const device = newDevice();
    const { tokens } = await signIn(device);
    const a = await mount(tokens, device, false);
    expire();
    void a.call({ case: "lookup", value: { path: [] } });
    expect(await a.closed).toBe(EXPIRED_CLOSE);
  });
});

/** The Open that creates a file named `name`, for writing, sharing reads only. */
function creating(name: string): Call {
  return { case: "open", value: { path: [name], disposition: Disposition.CREATE, access: { read: true, write: true }, share: { read: true } } };
}

/** Undoes {@link holdRenews}. */
let restoreKv = (): void => undefined;

/**
 * Has the next Renews wait for what's returned to be called, as if KV were
 * slow. Each then fails if `fails`, as if KV couldn't be read.
 */
function holdRenews(fails: boolean): () => void {
  let held = true;
  const get = env.OAUTH_KV.get.bind(env.OAUTH_KV) as (...args: unknown[]) => Promise<unknown>;
  const waits = async (...args: unknown[]): Promise<unknown> => {
    while (held) {
      await new Promise((resolve) => setTimeout(resolve, 5));
    }
    if (fails) {
      throw new Error("KV can't be read");
    }
    return get(...args);
  };
  // KV's get has an overload for each type, which a stand-in for them all can't match.
  const spy = vi.spyOn(env.OAUTH_KV, "get").mockImplementation(waits as unknown as typeof env.OAUTH_KV.get);
  restoreKv = (): void => {
    held = false;
    spy.mockRestore();
  };
  return () => {
    held = false;
  };
}

/** Waits until the dev Volume has a Renew in progress, or has none. */
function renewsInProgress(any: boolean): Promise<void> {
  return vi.waitFor(async () => {
    expect(await runInDurableObject(dev(), (object) => object.renewing.size > 0)).toBe(any);
  });
}

/** How many of the dev Volume's Handles belong to no Session. */
function ownerless(): Promise<number> {
  return runInDurableObject(dev(), (_, state) =>
    state.storage.sql.exec<{ n: number }>("SELECT COUNT(*) AS n FROM handles WHERE session NOT IN (SELECT session FROM sessions)").one().n,
  );
}

/** Whether `device` has a Session on the dev Volume. */
function sessionOn(device: string): Promise<boolean> {
  return runInDurableObject(dev(), (_, state) => state.storage.sql.exec("SELECT 1 FROM sessions WHERE device = ?", device).toArray().length > 0);
}

/** The object's end of `device`'s WebSocket, among `sockets`. */
function socketOf(sockets: WebSocket[], device: string): WebSocket {
  const found = sockets.find((ws) => Reflect.get(Object(ws.deserializeAttachment()), "device") === device);
  if (found === undefined) {
    throw new Error("the Device has no WebSocket");
  }
  return found;
}

describe("a call whose WebSocket has closed (#1061)", () => {
  afterEach(() => {
    // Only this one, as the identity provider's stand-in is a mock too.
    restoreKv();
  });

  it("doesn't run behind a Renew whose credential couldn't be checked", async () => {
    const device = newDevice();
    const { tokens } = await signIn(device);
    const a = await mount(tokens, device);
    const b = await other();
    const name = `unchecked-${device}`;
    const release = holdRenews(true);
    void a.call({ case: "renew", value: { credential: tokens.access_token } });
    void a.call(creating(name));
    await renewsInProgress(true);
    release();
    expect(await a.closed).toBe(1011);
    await renewsInProgress(false);
    expect(codeOf(await b.call({ case: "lookup", value: { path: [name] } }))).toBe(Code.NOT_FOUND);
    b.close();
  });

  it.each([
    { how: "closes", fails: false },
    { how: "closes", fails: true },
    { how: "drops", fails: false },
    { how: "drops", fails: true },
  ])("doesn't run if the client $how while it waits behind a Renew, leaving no Handle (the Renew fails: $fails)", async ({ how, fails }) => {
    const device = newDevice();
    const { tokens } = await signIn(device);
    const a = await mount(tokens, device);
    const b = await other();
    const name = `left-${device}`;
    const made = await b.call(creating(name));
    expect(made.result.case === "open" && codeOf(await b.call({ case: "release", value: { handle: made.result.value.handle } }))).toBe("ok");
    const release = holdRenews(fails);
    void a.call({ case: "renew", value: { credential: tokens.access_token } });
    void a.call({ case: "open", value: { path: [name], disposition: Disposition.OPEN, access: { read: true, write: true }, share: { read: true } } });
    await renewsInProgress(true);
    if (how === "closes") {
      a.close();
    } else {
      a.drop();
    }
    // The object has dealt with the close once the Session is gone.
    await vi.waitFor(async () => {
      expect(await sessionOn(device)).toBe(false);
    });
    release();
    await renewsInProgress(false);
    const opened = await b.call({
      case: "open",
      value: { path: [name], disposition: Disposition.OPEN, access: { read: true, write: true }, share: { read: true } },
    });
    expect(codeOf(opened)).toBe("ok");
    expect(await ownerless()).toBe(0);
    b.close();
  });

  it("doesn't run when it arrives after the server has closed the WebSocket", async () => {
    const device = newDevice();
    const { tokens } = await signIn(device);
    const a = await mount(tokens, device);
    const b = await other();
    const name = `late-${device}`;
    await runInDurableObject(dev(), async (object, state) => {
      const ws = socketOf(state.getWebSockets(), device);
      ws.close(1011, "the server couldn't check the sign-in; try again");
      // The runtime still delivers what was on its way, which a test's client can't send once it's told of the close.
      await object.webSocketMessage(ws, toBinary(ClientMessageSchema, message(ClientMessageSchema, { id: 9n, call: creating(name) })).slice().buffer);
    });
    expect(codeOf(await b.call({ case: "lookup", value: { path: [name] } }))).toBe(Code.NOT_FOUND);
    a.close();
    b.close();
  });

  it("is still pushed to the other Sessions if it was saved and only its Reply can't be sent", async () => {
    const device = newDevice();
    const { tokens } = await signIn(device);
    const a = await mount(tokens, device);
    const b = await other();
    const name = `unanswered-${device}`;
    await runInDurableObject(dev(), async (object, state) => {
      const ws = socketOf(state.getWebSockets(), device);
      ws.send = (): void => {
        throw new TypeError("Can't call WebSocket send() after close().");
      };
      await object.webSocketMessage(ws, toBinary(ClientMessageSchema, message(ClientMessageSchema, { id: 9n, call: creating(name) })).slice().buffer);
    });
    const saved = await b.call({ case: "lookup", value: { path: [name] } });
    const id = saved.result.case === "lookup" ? saved.result.value.entry?.id : undefined;
    expect(id).toBeDefined();
    expect(b.pushed).toContainEqual(expect.objectContaining({ id, kind: ChangeKind.CREATED }));
    a.close();
    b.close();
  });
});
