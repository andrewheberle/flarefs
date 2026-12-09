# Spike S3: findings

Results of [#10](https://github.com/andrewheberle/flarefs/issues/10): can a Go client on WinFsp enforce Windows **Share modes** across machines well enough for Microsoft Office? Stage 1 ran in CI and on a VM (#13, #14), stage 2 on two Windows 11 VMs with Microsoft 365 Apps (#16), and stage 3 on one of those VMs (#17), all in December 2026. The raw data is in `results/`, and the method was in the spike's `README.md` and `OFFICE-SCENARIOS.md`. Terms in bold are in the repo's `GLOSSARY.md`.

The spike's code was removed once it had served its purpose; it's in git history up to commit 817fe6e, under `spikes/s3-windows/`.

## Answer

**Go.** All three questions pass. The Windows client approach in design review §4.4 and §4.5 works with Office, so no fallback is needed.

| Question | Result | Evidence |
|---|---|---|
| **(A)** The client reads every open's access and **Share mode** and enforces them across **Sessions** as NTFS does | ✅ Pass | 12,288 open pairs and 192 rename and delete cases compared with NTFS: 0 mismatches, in CI and on a VM (#13, #14) |
| **(B)** Office on B shows "locked for editing by <A>"; *Read-Only* and *Notify* work, and B then edits with A's changes | ✅ Pass | Word and Excel on two VMs. PowerPoint has no *Notify* in its own UI, but is otherwise the same (#16) |
| **(C)** Word, Excel and PowerPoint save repeatedly with **Handles** tracked by file ID | ✅ Pass | Repeated saves in all three, **Locked** throughout, no leftover temp files (#16) |
| **Measured:** cost of each user action at 0 ms and 60 ms | **Unusable without a cache, as expected.** At 60 ms, opening a Word document took ~27 s and saving ~13 s. About three-quarters of the server calls in opening, saving and closing are repeated lookups of a handful of paths, which a metadata cache can answer locally. | Stage 3 below (#17) |

## (A): Share modes against NTFS

`checks/run-share-checks.ps1` mounts the **Volume** twice on one machine (two **Sessions**) and repeats each case against a local NTFS folder.

| Case | Cases | Match NTFS | Expected deviations | Mismatches |
|---|---|---|---|---|
| Two opens: every access × **Share mode**, second open as open, overwrite or supersede | 12,288 | 12,168 | 120 | **0** |
| Rename onto a file with a **Handle** open | 64 | 55 | 9 | **0** |
| Rename a folder with a **Handle** open inside | 64 | 55 | 9 | **0** |
| Delete pending | 64 | 55 | 9 | **0** |

- **Expected deviations are opens that skip the server:** read-only opens that share everything, which the client doesn't register (design review §4.4). Another machine's deny-read open doesn't block them.
- **Plain `DeleteFileW`** removes the name at once on local NTFS (a POSIX delete) but leaves it delete pending on the Volume (a classic delete), as decided for #14.
- **The same script reported zero mismatches on a VM,** and Word on the second mount showed "locked for editing" while the first had the document open (#13).
- **WinFsp's own test suite** (`winfsp-tests`, #19) passes its 49 gated tests. Three known gaps aren't gated: the requested allocation size isn't remembered; a file's final path keeps the opener's case, because `go-winfsp`'s Open can't return a normalized name; and one attribute test probably fails on the spike's permissive security descriptor.

## (B) and (C): Office on two VMs

Two Windows 11 VMs (`DESKTOP-H9GR271` and `WIN-8ETSG6CMD0O`), signed in to Office as different people, with the spike server on the host. The scenarios used documents in the 50-file `\Explorer test` folder. The server's log is `results/office-scenarios-server.log`, and the full write-up is [#16's comment](https://github.com/andrewheberle/flarefs/issues/16#issuecomment-7367908183).

| Scenario | Word | Excel | PowerPoint | Notes |
|---|---|---|---|---|
| 1: **Locked** by A, *Read-Only*, *Notify* | ✅ | n/a | n/a | B saw A's name. *Notify* fired only after A closed, and B then edited with A's three saved changes. |
| 2: the same, Excel and PowerPoint | n/a | ✅ | ✅ | PowerPoint's "file in use" UI is entirely different and offers only *Read-Only*: PowerPoint's own behaviour. |
| 3: repeated saves, **Locked** throughout, no temp files | ✅ | ✅ | ✅ | B was still refused between A's saves; no leftover `*.tmp` or `~$` files. |
| 4: browsing during an edit, no false locks | ✅ | n/a | n/a | B's preview pane showed the document A had open, and showed A's next save after reselecting it. Every refusal in the log is on a document the other machine had open, or its `~$` owner file. |
| 5: rename and delete refused | ✅ | n/a | n/a | Deleting and renaming the open document, and renaming its folder, were refused. Deleting the folder wasn't tried. |

- **Changes reach the other machine in both directions:** after B saved its own change, A reopened the document with it.
- **Both Sessions ended with no Handles left** (`dropped with 0 handles`), so none leaked.
- **No scenario failed,** so the `-local-disk` and `-ntfs` retries weren't needed. No screenshots were taken; the server log is the evidence.

## Stage 3: what each action costs

One VM, mounted as a network drive, with the server on another machine on the LAN. The "0 ms" run adds no delay, but each server call still took ~4-6 ms over the LAN. The 60 ms run took ~64 ms per call, which matches S1's measured round trip from Perth (`spikes/s1s2-do/FINDINGS.md`). Word opened, saved and closed a `.docx` in `\Explorer test`. No metadata cache: every lookup is a server call, by design (#10).

| Action | Server calls (0 / 60 ms) | Waiting on the server, summed (0 / 60 ms) | Elapsed (0 / 60 ms) |
|---|---|---|---|
| Browse the 50-file folder (large icons, preview pane) | 319 / 197 | 1.3 s / 13.6 s | 19.0 s / 15.1 s |
| Open a document in Word | 338 / 368 | 1.8 s / 23.9 s | 8.6 s / **27.2 s** |
| Word still working after the document was usable | 186 / 136 | 0.6 s / 9.0 s | 4.9 s / 9.6 s |
| Save | 146 / 186 | 0.5 s / 12.1 s | 7.7 s / **13.2 s** |
| Close | 122 / 126 | 0.6 s / 8.2 s | 4.7 s / **8.3 s** |

- **Elapsed** runs from the action's mark to its last callback, so it includes the time taken to reach the click. Browsing is paced by scrolling, so compare its calls, not its elapsed time. Summed waiting can exceed elapsed, because callbacks overlap.
- An earlier run that marked opening and closing as one action (`…-131528` and `…-131903`) agrees: 451 and 431 server calls, and roughly 2 s → 9 s to open and 1-2 s → 5 s to close.
- **Every summary matches its trace:** the callbacks and server calls per action in each `*-summary.txt` equal the CSV rows between its marks (#15's check).

### Where the calls go

Each server call classified by what it does (the same runs; 0 ms / 60 ms):

| Action | All calls | Lookups (`GetSecurityByName`, folder opens) | Distinct paths looked up or opened | File opens (a lookup or a **Handle** registration) | Folder listings | Content fetches | Changes |
|---|---|---|---|---|---|---|---|
| Browse | 319 / 197 | 144 / 98 | 61 / 38 | 115 / 63 | 1 / 1 | 59 / 35 | 0 / 0 |
| Open | 338 / 368 | 258 / 279 | 7 / 9 | 53 / 53 | 18 / 27 | 5 / 5 | 4 / 4 |
| Word after open | 186 / 136 | 129 / 94 | 11 / 11 | 11 / 7 | 45 / 34 | 0 / 0 | 1 / 1 |
| Save | 146 / 186 | 105 / 133 | 8 / 13 | 15 / 22 | 8 / 13 | 2 / 2 | 16 / 16 |
| Close | 122 / 126 | 91 / 95 | 4 / 4 | 20 / 20 | 8 / 8 | 0 / 0 | 3 / 3 |

"Changes" are Create, Rename, SetBasicInfo, CanDelete, and the Cleanups and Closes that **Commit** or release a **Handle**.

- **Opening a document looked up the same 7-9 paths about 260-280 times,** roughly 35 times each: the root, the folder, the document and its owner file. Close and save are the same pattern.
- **Nearly half of all server calls (39-49%) are `GetSecurityByName`.** WinFsp calls it before every Open. The spike answers it from the server, but the security descriptor is fixed, so the real client can answer it from its metadata cache.
- **Calls that change anything are few:** 16 in a save, 4 in an open and 3 in a close.
- **Browsing registered no Handles.** It made no release calls, so every open by Explorer's thumbnails and preview pane skipped the server, as the skip rule intends.
- **Names that don't exist are looked up repeatedly too:** 56-59 "not found" results per run, including Explorer's `Thumbs.db` 16-22 times, `desktop.ini` and `AutoRun.inf`.
- **Estimate, to verify in Phase 2:** with lookups, listings and attributes answered from a cache kept fresh by invalidations, roughly 5-25 calls per action would remain (content fetches, Handle registrations and changes). At S1's 60 ms plus S2's ~13 ms per write, that's about 0.5-2 s per action instead of 8-27 s.

## Surprises

1. **The Lock follows the document through Office's save.** Each save writes a temp file and renames it over the document, and B's refusals then name A's new Handle (Word: handle 3 before the first save, 19 after). Tracking Handles by file ID is what makes this work.
2. **Word's *Notify* polls by opening for read/write every 15 s.** That's one refused Handle registration per waiting user per 15 s: negligible load. Excel's *Notify* made no refused opens while waiting, so it checks some other way. PowerPoint has no *Notify*.
3. **Excel and PowerPoint on B first try to open A's `~$` owner file for read/write.** It's refused, as on NTFS, and they still read and show A's name.
4. **Word keeps working for 5-10 s after the document is usable:** 136-186 more server calls, mostly listings and lookups. Without a cache, that background work competes with the user's next action.
5. **Lookups dominate, not data.** The design review expected Office to be chatty. The surprise is how repetitive it is: a few paths, looked up dozens of times each, with `GetSecurityByName` alone making up nearly half of all calls.

## Changes needed to the design review

*Applied to `docs/design-review.md`, December 2026.*

- **§1 and §5.5 item 1: the Share mode risk is retired.** Reading the **Share mode**, returning `STATUS_SHARING_VIOLATION` and Office's "locked for editing" dialog are now confirmed on Windows with Office, not just from the source. The biggest remaining risks are caching over WAN latency and flaky networks.
- **§4.4 "What Office relies on", item 4:** *Notify* is Word and Excel only. PowerPoint offers only *Read-Only*.
- **§4.4 "Can the Windows client see and enforce share modes?": yes, confirmed by S3.** Replace "confirmed from source but not yet tested on Windows".
- **§4.4 "Not every open needs a round trip":** add that browsing with thumbnails and the preview pane registered no Handles in S3.
- **§4.3 and §5.4: the metadata cache is required from Phase 2, not an optimisation.** Add stage 3's per-action counts. The client must answer `GetSecurityByName`, lookups of recently seen paths, and attributes from listings locally, and cache "not found" results (56-59 per run, mostly Explorer's `Thumbs.db`). The target is the ~5-25 calls per action that change something, fetch content or register a Handle.
- **§4.5 gaps for the `go-winfsp` upstream change:** add returning a normalized name from Open (from winfsp-tests), alongside the request-context helper, cache-timeout options and change notifications already listed.
- **§6 Phase 0 and Phase 1:** the client stack is confirmed, and S3 is done. Server work and the Phase 2 client can both start.
- **Still to design, unchanged by S3:** fencing (the spike's Handles never expire), the generation check and conflicted copies, and Session grace periods.

## Candidate ADRs

- **Windows client on WinFsp's native API through `go-winfsp`:** read the **Share mode** from the raw create request (`FspFileSystemGetOperationContext`), return `STATUS_SHARING_VIOLATION` as an NTSTATUS, and have the server check only other **Sessions**' **Handles**, leaving same-machine checks to WinFsp's kernel. #10 asked for this ADR if the spike passed.
- **Handles refer to files by stable ID, never by path.** That's what keeps a document **Locked** through Office's temp-file-and-rename saves.
- **Read-only opens that share everything skip the server.** S3 measured the deviation (120 of 12,288 open pairs) and the benefit: Explorer browsing registered nothing.
- **Classic rename and delete rules for Windows clients:** delete pending, and folder rename refused while a Handle is open inside. Decided for #13 and #14 and now tested, but not yet recorded as an ADR.
- **A client metadata cache from Phase 2,** answering `GetSecurityByName` and lookups locally.

## Not covered

- Stage 3 measured Word only; Excel's and PowerPoint's save sequences weren't counted.
- Deleting a folder while a document inside it is open (scenario 5) wasn't tried. Stage 1 covers it against NTFS.
- How Excel's *Notify* detects that the document is free.
- Screenshots for #16.
- Anything with a cache, disconnects, grace periods or fencing: all out of scope for the spike.
