# Spike S4: findings

Results of [#75](https://github.com/andrewheberle/flarefs/issues/75): which FastCDC average chunk size makes saving a file quickest, and does the chunk path hold up against a deployed Worker? Everything ran in December 2026 against the Worker deployed by hand on a custom domain, from Perth: from home (about 53 Mbit/s up) and from the office (about 8 Mbit/s up). The raw data is in `results/`, and the method was in the spike's `README.md`. Terms in bold are in the repo's `GLOSSARY.md`.

The spike's code was removed once it had served its purpose; it's in git history up to commit 817fe6e, under `spikes/s4-chunks/`.

## Answer

**A 256 KiB average** (64 KiB minimum, 1 MiB maximum) is recommended in place of today's 1 MiB. Uploading a save is limited by the uplink, and 256 KiB uploads the least at every file type tested, so it saves fastest from both places: about 3-6× less for Word documents and 2-2.5× less for the database stand-in than 1 MiB. The cost is slower cold reads, which take more requests, so the client should read with more requests in flight.

| Question | Result |
|---|---|
| Upload per save | Smallest at 256 KiB for every series. Word: 0.3-1.1 MiB median per save, against 1.7-3.3 MiB at 1 MiB. |
| Time to upload a save | Office: Word 0.3-1.1 s at 256 KiB, 1.7-3.3 s at 1 MiB. The 300 MiB database: 64 s against 176 s. |
| Cold reads | Slower at 256 KiB: at 8 in flight, 2.4 MiB/s from the office and 9.6 MiB/s from home, against 7.6 and 22.6 MiB/s at 1 MiB. |
| Streamed uploads | No difference from buffered, so the Worker keeps buffering. |
| Largest **Commit** | 400,000 extents in 8 s. The limit is the 32 MiB message size, at about 800,000, so `MAX_EXTENTS` stays at 400,000. That's a largest file of about 100 GiB at 256 KiB. |

## Transport

`s4 transport` sends 32 random chunks for each chunk size and number in flight. These rows are `put-new` (an upload the **Volume** doesn't have) and `get-first` (a download from R2, not the edge cache), at one and at eight requests in flight. The client uploads eight at once.

| From | Size | PUT p50, 1 | PUT MiB/s, 8 | GET p50, 1 | GET MiB/s, 8 | Cached GET MiB/s, 8 |
|---|---:|---:|---:|---:|---:|---:|
| Home | 256 KiB | 469 ms | 3.4 | 180 ms | 9.6 | 30.5 |
| Home | 1 MiB | 601 ms | 5.9 | 257 ms | 22.6 | 34.6 |
| Home | 4 MiB | 1069 ms | 6.3 | 324 ms | 31.8 | 35.4 |
| Office | 256 KiB | 429 ms | 1.06 | 207 ms | 2.4 | 9.0 |
| Office | 1 MiB | 1029 ms | 0.98 | 390 ms | 7.6 | 6.4 |
| Office | 4 MiB | 4223 ms | 0.95 | 685 ms | 5.8 | 6.7 |

- **Every PUT carries about 430 ms of fixed cost.** From home that shows: 256 KiB chunks reach only 3.4 MiB/s at eight in flight, against the uplink's 6.3.
- **From the office the uplink is the limit,** at about 1 MiB/s for every chunk size and from one request in flight. There, fewer bytes is all that matters.
- **Uploading a chunk the Volume already has costs nearly as much as a new one,** since the bytes are still sent: from the office the same, from home about half at 256 KiB. `MissingChunks` is what avoids it.
- **Reads are bound by per-request latency at small chunks,** so they gain from more in flight: 256 KiB from the office goes from 2.4 MiB/s at 8 to 3.4 at 16.
- **The edge cache works:** every second GET was a `hit`.
- **The office's first batch failed with `401`** for every request (the first four rows of `transport-office.jsonl`), because of a problem with the token file there. They're kept as recorded and left out of everything above.

### Streamed uploads

A temporary build streamed each upload into R2 instead of buffering it (`results/stream-switch.patch`). Two alternating rounds of each, at every size and at one and eight in flight, came out the same within run-to-run noise (`transport-stream-ab-home.txt`). The Worker keeps buffering, which lets it check the SHA-256 before writing.

## Deduplication

`s4 dedup` chunks each saved version with FastCDC (`fastcdc-v1.0.0`) and counts the bytes no earlier version had: what the save uploads after `MissingChunks`. The minimum is a quarter of the average and the maximum four times it, capped at the server's 4 MiB.

- **Word and Excel:** three Word documents (3.6-7.3 MiB) and two Excel workbooks (2.6-9.4 MiB), each saved four times, so three saves each.
- **PDFs:** each Word version exported to PDF, since an exported PDF replacing the last is a common write.
- **The database stand-in:** `sqlite-versions.py`, a 300 MiB invoicing database with eight rounds of edits, either to recent records or anywhere in it.

Median MiB uploaded per save:

| Series | 256K | 512K | 1M | 2M | File size |
|---|---:|---:|---:|---:|---:|
| Word 1 | 0.3 | 0.7 | 1.7 | 4.0 | 6.9-7.3 MiB |
| Word 2 | 1.1 | 3.9 | 3.2 | 5.9 | 5.9-6.3 MiB |
| Word 3 | 0.4 | 0.9 | 2.5 | 3.7 | 3.6-3.7 MiB |
| Excel 1 | 2.0 | 2.6 | 2.6 | 2.6 | 2.6-2.7 MiB |
| Excel 2 | 5.5 | 5.6 | 6.3 | 7.3 | 5.4-9.4 MiB |
| PDF 1 | 1.0 | 1.6 | 1.6 | 1.6 | 1.6-1.7 MiB |
| PDF 2 | 3.9 | 3.9 | 3.9 | 3.9 | 3.8-3.9 MiB |
| PDF 3 | 2.6 | 2.6 | 2.6 | 2.6 | 2.6-2.6 MiB |
| Database, recent edits | 68 | 110 | 173 | 240 | 300 MiB |
| Database, scattered edits | 131 | 198 | 262 | 295 | 300 MiB |

- **Word documents deduplicate well at 256 KiB:** most saves upload under a fifth of the file. Unchanged parts of the package, such as embedded media, come through as the same chunks, and larger chunks are more likely to take an edit with them.
- **Excel workbooks and PDFs are close to full rewrites at any size.** A workbook's sheets are compressed inside the package, and a PDF export rewrites the file: one workbook's last two versions differ by 17 bytes in size but share only half their chunks. Smaller chunks help a little, and never hurt.
- **128 KiB** was tried on the Office files as well, and gained little on 256 KiB: smaller on some series, larger on others.

## Time to upload a save

The median upload per save, divided by the PUT throughput at eight in flight from each place. 512 KiB and 2 MiB throughput weren't measured, so they're interpolated between their neighbours. A **Commit** adds one round trip and its message: small for these files at any size.

| Series | 256K home | 256K office | 1M home | 1M office | 2M home | 2M office |
|---|---:|---:|---:|---:|---:|---:|
| Word 1 | 0.1 s | 0.3 s | 0.3 s | 1.7 s | 0.7 s | 4.1 s |
| Word 2 | 0.3 s | 1.1 s | 0.5 s | 3.3 s | 1.0 s | 6.1 s |
| Word 3 | 0.1 s | 0.4 s | 0.4 s | 2.5 s | 0.6 s | 3.8 s |
| Excel 1 | 0.6 s | 1.9 s | 0.4 s | 2.7 s | 0.4 s | 2.7 s |
| Excel 2 | 1.6 s | 5.2 s | 1.1 s | 6.4 s | 1.2 s | 7.6 s |
| PDF 2 | 1.1 s | 3.7 s | 0.7 s | 4.0 s | 0.6 s | 4.0 s |
| Database, recent | 20 s | 64 s | 29 s | 176 s | 39 s | 248 s |
| Database, scattered | 39 s | 123 s | 44 s | 266 s | 48 s | 305 s |

From the office, 256 KiB is fastest for every series. From home it's fastest for Word and the database, and up to 0.5 s slower for files that are rewritten whole, where the fixed cost of each PUT shows.

## The cost of 256 KiB

- **Cold reads are slower,** as above: a 10 MiB document not yet on the machine takes about 4 s to read from the office at eight in flight, against about 1.3 s at 1 MiB. Reading with more in flight narrows the gap, and the edge cache and a local cache answer repeats. A save happens every time, but a cold read happens once per file on each machine.
- **Four times the chunks:** four times the R2 writes for new data (about US$0.02 per GiB instead of $0.005 at today's Class A price), and four times the extents and chunk rows in each **Volume**.
- **A smaller largest file:** 400,000 extents is about 100 GiB at a 256 KiB average, down from about 400 GiB.
- **Larger Commit messages for large files:** each Commit sends the file's whole extent list, about 40 bytes an extent. A 10 GiB file is about 40,000 extents, 1.6 MB, under 2 s from the office.

## Commit size

`commit-probe.ts` commits N extents of one chunk to a new file, reads them back with `GetExtents`, and asks `MissingChunks` about N hashes (`results/commit-probe.txt`). Times include sending the message from home.

| Extents | Commit | GetExtents | MissingChunks | Build |
|---:|---:|---:|---:|---|
| 100,000 | 2.1 s | 0.6 s | | `main` |
| 250,000 | 4.8 s | 1.0 s | | `main` |
| 400,000 | 8.0 s | 1.3 s | 8.5 s | `main` |
| 600,000 | 10.8 s | 1.8 s | 11.2 s | test build |
| 800,000 | 15.0 s | 2.3 s | 15.4 s | test build |

At 800,000 extents the message is about 30 MB, close to the WebSocket's 32 MiB limit, so message size, not the Durable Object, sets the ceiling. 400,000 leaves a margin of two.

## Not covered

- **VM disks:** skipped. A mounted disk image rewritten in place is a case FlareFS doesn't aim to serve well, and the client README lists it under files it isn't suited for.
- **PSTs:** not tested, since PST files are rarely written today.
- **Real single-user databases** such as MYOB: SQLite stood in.
- **Fewer and smaller files than planned:** 2.6-9.4 MiB rather than 5-50 MiB, with three saves each rather than 5-10. They were the largest Word and Excel files to hand, and the pattern was consistent across series.
- **One run from each place,** with 512 KiB and 2 MiB throughput interpolated.

## What changes

- **The client:** `ChunkMin`, `ChunkTarget` and `ChunkMax` in `client/internal/work/chunk.go` become 64 KiB, 256 KiB and 1 MiB (ADR 0016). Changing them changes every chunk boundary, so it's best done before any real data is stored. It's a change of its own, not part of this spike.
- **The server:** nothing. It keeps buffering uploads, the 4 MiB chunk limit and `MAX_EXTENTS` of 400,000.
- **Follow-up:** reading with more than eight requests in flight, to recover cold-read speed at small chunks.
