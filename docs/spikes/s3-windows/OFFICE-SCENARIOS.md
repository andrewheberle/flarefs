# Runbook: Office scenarios on two VMs (#16)

This runbook is for [#16](https://github.com/andrewheberle/flarefs/issues/16): the evidence for questions (B) and (C) of spike S3 ([#10](https://github.com/andrewheberle/flarefs/issues/10)). Terms in bold are defined in the repo's `GLOSSARY.md`.

The spike's code was removed once it had served its purpose; it's in git history up to commit 817fe6e, under `spikes/s3-windows/`. The commands below ran from that folder.

- **(B):** when A has a document open for editing, Office on B says it's **Locked** for editing by A. *Read-Only* works, and *Notify* lets B edit it with A's changes once A closes it.
- **(C):** Word, Excel and PowerPoint save repeatedly with **Handles** tracked by file ID.

Allow about two hours. Each scenario takes 10-15 minutes, including the evidence.

## 0. What you need

- **Host:**
  - runs `s3-server`;
  - can be any OS, but if it's Windows the Volume keeps real timestamps;
  - must be reachable from both VMs on TCP 8080.
- **VM A and VM B:**
  - Windows 11, with different machine names;
  - Microsoft 365 Apps, signed in as **two different people**;
  - the current WinFsp 2.x;
  - the spike binaries in `C:\s3\bin`.
- **Seed documents:**
  - a real `.docx`, `.xlsx` and `.pptx`, each saved from its Office app;
  - real documents give Explorer real thumbnails, which scenario 4 needs.

**Office's user name** is what the "locked for editing by …" dialog shows, read from the `~$` owner file. Check it on each VM: *File › Options › General › User name*. It must differ between A and B, or scenario 1 can't show *whose* lock it is.

## 1. Prepare the host

```sh
# Windows binaries for the VMs (from any OS), plus the host's own server and tools
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o bin/ ./cmd/...
go build -o host-bin/ ./cmd/s3-server ./cmd/s3-samples ./cmd/s3-summary

# Content: the Office documents under fixed names, and the 50-file folder
mkdir -p volume/Docs
cp seeds/your.docx volume/Docs/Report.docx
cp seeds/your.xlsx volume/Docs/Budget.xlsx
cp seeds/your.pptx volume/Docs/Deck.pptx
host-bin/s3-samples -seeds seeds -out "volume/Explorer test" -count 50

# Run the server, logging every request; keep the log
host-bin/s3-server -preload volume -listen :8080 -v 2> server.log
```

Allow inbound TCP 8080 through the host firewall. To reset the Volume between attempts, stop the server and start it again: it's in memory.

## 2. Prepare each VM

```powershell
mkdir C:\s3\results -Force
cd C:\s3
.\bin\s3-client.exe -server http://<host>:8080 -mount X: -trace C:\s3\results\trace-$env:COMPUTERNAME.csv
```

Leave that window open: it's the client's log. The Session is `<machine>-X`, so A and B are separate Sessions.

On **VM B only**, set up Explorer for scenario 4:
- open `X:\Explorer test`;
- choose *View › Large icons*;
- turn on *View › Show › Preview pane*.

**Before every scenario**, on both VMs:
- **Close all Office apps,** and check Task Manager for leftover `WINWORD.EXE`, `EXCEL.EXE` or `POWERPNT.EXE`. A leftover process can keep a document open, and so **Locked**.
- **Mark the step** with `s3-mark` (run from `C:\s3`), so the trace and `s3-summary` can tell the scenarios apart:

  ```powershell
  .\bin\s3-mark.exe X: "s1 A open Report.docx"
  ```

**If Office opens a document in Protected View** (a yellow bar), click *Enable Editing*. Until then the document is open read-only, and it locks nothing. Note it in the results if it happens.

## 3. The scenarios

For each step, the **Expect** line is what a pass looks like. Take the screenshots named in **Capture**, into `C:\s3\results\` on the VM that shows them.

### Scenario 1: Word (B)

| # | VM | Do | Expect |
|---|---|---|---|
| 1.1 | A | Mark `s1 A open`. Open `X:\Docs\Report.docx` in Word and type a line, without saving. | Opens for editing. |
| 1.2 | B | Mark `s1 B open`. Open `X:\Docs\Report.docx` in Word. | "Report.docx is locked for editing by **<A's name>**", offering *Read-Only*, *Notify* and *Cancel*. |
| 1.3 | B | Choose *Read-Only*. | Opens read-only, showing the last saved version, without A's unsaved line. Close it. |
| 1.4 | B | Mark `s1 B notify`. Open it again and choose *Notify*. | Opens read-only, with B waiting to be notified. |
| 1.5 | A | Mark `s1 A save close`. Save (Ctrl+S), then close Word. | Saves without errors. |
| 1.6 | B | Wait for "File Now Available" (Word checks every few seconds to a minute). Choose *Read-Write*. | Opens for editing, **with A's line present**. Close it. |

**Capture:**
- `s1-locked.png`: B's dialog with A's name;
- `s1-notify.png`: B's "File Now Available";
- `s1-changes.png`: B's editable copy showing A's line.

**Trace on B:** the refused open, with result `0xC0000043`:

```powershell
Import-Csv C:\s3\results\trace-$env:COMPUTERNAME.csv | Where-Object result -eq '0xC0000043' | Format-Table time, operation, path, result
```

**Server log:** the matching `REFUSED (sharing violation): open of \Docs\Report.docx by session "<B>-X" … conflicts with handle … of session "<A>-X"` line.

### Scenario 2: Excel and PowerPoint (B)

Repeat scenario 1 twice:
- with `X:\Docs\Budget.xlsx` in Excel (marks `s2x …`);
- with `X:\Docs\Deck.pptx` in PowerPoint (marks `s2p …`).

For A's change, type in a cell, or add text to a slide.

**Expect:** the same as scenario 1. Excel's dialog wording differs slightly. PowerPoint may offer *Read-Only* and *Notify* differently, or not at all; record exactly what it shows.

**Capture:** `s2x-locked.png`, `s2x-notify.png`, `s2x-changes.png`, and the same three with `s2p-`.

### Scenario 3: saving repeatedly while Locked (C)

| # | VM | Do | Expect |
|---|---|---|---|
| 3.1 | A | Mark `s3 A open`. Open `X:\Docs\Report.docx` in Word. | Opens for editing. |
| 3.2 | A | Three times: mark `s3 A save N` (N = 1, 2, 3), make a change, and save with Ctrl+S. | Each save completes, with no "file in use" or "can't save" errors. |
| 3.3 | B | After each of A's saves, try to open it for writing: `[IO.File]::Open('X:\Docs\Report.docx','Open','ReadWrite','ReadWrite')` | Fails every time with "…being used by another process": still **Locked** during and after each save. |
| 3.4 | A | Mark `s3 A close`. Close Word. | Closes cleanly. |
| 3.5 | B | `Get-ChildItem X:\Docs -Force` | No leftover temp files (`~WRD*.tmp`, `~WRL*.tmp`, `*.tmp`), and no `~$Report.docx`. Only the documents remain. |
| 3.6 | B | Repeat 3.3's open. | Succeeds: the lock has gone. |

Repeat 3.1-3.5 with Excel (`Budget.xlsx`) and PowerPoint (`Deck.pptx`). Their save sequences differ from Word's, and Excel's is the most unusual.

**Capture:**
- `s3-b-refused.png`: B's PowerShell showing the refusal after a save;
- `s3-listing.png`: the `Get-ChildItem` output.

**Trace on A:** `Rename` rows show each save's temp-file and rename sequence, and none should have a failing result. On the host, count the Commits: `grep -c 'commit id=.*Report.docx' server.log`.

### Scenario 4: browsing during an edit (no false locks)

| # | VM | Do | Expect |
|---|---|---|---|
| 4.1 | A | Open one document from `X:\Explorer test` in Word for editing. | Opens for editing. |
| 4.2 | B | Mark `s4 B browse`. In `X:\Explorer test` (large icons, preview pane on), scroll the whole folder, then click through about ten files, including the one A has open. | Thumbnails appear. The preview pane previews the other files, with no "file in use" or "can't preview" errors. |
| 4.3 | B | Right-click › *Properties* on A's file, and open another file in the folder in Word. | Properties shows. The other file opens for editing normally. |

**Expect:**
- No "file in use" errors on any file other than A's.
- A's file **may** fail to preview, if the previewer asks for more than read access. That's a real lock, not a false one. Note what it showed.

**Capture:**
- `s4-thumbnails.png`;
- `s4-preview.png`, previewing a file A doesn't have open;
- `s4-open-file.png`, whatever selecting A's file shows.

**Trace on B:** any `0xC0000043` rows other than on A's file would be false locks:

```powershell
Import-Csv C:\s3\results\trace-$env:COMPUTERNAME.csv | Where-Object { $_.result -eq '0xC0000043' } | Group-Object path | Format-Table Count, Name
```

### Scenario 5: rename and delete while open

With A keeping `X:\Docs\Report.docx` open in Word throughout:

| # | VM | Do | Expect |
|---|---|---|---|
| 5.1 | B | Mark `s5 B file`. In Explorer, rename `Report.docx`, then try to delete it. | Refused with "File In Use"; the file is unchanged. |
| 5.2 | B | Mark `s5 B folder`. In Explorer, rename the `Docs` folder, then try to delete it. | Refused with "Folder In Use" or "File In Use"; nothing is deleted. |
| 5.3 | A | Save (Ctrl+S), then close Word. | Saves and closes without errors: B's attempts didn't disturb A. |

**Capture:** `s5-file.png`, `s5-folder.png`.

**Trace on B:**
- the file attempts appear as `0xC0000043` on the open;
- the folder rename appears as `0xC0000022` (access denied) on `Rename`.

**Server log:** the matching `REFUSED` lines.

## 4. If a scenario fails

**Retry it before recording a failure** (as #16 requires), unmounting and remounting both VMs each time:
1. with `-local-disk`, which mounts as a local disk instead of a network drive;
2. with `-ntfs`, which reports the filesystem name as "NTFS".

Record all three outcomes. If only a retry passes, Office treats network drives or unfamiliar filesystems differently, and that's a finding for #17.

Also note:
- **The client window:** the client's log lines, especially any `COMMIT FAILED`;
- **Leftover locks:** if a document stays **Locked** after everything is closed, find the leftover process. As a last resort, drop that VM's Session from the host:

  ```sh
  curl -X DELETE http://localhost:8080/v1/sessions/<machine>-X
  ```

## 5. Collect the evidence

From each VM:
- `C:\s3\results\` (screenshots and the trace);
- the summary:

  ```powershell
  .\bin\s3-summary.exe C:\s3\results\trace-$env:COMPUTERNAME.csv > C:\s3\results\summary-$env:COMPUTERNAME.txt
  ```

From the host: `server.log`.

Then fill in the table below and paste it, with the screenshots, into a comment on #16. Tick #16's boxes from it.

| Scenario | Word | Excel | PowerPoint | Retried with | Notes |
|---|---|---|---|---|---|
| 1: Locked by A, Read-Only, Notify | | n/a | n/a | | |
| 2: the same, Excel and PowerPoint | n/a | | | | |
| 3: three saves; Locked throughout; no temp files | | | | | |
| 4: browsing, no false locks | | n/a | n/a | | |
| 5: rename and delete refused | | n/a | n/a | | |

The summaries also seed #17. Its measurement runs repeat the open, save and close and the browse, with `-latency 0` and `-latency 60ms`, using the same marks.
