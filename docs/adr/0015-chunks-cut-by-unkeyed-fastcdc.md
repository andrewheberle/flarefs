# Chunks are cut by unkeyed FastCDC

Status: built. Decided 4 December 2026.

The client cuts a **Working copy** into chunks with go-cdc-chunkers' `fastcdc-v1.0.0`, with no key. The target is FastCDC's only tuning, and spike S4 (#75) picked 256 KiB (ADR 0016); FastCDC needs a power of two. The comparison below was measured at a 256 KiB minimum, 1 MiB target and 4 MiB maximum, before S4. The algorithm is named by its version, so library updates keep its cut points: v1.1.0 and v2.0.0 cut byte-for-byte the same chunks.

FastCDC was assumed by the design review rather than compared, so before the first deploy every chunker go-cdc-chunkers v2 registers was measured at these sizes, on an i5-1335U laptop. The measure that matters is what an edit re-uploads, averaged over 40 random edit positions (KiB):

| Chunker | 64 MiB of random data | 125 MiB tar of documentation |
|---|---:|---:|
| `fastcdc-v1.0.0` | 1,204 | 1,440 |
| `fastcdc4stadia` | 1,306 | 2,295-2,303 |
| `jc-v1.1.0` | 1,424-2,599 | 4,419-4,771 |

The ranges cover a 7-byte insert, a 100-byte delete and a 4 KiB overwrite. FastCDC's normalised chunking keeps sizes close to the target (1,193 KiB average, 322 KiB standard deviation, none cut at the maximum), so an edit costs about one average chunk. JC's sizes spread from the minimum to past 1.7 MiB (783 KiB average, 762 KiB standard deviation), and an edit often lands in a large chunk or moves more than one cut.

## Considered Options

- **JC (`jc-v1.1.0`).** It chunks at 6.5 GB/s against FastCDC's 1.6 GB/s, but every chunk is also hashed with SHA-256 at about 1.7 GB/s, so a **Commit**'s chunking and hashing gets only about 1.6× faster, for 1.2-3× more upload per edit. Upload over the WAN costs more than local CPU, and #89 is the better route to faster **Commits** of large files.
- **FastCDC for Stadia (`fastcdc4stadia`).** Re-uploads more than `fastcdc-v1.0.0` on real files, and has no versioned name, so its cut points could change in a library update.
- **UltraCDC (`ultracdc-v1.0.0`) and the older keyed FastCDC (`kfastcdc`).** Both use fixed masks made for an 8-10 KiB average and ignore the target, so at these sizes they cut just after the minimum. UltraCDC also fails to resynchronise: one 7-byte insert re-uploaded 32-63 MiB.
- **Fixed-size chunks (`fixed-v1.0.0`).** An insert or delete re-uploads everything after it.
- **FastCDC with a key.** `fastcdc-v1.0.0` takes a key, which derives a secret Gear table and moves every cut point without changing chunk sizes. Its purpose is to stop someone who sees only chunk sizes from recognising known files by their pattern of sizes. FlareFS has no such observer today: R2 and the **Volume** hold the content itself, and chunks are named by the SHA-256 of their plaintext, which identifies known content more directly than sizes do. A key would also have to be shared by every client of a **Volume** and kept from the server, which is the key management of client-side encryption without its protection. Even with encryption, keyed chunking of this kind isn't a reliable defence: in 2025 two papers ([Truong et al.](https://eprint.iacr.org/2025/558), [Alexeev et al.](https://eprint.iacr.org/2025/532)) recovered the keys of the keyed chunkers in Borg, Restic, Tarsnap and others from known or chosen files. Borg's documentation notes that its keyed hash is linear in its key material. The Gear hash is too, as a sum of table entries, so it's likely open to the same approach, though that wasn't tested here. (Note, January 2027: since ADR 0023, R2 holds new chunks encrypted and under keyed names, so what this says of R2 is true only of chunks from before it. That ADR weighs the sizes that still show.)

## Consequences

- Chunking decisions belong with client-side encryption (Phase 5), if it's ever built. That design would need chunk names that aren't plaintext hashes, and chunk-size protection that holds up, such as Truong et al.'s construction. Its new cut points would cost nothing extra then, because encrypting already means uploading every chunk again.
- Changing the chunker or the target after the first deploy changes the cut points of new **Commits**: each file uploads in full the next time it's changed, once, and its old chunks stay until garbage collection. So spike S4 settles the target before then.
- These numbers come from one machine and synthetic edits. Office documents are zip archives, whose edits rewrite compressed parts, so they deduplicate less with any chunker; that doesn't change the ranking.
