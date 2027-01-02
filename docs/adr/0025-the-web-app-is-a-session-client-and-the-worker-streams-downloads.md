# The web app is a client that opens a Session, and the Worker streams its downloads

> Its "no editing" is superseded by ADR 0057: Word and Excel files are edited in the browser, once that's built, in an editor on a hostname of its own. The rest stays.

Web access to a **Volume** (#209) is a file manager in the browser: browsing, downloads, new folders, renames, moves, deletes and uploads, with no editing. The browser could have reached the **Volume** through a separate HTTP API in the Worker. Instead it's a client like the Go one, opening a **Session** over the WebSocket and speaking `flarefs.v1`, and only downloads go through a route of their own.

- **One model for metadata and writes.**
  - Listings, operations and uploads go through the **Session**, so the browser gets **Share modes**, pushed changes and the **Generation** check as the Go client does, without a second implementation of them on the server.
  - A web upload over a file open for editing on a **Device** meets the same **Sharing violation** a mounted client would, and shows as **Locked**.
  - Listings update live from the same pushes that keep the clients' caches current.
- **Uploads chunk in the browser.**
  - The browser cuts files with FastCDC (ADR 0016) and hashes them with WebCrypto, then uses `MissingChunks`, the chunk endpoint, and `CreateFile` for a new file (ADR 0050) or `Commit` for one it replaces.
  - Its chunker is a TypeScript port, tested against files and boundaries shared with the Go chunker's tests, because deduplication against what **Devices** commit needs exactly the same chunks.
  - A new file is created with its content once its chunks are there, so an interrupted upload leaves no empty file. If the connection drops before the **Volume** answers, the app checks on its next **Session** whether the file was uploaded (ADR 0050). One being replaced is opened first, so that a **Locked** file is found before anything is sent, and held until its **Commit**. If it's no longer the file and **Generation** the user was asked about, the app asks again.
  - An upload cut off while it replaces a file would keep that file **Locked** for the dropped **Session**'s grace (ADR 0040). So the app's next `Hello` resumes that **Session**, listing no **Handles**, which releases them, and a page being closed ends its **Session** itself. It also resumes one that hadn't been answered about a file it was creating, so that nothing left on the old connection takes effect late. The app resumes nothing else: the upload is tried again from its start, and `MissingChunks` skips what was sent. *Amended by ADR 0057:* a tab with a document open in the editor lists its **Handle**, and so keeps the file.
  - Chunking in the Worker instead would cap uploads at the Worker's request size (100 MB on the Free and Pro plans) and spend its CPU and memory on large files.
- **Downloads are streamed by the Worker.**
  - A route streams a file's current **Generation** by ID, with `Range` and an `ETag`. A download is then an ordinary link: it goes to the browser's download manager, resumes, and a PDF or video opens in a tab. Reassembling chunks in JavaScript could do none of that well.
  - Chunks never change, so a **Commit** during a download can't mix two **Generations**.
  - A user's file shown on the app's own origin could run script with the user's access. So the route serves files as attachments, except PDF, raster images, audio, video and plain text, with `nosniff`, `Content-Security-Policy: sandbox` and `no-store`. Other sites can't frame or embed one either (#927): `frame-ancestors 'none'` and `Cross-Origin-Resource-Policy: same-origin`.
  - Audio and video get `sandbox allow-same-origin` instead (#927, #994). A browser opens them in a page of its own, which asks for the file again. Under `sandbox` alone that page has no origin, so the browser leaves the sign-in's cookies out of that request, and nothing plays. It's safe because the type comes from the route's own list, never from the file, `nosniff` holds the browser to it, and the sandbox still stops script and forms if both failed. `allow-scripts` must never join `allow-same-origin`: together they would let a user's file run script with the user's access.
- **The browser isn't a Device.** It sends no device ID, so it isn't given a cache key (ADR 0024), and it keeps no **Volume** content beyond the page's memory. A browser tab's connection is just a **Session**.

## Considered options

- **An HTTP API in the Worker** for listings, operations, downloads and uploads. It's simpler for the browser, but it's a second protocol whose **Share mode**, **Generation** and push behaviour would have to match the **Session**'s, uploads would be chunked in the Worker within its limits, and listings wouldn't update live without more machinery.
- **Downloads through the Session as well,** reassembling chunks in the browser. It keeps one path, but loses resumable downloads, the browser's download manager and opening files in a tab, and holds large files in memory.
- **The Go chunker compiled to WebAssembly.** It can't drift from the Go client, but it adds about 2 MB to the page and a Go step to the web build. Shared test files keep a TypeScript port from drifting just as well.
