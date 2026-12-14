# A Working copy is sparse over the content it was filled from

When the last **Handle** on a file closes, its clean **Working copy** is deleted. The next first write then copied the whole file into a new one before it could go ahead: from the chunk cache if it held the file, from R2 if not. #369's scenarios measured that copy for a 256 MiB file at 11.6 s cold and 0.6 s warm on Linux, so a 20 GiB PST cost about 45 s each time Outlook started, even with every chunk cached, and a PST larger than the chunk cache came from R2 each time ([#371](https://github.com/andrewheberle/flarefs/issues/371)). #370 had already made each **Commit** read only around what changed. The first write's copy was the only part of saving still proportional to the file's size.

A **Working copy** is now sparse.

- **The fill copies nothing.** The first write saves the extents of the **Generation** being written, sealed, beside the copy as `<id>.base`, and makes the copy's content file the file's size, all holes. Only then does the write go ahead.
- **A block never written reads from the base.** A sealed block can't be all zeros, as its nonce is random, so a slot of zeros is a block never written. Below the copy's **horizon**, such a block reads from the base's chunks, through the chunk cache, with its readahead. At or above the horizon, it reads as zeros. The horizon is the smallest size the copy has been since it was filled, so content a truncation cut off doesn't come back when the file grows again. Growing leaves holes too, rather than writing sealed zeros.
- **No new format.** A copy without a base, as a created file's or one truncated to nothing when opened, works as before. Existing leftovers recover as they did.
- **A snapshot copies only what was written.** For a **Commit** that cuts only what changed, it copies the written blocks around each change, and other written blocks only if the cut or an upload reads them, as #370's partial snapshots do. Blocks never written read from the base, which can't change, so a write to one during the **Commit** can't reach it. The snapshot reads the base through a source of its own, which fetches the chunks around each change at once and nothing ahead of them, so the downloads a **Commit** makes don't depend on the order its reads happen to run in.
- **The base moves on with each Commit.** Once a **Commit** lands, the copy's base becomes that **Generation**, and `<id>.base` is saved again. Blocks never written hold the same bytes in both, and the new one's chunks are those the **Volume** keeps. A replaced **Generation**'s chunks may be deleted 31 days after their last reference (ADR 0022), and a mail client keeps its mailbox open for longer than that.
- **Shrinking below the horizon saves the new horizon first.** A crash after that leaves the copy reading zeros where it should, never content the truncation removed.
- **Recovery reads the base.** A **Recovered copy** of a sparse leftover reads its blocks never written through `<id>.base`. A block whose chunk is gone from the **Volume** reads as zeros and counts among the blocks lost, as a torn one does (ADR 0014). While the client runs, a read of such a block fails, and so does a **Commit** that needs it, leaving the copy dirty.
- **On Windows, the content file is marked sparse,** as NTFS otherwise keeps a file's unwritten ranges as zeros on disk. If that fails, the copy still works and uses more disk, and the client logs it at debug level.

## Considered options

- **Keeping clean Working copies after close,** as a cache checked against the file's current **Generation**. It needs no change to how a copy is read. But it keeps a second whole copy of each large file beside the chunk cache, needs its own size limit and eviction, and still copies the whole file whenever another machine has saved it since.
- **Filling in the background after the first write,** which waits only for the blocks that write touches. It's cheaper to build, but still reads, decrypts and re-encrypts the whole file every time.
- **A map of the blocks written, saved beside the copy,** rather than treating a slot of zeros as never written. It needs its own crash ordering against the blocks it describes, where a slot of zeros is already on disk exactly when the block is.
- **Fetching only the Generation number at recovery,** and its extents from **Generation history**. History thins a **Generation** out after a day, so recovery would fail for a copy left longer than that.

## Consequences

- A **Working copy** opened to write is sparse, so reads of its blocks never written can wait on the network as reads of a file not being written do. A **Commit** after a cold open fetches the chunks around each change that the cache lacks: #369's scenario now downloads 19 chunks at its first flush, where the fill downloaded 910 before.
- `<id>.base` holds about 36 bytes for each extent, about 3 MB for a 20 GiB file, written at the fill and after each **Commit**, locally.
- **Cost:** for the README's office, billable usage doesn't change. Reopening a large file whose chunks aren't cached, as one larger than the chunk cache, now downloads only the chunks a save reads rather than the whole file, which saves R2 Class B reads and Worker requests. The README's table doesn't move.
