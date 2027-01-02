# Scenarios

Each `.scn` file is a scenario: recorded file system calls that stand for user actions, replayed against a folder by the scenario suite (#162). Each `.budget` file beside it holds what each action costs, per platform: its server calls, its chunk transfers and their bytes, and the rows the server reads and writes. The format is modelled on dbench's loadfile.

## The format

One line per header field or operation. A `#` starts a comment.

The header comes first, with these lines, all optional:

| Line | Meaning | Default |
| --- | --- | --- |
| `scenario NAME` | The scenario's name. | The file name |
| `office VERSION` | The Office version a captured scenario came from. | |
| `platforms linux windows` | Where it runs. | Both |
| `sessions 1` or `2` | How many **Sessions** it goes through, `a` and `b`. Against a plain folder both are the same folder. | 1 |
| `cache warm`, `cold` or `kept` | `warm` leaves the caches as the setup left them. `cold` restarts every mount with an empty cache after the setup, and looks up the scenario's folder, so only the root's listing is cached, as a desktop's file services would leave it. `kept` restarts every mount the same way, but keeps the cache, so what earlier runs cached is still there while no Handle or **Working copy** outlives the setup. `flarefs-bench` can restart that way only on mounts it starts itself (`-volume`), and otherwise skips `kept` scenarios. A cold or kept scenario's setup must close every Handle it opens. | `warm` |
| `content fixed` or `random` | `fixed` has `seed` and `seeds` write the same content in every run and every time the suite runs, so files over 64 KiB are cut into the same chunks and their counts can have a budget. `random` writes new content each run. | `random` |
| `repeat N` | How many runs. | 1 |
| `warmup N` | How many of the first runs aren't measured, for a steady state. | 0 |

Then `setup`, on a line of its own, followed by the operations that make the starting files. Then one or more `action NAME` lines, each followed by the operations measured together as that action. The setup isn't counted or timed.

Each run works in a new folder of its own, `run1`, `run2` and so on, inside the folder the suite is given. The suite makes them all before the first run, with one named `spare` after the last, as the rows a listing reads depend on the folders there are. Paths are relative to it, with `/` between names. Handles are named, and the name is reused once the Handle is closed. Handles still open after the last action are closed, unmeasured.

An operation line is an optional `&` (to run it in the background), an optional `@b` (for **Session** b; `@a` is the default), the operation, its arguments, and the status the local file system gives it. The run stops at the first status that differs.

| Operation | Arguments | Windows | Linux |
| --- | --- | --- | --- |
| `open` | handle path disposition access share [flags] | `NtCreateFile` | `open(2)` |
| `close` | handle | `CloseHandle` | `close(2)`, then unlink if delete is on |
| `read` | handle offset length | `ReadFile` | `pread(2)` |
| `write` | handle offset length | `WriteFile` | `pwrite(2)` |
| `truncate` | handle size | `FileEndOfFileInfo` | `ftruncate(2)` |
| `setbasic` | handle | `FileBasicInfo`, setting the last write time | `utimensat(2)` on the Handle's path |
| `query` | handle | `GetFileInformationByHandle` | `fstat(2)` |
| `flush` | handle | `FlushFileBuffers` | `fsync(2)` |
| `rename` | handle newpath `replace`\|`keep` | `FileRenameInformation` | `rename(2)` on the Handle's path; with `keep`, a lookup of the new name first, as FUSE refuses `RENAME_NOREPLACE` |
| `delete` | handle `on`\|`off` | `FileDispositionInformation` | Marks the file to be unlinked at close |
| `stat` | path | `GetFileAttributesEx` | `lstat(2)` |
| `list` | path | `FindFirstFile` and `FindNextFile` | `getdents64(2)` |
| `find` | path | `FindFirstFile` on the path, a search of its folder for one name | `getdents64(2)` on its folder, looking for the name |
| `mkdir` | path | `CreateDirectory` | `mkdir(2)` |
| `seed` | path size | Writes a file of new content | The same |
| `seeds` | folder count size | Setup only: writes `count` files named `f001` on, 8 at a time | The same |
| `wait` | milliseconds | Only waits, for an hour at most, and is always `ok` | The same |

- **Dispositions** are NtCreateFile's: `open`, `create`, `openif`, `overwrite`, `overwriteif` and `supersede`. On Linux:
  - `create` is `O_CREAT|O_EXCL`;
  - `openif` is `O_CREAT`;
  - `overwrite` is `O_TRUNC`;
  - `overwriteif` and `supersede` are `O_CREAT|O_TRUNC`.
- **Access** is letters from `rwda`, or `-` for none:
  - `r` and `w` are `FILE_GENERIC_READ` and `FILE_GENERIC_WRITE`;
  - `d` is `DELETE`;
  - `a` is `FILE_WRITE_ATTRIBUTES`.

  Every open also reads attributes. On Linux, `r`, `w` or both choose `O_RDONLY`, `O_WRONLY` or `O_RDWR`, and an open with neither is `O_PATH`.
- **Share** is letters from `rwd`, or `-`. Linux ignores it.
- **Flags:**
  - `dir` is `FILE_DIRECTORY_FILE`, and `O_DIRECTORY` on Linux;
  - `file` is `FILE_NON_DIRECTORY_FILE`; on Linux, an open that finds a folder is closed and gives `isdir`;
  - `deleteonclose` is `FILE_DELETE_ON_CLOSE`, and needs `d`.
- **Statuses:** `ok`, `notfound`, `exists`, `sharing` (a **Sharing violation**), `deletepending`, `denied`, `notempty`, `isdir` and `notdir`. Linux has no delete pending or **Share modes**, so a scenario that expects `sharing` or `deletepending` runs on Windows only.

Every write is new random content, so every save uploads. A file of 64 KiB or less is always one chunk. A larger one is cut where its content says (ADR 0016), so its upload count can vary from run to run. Keep the files a scenario writes to 64 KiB or less.

## Operations that overlap

An action's operations run one after another, except that those marked `&` run in the background, alongside the others (#389). This lists a folder while a write to a file in it is under way:

```
action list
& write h 16777316 100 ok
wait 100 ok
list docs ok
```

- **Order.** The action's `&` lines run in order, and so do its other lines, the foreground. The action ends when both have finished, and its counts cover both. When a status differs on one side, the other stops after the operation it's at.
- **`wait`** lets the foreground start once the background is under way. Check that it's long enough: a foreground that starts too early overlaps the wrong part of the background, and nothing reports that.
- **The time** of an action is what its foreground took, without its `wait`s and without the rest of the background. So the operation that might wait for the other is the one to put in the foreground.
- **The overlap check.** Each foreground operation other than `wait` must start while the background is still running, as otherwise the time means nothing. When one doesn't, the integration harness fails the scenario, `flarefs-bench` reports it without failing, and a run against a plain folder, where everything is instant, ignores it. The message gives the run, the action and the operation.
- **Refused:**
  - `&` in the setup;
  - a Handle used by both sides of one action, its open and close included, as Windows runs one Handle's operations one at a time. Another action may use it on the other side;
  - an action with a background and nothing else but `wait`s, as it would have no time.

## Checks

- **Against a plain folder:** `go test ./internal/scenario/` runs every scenario for the platform it runs on against a temporary folder, and fails if any status differs from the one recorded. CI runs it on Linux and Windows.
- **Against a mount:** the integration harness runs them with `-tags integration,bench`. It mounts the **Volume** through the 60 ms proxy, one mount per **Session**, and counts each action's server calls, chunk transfers and their bytes from the mount's metrics, and the rows from the server. It then compares them with the budget (`client/README.md`).
- **Against a real mount:** `flarefs-bench` runs them against a real **Volume**, on mounts it starts itself or ones already running, and reports differences from the budget without failing (`client/README.md`).

## Budgets

A budget line is the action, the platform, the **Session**, the counter, and its count in one run. A counter not listed is zero. A **Session**'s counters are:
- the server calls, by the name the `call` oneof in `proto/` gives them, such as `open`, `commit` or `release`;
- `upload` and `download`, the chunk transfers;
- `upload_bytes` and `download_bytes`, the chunks' content in those transfers;
- `changes`, the changes pushed from other **Sessions**.

A line with `volume` in the **Session**'s place is for the whole **Volume**, whichever **Session** caused it:
- `rows_read` and `rows_written`, the rows of every SQL statement the **Volume**'s Durable Object ran for the action's calls, as Cloudflare bills them.

These aren't budgeted:
- **The file system operations** the mount answered, which depend on the kernel's caching. They're reported.
- **The size of messages.** It isn't steady, as IDs grow. So a **Commit** that sends its whole chunk list rather than a delta shows only in the server's `commit-cost.test.ts`.
- **Rows outside a call:** the object's alarm, which includes garbage collection's batches, the object starting again, and a WebSocket closing. The results file has them for each action under `rows`, in `apart`.
- **Which call the rows were for.** The results file has that too, under `rows`, in `calls`. A **Commit** sent with its chunks mostly does its work when the last chunk arrives, so its rows are under `upload`. A **Session**'s WebSocket opening is under `connect`. A way into the object that the counter doesn't know is under `other`, and still in the total.

The rows come from a Worker file for tests only, `server/test/counting-worker.ts`, which wraps the real object. The deployed Worker has none of it, so `flarefs-bench` can't see rows on a real mount: it leaves those lines out, and says so.

With `content fixed`, run 1's chunks are new to the server and later runs' aren't. So rows leave run 1 out, though its calls, bytes and time still count.

Rows also depend on how many run folders there are, so `FLAREFS_BENCH_REPEAT` must be no more than the scenario's own `repeat` for its rows to be checked, and at least 2 with `content fixed`. Otherwise the suite says that they weren't.

A **Release** isn't waited for, so the next operation can overtake it, and an action's rows can then differ by one or two between runs. If a new scenario's do, put a `wait` after the `close`, as `folder-of-files` does.

CI requires an exact match on Linux and Windows, so a change to the calls, bytes or rows of an action updates both platforms' budgets in the same PR. To write the budgets from a run, set `FLAREFS_BENCH_UPDATE=1`, then review the diff.

For a platform you can't run the suite on, take the budgets from CI. Its scenario jobs upload their results as the `scenarios-linux` and `scenarios-windows` artifacts, even when the budgets don't match. Download one from the pull request's Client run, and write its platform's lines from it, from `client/`:

```sh
gh run download RUN-ID -n scenarios-windows
go run ./cmd/flarefs-bench budget scenarios-windows.json
```

It writes nothing if any scenario's counts differed between runs, or if the results are from a real mount. A scenario that failed for another reason isn't in the results, so its lines stay as they were.

## Capturing an Office action

The Office scenarios come from Process Monitor (Sysinternals) captures of Office on a mount, which `flarefs-bench convert` turns into scenarios with neutral names. A capture holds real file and folder names, so it stays outside the repo: only the converted scenario is committed, once reviewed.

1. On Windows, mount a **Volume**, and copy a document of 64 KiB or less into a new folder on it, such as `X:\Capture\Report.docx`. A larger document makes its upload count vary.
2. In Process Monitor:
   - add the filter *Path begins with* `\\flarefs\VOLUME\Capture`, *Include*, where `VOLUME` is the **Volume**'s name (or the mount's `--unc-name`), and keep the default filters. Process Monitor shows files on the mount by their UNC path, not by the drive letter;
   - turn off the registry, network, process and profiling events in the toolbar, leaving file system events;
   - leave *Filter › Enable Advanced Output* off;
   - don't filter by process, as the marks come from PowerShell.
