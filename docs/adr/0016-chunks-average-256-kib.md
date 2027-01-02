# Chunks average 256 KiB

Status: built. Decided 4 December 2026.

The client cuts a **Working copy** with FastCDC (ADR 0015) at a 256 KiB target, a 64 KiB minimum and a 1 MiB maximum: a quarter and four times the target, as before. Spike S4 (#75, `docs/spikes/s4-chunks/FINDINGS.md`) measured the deployed Worker from home and the office in Perth, and chunked saved versions of Word documents, Excel workbooks, exported PDFs and a SQLite database at 256 KiB to 2 MiB.

Uploading a save is limited by the uplink. From the office (about 1 MiB/s up) every chunk size uploads at the same rate, so the size that uploads the fewest bytes saves fastest, and 256 KiB uploads the least for every file tested: a Word save's median upload was 0.3-1.1 MiB, against 1.7-3.3 MiB at 1 MiB, and a 300 MiB database's 68 MiB against 173 MiB. Excel workbooks and PDFs are close to full rewrites at any size, and smaller chunks never made them worse. From home (about 6 MiB/s up), every upload's fixed cost of about 430 ms means 256 KiB chunks reach only 3.4 MiB/s at eight in flight, but it still saves Word documents and the database fastest.

## Considered Options

- **1 MiB, the design review's proposal.** 3-6× more upload per Word save, and from the office 1.7-3.3 s per save instead of 0.3-1.1 s. Cold reads are about 3× faster.
- **512 KiB.** Between the two on reads, but a Word save uploaded 2-3.5× more than at 256 KiB (0.7-3.9 MiB).
- **128 KiB.** Gained little on 256 KiB in upload, smaller for some files and larger for others, with twice the requests.
- **2 MiB and above.** Uploads the most. FastCDC's 4× maximum would also pass the server's 4 MiB chunk limit above 1 MiB.

## Consequences

- Cold reads, of a file not yet on the machine, are slower: at eight in flight 2.4 MiB/s from the office against 7.6 MiB/s at 1 MiB. Reads are bound by each request's latency, so reading with more in flight narrows the gap; the edge cache and the client's own cache answer repeats.
- Four times the chunks of 1 MiB: four times the R2 writes and reads per byte, which stay inside the free allowance for an office (design review §5.3), and four times the extents and chunk rows in a **Volume**.
- The largest file is about 100 GiB: `MAX_EXTENTS` stays at 400,000, which the 32 MiB message limit allows twice over.
- A **Commit** that sends the file's whole extent list, about 40 bytes an extent, grows four times as fast with file size: 1.6 MB for a 10 GiB file. Every **Commit** did when this was decided. Since ADR 0039, most send only what changed.
- The change lands before any real data is stored. After that, changing the target again would make each file upload in full on its next change, once (ADR 0015).
