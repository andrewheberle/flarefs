import { env } from "cloudflare:workers";
import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Code, Disposition, Role, type HelloResult, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { serviceAccounts } from "../src/service";
import { EXPIRED_CLOSE, RECONNECT_CLOSE, SESSION_GRACE_MS, type VolumeObject } from "../src/volume/object";
import { TEST_PRINCIPAL, connect, hello, restoreObjectVolumes, setObjectVolumes, type TestClient } from "./client";
import { cliClient, oauthEnv, refresh, signInCli, standInForProvider, type Provider } from "./oidc";
import { WEB_ORIGIN, send, signInWeb } from "./web";

/**
 * The Volume's object checks its own copy of the `users` list for the
 * Sessions it has open (ADR 0041). The Worker and the object each have a
 * config here, as after a deploy, when the object can take up the new one
 * minutes after the Worker does, or before a Worker still running the old one.
 */

const ALICE = "alice@example.com";
const HOUR_MS = 60 * 60 * 1000;

const dev = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

/** The dev Volume with `users`, and the tests' Principal, whose Sessions make changes. */
function listing(users: readonly string[]): unknown {
  return [{ id: "dev", label: "FlareFS dev", users: [TEST_PRINCIPAL, ...users] }];
}

function workerEnv(users: readonly string[]): Env {
  return oauthEnv({ FLAREFS_VOLUMES: listing(users) });
}

let provider: Provider;

beforeEach(async () => {
  provider = await standInForProvider();
  setObjectVolumes(listing([ALICE]));
});