3. Close Word. Start the capture (Ctrl+E) and clear it (Ctrl+X).
4. In PowerShell, mark each action just before doing it. A lookup of `.mark-NAME` in the folder starts the action `NAME`:

   ```powershell
   Test-Path X:\Capture\.mark-open      # False
   Start-Process winword X:\Capture\Report.docx
   # wait until the document is open
   Test-Path X:\Capture\.mark-save
   # type a character in Word, press Ctrl+S, and wait until the save is done
   Test-Path X:\Capture\.mark-close
   # close Word, and wait until it has gone
   ```

5. Stop the capture, and save it with *File › Save*: the events shown by the current filter, as CSV, to a file outside the repo.
6. Convert it, from `client/`:

   ```sh
   go run ./cmd/flarefs-bench convert -name word-open-save-close -root '\\flarefs\VOLUME\Capture' -doc Report.docx \
     -process WINWORD.EXE -office 'Microsoft 365 Apps 2611' \
     -o internal/scenario/scenarios/word-open-save-close.scn ../capture.csv
   ```

7. Review the scenario:
   - **Guesses.** Process Monitor doesn't say which Handle a row used, so the converter gives each row to the latest Handle opened on its file. When that Handle lacks the access the row needs, it gives the row to the latest that has it, and marks it with a `# guessed` comment. Check each against the capture.
   - **Rows left out,** listed at the top: operations a scenario doesn't model, such as byte-range locks, and the cache manager's own reads and writes.
   - **Against plain folders.** `go test ./internal/scenario/` must pass on Windows and Linux, so the scenario gives the captured statuses on NTFS and ext4. A status only Windows gives (`sharing`, `deletepending`) already makes it `platforms windows`. If Linux differs in another way, add `platforms windows` by hand, with a comment saying why.
