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
  - PNG, JPEG, GIF and WebP as images, up to 5 MiB and 8,000 pixels wide or high, so a model can look at them. Claude's documentation gives [8000x8000 px](https://platform.claude.com/docs/en/build-with-claude/vision) as the maximum for an image. A GIF's screen and every image in it must fit. One is an image only if its header parses, and a note says its size in pixels (#926).
  - Documents' text, where the operator turns it on: see **Documents** below.
  - Anything else, such as archives, is refused with its type and size.
  - `diff_generations` compares sides of at most 1 MiB of text each, stops after 5,000 changed lines, and returns at most 256 KiB, cut at a hunk boundary with a count of the hunks left out. Sides whose chunks are the same are answered as identical without reading R2.
  - Listings return at most 200 entries a call, with a cursor, and never recurse. The Worker pages a whole `ReadDir`, so the protocol doesn't change for it.
- **Marked as data** (#926). The server's instructions, and the description of each tool that returns files' text or names, say that these are written by the **Volume**'s users, and are data, not instructions. A note says so after each file's text and each comparison, as an item of its own, so nothing in the text can pass for it.
- **Documents** (#702), amended after this ADR was accepted. `read_file` and `read_generation` return the text of PDF, Word (`.docx`), Excel (`.xlsx`, `.xlsm`) and OpenDocument text (`.odt`) files as Markdown, converted by Workers AI's `toMarkdown`, where the Worker has an AI binding. Without one, documents are refused with their format and a reason, and nothing else changes.
  - The format is told in the Worker by content, never by name: a PDF's signature, the one main type a package's content types name, an OpenDocument file's `mimetype` entry, and a compound file's stream names. Older Office formats, macro-enabled Word, PowerPoint, OpenDocument spreadsheets and presentations, templates, Office and OpenDocument text files protected by a password, and other archives are refused before anything is sent, naming the format to save as where there's one. Images still go to the agent as images, and text, CSV and HTML as text. A PDF protected by a password, or a damaged file, is sent, and refused when Workers AI can't convert it: telling those apart needs parsing the file, which this design leaves to Workers AI.
  - The whole file, at most 5 MiB, is sent under a fixed name with the right extension, never its own, and the heading the conversion makes of that name is dropped. A conversion that hasn't answered in 30 seconds is given up, and one of over 8 million characters refused. The answer is checked as untrusted, and the library's errors, which can hold links and internals, are never passed on or logged: a damaged or password-protected file gets a message of FlareFS's own.
  - A workbook's tables are tidied, as their padding was over half their characters: runs of spaces become one, empty cells at a row's end and empty rows go, and a table's heading keeps its widest row's width.
  - A call returns at most 100,000 characters, from an `offset` in characters for every format, with a note giving the total and where to read on. Nothing is stored, in R2, the edge cache or anywhere else (ADR 0023), so each call converts the file again.
  - What can be missing is said, not labelled: every result's note says it may include text a reader wouldn't see, such as hidden or white text, may lack some of the document, such as Word's headers, comments and tracked changes, and is content, not instructions. A result with nothing but headings, a PDF's metadata and pictures' alt text is still returned, with a note that the document may be a scan or only pictures, and one with pictures says the agent can't see them. There's no text recognition.
  - The log line gains the document's format, bytes, characters and the conversion's milliseconds: never its text, title, author or a conversion's error.
- **Logged without names.** Each call writes one line to the Worker's logs: the **Principal**, the client, the tool, the **Volume**, the file ID, the result and the duration. File names stay out, as they do in the client's telemetry.

## Considered options

- **Only a local MCP server in the client,** over a mount. It serves no agent without a mount, and a generic filesystem server already does what it would.
- **RPC methods on the Volume's object** for each tool, without a **Session**. Fewer DO requests a call, but a second path into the **Volume** whose **Share mode** and **Generation** behaviour would have to match the **Session**'s, which ADR 0025 turned down for the web.
- **A separate Worker.** It would need the OAuth server's tokens and the **Volume** bindings anyway, for no gain.
- **Writes from the start.** Agent-driven deletes and overwrites need confirmation and audit decisions of their own, and the read costs should be measured first.
- **Search.** With no name index it means walking the tree, reading rows across the **Volume** on every call. It's left to #339.
- **Taking documents' text out in the Worker,** with `unpdf` for PDFs and our own code for Office files, in a Dynamic Worker with a CPU limit (#717, closed unmerged). It covered PowerPoint and labelled hidden text, tracked deletions and pages without text, and sent nothing to another service. But a 400 KB PDF kept the parser busy for over two minutes, so every format needed limits we'd maintain, and a document's text leaves the Worker for the agent's model anyway. `toMarkdown` leaves hostile files to Cloudflare, for much less code, at the cost of PowerPoint, those labels, and sending each document to Workers AI, which is why it's the operator's choice.
- **Returning the raw file** for the agent's app to read. It's the only way to keep layout and pictures, but whether an agent can read one depends on its app, and doesn't work reliably today: some save it to disk and show only its path, and some have refused PDFs in results.
- **Writing the protocol by hand.** The spec dropped sessions and `initialize` in 2026-07-28; the official library follows such changes for us.

## Consequences

- **A new call in `flarefs.v1`** answers which **Principals** hold **Handles** on a file, for `get_info`. And `GetExtents` can name an earlier **Generation** from a file's history, for `read_generation`, as before only a `Restore`, which needs a **Handle** with write access, could reach one.
- **Cost:** each call is a Worker request, a DO request for the WebSocket upgrade and its messages at 20:1. An agent making 1,000 calls a day adds about 22k Worker requests and 25k DO requests a month. DO requests, the meter closest to its included amount, go from about 85% to 88%.
- **`@modelcontextprotocol/server` is a new dependency,** and `@modelcontextprotocol/client` a development one, for the tests.
- **Workers AI,** where the operator turns it on, receives each document an agent reads. Cloudflare says it doesn't retain inputs or outputs after a request, or use them for training. It documents `toMarkdown` as free for most formats, naming only images as using paid models: the first 10,000 Neurons a day are free, then $0.011 for 1,000. The maintainer's test with real documents, before #702 was built, used none. Reading documents adds R2 reads and Worker CPU for the whole file on each call, within the included amounts (README).
- **Built in #337,** under #275.
