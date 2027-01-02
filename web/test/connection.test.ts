import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { RequestFailed, SignedOut, type Account } from "../src/api";
import { keepConnected, type ConnectionView } from "../src/connection";
import { Disconnected, type Resumable } from "../src/session";
import { FakeConnectedSession, resumable } from "./fake";

const ALICE = "alice@example.com";
const BOB = "bob@example.com";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

const account = (email: string, ...volumes: string[]): Account => ({ email, volumes: volumes.map((id) => ({ id, label: `${id}'s label` })) });

/**
 * A page on the Volume "dev", kept connected through a fake browser. The
 * test sets who the browser is signed in as, and what the page holds.
 */
class Harness {
  /** What checking the sign-in answers, or how it fails. */
  check: () => Promise<Account> = () => Promise.resolve(account(ALICE, "dev"));
  /** What opening a Session comes to. */
  opening: (connection: FakeConnectedSession) => Promise<FakeConnectedSession> = (connection) => Promise.resolve(connection);
  /** Whether the page has uploads, a selection or an open dialog. */
  holds = false;
  checks = 0;
  signIns = 0;
  /** Every connection opened, and the Session each was to take over. */
  readonly opened: { readonly connection: FakeConnectedSession; readonly dropped: Resumable | null; closed: boolean }[] = [];
  /** What the uploads were told, in order. */
  readonly told: string[] = [];
  view: ConnectionView | null = null;
  private readonly pageHide = new Set<() => void>();
  readonly stop: () => void;

  constructor(setUp: (harness: Harness) => void = () => undefined) {
    setUp(this);
    this.stop = keepConnected(
      "dev",
      {
        fetchAccount: () => {
          this.checks++;
          return this.check();
        },
        signIn: () => {
          this.signIns++;
        },
        open: (volume, dropped) => {
          expect(volume).toBe("dev");
          const opened = { connection: new FakeConnectedSession(), dropped, closed: false };
          this.opened.push(opened);
          return {
            session: this.opening(opened.connection),
            close: () => {
              opened.closed = true;
            },
          };
        },
        page: { visible: () => true, onVisibilityChange: () => () => undefined },
        onPageHide: (listener) => {
          this.pageHide.add(listener);
          return () => this.pageHide.delete(listener);
        },
      },
      {
        any: () => this.holds,
        connect: (session) => {
          this.told.push(session === null ? "down" : `session ${String(this.opened.findIndex((o) => o.connection === session) + 1)}`);
        },
        changeAccount: (email) => {
          this.told.push(email);
        },
      },
      (view) => {
        this.view = view;
      },
    );
  }

  /** The `n`th connection opened, counting from 1. */
  nth(n: number): FakeConnectedSession {
    const opened = this.opened[n - 1];
    if (opened === undefined) {
      throw new Error(`only ${String(this.opened.length)} connections were opened`);
    }
    return opened.connection;
  }

  hidePage(): void {
    for (const listener of this.pageHide) {
      listener();
    }
  }
}

/** Lets everything that's ready happen, without the clock moving. */
const settle = (): Promise<unknown> => vi.advanceTimersByTimeAsync(0);

/** A harness connected for the first time, as alice. */
async function connected(setUp?: (harness: Harness) => void): Promise<Harness> {
  const harness = new Harness(setUp);
  await settle();
  expect(harness.view).toMatchObject({ connection: { status: "connected" }, shownTo: ALICE });
  return harness;
}

/** An answer that waits until the test gives it. */
function held<T>(): { readonly promise: Promise<T>; readonly resolve: (value: T) => void; readonly reject: (err: Error) => void } {
  return Promise.withResolvers<T>();
}

