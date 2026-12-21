import { tracing } from "cloudflare:workers";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ClientMessageSchema, Code } from "../src/gen/flarefs/v1/flarefs_pb";
import { annotate, attributesOf, traced, type CallCase, type SpanFacts } from "../src/tracing";

/** The attributes `facts` sets, without those left undefined, which the runtime ignores. */
function set(facts: SpanFacts): Record<string, unknown> {
  return Object.fromEntries(Object.entries(attributesOf(facts)).filter(([, value]) => value !== undefined));
}

describe("attributesOf", () => {
  it.each<[SpanFacts, Record<string, unknown>]>([
    [{}, {}],
    // As the client's spans name them.
    [{ call: "readDir" }, { "flarefs.call": "read_dir" }],
    [{ refusal: Code.MISSING_CHUNK }, { "flarefs.refusal": "CODE_MISSING_CHUNK" }],
    [{ bytes: 0 }, { "flarefs.bytes": 0 }],
    [{ chunks: 2 }, { "flarefs.chunks": 2 }],
    [{ auth: "pass", cache: "hit" }, { "flarefs.auth": "pass", "flarefs.cache": "hit" }],
    [{ result: "existed" }, { "flarefs.result": "existed" }],
    [{ phase: "sweep" }, { "flarefs.phase": "sweep" }],
  ])("records %j", (facts, want) => {
    expect(set(facts)).toEqual(want);
  });

  it("names every call", () => {
    const calls = ClientMessageSchema.oneofs.find((o) => o.localName === "call")?.fields ?? [];
    expect(calls.length).toBeGreaterThan(0);
    for (const { localName, name } of calls) {
      // The oneof's fields are what CallCase is made from.
      expect(set({ call: localName as CallCase })).toEqual({ "flarefs.call": name });
    }
  });
});

describe("annotate", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("does nothing when there's no span", () => {
    vi.spyOn(tracing, "getActiveSpan").mockReturnValue(undefined);
    expect(() => {
      annotate({ bytes: 1 });
    }).not.toThrow();
  });
});

describe("traced", () => {
  it("returns what the work returns, and passes on what it throws", async () => {
    expect(traced("chunk body read", {}, () => 1)).toBe(1);
    await expect(traced("chunk body read", {}, () => Promise.resolve(2))).resolves.toBe(2);
    await expect(traced("chunk body read", {}, () => Promise.reject(new Error("dropped")))).rejects.toThrow("dropped");
  });
});
