import { describe, expect, it } from "vitest";
import type { CallDefinition, CallTable } from "../src/volume/calls/definition";
import { CALLS } from "../src/volume/calls/table";

/**
 * What the table of calls says that no Reply shows for every call. Who may
 * make each of the rest is in roles.test.ts, and its size limit in
 * message-size.test.ts.
 */

describe("the table of calls", () => {
  const casesWhere = (is: (definition: CallTable[keyof CallTable]) => boolean): string[] =>
    Object.entries(CALLS).flatMap(([name, definition]) => (is(definition) ? [name] : [])).sort();

  it("has the calls about the Session itself need no more than a Viewer", () => {
    expect(CALLS.hello.needs).toBe("viewer");
    expect(CALLS.renew.needs).toBe("viewer");
  });

  it("says which calls can move names", () => {
    expect(casesWhere((d) => d.movesNames)).toEqual(["createFile", "open", "posixRename", "release", "rename", "restoreFolder", "unlink"]);
  });

  it("says which calls don't run inside one transaction", () => {
    expect(casesWhere((d) => d.runs === "on the connection")).toEqual(["hello", "renew"]);
    expect(casesWhere((d) => d.runs === "its own transaction")).toEqual(["commit", "restore", "restoreFolder"]);
  });

  it("doesn't compile without a call, or without what one has to state", () => {
    // tsc, which `npm run lint` runs, fails if any of these compiles.
    const { lookup, ...others } = CALLS;
    // @ts-expect-error -- lookup is missing.
    const table: CallTable = others;
    const { needs, bytes, movesNames, runs, answer } = lookup;
    const definitions: CallDefinition<"lookup">[] = [
      // @ts-expect-error -- needs is missing.
      { bytes, movesNames, runs, answer },
      // @ts-expect-error -- bytes is missing.
      { needs, movesNames, runs, answer },
      // @ts-expect-error -- movesNames is missing.
      { needs, bytes, runs, answer },
      // @ts-expect-error -- runs is missing.
      { needs, bytes, movesNames, answer },
      // @ts-expect-error -- answer is missing.
      { needs, bytes, movesNames, runs },
    ];
    expect(table).not.toHaveProperty("lookup");
    expect(definitions).toHaveLength(5);
  });
});
