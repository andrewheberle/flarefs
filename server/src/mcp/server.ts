import { McpServer, createMcpHandler, fromJsonSchema } from "@modelcontextprotocol/server";
import type { Principal } from "../auth";
import { DATA_RULE, InFile, TOOLS, type Tool, type ToolContext, type ToolOutcome } from "./tools";

/** Where the MCP server is, on the API hostname (ADR 0035). */
export const MCP_PATH = "/mcp";

/**
 * What every tool is: it reads, and changes nothing. `openWorldHint` is
 * false as a tool reaches only the Volumes its user can read, and looks
 * nothing up elsewhere. Where the operator has turned reading documents on,
 * a document read is sent to Workers AI to be converted, which the
 * descriptions of the tools that do so say.
 */
const READ_ONLY = { readOnlyHint: true, destructiveHint: false, idempotentHint: true, openWorldHint: false } as const;

/**
 * Serves one request to the MCP server (ADR 0035), over Streamable HTTP:
 * the 2026-07-28 protocol, and the 2025 ones statelessly. The caller has
 * authenticated `principal` with a token for `/mcp`, and `context` holds
 * only the Volumes whose list includes them.
 */
export function serveMcp(request: Request, principal: Principal, context: ToolContext): Promise<Response> {
  const handler = createMcpHandler(() => mcpServer(principal, context), {
    legacy: "stateless",
    onerror: (err) => {
      console.error({ message: "serving MCP", error: err.message });
    },
  });
  return handler.fetch(request);
}

/** An MCP server with the read-only tools, for one request. No write tool is registered. */
function mcpServer(principal: Principal, context: ToolContext): McpServer {
  const server = new McpServer(
    { name: "flarefs", title: "FlareFS", version: "1" },
    {
      instructions: `Reads FlareFS Volumes: shared folders of files. Start with list_volumes, then list_folder. Paths use / and start at the Volume's root. ${DATA_RULE}`,
    },
  );
  for (const tool of TOOLS) {
    server.registerTool(
      tool.name,
      {
        title: tool.title,
        description: tool.description,
        inputSchema: fromJsonSchema(tool.inputSchema),
        annotations: { title: tool.title, ...READ_ONLY },
      },
      async (args: unknown) => {
        const outcome = await call(tool, principal, context, args);
        return { content: outcome.content, isError: outcome.isError };
      },
    );
  }
  return server;
}

/**
 * Runs `tool` and writes the call's log line: who, through which client,
 * which tool, Volume and file, the result and how long it took, and for a
 * document, its format, sizes and how long converting it took. No file
 * name, and nothing of a document's text, metadata or conversion errors,
 * reaches the log.
 */
async function call(tool: Tool, principal: Principal, context: ToolContext, args: unknown): Promise<ToolOutcome> {
  const began = Date.now();
  let outcome: ToolOutcome;
  try {
    outcome = await tool.run(context, args);
  } catch (thrown) {
    // A call that had found its file before it failed still names it.
    const err = thrown instanceof InFile ? thrown.cause : thrown;
    // Only the error's kind: a message can carry what the log line leaves
    // out, such as a chunk's hash.
    console.error({ message: "an MCP tool call failed", tool: tool.name, error: err instanceof Error ? err.name : "unknown" });
    outcome = {
      content: [{ type: "text", text: "The call failed; try again shortly." }],
      isError: true,
      file: thrown instanceof InFile ? String(thrown.file) : null,
      result: "failed",
      document: null,
    };
  }
  console.log({
    message: "mcp tool call",
    principal: principal.name,
    client: principal.client ?? null,
    tool: tool.name,
    volume: volumeOf(context, args),
    file: outcome.file,
    result: outcome.result,
    // A document's format and sizes, and how long it took to convert: never its text or metadata.
    ...(outcome.document === null ? {} : { document: outcome.document }),
    ms: Date.now() - began,
  });
  return outcome;
}

/** The Volume a call names, if it's one the Principal may use: anything else could be any text. */
function volumeOf(context: ToolContext, args: unknown): string | null {
  const volume: unknown = typeof args === "object" && args !== null ? Reflect.get(args, "volume") : undefined;
  return context.volumes.find((v) => v.id === volume)?.id ?? null;
}
