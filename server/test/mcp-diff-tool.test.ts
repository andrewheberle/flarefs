import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import {
  EntrySchema,
  GetExtentsResultSchema,
  HistoricGenerationSchema,
  Kind,
  ListGenerationsResultSchema,
  LookupResultSchema,
  type Reply,
} from "../src/gen/flarefs/v1/flarefs_pb";
import type { Call, WorkerSession } from "../src/mcp/session";
import { TOOLS, type ToolContext, type ToolOutcome } from "../src/mcp/tools";

const FILE = 7n;

/** Generation `g`'s one chunk: its hash is 32 bytes of `g`, and it holds "g<g>\n". */
function chunkHash(g: number): Uint8Array {
  return new Uint8Array(32).fill(g);
}

/**
 * A Volume holding one file, /f.txt, at Generation 2, which another Session
 * saves again, as Generation 3, just after this Session's call `commitAfter`.
 */
function racingVolume(commitAfter: number): ToolContext {
  let calls = 0;
  let current = 2;
  const answer = (call: Call): Reply["result"] => {
    if (call?.case === "lookup") {
      return {
        case: "lookup",
        value: create(LookupResultSchema, {
          entry: create(EntrySchema, { id: FILE, kind: Kind.FILE, generation: BigInt(current), writtenNs: BigInt(current) * 1_000_000_000n }),
        }),
      };
    }
    if (call?.case === "getExtents") {
      const g = call.value.fromGeneration === undefined || call.value.fromGeneration === 0n ? current : Number(call.value.fromGeneration);
      return {
        case: "getExtents",
        value: create(GetExtentsResultSchema, { generation: BigInt(g), size: 3n, extents: [{ sha256: chunkHash(g), length: 3 }] }),
      };
    }
    if (call?.case === "listGenerations") {
      return {
        case: "listGenerations",
        value: create(ListGenerationsResultSchema, {
          generations: Array.from({ length: current - 1 }, (_, i) =>
            create(HistoricGenerationSchema, { id: FILE, generation: BigInt(current - 1 - i), size: 3n, writtenNs: BigInt(current - 1 - i) * 1_000_000_000n }),
          ),
        }),
      };
    }
    throw new Error(`unexpected call ${String(call?.case)}`);
  };
  const session: WorkerSession = {
    call: (call) => {
      const result = answer(call);
      calls++;
      if (calls === commitAfter) {
        current++;
      }
      return Promise.resolve(result);
    },
    close: () => undefined,
  };
  const volume = { id: "v", label: "V", role: "editor" } as const;
  return {
    volumes: [volume],
    open: () => Promise.resolve(session),
    read: (_volume, hash) => Promise.resolve(new TextEncoder().encode(`g${String(Number.parseInt(hash.slice(0, 2), 16))}\n`)),
    converter: null,
  };
}

function diff(context: ToolContext): Promise<ToolOutcome> {
  const tool = TOOLS.find((t) => t.name === "diff_generations");
  if (tool === undefined) {
    throw new Error("no diff_generations tool");
  }
  return tool.run(context, { volume: "v", path: "/f.txt" });
}

function textOf(outcome: ToolOutcome): string {
  const first = outcome.content[0];
  return first?.type === "text" ? first.text : "";
}

describe("comparing Generations while another Session saves the file", () => {
  it("compares the current content with the Generation it replaced, whenever the save lands", async () => {
    // Saved between reading the current content and listing the history,
    // so the history lists the Generation that was current.
    const outcome = await diff(racingVolume(2));
    expect(outcome.isError).toBe(false);
    expect(textOf(outcome)).toMatch(/^--- generation 1 of file 7, modified [^\n]+\n\+\+\+ current content, generation 2 of file 7[,\n]/);
    expect(textOf(outcome)).toContain("-g1\n+g2\n");
  });

  it("leaves out a modified time the lookup gave for an earlier Generation", async () => {
    // Saved between the path's lookup and reading the current content.
    const outcome = await diff(racingVolume(1));
    expect(textOf(outcome)).toContain("+++ current content, generation 3 of file 7\n");
    expect(textOf(outcome)).toMatch(/^--- generation 2 of file 7,/);
  });
});
