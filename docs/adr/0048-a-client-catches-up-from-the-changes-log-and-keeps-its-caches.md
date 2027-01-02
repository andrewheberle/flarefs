# A client catches up from the changes log and keeps its caches

Status: built. Decided 22 December 2026.

A client clears its metadata and extent caches at every reconnect, resumed or not, because it missed the changes pushed while it was away. It also starts every mount with none. So after a Wi-Fi blip or a restart, each path walk lists every folder on the way again, one round trip after another: in the scenario suite, two or three `ReadDir`s before a cold read begins (#513). The **Volume** already has what a client missed. Its `changes` log is kept for 30 days (ADR 0022), and a `Renew` catches a **Session** up from it (ADR 0041). A `Hello` now does too, and a client keeps its folder listings on disk between mounts.

It's built in two steps: catching up at a reconnect (#555), then keeping listings across restarts (#556).

## Catching up at Hello

- **A client keeps a cursor:** the `seq` up to which its caches reflect the **Volume**. `HelloResult` gives the log's latest `seq`, where the cursor starts, and each push the client applies moves it on. A client can't rely on pushes alone, as a **Session** isn't sent its own changes, and a quiet **Volume** pushes none.
- **A call with no reply drops the cursor.** If a call that may change the **Volume** gets no reply within 2 minutes while the connection stays up, the client can't tell whether it landed, and a later push would move the cursor past it. So the client forgets its cursor: the next reconnect resets, and an unmount before then keeps no listings.
- **Hello carries `since_seq` and the Incarnation** the cursor belongs to. The cursor is the **Volume**'s, not the **Session**'s, so a new **Session** can catch up as well as a resumed one. The **Incarnation** in `Resume` isn't enough, as a client starting from disk has nothing to resume.
- **The changes come before `HelloResult`,** and the client applies them before it counts as connected, so no call is answered from a cache that's behind.
- **They're sent in slices of at most 1,000,** a message each, and the object lets other calls in between slices. A slice's entries and folders are read with one query, rather than one each. Changes made meanwhile are in a later slice. The last slice, resuming or opening the **Session**, and `HelloResult` happen in one step, without awaiting, so no change falls between the catch-up and the first push. In that step resuming comes first, as releasing the **Handles** the client no longer lists can itself remove files.
- **Reach:** up to 50,000 changes. That's about two working days of the README's 0.5M changes a month, so a mount left overnight or over a weekend catches up. `Renew` keeps its limit of 10,000 and isn't sliced, as its **Session** is already live, but reads with the same one query for each 1,000.
- **The client resets instead,** clearing its caches as it does today, when:
  - more than 50,000 changes were made since the cursor;
  - the log has been trimmed past the cursor, or the cursor is ahead of the log;
  - the **Incarnation** changed (ADR 0027), as a **Rollback** also takes back `seq`, file IDs and **Generation** numbers;
  - the caches last started empty more than 7 days ago, by the client's clock, so that a mistake in them can't last. The client then sends no `since_seq`;
  - `HelloResult` has no `seq`, as from an older server.

  The server decides the first three before it sends any change, sends none, and sets `caches_stale` in `HelloResult`. It also sets it if garbage collection trims the log past the next slice partway through, and the client then resets whatever it has applied. After a reset, the cursor starts again from the `seq` in `HelloResult`.
- **A replay includes the client's own changes.** For the caches that's harmless, as each change carries the entry as it is now.
- **A catch-up updates the caches, but doesn't mark open files as changed elsewhere,** as a push does. The change may be the client's own **Commit**, which landed as the connection dropped and lost its reply: marking the file would fail every later read and write through that open. Open files are settled as they are after a reconnect today. A **Handle** the resume kept can't have had another writer (ADR 0043), and one registered again compares **Generations** then.
- **Extents are kept,** and those of a file whose content changed become stale, so the next read asks only for what changed (ADR 0039). If the change's entry has the **Generation** the client already holds, as after its own **Commit**, they stay current.
- **The web app and the MCP server don't catch up.** They send no `since_seq`.

## Keeping listings across restarts

- **What's kept:** folder listings, their entries, the cursor, the **Incarnation** and when the caches last started empty, in one file in the **Volume**'s cache folder. Extents aren't kept.
- **Sealed with the Device's cache key** (ADR 0024), as listings are full of names. The cursor, the **Incarnation** and that time are the exception. The client needs them for its `Hello`, and the key only comes in the answer, so they're stored in the clear, as the **Incarnation** already is, and authenticated with the sealed part. They show about how many changes the **Volume** has had, and nothing about any file.
- **At start, the changes wait for the key.** The client holds the catch-up in memory until `HelloResult`, unseals the file, then applies the changes to it. If the file can't be opened or unsealed, the client discards it and the changes, and starts empty.
- **Written only at a clean unmount,** once the last call has ended. After a crash there's no file, or an older one, which is still sound: its cursor is as old as its listings, so it catches up or resets like any other.
- **At most 200,000 entries,** taking the most recently used folders first and each folder whole, as a listing with names missing would answer "not found" wrongly. The limit stands until the metadata cache itself is bounded.
- *As built (#556):* a folder that would pass the limit is left out, and less recently used ones that still fit are taken after it. A folder is used when a name is looked up in it or it's listed. The root's own entry is kept too. A file that doesn't open is removed, so a crash can't bring it back. The client takes the cursor once the **Session** is closed, and before the listings, so no push can move it past them.

## Considered options

- **Sending the listings of child folders with each `ReadDir`.** It saves one level of a walk, about 51 ms, but reads rows for folders nobody opens and does nothing for a reconnect. Keeping listings makes it mostly redundant.
- **A `ChangesSince` call after Hello,** as the design review sketched (§3.2.4). It costs another round trip, and either holds up every call until it's answered or lets some be answered from old caches.
- **Sending the changes after `HelloResult`.** The client would need another message to say when it had caught up.
- **Sending the whole catch-up in one step.** Simpler, but it holds up everyone on the **Volume** for as long as it takes: see the measurements below.
- **A cursor held back at a call with no reply,** so that the change is replayed. It keeps the caches, but needs the cursor recorded for every call in flight, for something that hardly happens.
- **Unsealing the listings first, then catching up with a second call,** so that the cursor could be sealed too. It costs a round trip at each mount to hide a count of changes.
- **No limit.** Past some point, listing again the few folders in use is cheaper than replaying everything the office did.
- **Merging several changes to one file into one.** It would lengthen the reach and shorten the replay. Left for later.
- **Writing the listings during the mount.** It would survive a crash, but costs disk writes all day to save a few `ReadDir`s after a rare event.
- **Keeping extents on disk.** They're much larger than listings, and a file's are fetched in one call when it's first read.

## Consequences

- A reconnect or a restart leaves folders as quick to browse as before it, and a program watching a folder hears of changes made during a drop.
- **A mistake in the caches lasts longer.** Every reconnect used to clear one. Now it can outlive the **Session** and the mount, until the first reconnect or start after 7 days. Unmounting and deleting the file clears it sooner, at no risk to unsaved work.
- **A reconnecting client waits for its catch-up,** 1 to 3 s for 50,000 changes by the measurements below, plus the transfer of 6 to 8 MB. On a deployment it was about 1.3 s, transfer included. Several clients catching up at once share the object, so each slice waits its turn.
- `Hello` gains `since_seq` and `incarnation`, and `HelloResult` gains `seq` and `caches_stale`.

## Measurements

How long the object is busy reading and encoding a catch-up, the median of five runs on local workerd in December 2026, on an i3-7100U with a **Volume** of 200,000 files and folders. Sending isn't included, and a deployment's times will differ, so the comparisons say more than the figures. "Office" is five changes a save, to one file in one folder. "Worst" is another file and another folder for every change.

| Changes | Office, a query an entry | Office, a query a slice | Worst, a query an entry | Worst, a query a slice |
|---|---|---|---|---|
| 1,000 | 51 ms | 23 ms | 196 ms | 62 ms |
| 10,000 | 0.45 s | 0.24 s | 1.8 s | 0.58 s |
| 23,000 | 1.0 s | 0.56 s | 4.2 s | 1.3 s |
| 50,000 | 2.2 s | 0.93 s | 9.1 s | 2.9 s |

`Renew` read with a query an entry when this was measured, so its 10,000 changes could hold up the **Volume** for as long as that row says. It now reads with one query for each 1,000. In slices, no catch-up at `Hello` holds it for longer than the first row does.

*Measured as built (#555):* on a deployment in December 2026, a reconnect that caught up on 49,048 or 49,049 changes took 1.22, 1.34 and 1.38 s, from dialling to caught up. The changes went round 1,000 files, each in a folder of its own, so nearly every change in a slice was to another file in another folder, as in "worst". The client logs the time as `took` on its `reconnected` line.

## Cost

Against the README's office, only rows read go up, and they stay far inside the included amount.

- **Rows read.** Up to about 3 for each change: its row in the log, its entry and its folder.
  - An overnight restart catches up on about a working day's changes, 23,000, for about 70,000 rows. If all 50 **Devices** do that on each of 22 working days, it's about 75M a month: 0.3% of the included 25B, on top of about 1.0B today.
  - A drop is much smaller. In working hours the office makes about 40 changes a minute, so one of 90 s reads about 200 rows, and the 2,200 a month the README counts read about 0.4M.
  - The largest catch-up reads about 150,000.
  - *Measured as built (#555):* one row for each change, and four for each file or folder changed. At five changes a save that's 1.8 a change, so the figures above come to about 41,000 rows for an overnight restart, 46M a month, about 110 for a drop of 90 s, and 90,000 for the largest catch-up. If every change is to another file in another folder it's 9 a change, up to 450,000.
- **Saved:** the `ReadDir`s that filled the caches again, each a message and a row for every entry in the folder.
- **Rows written, DO requests and stored data** don't go up. The changes go out on the WebSocket, which isn't billed.
- **On the Device,** the file is about 20 MB at its limit, if an entry takes about 100 bytes.
