# Chunks are kept 30 days after their last reference, and deleted in two steps

A chunk is live while anything in the **Volume** references it: a current **Generation**, a **Generation** in a file's **Generation history**, or later a snapshot or backup (#177). Once nothing does, it's kept another 30 days, then deleted. The 30 days start from the last reference, not from when the chunk was first stored. That way a restore with the **Volume** object's point-in-time recovery, to any moment in its 30-day window, finds every chunk its extent pages name. A chunk referenced at a restore point T and no longer referenced from U, after T, can't be deleted before U + 30 days, which is after any moment from which T can still be restored. Snapshots and history keep their chunks for as long as they're kept; the 30 days apply only after they go.

The **Volume**'s object decides everything, because it sees every **Commit**. A client's belief that the **Volume** has a chunk is a hint, never proof: deleting is a state the object records before it touches R2, and a **Commit** is checked against that state.

- **Finding unreferenced chunks: a periodic mark, held in memory.**
  - A run reads the extent pages in batches and builds the set of referenced chunks in the object's memory, by the first 8 bytes of each hash. Two chunks sharing those only keeps an unreferenced one longer.
  - The set is bounded, at about a million chunks (18 MB). A **Volume** with more is marked in slices of the hash space, reading every extent list once per slice, and a page **Generations** share only once (ADR 0039). When the object restarts mid-run, the set is lost and the run starts its slice again.
  - A **Commit** adds its own chunks to the set as it lands, so a run in progress can't miss them.
  - A chunk a run finds unmarked gets `unreferenced_since`, the object's time when the run found it. A chunk that's marked again, or that a **Commit** references, has the time cleared.
  - Only those changes write a chunk's row. Rows written are billed and rows read nearly free, so a run costs reads in proportion to the **Volume**, and writes in proportion to what changed since the last run.
  - The time lags the moment its last reference went by up to one run, which keeps chunks a little longer, never shorter. Times from clients, such as a file's written time, are never used.
- **A chunk's row is live, condemned or deleting.**
  - **Condemned:** unreferenced, still in R2, and counted as missing for any new reference. MissingChunks lists it, and a **Commit** naming it is refused unless the chunk is being uploaded with it. An upload of it makes it live again, so a client acting on a stale cache can't bring back a chunk that's on its way out.
  - **Deleting:** reached 30 days plus a margin after the chunk was condemned, which is at least that long after `unreferenced_since`. Counting from the condemnation keeps a restore to any moment in the 30 days from finding a deleted chunk's row live, even in a **Volume** left idle, whose chunks are condemned long after their last reference went. The state is saved in a transaction before the R2 delete, and the row is removed only once the delete succeeds. An upload that finds its chunk deleting, once its awaits return, is told to retry.
  - The R2 delete therefore always follows the row's own state change. A chunk a point-in-time restore brings back with a row comes back condemned, since it was unreferenced at the restore point, so a client uploads it again rather than trusting it.
- **A Commit lists the chunks uploaded alongside it.** The object holds a **Commit** for those (ADR 0021), including any it's reviving from condemned. Any other chunk it names that has no row, or is condemned or deleting, is refused at once with those chunks listed, and the client uploads them and commits again. A client that doesn't send the list keeps ADR 0021's behaviour, waiting for every unrecorded chunk.
- **Objects without a row** come from uploads abandoned before their row was written. An occasional sweep lists the **Volume**'s chunk prefix in R2 and deletes those more than 8 days old by R2's upload time, past the bucket lock (ADR 0030). Each is fenced first, so an upload landing at that moment is told to retry, as for a chunk that's deleting. A sealed object's name doesn't give its hash (ADR 0023), so the fence is a row keyed by the name, not a chunk's row in the deleting state.
- **Garbage collection runs only while the Volume's object is awake.**
  - The first call more than 24 hours after the last run schedules an alarm a second away.
  - The run continues one batch per alarm, each a few tens of milliseconds, so calls barely wait.
  - A finished run leaves no alarm pending. Cloudflare's docs don't say clearly whether a pending alarm stops an object hibernating, and a daily alarm that did would bill the object around the clock.
  - A **Volume** nobody uses isn't collected, which only keeps its condemned chunks longer.
- **Readers the server can't see** have the same 30 days. An open that only reads and shares everything registers no **Handle** (ADR 0006), and that includes every read-only open on Linux. Such a reader can keep fetching a **Generation**'s chunks after another **Session** replaces or deletes the file. It can do so for 30 days after their last reference goes, and after that its reads may fail.
- **Generation history follows the name.**
  - History is captured whenever content is replaced: at a **Commit**, at an overwrite at Open, and when a rename or delete removes a file.
  - A rename carries a file's history with it.
  - A file that takes a name within 15 seconds of another file leaving it, by a rename or a delete, inherits that file's history, like NTFS's tunneling of creation times.
  - Office saves either by renaming a temporary file over the document, or by renaming the document away, renaming the new file to its name, and deleting the old one. Both keep the document's history.
