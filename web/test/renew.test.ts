import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { SignedOut } from "../src/api";
import { RENEW_RETRY_MS, keepRenewed, type Page, type Renewable } from "../src/renew";

/** A Session whose renewals the test counts, and answers as it says. */
class FakeRenewable implements Renewable {
  renewals = 0;
  dueAt: number | null;
  answer: () => Promise<void> = () => Promise.resolve();
  private readonly closeListeners: (() => void)[] = [];

  constructor(dueAt: number | null) {
    this.dueAt = dueAt;
  }

  renewalDueIn(): number | null {
    return this.dueAt === null ? null : this.dueAt - Date.now();
  }

  renew(): Promise<void> {
    this.renewals++;
    return this.answer();
  }

  onClose(listener: () => void): void {
    this.closeListeners.push(listener);
  }

  close(): void {
    for (const listener of this.closeListeners) {
      listener();
    }
  }
}

/** A page the test shows and hides. */
class FakePage implements Page {
  shown = true;
  private readonly listeners = new Set<() => void>();

  visible(): boolean {
    return this.shown;
  }

  onVisibilityChange(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  set(shown: boolean): void {
    this.shown = shown;
    for (const listener of this.listeners) {
      listener();
    }
  }
}

const HOUR = 3_600_000;

beforeEach(() => {
  vi.useFakeTimers({ now: 1_000_000_000 });
});

afterEach(() => {
  vi.useRealTimers();
});

describe("keepRenewed", () => {
  it("renews a page in view when the renewal falls due, and again after it", async () => {
    const session = new FakeRenewable(Date.now() + HOUR);
    session.answer = () => {
      session.dueAt = Date.now() + HOUR;
      return Promise.resolve();
    };
    keepRenewed(session, new FakePage());
    await vi.advanceTimersByTimeAsync(HOUR - 1);
    expect(session.renewals).toBe(0);
    await vi.advanceTimersByTimeAsync(1);
    expect(session.renewals).toBe(1);
    await vi.advanceTimersByTimeAsync(HOUR);
    expect(session.renewals).toBe(2);
  });

  it("calls nothing while the page is hidden, and renews at once when it's shown past the margin", async () => {
    const session = new FakeRenewable(Date.now() + HOUR);
    const page = new FakePage();
    page.shown = false;
    keepRenewed(session, page);
    await vi.advanceTimersByTimeAsync(3 * HOUR);
    expect(session.renewals).toBe(0);
    page.set(true);
    await vi.advanceTimersByTimeAsync(0);
    expect(session.renewals).toBe(1);
  });

  it("stops renewing when the page is hidden", async () => {
    const session = new FakeRenewable(Date.now() + HOUR);
    const page = new FakePage();
    keepRenewed(session, page);
    page.set(false);
    await vi.advanceTimersByTimeAsync(2 * HOUR);
    expect(session.renewals).toBe(0);
  });

  it("tries again after a renewal fails for a reason that may pass", async () => {
    const session = new FakeRenewable(Date.now());
    session.answer = () => Promise.reject(new Error("the server answered 503"));
    keepRenewed(session, new FakePage());
    await vi.advanceTimersByTimeAsync(0);
    expect(session.renewals).toBe(1);
    await vi.advanceTimersByTimeAsync(RENEW_RETRY_MS);
    expect(session.renewals).toBe(2);
  });

  it("stops once the sign-in has ended", async () => {
    const session = new FakeRenewable(Date.now());
    session.answer = () => Promise.reject(new SignedOut("ended"));
    keepRenewed(session, new FakePage());
    await vi.advanceTimersByTimeAsync(10 * RENEW_RETRY_MS);
    expect(session.renewals).toBe(1);
  });

  it("stops when the Session closes, or when told to", async () => {
    const closing = new FakeRenewable(Date.now() + HOUR);
    keepRenewed(closing, new FakePage());
    closing.close();
    const told = new FakeRenewable(Date.now() + HOUR);
    keepRenewed(told, new FakePage())();
    await vi.advanceTimersByTimeAsync(2 * HOUR);
    expect(closing.renewals + told.renewals).toBe(0);
  });

  it("renews nothing for a sign-in that doesn't expire", async () => {
    const session = new FakeRenewable(null);
    keepRenewed(session, new FakePage());
    await vi.advanceTimersByTimeAsync(10 * HOUR);
    expect(session.renewals).toBe(0);
  });
});