afterEach(() => {
  restoreObjectVolumes();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/** Someone who can open Sessions on the dev Volume. */
interface User {
  /** The credential to open a Session with. */
  readonly credential: string;
  readonly device: string;
  /** A credential to renew the Session with. */
  renewed(): Promise<string>;
}

async function alice(): Promise<User> {
  const device = crypto.randomUUID().replaceAll("-", "");
  const tokens = await signInCli(provider, device, { email: ALICE });
  const { clientId } = await cliClient(device);
  return {
    credential: tokens.access_token,
    device,
    renewed: async () => (await (await refresh(clientId, tokens.refresh_token)).json<{ access_token: string }>()).access_token,
  };
}

async function serviceAccount(name: string): Promise<User> {
  const accounts = serviceAccounts(env.OAUTH_KV);
  const issued = await accounts.issue(name, ["client"], 30);
  if ("kind" in issued) {
    throw new Error(`issuing ${name}: ${issued.kind}`);
  }
  return {
    credential: issued.key.key,
    device: issued.account.device,
    renewed: async () => {
      const second = await accounts.renew(name, 30);
      if ("kind" in second) {
        throw new Error(`renewing ${name}: ${second.kind}`);
      }
      return second.key.key;
    },
  };
}

interface Mounted {
  readonly client: TestClient;
  readonly hello: HelloResult;
}

/** Opens a Session through a Worker whose list has `users`, as a client that renews, resuming `from` with `handles`. */
async function mount(user: User, users: readonly string[], from?: Mounted, handles: readonly bigint[] = []): Promise<Mounted> {
  const client = await connect({ Authorization: `Bearer ${user.credential}` }, (request) => send(request, workerEnv(users)));
  const resume =
    from === undefined
      ? {}
      : { resume: { session: from.hello.session, secret: from.hello.resumeSecret, incarnation: from.hello.incarnation, handles: [...handles] } };
  const reply = await client.call({
    case: "hello",
    value: { protocolVersion: 1, machine: "listed", deviceId: user.device, renewsSignIn: true, ...resume },
  });
  if (reply.result.case !== "hello") {
    throw new Error(`expected a HelloResult, got ${JSON.stringify(reply.result.case)}`);
  }
  return { client, hello: reply.result.value };
}

/** The status a Worker whose list has `users` answers a Session's upgrade with. */
async function upgradeStatus(user: User, users: readonly string[]): Promise<number> {
  const request = new Request("https://flarefs.test/v1/volumes/dev/session", {
    headers: { Upgrade: "websocket", Authorization: `Bearer ${user.credential}` },
  });
  return (await send(request, workerEnv(users))).status;
}

async function other(): Promise<TestClient> {
  const client = await connect();
  await client.call(hello("other"));
  return client;
}

function codeOf(reply: Reply): Code | "ok" {
  return reply.result.case === "error" ? reply.result.value.code : "ok";
}

/** Opens `name` for writing, creating it if need be. */
function openForWriting(client: TestClient, name: string): Promise<Reply> {
  return client.call({
    case: "open",
    value: { path: [name], disposition: Disposition.OPEN_IF, access: { read: true, write: true }, share: { read: true, write: true, delete: true } },
  });
}

/** Opens a new file for writing, and returns its name and Handle. */
async function hold(client: TestClient): Promise<{ name: string; handle: bigint }> {
  const name = `held-${crypto.randomUUID()}`;
  const reply = await openForWriting(client, name);
  if (reply.result.case !== "open") {
    throw new Error(`creating ${name}: ${JSON.stringify(reply.result.case)}`);
  }
  return { name, handle: reply.result.value.handle };
}

/** Checks that a Session still holds `name` open for writing, as another's open of it is refused: a Release answers ok either way. */
async function expectHeld(name: string): Promise<void> {
  const b = await other();
  expect(codeOf(await openForWriting(b, name))).toBe(Code.SHARING_VIOLATION);
  b.close();
}

/** Whether Session `session` is there, and connected. */
function connected(session: string): Promise<boolean | null> {
  return runInDurableObject(dev(), (_, state) => {
    const row = state.storage.sql.exec<{ connected: number }>("SELECT connected FROM sessions WHERE session = ?", session).toArray()[0];
    return row === undefined ? null : row.connected === 1;
  });
}

/** Restarts the object as hibernating does: its WebSockets stay open. */
function hibernate(): Promise<void> {
  return evictDurableObject(dev());
}

/** Moves the clock past the grace, and runs the alarm that ends it. */
async function passGrace(): Promise<void> {
  vi.setSystemTime(Date.now() + SESSION_GRACE_MS + 1000);
  await runInDurableObject(dev(), (instance) => instance.alarm());
}

describe("a Session whose Principal is no longer on the Volume's users list", () => {
  it.each([
    { name: "a person", user: alice, listed: [ALICE], after: [] },
    { name: "a person let in by *", user: alice, listed: ["*"], after: ["bob@example.com"] },
    { name: "a Service account", user: () => serviceAccount("list-woken"), listed: ["svc:list-woken"], after: ["*"] },
  ])("is ended when the object wakes, for $name", async ({ user, listed, after }) => {
    const who = await user();
    setObjectVolumes(listing(listed));
    const a = await mount(who, listed);
    const b = await other();

    setObjectVolumes(listing(after));
    await hibernate();
    const made = await hold(b);
    expect(await a.client.closed).toBe(RECONNECT_CLOSE);
    expect(a.client.pushed).toEqual([]);
    // It held nothing, so it's gone at once.
    expect(await connected(a.hello.session)).toBeNull();
    expect(await upgradeStatus(who, after)).toBe(404);
    expect(codeOf(await b.call({ case: "release", value: { handle: made.handle } }))).toBe("ok");
    b.close();
  });

  it.each([
    { name: "a person", user: alice, listed: [ALICE], after: [] },
    { name: "a person let in by *", user: alice, listed: ["*"], after: ["bob@example.com"] },
    { name: "a Service account", user: () => serviceAccount("list-renewing"), listed: ["svc:list-renewing"], after: ["*"] },
  ])("is ended when it renews, for $name", async ({ user, listed, after }) => {
    const who = await user();
    // The object has the newer list, and the Worker that let them in the older.
    setObjectVolumes(listing(after));
    const a = await mount(who, listed);
    void a.client.call({ case: "renew", value: { credential: await who.renewed() } });
    expect(await a.client.closed).toBe(RECONNECT_CLOSE);
    expect(await connected(a.hello.session)).toBeNull();
  });

  it("applies nothing it sends as the object wakes", async () => {
    const a = await mount(await alice(), [ALICE]);
    setObjectVolumes(listing([]));
    await hibernate();
    const name = `unsent-${crypto.randomUUID()}`;
    const replied = vi.fn();
    void openForWriting(a.client, name).then(replied);
    expect(await a.client.closed).toBe(RECONNECT_CLOSE);
    expect(replied).not.toHaveBeenCalled();
    const b = await other();
    expect(codeOf(await b.call({ case: "lookup", value: { path: [name] } }))).toBe(Code.NOT_FOUND);
    b.close();
  });

  it("can't start on a WebSocket that was still to say Hello when the object woke", async () => {
    const who = await alice();
    const client = await connect({ Authorization: `Bearer ${who.credential}` }, (request) => send(request, workerEnv([ALICE])));
    setObjectVolumes(listing([]));
    await hibernate();
    void client.call({ case: "hello", value: { protocolVersion: 1, machine: "late", deviceId: who.device, renewsSignIn: true } });
    expect(await client.closed).toBe(RECONNECT_CLOSE);
  });

  it.each(["wakes", "renews"])("has its Handles released after the grace, when it's ended as it %s", async (how) => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const who = await alice();
    const a = await mount(who, [ALICE]);
    const { name } = await hold(a.client);
    setObjectVolumes(listing([]));
    if (how === "wakes") {
      await hibernate();
    } else {
      void a.client.call({ case: "renew", value: { credential: await who.renewed() } });
    }
    const b = await other();
    expect(await a.client.closed).toBe(RECONNECT_CLOSE);
    expect(await connected(a.hello.session)).toBe(false);
    expect(codeOf(await openForWriting(b, name))).toBe(Code.SHARING_VIOLATION);
    expect(await upgradeStatus(who, [])).toBe(404);

    await passGrace();
    expect(await connected(a.hello.session)).toBeNull();
    expect(codeOf(await openForWriting(b, name))).toBe("ok");
    b.close();
  });

  it("is ended when the object's list no longer has the Volume", async () => {
    const a = await mount(await alice(), [ALICE]);
    setObjectVolumes([{ id: "another", label: "Another", users: ["*"] }]);
    await hibernate();
    void a.client.call({ case: "lookup", value: { path: [] } });
    expect(await a.client.closed).toBe(RECONNECT_CLOSE);
  });
});

describe("a Session whose Principal is on the Volume's users list", () => {
  it.each([
    { name: "a person", user: alice, listed: [ALICE] },
    { name: "a person let in by *", user: alice, listed: ["*"] },
    { name: "a Service account", user: () => serviceAccount("list-kept"), listed: ["svc:list-kept"] },
  ])("stays open as the object wakes and as it renews, for $name", async ({ user, listed }) => {
    const who = await user();
    setObjectVolumes(listing(listed));
    const a = await mount(who, listed);
    const { name, handle } = await hold(a.client);
    setObjectVolumes(listing([...listed, "bob@example.com"]));
    await hibernate();
    expect((await a.client.call({ case: "renew", value: { credential: await who.renewed() } })).result.case).toBe("renew");
    await expectHeld(name);
    expect(codeOf(await a.client.call({ case: "release", value: { handle } }))).toBe("ok");
    a.client.close();
  });

  it("resumes with its Handles when it was just added, and the object still has the older list", async () => {
    const who = await alice();
    setObjectVolumes(listing([]));
    // The Worker's list decides who may open a Session.
    const a = await mount(who, [ALICE]);
    const { name, handle } = await hold(a.client);
    const credential = await who.renewed();
    void a.client.call({ case: "renew", value: { credential } });
    expect(await a.client.closed).toBe(RECONNECT_CLOSE);

    // The client reconnects with the token it renewed with.
    const again = await mount({ ...who, credential }, [ALICE], a, [handle]);
    expect(again.hello.resumed).toBe(true);
    expect(again.hello.session).toBe(a.hello.session);
    await expectHeld(name);
    expect(codeOf(await again.client.call({ case: "release", value: { handle } }))).toBe("ok");
    again.client.close();
  });

  it("resumes with its Handles when it was just added, and the object wakes with the older list", async () => {
    const who = await alice();
    const a = await mount(who, [ALICE]);
    const { name, handle } = await hold(a.client);
    setObjectVolumes(listing([]));
    await hibernate();
    void a.client.call({ case: "lookup", value: { path: [] } });
    expect(await a.client.closed).toBe(RECONNECT_CLOSE);

    const again = await mount(who, [ALICE], a, [handle]);
    expect(again.hello.resumed).toBe(true);
    await expectHeld(name);
    expect(codeOf(await again.client.call({ case: "release", value: { handle } }))).toBe("ok");
    again.client.close();
  });

  it("renews from the web app by the Worker's list, which has just let the request in", async () => {
    const { browser } = await signInWeb(provider);
    const client = await connect({ Origin: WEB_ORIGIN }, (request) =>
      browser.fetch(`${WEB_ORIGIN}/v1/volumes/dev/session`, { headers: request.headers }),
    );
    const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "a browser", renewsSignIn: true } });
    if (reply.result.case !== "hello") {
      throw new Error("expected a HelloResult");
    }
    setObjectVolumes(listing([]));
    const response = await browser.fetch(`${WEB_ORIGIN}/v1/volumes/dev/session/renew`, {
      method: "POST",
      headers: { Origin: WEB_ORIGIN, "Content-Type": "application/json" },
      body: JSON.stringify({ session: reply.result.value.session }),
    });
    expect(response.status).toBe(200);
    client.close();
  });
});