describe("keepConnected", () => {
  it("checks the sign-in, then connects, and shows the Volume to who is signed in", async () => {
    const h = new Harness();
    expect(h.view).toEqual({ connection: { status: "connecting", reason: null }, label: null, shownTo: null, reloads: 0 });
    await settle();
    expect(h.view).toEqual({ connection: { status: "connected", session: h.nth(1) }, label: "dev's label", shownTo: ALICE, reloads: 0 });
    expect(h.told).toEqual(["session 1"]);
    expect(h.checks).toBe(1);
  });

  it("keeps what's shown when the connection drops, and reconnects after a second", async () => {
    const h = await connected();
    h.nth(1).drop();
    expect(h.view).toEqual({ connection: { status: "waiting", reason: "dropped" }, label: "dev's label", shownTo: ALICE, reloads: 0 });
    expect(h.told).toEqual(["session 1", "down"]);
    await vi.advanceTimersByTimeAsync(999);
    expect(h.checks).toBe(1);
    const check = held<Account>();
    h.check = () => check.promise;
    await vi.advanceTimersByTimeAsync(1);
    expect(h.view).toMatchObject({ connection: { status: "connecting", reason: "dropped" }, shownTo: ALICE });
    check.resolve(account(ALICE, "dev"));
    await settle();
    expect(h.view).toMatchObject({ connection: { status: "connected", session: h.nth(2) }, shownTo: ALICE });
    expect(h.told).toEqual(["session 1", "down", "session 2"]);
    // Nothing was waiting, so the sign-in was checked just once for each.
    expect(h.checks).toBe(2);
  });

  it("waits longer after each attempt that fails, and a second again once it has connected", async () => {
    const h = await connected();
    h.check = () => Promise.reject(new RequestFailed({ kind: "status", status: 503 }));
    h.nth(1).drop();
    let checks = 1;
    for (const seconds of [1, 2, 5, 10, 30, 30]) {
      await vi.advanceTimersByTimeAsync(seconds * 1000 - 1);
      expect(h.checks).toBe(checks);
      await vi.advanceTimersByTimeAsync(1);
      expect(h.checks).toBe(++checks);
      expect(h.view?.connection).toEqual({ status: "waiting", reason: { kind: "status", status: 503 } });
    }
    h.check = () => Promise.resolve(account(ALICE, "dev"));
    await vi.advanceTimersByTimeAsync(30_000);
    expect(h.view?.connection.status).toBe("connected");
    h.nth(2).drop();
    await vi.advanceTimersByTimeAsync(1000);
    expect(h.view?.connection).toEqual({ status: "connected", session: h.nth(3) });
  });

  it("tries again when the Session can't be opened, without showing the Volume before it has connected", async () => {
    const h = new Harness((h) => {
      h.opening = () => Promise.reject(new Disconnected("the connection couldn't be opened"));
    });
    await settle();
    expect(h.view).toMatchObject({ connection: { status: "waiting", reason: { kind: "no-answer" } }, label: "dev's label", shownTo: null });
    h.opening = (connection) => Promise.resolve(connection);
    await vi.advanceTimersByTimeAsync(1000);
    expect(h.view).toMatchObject({ connection: { status: "connected" }, shownTo: ALICE });
  });

  it("takes over a dropped Session that held Handles, through attempts that fail, and only once", async () => {
    const h = await connected();
    h.nth(1).resumable = resumable("first");
    h.opening = () => Promise.reject(new Disconnected("the connection couldn't be opened"));
    h.nth(1).drop();
    await vi.advanceTimersByTimeAsync(1000);
    h.opening = (connection) => Promise.resolve(connection);
    await vi.advanceTimersByTimeAsync(2000);
    h.nth(3).drop();
    await vi.advanceTimersByTimeAsync(1000);
    expect(h.opened.map(({ dropped }) => dropped?.session)).toEqual([undefined, "first", "first", undefined]);
  });

  it("checks the sign-in again before a new Session takes over what the page holds", async () => {
    const h = await connected();
    h.holds = true;
    h.nth(1).drop();
    const checks = [held<Account>(), held<Account>()];
    h.check = () => checks[h.checks - 2]?.promise ?? Promise.reject(new Error("checked too often"));
    await vi.advanceTimersByTimeAsync(1000);
    checks[0]?.resolve(account(ALICE, "dev"));
    await settle();
    // There's a Session, but not yet one to use.
    expect(h.opened).toHaveLength(2);
    expect(h.view).toMatchObject({ connection: { status: "connecting", reason: "dropped" }, shownTo: ALICE });
    expect(h.told).toEqual(["session 1", "down"]);
    checks[1]?.resolve(account(ALICE, "dev"));
    await settle();
    expect(h.view?.connection).toEqual({ status: "connected", session: h.nth(2) });
    expect(h.told).toEqual(["session 1", "down", "session 2"]);
  });

  it("reconnects when that second check fails, or the connection drops during it", async () => {
    const h = await connected();
    h.holds = true;
    h.nth(1).drop();
    h.check = () => (h.checks === 3 ? Promise.reject(new RequestFailed({ kind: "no-answer" })) : Promise.resolve(account(ALICE, "dev")));
    await vi.advanceTimersByTimeAsync(1000);
    expect(h.nth(2).closedByApp).toBe(true);
    expect(h.view?.connection).toEqual({ status: "waiting", reason: "dropped" });

    const check = held<Account>();
    h.check = () => (h.checks === 5 ? check.promise : Promise.resolve(account(ALICE, "dev")));
    await vi.advanceTimersByTimeAsync(1000);
    h.nth(3).drop();
    check.resolve(account(ALICE, "dev"));
    await settle();
    expect(h.view?.connection).toEqual({ status: "waiting", reason: "dropped" });
    expect(h.told).not.toContain("session 3");
    await vi.advanceTimersByTimeAsync(1000);
    expect(h.view?.connection).toEqual({ status: "connected", session: h.nth(4) });
  });

  describe("when someone else signs in", () => {
    it("while the connection is down, hands them the page, and nothing that was waiting", async () => {
      const h = await connected();
      h.holds = true;
      h.nth(1).drop();
      h.check = () => Promise.resolve(account(BOB, "dev"));
      const opening = held<FakeConnectedSession>();
      h.opening = () => opening.promise;
      await vi.advanceTimersByTimeAsync(1000);
      // At once, before there's a Session of theirs.
      expect(h.view).toMatchObject({ connection: { status: "connecting" }, shownTo: BOB });
      expect(h.told).toEqual(["session 1", "down", BOB]);
      opening.resolve(h.nth(2));
      await settle();
      expect(h.view).toMatchObject({ connection: { status: "connected", session: h.nth(2) }, shownTo: BOB });
      expect(h.told).toEqual(["session 1", "down", BOB, "session 2"]);
    });

    it("as the page reconnects, closes that Session unused, and opens one that's theirs", async () => {
      const h = await connected();
      h.holds = true;
      h.nth(1).drop();
      // The check before the Session still finds alice, and the one after it bob.
      h.check = () => Promise.resolve(account(h.checks === 2 ? ALICE : BOB, "dev"));
      await vi.advanceTimersByTimeAsync(1000);
      expect(h.nth(2).closedByApp).toBe(true);
      expect(h.view).toMatchObject({ connection: { status: "waiting", reason: "dropped" }, shownTo: BOB });
      expect(h.told).toEqual(["session 1", "down", BOB, "down"]);
      await vi.advanceTimersByTimeAsync(1000);
      expect(h.view).toMatchObject({ connection: { status: "connected", session: h.nth(3) }, shownTo: BOB });
      expect(h.told).toEqual(["session 1", "down", BOB, "down", "session 3"]);
      expect(h.opened).toHaveLength(3);
    });

    it("before the page first connects, shows the Volume to no one until it has", async () => {
      const h = new Harness((h) => {
        h.opening = () => Promise.reject(new Disconnected("the connection couldn't be opened"));
      });
      await settle();
      h.check = () => Promise.resolve(account(BOB, "dev"));
      await vi.advanceTimersByTimeAsync(1000);
      expect(h.view?.shownTo).toBeNull();
      expect(h.told).toEqual([BOB]);
      h.opening = (connection) => Promise.resolve(connection);
      await vi.advanceTimersByTimeAsync(2000);
      expect(h.view?.shownTo).toBe(BOB);
    });

    it("who may not use the Volume, says so and stops, whether during the drop or the reconnect", async () => {
      for (const aliceChecks of [1, 2]) {
        const h = await connected();
        h.holds = true;
        h.nth(1).drop();
        h.check = () => Promise.resolve(h.checks <= aliceChecks ? account(ALICE, "dev") : account(BOB, "other"));
        await vi.advanceTimersByTimeAsync(2000);
        expect(h.view).toMatchObject({ connection: { status: "unavailable" }, label: null, shownTo: BOB });
        expect(h.opened).toHaveLength(aliceChecks);
        const { checks } = h;
        await vi.advanceTimersByTimeAsync(60_000);
        expect(h.checks).toBe(checks);
      }
    });
  });

  it("sends the browser to sign in once, and stops, when the sign-in has ended", async () => {
    const found = await connected();
    found.nth(1).drop();
    found.check = () => Promise.reject(new SignedOut("not signed in"));
    await vi.advanceTimersByTimeAsync(60_000);
    expect(found).toMatchObject({ signIns: 1, checks: 2 });

    const told = await connected();
    told.nth(1).signOut();
    told.nth(1).signOut();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(told).toMatchObject({ signIns: 1, checks: 1 });
    expect(told.nth(1).closedByApp).toBe(true);
  });

  it("counts the times its Session may have missed changes, and not an earlier Session's", async () => {
    const h = await connected();
    h.nth(1).missChanges();
    h.nth(1).missChanges();
    expect(h.view).toMatchObject({ connection: { status: "connected" }, reloads: 2 });
    h.nth(1).drop();
    await vi.advanceTimersByTimeAsync(1000);
    h.nth(1).missChanges();
    h.nth(1).signOut();
    expect(h.view).toMatchObject({ connection: { status: "connected" }, reloads: 2 });
    expect(h.signIns).toBe(0);
  });

  it("keeps the sign-in renewed while it's connected, and not after", async () => {
    const h = new Harness((h) => {
      h.opening = (session) => {
        session.renewAt = Date.now() + 60_000;
        return Promise.resolve(session);
      };
    });
    await vi.advanceTimersByTimeAsync(60_000);
    expect(h.nth(1).renewals).toBe(1);
    h.nth(1).drop();
    await vi.advanceTimersByTimeAsync(1000);
    h.nth(2).drop();
    await vi.advanceTimersByTimeAsync(1000);
    h.stop();
    await vi.advanceTimersByTimeAsync(120_000);
    expect(h.nth(2).renewals + h.nth(3).renewals).toBe(0);
  });

  it("ends the Session as the browser leaves the page only if it would leave a file Locked", async () => {
    const h = await connected();
    h.hidePage();
    expect(h.nth(1).closedByApp).toBe(false);
    h.nth(1).resumable = resumable("first");
    h.hidePage();
    expect(h.nth(1).closedByApp).toBe(true);
    // A page brought back reconnects.
    await vi.advanceTimersByTimeAsync(1000);
    expect(h.view?.connection).toEqual({ status: "connected", session: h.nth(2) });
  });

  it("when stopped, closes its Session, and does nothing more at any point", async () => {
    const idle = await connected();
    const shown = idle.view;
    idle.stop();
    expect(idle.nth(1).closedByApp).toBe(true);

    const waiting = await connected();
    waiting.nth(1).drop();
    waiting.stop();

    const check = held<Account>();
    const checking = new Harness((h) => {
      h.check = () => check.promise;
    });
    checking.stop();
    check.resolve(account(ALICE, "dev"));

    const opening = held<FakeConnectedSession>();
    const pending = new Harness((h) => {
      h.opening = () => opening.promise;
    });
    await settle();
    pending.stop();
    expect(pending.opened[0]?.closed).toBe(true);
    opening.resolve(pending.nth(1));

    // As a real one does once its socket is closed.
    const refused = held<FakeConnectedSession>();
    const failing = new Harness((h) => {
      h.opening = () => refused.promise;
    });
    await settle();
    failing.stop();
    refused.reject(new Disconnected("the connection couldn't be opened"));

    const second = held<Account>();
    const rechecking = new Harness((h) => {
      h.holds = true;
      h.check = () => (h.checks === 1 ? Promise.resolve(account(ALICE, "dev")) : second.promise);
    });
    await settle();
    expect(rechecking.checks).toBe(2);
    rechecking.stop();
    second.resolve(account(BOB, "dev"));

    await vi.advanceTimersByTimeAsync(60_000);
    expect(failing.checks).toBe(1);
    expect(failing.view?.connection.status).toBe("connecting");
    expect(rechecking.view?.connection.status).toBe("connecting");
    expect(rechecking.told).toEqual(["down"]);
    expect(idle.view).toBe(shown);
    expect(idle.checks).toBe(1);
    expect(waiting.checks).toBe(1);
    expect(checking.opened).toHaveLength(0);
    expect(pending.nth(1).closedByApp).toBe(true);
    expect(pending.view?.connection.status).toBe("connecting");
  });
});
