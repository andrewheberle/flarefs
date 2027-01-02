import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ANSWER_LIMIT_MS, RequestFailed, SignedOut, fetchAccount, parseAccount, parseRenewal, renewSession, signInHref } from "../src/api";

describe("parseAccount", () => {
  it("accepts the Worker's answer", () => {
    const value = { email: "a@example.com", volumes: [{ id: "dev", label: "Dev" }] };
    expect(parseAccount(value)).toEqual(value);
  });

  it.each([
    { name: "null", value: null },
    { name: "no email", value: { volumes: [] } },
    { name: "no Volumes", value: { email: "a@example.com" } },
    { name: "a Volume without a label", value: { email: "a@example.com", volumes: [{ id: "dev" }] } },
    { name: "a Volume that isn't an object", value: { email: "a@example.com", volumes: ["dev"] } },
  ])("refuses $name", ({ value }) => {
    expect(() => parseAccount(value)).toThrow();
  });
});

describe("fetchAccount", () => {
  it("asks the Worker", async () => {
    const urls: string[] = [];
    const fetcher = (input: string): Promise<Response> => {
      urls.push(input);
      return Promise.resolve(Response.json({ email: "a@example.com", volumes: [] }));
    };
    await expect(fetchAccount(fetcher as typeof fetch)).resolves.toEqual({ email: "a@example.com", volumes: [] });
    expect(urls).toEqual(["/api/volumes"]);
  });

  it("throws SignedOut when the browser isn't signed in", async () => {
    const fetcher = (): Promise<Response> => Promise.resolve(new Response("Sign in first", { status: 401 }));
    await expect(fetchAccount(fetcher)).rejects.toBeInstanceOf(SignedOut);
  });

  /** An answer cut off partway through its body. */
  const cutOff = (): Response =>
    new Response(
      new ReadableStream({
        start: (controller) => {
          controller.error(new TypeError("network error"));
        },
      }),
    );

  it.each([
    { name: "an error's status", answer: () => Promise.resolve(new Response("no", { status: 500 })), fault: { kind: "status", status: 500 } },
    { name: "no answer", answer: () => Promise.reject(new TypeError("Failed to fetch")), fault: { kind: "no-answer" } },
    { name: "an answer cut off", answer: () => Promise.resolve(cutOff()), fault: { kind: "no-answer" } },
    { name: "an answer that isn't JSON", answer: () => Promise.resolve(new Response("<html>")), fault: { kind: "unexpected-answer" } },
    { name: "an answer of another shape", answer: () => Promise.resolve(Response.json({ volumes: [] })), fault: { kind: "unexpected-answer" } },
  ])("throws RequestFailed with $name", async ({ answer, fault }) => {
    const failure = await fetchAccount(answer).catch((err: unknown) => err);
    expect(failure).toBeInstanceOf(RequestFailed);
    expect(failure).toMatchObject({ fault });
  });
});

describe("signInHref", () => {
  it.each([
    { path: "/", want: "/login?next=%2F" },
    { path: "/v/dev/Docs/", want: "/login?next=%2Fv%2Fdev%2FDocs%2F" },
    { path: "/v/dev/a b?x=1", want: "/login?next=%2Fv%2Fdev%2Fa%20b%3Fx%3D1" },
  ])("comes back to $path", ({ path, want }) => {
    expect(signInHref(path)).toBe(want);
  });
});

describe("renewSession", () => {
  it("posts the Session's ID to the Volume's renewal route, and reads the expiry", async () => {
    const requests: { url: string; init: RequestInit | undefined }[] = [];
    const fetcher = (url: string, init?: RequestInit): Promise<Response> => {
      requests.push({ url, init });
      return Promise.resolve(Response.json({ expiresMs: "1800000000000", cachesStale: true }));
    };
    await expect(renewSession("my vol", "s1", fetcher as typeof fetch)).resolves.toEqual({
      kind: "renewed",
      expiresMs: 1_800_000_000_000,
      cachesStale: true,
    });
    expect(requests[0]?.url).toBe("/v1/volumes/my%20vol/session/renew");
    expect(requests[0]?.init?.method).toBe("POST");
    expect(requests[0]?.init?.body).toBe(JSON.stringify({ session: "s1" }));
  });

  it.each([
    { status: 401, kind: "signed-out" },
    { status: 404, kind: "ended" },
    { status: 409, kind: "ended" },
    { status: 503, kind: "unavailable" },
  ])("answers $kind to a $status", async ({ status, kind }) => {
    const fetcher = (): Promise<Response> => Promise.resolve(new Response("no", { status }));
    await expect(renewSession("dev", "s1", fetcher)).resolves.toMatchObject({ kind });
  });

  it("answers unavailable when the request fails", async () => {
    const fetcher = (): Promise<Response> => Promise.reject(new TypeError("Failed to fetch"));
    await expect(renewSession("dev", "s1", fetcher)).resolves.toMatchObject({ kind: "unavailable", failure: { fault: { kind: "no-answer" } } });
  });
});

describe("parseRenewal", () => {
  it.each([
    { name: "null", value: null },
    { name: "no caches_stale", value: { expiresMs: "1" } },
    { name: "a numeric expiry", value: { expiresMs: 1, cachesStale: false } },
    { name: "an expiry that isn't a number", value: { expiresMs: "soon", cachesStale: false } },
  ])("refuses $name", ({ value }) => {
    expect(() => parseRenewal(value)).toThrow();
  });

  it("accepts a sign-in that doesn't expire", () => {
    expect(parseRenewal({ expiresMs: null, cachesStale: false })).toEqual({ kind: "renewed", expiresMs: null, cachesStale: false });
  });
});

describe("a request that isn't answered", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  /** Rejects once `signal` aborts, as a browser's fetch does, and never otherwise. */
  const ended = (signal: AbortSignal | null | undefined): Promise<never> =>
    new Promise((_, reject) => {
      signal?.addEventListener("abort", () => {
        reject(new DOMException("signal is aborted without reason", "AbortError"));
      });
    });
  const silent: typeof fetch = (_, init) => ended(init?.signal);
  /** An answer whose headers come, and whose body stops partway. */
  const stalled: typeof fetch = (_, init) =>
    Promise.resolve(
      new Response(
        new ReadableStream({
          start: async (controller) => {
            controller.enqueue(new TextEncoder().encode('{"email":'));
            await ended(init?.signal).catch((err: unknown) => {
              controller.error(err);
            });
          },
        }),
      ),
    );

  it.each([
    { name: "no headers", fetcher: silent },
    { name: "half a body", fetcher: stalled },
  ])("is given up after 30 seconds, with $name", async ({ fetcher }) => {
    const outcomes: unknown[] = [];
    void fetchAccount(fetcher).catch((err: unknown) => outcomes.push(err));
    void renewSession("dev", "s1", fetcher).then((renewal) => outcomes.push(renewal));
    await vi.advanceTimersByTimeAsync(29_999);
    expect(outcomes).toEqual([]);
    await vi.advanceTimersByTimeAsync(1);
    expect(outcomes).toHaveLength(2);
    expect(outcomes).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ fault: { kind: "no-answer" } }),
        expect.objectContaining({ kind: "unavailable", failure: new RequestFailed({ kind: "no-answer" }) }),
      ]),
    );
  });

  it("leaves nothing to run out once it's answered", async () => {
    await fetchAccount(() => Promise.resolve(Response.json({ email: "a@example.com", volumes: [] })));
    expect(vi.getTimerCount()).toBe(0);
    expect(ANSWER_LIMIT_MS).toBe(30_000);
  });
});
