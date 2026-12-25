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
  - The text of PDF, Word, Excel and PowerPoint files, as **Documents' text** below says.
  - Anything else, such as the older Office formats, OpenDocument files and archives, is refused with its type and size.
  - `diff_generations` compares sides of at most 1 MiB of text each, stops after 5,000 changed lines, and returns at most 256 KiB, cut at a hunk boundary with a count of the hunks left out. Sides whose chunks are the same are answered as identical without reading R2.
  - Listings return at most 200 entries a call, with a cursor, and never recurse. The Worker pages a whole `ReadDir`, so the protocol doesn't change for it.
- **Logged without names.** Each call writes one line to the Worker's logs: the **Principal**, the client, the tool, the **Volume**, the file ID, the result and the duration, and for a document its format, its size, the characters returned and how long their extraction took. File names stay out, as they do in the client's telemetry, and so do a document's text, title, author and other metadata.
- **Documents' text** (amended by #702). `read_file` and `read_generation` return the text of PDF, `.docx`, `.xlsx` and `.pptx` files, and of the macro-enabled `.docm`, `.xlsm` and `.pptm`, so agents in every app that reads text can read them.
  - **Taken out in a Dynamic Worker,** with a CPU limit of 5 seconds, no network and no bindings or keys, as a hostile file can take a parser's CPU and memory: a 0.4 MB PDF whose one page unzips to 400 MB kept PDF.js busy for over two minutes in triage. A file that runs it out of either is refused, and other requests aren't held up. A Worker deployed without the `DOCUMENTS` binding refuses documents and reads everything else.
  - **PDF.js through `unpdf`** for PDFs, and for Office files the runtime's own `inflateRawSync`, whose output limit stops a zip bomb at the limit rather than after it, and a small XML scanner of our own, which expands no DTD's entities. Only a document's text parts are read: never its macros, pictures or embedded files.
  - **Worked out from the content,** not the name: a ZIP archive is an Office document when its directory, at its end, has the parts of one. A compound file is an older format, or a newer one protected by a password, by its streams' names.
  - **Limits:** a document of at most 5 MiB, whose parts that are read come to at most 16 MiB unzipped, and whose text comes to at most 8 million characters, as a workbook's shared strings can make it far more than its parts and the Worker that takes it in serves everything else; and at most 100,000 characters a call, as Claude's apps keep about 150,000 in a result. PDFs and presentations are read on by page or slide, so a page near a long PDF's end is cheap to reach; Word and Excel files by an offset into their text. The limits are to be checked on a deployed Worker, which, unlike the local runtime, enforces the CPU limit and an isolate's 128 MB.
  - **Labelled:** each page, slide, sheet and Word part, and a PDF page with no text, so a scanned document isn't taken for blank. There's no text recognition. A result always notes that it may hold text a person reading the document wouldn't see, such as white text meant for an agent; what the file itself marks hidden is labelled where it is.
  - **Never kept.** Text is taken out again on each call: a stored copy would be content outside ADR 0023's encryption.
  - **The extraction is apart from the tools,** bytes in and labelled parts out with a version number, so that search by content (#705) can use it.

## Considered options

- **Only a local MCP server in the client,** over a mount. It serves no agent without a mount, and a generic filesystem server already does what it would.
- **RPC methods on the Volume's object** for each tool, without a **Session**. Fewer DO requests a call, but a second path into the **Volume** whose **Share mode** and **Generation** behaviour would have to match the **Session**'s, which ADR 0025 turned down for the web.
- **A separate Worker.** It would need the OAuth server's tokens and the **Volume** bindings anyway, for no gain.
- **Writes from the start.** Agent-driven deletes and overwrites need confirmation and audit decisions of their own, and the read costs should be measured first.
- **Search.** With no name index it means walking the tree, reading rows across the **Volume** on every call. It's left to #339.
- **Converting documents to text in the Worker.** It spends Worker CPU on every read of a large file, and was left for later, then taken up in #702, as above, for about 0.2 s of CPU a read.
- **Workers AI's `toMarkdown`** for documents. Much less code, and hostile files would be Cloudflare's to handle, but it lacks PowerPoint, sends each document to another service, documents no size limit, and can't be tested without an account.
- **Raw files in the result,** for the agent's app to read. The least work, and the only way to keep layout and pictures, but apps handle them unreliably: some save them to disk and show the agent a path, some have refused PDFs, and Claude's file transfers don't work for servers added by address, as FlareFS's are. They could be added once the main apps read them.
- **Writing the protocol by hand.** The spec dropped sessions and `initialize` in 2026-07-28; the official library follows such changes for us.

## Consequences

- **A new call in `flarefs.v1`** answers which **Principals** hold **Handles** on a file, for `get_info`. And `GetExtents` can name an earlier **Generation** from a file's history, for `read_generation`, as before only a `Restore`, which needs a **Handle** with write access, could reach one.
- **Cost:** each call is a Worker request, a DO request for the WebSocket upgrade and its messages at 20:1. An agent making 1,000 calls a day adds about 22k Worker requests and 25k DO requests a month. DO requests, the meter closest to its included amount, go from about 85% to 88%.
- **`@modelcontextprotocol/server` is a new dependency,** and `@modelcontextprotocol/client` a development one, for the tests. **`unpdf`** is another, at an exact version, for documents: PDF.js has had serious vulnerabilities, so its updates are to be taken promptly.
- **Documents' cost:** a quarter of the calls above reading a document of about 2 MB adds about 1.1M ms of Worker CPU a month (23% to 26% of what's included), at most 44k R2 reads, a Worker request each into the Dynamic Worker, and about 30 Dynamic Workers a month of the 1,000 included, as one is billed a day for each version of its code. The Worker grows from about 1.6 MB to 3.0 MB, with PDF.js.
- **Built in #337,** under #275.