8. Delete the capture. Write the scenario's budget with the suite (`FLAREFS_BENCH_UPDATE=1`).

What the converter makes of each row:

| Process Monitor | Scenario |
| --- | --- |
| `CreateFile` | `open`, with its disposition, access, Share mode and the `dir`, `file` and `deleteonclose` options |
| `CloseFile` | `close` |
| `ReadFile`, `WriteFile` | `read`, `write`, except paging I/O |
| `SetEndOfFileInformationFile` | `truncate` |
| `SetBasicInformationFile` | `setbasic` |
| `FlushBuffersFile` | `flush` |
| `SetRenameInformation…` | `rename`, through the Handle, `replace` if it replaces an existing file |
| `SetDispositionInformation…` | `delete on` or `off` |
| `QueryBasicInformationFile` and the other classes `GetFileInformationByHandle` reads | `query`, once for a run of them on one Handle |
| `QueryOpen`, or a query with no Handle open | `stat` |
| `QueryDirectory` with one name as its filter | `find` of that name |
| The first other `QueryDirectory` on a Handle | `list` of its folder |

- **Names:** the captured folder becomes the working folder, and the document `doc` with its extension. Its owner file (`~$…`) becomes `~$doc` with the same extension. Office's temporary names, such as `~WRD0001.tmp`, are kept. Every other name becomes `file1`, `file2` and so on, with its extension.
- **The setup** seeds each file the capture found already there, at the largest size it showed before writing to it, and makes each folder.
- **Rows left out:**
  - every operation not in the table, whatever its result;
  - a call that Windows makes again another way: a fast I/O call it makes again as a request (`FAST IO DISALLOWED`), or a POSIX rename or delete (`SetRenameInformationEx`, `SetDispositionInformationEx`) that it makes again with the older class (`INVALID PARAMETER`);
  - the end of a listing, and a refused oplock;
  - opens of a stream, such as `Report.docx:Zone.Identifier`, and other names the file system refused (`NAME INVALID`);
  - opens refused for asking for the audit settings (`Access System Security`), which Office makes again without them;
  - the open a rename makes of the folder it renames into, shown with the result `Exists` or `DoesNotExist`, and its close, as the replay's rename makes its own.
- **Content written through a mapped view.** Word writes a saved file through a mapped view, so Process Monitor shows the write as the System process's, which its default filters hide: one write of the whole file, after Word sets the file's size and before it closes the file. So when a Handle sets a file's size and closes without writing to it, the converter writes the file's content after the size is set, with a comment.
- **Deletes differ slightly.** The replay marks a file deleted with `FileDispositionInformation`, so its name stays until its last Handle closes. Recent versions of Windows delete with POSIX semantics, which remove the name at once.