- **Which earlier Generations are kept.**
  - Every **Generation** superseded in the last 24 hours, then one per hour for 7 days, one per day for 30 days, and one per week for 180 days.
  - A **Generation** expires only when it's past that schedule and also outside the file's 10 newest earlier **Generations**, as S3's lifecycle rules require both limits. A file nobody edits keeps its recent history.
  - A deleted file's history is kept for 30 days after the delete. The delete is recorded as it happens, with the path the file had, rather than inferred from the history, which a file emptied before its delete would date too early.
  - Expiring a **Generation** removes its own row. The extent pages it named can be shared, so the run's last phase deletes those no **Generation** names any more (ADR 0039), and the next run's mark finds their chunks unreferenced.
  - These start as constants on the server, with settings per **Volume** later.
- **Restoring a Generation** makes it the file's next **Generation**, so the restore can itself be undone. It can also be restored beside the file as a new file. It needs write access to the file. Purging history waits for an admin role (design review §3.2.5); until then, expiry is the only thing that removes history.
- **Restoring a deleted file.** Deleted files can be listed, newest first, by the path they had, and any **Generation** their history keeps restored, by default at that path, recreating folders that have gone too. Without this, a deleted file could only come back by rolling back the whole **Volume** (#177).
  - A file counts as deleted once no file with a name has its history. The delete is a row of its own, with the file's last ID, its path and the time, written only for a file with history, and removed when a file inherits the history by tunneling, or by a restore to the file's path.
  - The path is kept as text, not as the folder's ID, so files of a folder deleted with them are listed under where they were.
  - A restore of a deleted file creates a new file and restores into it, as a restore beside a file does, and needs write access to that file. A restore to the path the file had gives the new file the history back.
  - It's kept for the same 30 days as the deleted file's history, after which both go. Windows' Recycle Bin keeps files until it's full; a longer limit, or one per **Volume**, can come with the settings.
- **The `changes` log** is trimmed to 30 days by the same runs. Nothing reads older rows today, and the window leaves room for a call that catches up from a sequence number.
- **Chunks are cached at the edge for 30 days,** down from a year. A cached copy of a deleted chunk then expires within 30 days of its last fetch, which limits both how long deleted content stays readable there and how long a download can make a deleted chunk look present to a client's cache.

## Considered options

- **Grace measured from `first_seen`,** as the `chunks` table and design review §3.2.8 first had it. A chunk stored 60 days ago and dropped yesterday would be past its grace while a reader of yesterday's **Generation**, or a restore to yesterday, still needs it.
- **Marking each referenced chunk's row,** with the number of the run that found it. It needs no memory, but writes a row for every chunk on every run: about 150 million rows a month for a **Volume** of 5 million chunks, three times the included rows written, against under a million for the mark held in memory.
- **Reference counts updated by each Commit,** as JuiceFS keeps them. They're exact, but a **Commit** of a large file would update a row for each of up to 400,000 distinct chunks in its transaction. Borg dropped client-side counts after they drifted; a mark needs no reconciliation.
- **Renaming chunks to fossils,** as Duplicacy does. R2 has no rename, and the object, which sees every **Commit**, can record the state itself, as Kopia's tombstones do.
- **Registering every reader with the server,** so chunks are kept for as long as they're read. It would bring back a call on every read-only open, which ADR 0006 removed.
- **Holding a Commit for every unrecorded chunk,** as ADR 0021 does. A chunk the client skipped because its cache said the **Volume** had it would stall the save for 60 s before the refusal.
- **A daily alarm left pending.** It's simpler, but may keep the object from hibernating.
- **History kept per file ID.** Office's saves remove the file that held the previous content, so the history would restart at almost every save.
- **Purging cached copies by URL** through the zone API. It needs a zone token in the Worker and a call per chunk, and a 30-day `max-age` bounds the same exposure.
- **R2 bucket locks or lifecycle rules on chunks.** Both count from when an object was created, not from when it lost its last reference, and an old object is often current content.

## Consequences

- **A save naming a chunk the Volume lacks is refused at once.** That covers a chunk the **Volume** never had, one it has condemned and one it's deleting. The client already retries a MISSING_CHUNK refusal by asking about every chunk. It must also stop counting those chunks as present in its own cache.
- **Storage holds about 30 days of replaced content** beyond what history and snapshots keep.
- **A point-in-time restore can reuse IDs.** It rolls back the sequences behind file IDs, **Handle** IDs and `changes` sequence numbers, so anything keyed by them across a restore, such as a client's extent cache or a later catch-up call, has to expect reuse (#177).
- **Built in six steps** under #178: the fences and the **Commit**'s list of uploads; the mark, reporting only; capturing **Generation history**; deletion with the sweep of objects without a row and the `changes` trimming; the retention schedule and restoring; then listing and restoring deleted files. History is captured before anything is deleted, because nothing is deleted today.
- **A delete writes a row,** for a file with history, and its expiry removes it: about 50-100k rows a month for the README's office, against 50M included.