describe("a Session whose Principal's role changes (ADR 0053)", () => {
  const viewing = [{ id: "dev", label: "FlareFS dev", users: [TEST_PRINCIPAL], viewers: [ALICE] }];

  it("is told of it as it renews, and stays open", async () => {
    const who = await alice();
    const a = await mount(who, [ALICE]);
    expect(a.hello.role).toBe(Role.EDITOR);
    const { name, handle } = await hold(a.client);

    setObjectVolumes(viewing);
    await hibernate();
    const renewed = await a.client.call({ case: "renew", value: { credential: await who.renewed() } });
    expect(renewed.result).toMatchObject({ case: "renew", value: { role: Role.VIEWER } });
    await expectHeld(name);
    expect(codeOf(await openForWriting(a.client, name))).toBe(Code.ACCESS_DENIED);

    setObjectVolumes(listing([ALICE]));
    await hibernate();
    const again = await a.client.call({ case: "renew", value: { credential: await who.renewed() } });
    expect(again.result).toMatchObject({ case: "renew", value: { role: Role.EDITOR } });
    expect(codeOf(await openForWriting(a.client, name))).toBe("ok");
    expect(codeOf(await a.client.call({ case: "release", value: { handle } }))).toBe("ok");
    a.client.close();
  });

  it("is told of it as it renews from the web app", async () => {
    const { browser } = await signInWeb(provider);
    const client = await connect({ Origin: WEB_ORIGIN }, (request) =>
      browser.fetch(`${WEB_ORIGIN}/v1/volumes/dev/session`, { headers: request.headers }),
    );
    const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "a browser", renewsSignIn: true } });
    if (reply.result.case !== "hello") {
      throw new Error("expected a HelloResult");
    }
    const { session } = reply.result.value;
    const renew = async (): Promise<unknown> =>
      (
        await browser.fetch(`${WEB_ORIGIN}/v1/volumes/dev/session/renew`, {
          method: "POST",
          headers: { Origin: WEB_ORIGIN, "Content-Type": "application/json" },
          body: JSON.stringify({ session }),
        })
      ).json();
    expect(await renew()).toMatchObject({ role: "editor" });
    setObjectVolumes(viewing);
    expect(await renew()).toMatchObject({ role: "viewer" });
    client.close();
  });
});

