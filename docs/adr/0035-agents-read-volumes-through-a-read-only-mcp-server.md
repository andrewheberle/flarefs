# Agents read Volumes through a read-only MCP server in the Worker

Agents can reach a mounted **Volume** with any filesystem MCP server, but an agent with no mount, such as a claude.ai connector or a hosted agent, can't, and none can see what a mount doesn't show: **Generation history**, deleted files, or who has a file **Locked**. So the Worker serves an MCP server at `/mcp` on the API hostname, signed in through ADR 0034, and read-only to begin with.

- **A client like the others.**
  - Each tool call opens a short-lived **Session** to the **Volume**'s object over its WebSocket: `Hello`, its calls, then close. So **Share modes**, the **Generation** check and each **Volume**'s list of users apply exactly as for a mount, and there's no second way into the **Volume** (ADR 0025).
  - It isn't a **Device**, so it gets no cache key (ADR 0024), like the browser.
  - It takes only tokens issued for `/mcp`, and those open no **Session** on `/v1`. It also takes the keys of **Service accounts** with the `mcp` scope (ADR 0036).
- **Streamable HTTP only,** on the official `@modelcontextprotocol/server` v2, which implements the 2026-07-28 spec. The deprecated SSE transport isn't offered.
- **Read-only.** No write tool is registered, and each tool is annotated `readOnlyHint`:
  - `list_volumes`, `list_folder`, `get_info` (including whether a file is **Locked**, and by whose email), `read_file`;
  - `list_history`, `read_generation`, `diff_generations` (a unified diff of two **Generations** of a file's text) and `list_deleted`.
- **Bounded output.**
  - Text, if it's valid UTF-8, up to 256 KiB a call, with an offset and length to page through more.
  - PNG, JPEG, GIF and WebP as images, up to 5 MiB, so a model can look at them.
  - Anything else, such as Office documents, PDFs and archives, is refused with its type and size.
  - `diff_generations` compares sides of at most 1 MiB of text each, stops after 5,000 changed lines, and returns at most 256 KiB, cut at a hunk boundary with a count of the hunks left out. Sides whose chunks are the same are answered as identical without reading R2.
  - Listings return at most 200 entries a call, with a cursor, and never recurse. The Worker pages a whole `ReadDir`, so the protocol doesn't change for it.
- **Logged without names.** Each call writes one line to the Worker's logs: the **Principal**, the client, the tool, the **Volume**, the file ID, the result and the duration. File names stay out, as they do in the client's telemetry.

## Considered options

- **Only a local MCP server in the client,** over a mount. It serves no agent without a mount, and a generic filesystem server already does what it would.
- **RPC methods on the Volume's object** for each tool, without a **Session**. Fewer DO requests a call, but a second path into the **Volume** whose **Share mode** and **Generation** behaviour would have to match the **Session**'s, which ADR 0025 turned down for the web.
- **A separate Worker.** It would need the OAuth server's tokens and the **Volume** bindings anyway, for no gain.
- **Writes from the start.** Agent-driven deletes and overwrites need confirmation and audit decisions of their own, and the read costs should be measured first.
- **Search.** With no name index it means walking the tree, reading rows across the **Volume** on every call. It's left to #339.
- **Converting documents to text in the Worker.** It spends Worker CPU on every read of a large file, and can come later.
- **Writing the protocol by hand.** The spec dropped sessions and `initialize` in 2026-07-28; the official library follows such changes for us.

## Consequences

- **A new call in `flarefs.v1`** answers which **Principals** hold **Handles** on a file, for `get_info`. And `GetExtents` can name an earlier **Generation** from a file's history, for `read_generation`, as before only a `Restore`, which needs a **Handle** with write access, could reach one.
- **Cost:** each call is a Worker request, a DO request for the WebSocket upgrade and its messages at 20:1. An agent making 1,000 calls a day adds about 22k Worker requests and 25k DO requests a month. DO requests, the meter closest to its included amount, go from about 85% to 88%.
- **`@modelcontextprotocol/server` is a new dependency,** and `@modelcontextprotocol/client` a development one, for the tests.
- **Built in #337,** under #275.
