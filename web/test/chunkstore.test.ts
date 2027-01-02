import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { RequestFailed, SignedOut } from "../src/api";
import { chunkStore } from "../src/chunkstore";

const HASH = new Uint8Array(32).fill(0xab);
const BYTES = new Uint8Array([1, 2, 3]);
const never = new AbortController().signal;

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

/** A fetch that answers each request with the next of `answers`: a status, or a network failure. */
function answering(...answers: (number | "offline")[]): { readonly fetcher: typeof fetch; readonly requests: { readonly url: unknown; readonly init: RequestInit | undefined }[] } {
  const requests: { url: unknown; init: RequestInit | undefined }[] = [];
  return {
    requests,
    fetcher: (url, init) => {
      requests.push({ url, init });
      const answer = answers.shift() ?? 201;
      return answer === "offline" ? Promise.reject(new TypeError("Failed to fetch")) : Promise.resolve(new Response(null, { status: answer }));
    },
  };
}

describe("chunkStore", () => {
  it("puts a chunk at its hash on the Volume's chunk route", async () => {
    const { fetcher, requests } = answering(201);
    await chunkStore("my vol", fetcher).put(HASH, BYTES, never);
    expect(requests).toMatchObject([{ url: `/v1/volumes/my%20vol/chunks/${"ab".repeat(32)}`, init: { method: "PUT", body: BYTES } }]);
  });

  it("tries again after a failure that may pass", async () => {
    const { fetcher, requests } = answering("offline", 503, 429, 200);
    const put = chunkStore("dev", fetcher).put(HASH, BYTES, never);
    await vi.runAllTimersAsync();
    await put;
    expect(requests).toHaveLength(4);
  });

  it.each([
    { name: "the server fails it", answer: 503, fault: { kind: "status", status: 503 } },
    { name: "the network fails it", answer: "offline", fault: { kind: "no-answer" } },
  ] as const)("gives up in the end if $name", async ({ answer, fault }) => {
    const { fetcher, requests } = answering(...Array<typeof answer>(20).fill(answer));
    const put = expect(chunkStore("dev", fetcher).put(HASH, BYTES, never)).rejects.toEqual(new RequestFailed(fault));
    await vi.runAllTimersAsync();
    await put;
    expect(requests).toHaveLength(6);
  });

  it.each([
    { status: 400, name: "a refusal", want: new RequestFailed({ kind: "status", status: 400 }) },
    { status: 401, name: "the end of the sign-in", want: new SignedOut("the sign-in has ended") },
  ])("doesn't try again after $name", async ({ status, want }) => {
    const { fetcher, requests } = answering(status);
    await expect(chunkStore("dev", fetcher).put(HASH, BYTES, never)).rejects.toEqual(want);
    expect(requests).toHaveLength(1);
  });

  it("stops waiting to try again once it's aborted", async () => {
    const { fetcher, requests } = answering(503);
    const abort = new AbortController();
    const put = expect(chunkStore("dev", fetcher).put(HASH, BYTES, abort.signal)).rejects.toThrow("cancelled");
    await vi.advanceTimersByTimeAsync(100);
    abort.abort(new Error("cancelled"));
    await put;
    expect(requests).toHaveLength(1);
  });
});
