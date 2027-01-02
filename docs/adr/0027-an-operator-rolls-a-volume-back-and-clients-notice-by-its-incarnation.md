# An operator rolls a Volume back, and clients notice by its incarnation

Status: built, except an admin role for its route (#813). Decided 7 December 2026.

A **Rollback** returns a whole **Volume** to a moment in the last 30 days, using its Durable Object's point-in-time recovery. It's the answer to damage across many files at once: ransomware working through one machine's mount, or a FlareFS bug in the metadata. A person's mistake on one file is answered by **Generation history** (ADR 0022) instead. A **Rollback** undoes everyone's work since the chosen moment. The chunks a restored **Volume** names are still in R2, because ADR 0022 keeps every chunk 30 days after its last reference.

- **Only the operator can roll a Volume back, until there's an admin role.**
  - The Worker exposes a route guarded by an admin secret of its own, set with `wrangler secret put`, as `FLAREFS_TOKEN` is. Clients' bearer token can't reach it, and neither can the web app. (Note: #338 has since retired `FLAREFS_TOKEN`; the admin token must still differ from it while a deployment has it.)
  - The operator gives a **Volume** and a time. The route is to move behind an admin role (design review §3.2.5), which isn't built yet (#813). Until then it takes the admin token.
- **A Rollback takes two steps.**
  1. The route asks the **Volume**'s object to restore: the object finds the bookmark for the time, calls `onNextSessionRestoreBookmark`, and aborts, which closes every WebSocket.
  2. The route calls the restarted object again, and it writes a new random **Incarnation**.

  (Note, December 2026, from building #220: the restore must not take the **Volume**'s keys and revocations back with it. The first step returns the rows of `volume_key`, `device_keys` and `revoked_grants` as they are before the restore, and the second puts them in place of the restored ones, with the new **Incarnation**. Otherwise a **Volume** whose master key was rotated since the chosen time couldn't open its own key, a **Device** first seen since then would get a new cache key and lose unsaved changes a stopped client left (ADR 0024), and a sign-in revoked just before could open a **Session** again. Both kinds of key stay wrapped throughout. The second step also removes the restored `sessions` and `handles` rows: no client holds those Handles any more, and a client from before Incarnations, which can't say which one its **Session** was in, must not resume one.)

  (Note, December 2026, from building #221: the restored database can't tell that it went back, and several things go wrong if it's used before the second step. So the first step also leaves a marker in R2, at `rollback/<volume ID>`, which no restore touches, with the rows to carry. The restarted object reads it before it opens a **Session**, makes a **Volume** key or deletes a chunk, and runs the second step itself if the storage needs it. The second step no longer depends on the Worker, and no client sees the old **Incarnation** or gets in with a sign-in revoked since. The marker holds wrapped keys only. It sits outside `vol/`, whose bucket lock (ADR 0030) would keep the next **Rollback** from replacing it.

  Undoing a **Rollback** also needs chunks the restored **Volume** knows nothing about. Those stored since the chosen time have no row in it, so garbage collection would delete them once they're 8 days old, and others it has condemned may have been used again later. So while the marker is less than 31 days old, as long as the undo bookmark lasts with a day's margin, garbage collection deletes no chunks.)

  (Note, December 2026, from building #922: the marker is signed, and one that isn't, was made for another **Volume**, or is from an older **Rollback** than the last one finished, is never applied.
  - Its key is derived from the master key for this use alone. The **Volume**'s own key can't sign it, as the storage may go back to before the **Volume** had one. The marker names the master key that signed it, which has to be the current or the previous one. So beginning a **Rollback** now needs the master key.
  - The MAC covers the **Volume**'s ID, the **Rollback**'s name, the date until which chunks are kept, and every row carried. The **Rollback**'s name starts with the time it began, which gives **Rollbacks** their order.
  - It's checked only when there's something to apply. A marker that fails keeps the **Volume** shut, as one that can't be read does, because the storage can't tell whether it went back: opened, it could have its old **Incarnation** and lack the **Grants** revoked since. `docs/operating.md` says how to deal with one.
  - Between the marker and the restart, the object goes on answering the calls it can, but makes no new **Volume** key or **Device** cache key: it would be in neither the marker nor the restored storage. The client tries again, and gets its key after the restart. Keys made before still work.)

  The restored database can't tell it was restored, so the second step is what marks it. A client that reconnects between the steps waits for it.
- **Each Rollback can be undone.** A restore returns a bookmark that reverses it. The route prints it, and logs one structured line for each **Rollback**: the **Volume**, the target time, the undo bookmark and the new **Incarnation**.
- **Hello's reply carries the Incarnation.** A point-in-time restore also rolls back the sequences behind file IDs, **Handle** IDs and `changes` sequence numbers, so after a **Rollback** a client's ID may name a different file. A client that sees the **Incarnation** change from the last it knew:
  - drops its metadata cache, its extent cache and its belief that the **Volume** has each chunk. Chunk content in its cache stays, because a chunk's hash still names the same bytes;
  - treats each of its **Handles** as gone;
  - saves any **Working copy** with changes not yet committed as a **Recovered copy** (ADR 0014), placed by path, and never commits it by ID.
- **Testing.** Point-in-time recovery doesn't run under `wrangler dev`.
  - The restore call sits behind a small interface, and a fake in the vitest tests covers the route, the second step, the **Incarnation** and the log line.
  - The integration suite covers the client's reaction, by changing the **Incarnation** directly.
  - The real restore is checked once by hand against a deployed test **Volume**, with the steps in `server/README.md`.

## Considered options

- **Snapshots of the metadata kept in R2,** restored in place. They could go back further than 30 days, but GC would have to keep every chunk they name, and the mark would read them from R2. **Generation history** already keeps weekly **Generations** for 180 days. They're left for later (#177).
- **Detecting a Rollback from the `changes` sequence number.** A client that last saw sequence 900 and finds the server at 700 knows something rolled back. After enough new changes the server passes 900 again, and a client that was away that long can't tell.
- **A new Incarnation each time the object starts.** It needs no second step, but the object starts after every eviction, so clients would drop their caches many times a day.
- **A marker kept outside the object,** such as in R2, read when the object starts. It's one extra read on every wake for an event that may never happen. (Note, December 2026: #221 does keep one, but reads it only at the first call that needs it since the object started, such as a `Hello` or a deletion, not on every wake.)
- **A client call to roll back.** It undoes every person's work, so it waits for an admin role.

## Consequences

- **A Rollback costs nearly nothing:** a few calls to the object, its restart and an R2 write. Between **Rollbacks**, the first `Hello`, or other call that needs it, after the object wakes reads the marker, an R2 read, about 30k a month for the README's office.
- **Clients lose their caches after a Rollback,** and refill them as people work, as after a first mount.
- **Uncommitted work survives** as **Recovered copies** beside the restored files.
- **The undo bookmark matters,** because a Rollback to the wrong time is reversed only with it. The route prints it, and the log keeps it.
- **Built first in #177,** in two steps: the **Incarnation** and the client's reaction, then the operator's route.
