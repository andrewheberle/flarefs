# Extent lists are cut by content into pages that Generations share

ADR 0012 stores each **Generation**'s extent list whole, in pages of 1,024 extents, each extent with its offset. One inserted chunk changes every page after it, and **Generation history** (ADR 0022) keeps a full copy of the list for each **Generation**. For a 5 GiB file of 20,000 extents, a **Commit** that changed one chunk wrote 20 pages, 0.88 MB, and the README's five such files held about 0.5 GB of history's pages ([#372](https://github.com/andrewheberle/flarefs/issues/372)). What a **Commit** stores should grow with what it changed, not with the file. This supersedes ADR 0012, whose reason for packing extents rather than giving each a row still holds.

- **Pages are cut by content.** A page ends after an extent whose SHA-256 has its low 10 bits zero, which is 1 in 1,024, or at 4,096 extents, about 147 KB. Where a page ends depends only on the extents since it began, so a change alters the page or two around it, and every later page is the same, byte for byte.
- **A page holds at least 64 extents,** unless it's the last. A file can repeat one chunk many times, as a disk image's zeros do. If that chunk's hash ended a page, each repeat would be a page, and the list of pages would pass a Durable Object's 2 MB row limit. With the minimum, the 400,000 extents a **Commit** may carry have an index of at most 275 KB. The cost is that a change can now and then alter one page more, when it moves a page's start to within 64 extents of the next boundary.
- **Pages have no offsets.** A page packs each extent's length and SHA-256, 36 bytes. Nothing on the server read the offsets, and they would make a page depend on where in the file it is.
- **Pages are named by their own SHA-256 and shared.** A `pages` row is one distinct page, whichever **Generations** and files name it. A **Generation** has one row of its own, in `generations`: an index of its pages in order, with each one's extent count and how many bytes of the file it covers.
- **A list of one page is stored in the Generation's own row.** So a typical Office document stays at one row written for each **Commit**, and one read.
- **A Commit writes only the pages its base doesn't name.** The base **Generation** joins the file's history in the same transaction, which keeps its pages.
- **The garbage collection run collects pages.** Expiring a **Generation** removes only its own row. A new last phase then reads the index of every **Generation** that has one into a set in memory, and deletes the pages outside it.
  - **Commits** land between its batches. Each page's row holds the run in progress when it was last written, and the phase keeps the pages of its own run. A **Commit** naming a page that's stored already, though its base doesn't name it, marks the page with the run, as nothing else may name it any more.
  - The set has a fixed size, 18 MB, and covers a slice of the hash space, as the chunk mark's does. A **Volume** naming more than about a million distinct pages takes more slices, reading the indexes again for each, so no number of pages can run the object out of memory and stall garbage collection.
  - If the object restarts, the set is lost and the phase starts again.
  - A partial index finds the **Generations** with an index, so the phase doesn't read the 2M or so without one. It costs a row written for each **Commit** of a file of more than one page.
- **The chunk mark reads each distinct page once** for each slice, rather than each **Generation**'s copy. A page nothing names still counts as referencing its chunks until it's deleted, in the same run that expired its last **Generation**. The next run's mark finds them unreferenced, as before.
- **Restoring a kept Generation copies its row,** sharing every page. Its chunks are live, as history references them, so only lost ones (ADR 0030) are looked for.
- **Both formats are read until the old one is gone.** New **Generations** are written in the new format. Those stored before stay in `extent_pages` until a pass after each garbage collection run moves them, up to 250,000 a run ([#384](https://github.com/andrewheberle/flarefs/issues/384)). Each moves whole, deleting its old rows, so the table itself records what's left. No batch runs during a garbage collection run, whose mark could miss a **Generation** that moved behind it. A later release drops the table.

## Considered options

- **Fixed pages, shared by hash.** Simpler, but an inserted chunk moves every extent after it, so every later page is new.
- **Storing each Generation as its difference from the one before.** Reading a **Generation** would follow a chain as long as its history, and expiring one in the middle would rewrite its neighbour.
- **Reference counts on pages.** Exact, and no set in memory, but they write a row for every page of every **Commit** and every expiry, where most pages don't change.
- **No minimum page size,** as #383 first had it. The cut would be slightly steadier, but one unlucky repeated chunk would make a file impossible to **Commit**.
- **Hashing pages with WebCrypto.** It's asynchronous, and a **Commit** runs in a synchronous transaction, so pages would be hashed before it and the file could change meanwhile. `node:crypto` hashes synchronously, for the `nodejs_compat` compatibility flag.

## Consequences

- **The Worker needs the `nodejs_compat` flag.** A deploy's own `wrangler.production.jsonc` must add it.
- **Splices come next.** A **Commit** still carries the whole list. As a page depends only on the extents from its start, one that sends only what changed ([#385](https://github.com/andrewheberle/flarefs/issues/385)) can cut again from the first page it touches and stop where the boundaries meet the old ones.
- **A Backup's metadata snapshot** (ADR 0028) can export each distinct page once.
- **Cost:** a **Commit** changing one chunk of a 20,000-extent file writes 7 rows rather than 24, and stores about 65 KB rather than 0.88 MB. For the README's office, history's lists for its five large files fall from about 0.5 GB to about 40 MB, and rows written from 10.4M a month to 10.2M. Rows read don't move. Small files are unchanged.