describe("an object whose FLAREFS_VOLUMES can't be read", () => {
  it.each([
    { name: "malformed", setting: "not JSON" },
    { name: "missing", setting: undefined },
  ])("keeps its Sessions as it wakes, but renews none until it can, when it's $name", async ({ setting }) => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const errors = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const who = await alice();
    const a = await mount(who, [ALICE]);
    const { name, handle } = await hold(a.client);
    setObjectVolumes(setting);
    await hibernate();
    expect(codeOf(await a.client.call({ case: "lookup", value: { path: [] } }))).toBe("ok");
    expect(errors).toHaveBeenCalled();

    vi.setSystemTime(Date.now() + HOUR_MS + 1000);
    const credential = await who.renewed();
    expect(codeOf(await a.client.call({ case: "renew", value: { credential } }))).toBe(Code.SIGN_IN_EXPIRED);
    // It has expired, so it can do nothing until it renews, but it keeps its Handles.
    expect(codeOf(await a.client.call({ case: "lookup", value: { path: [] } }))).toBe(Code.SIGN_IN_EXPIRED);

    setObjectVolumes(listing([ALICE]));
    await hibernate();
    expect((await a.client.call({ case: "renew", value: { credential } })).result.case).toBe("renew");
    await expectHeld(name);
    expect(codeOf(await a.client.call({ case: "release", value: { handle } }))).toBe("ok");
    a.client.close();
  });

  it.each([
    { name: "isn't valid", credential: () => Promise.resolve("not-a-token") },
    { name: "is for another Device", credential: async () => (await alice()).credential },
  ])("still ends a Session whose credential $name", async ({ credential }) => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const a = await mount(await alice(), [ALICE]);
    setObjectVolumes("not JSON");
    void a.client.call({ case: "renew", value: { credential: await credential() } });
    expect(await a.client.closed).toBe(EXPIRED_CLOSE);
  });
});
