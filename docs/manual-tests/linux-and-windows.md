# Linux and Windows on one Volume: a manual test

This test mounts one **Volume** on a Linux machine and a Windows machine at the same time. It checks what CI can't: a Linux open and a Windows open of the same file, against each other. CI runs each platform alone (`client/README.md`).

Run it after changing how the client opens, deletes, renames or caches files, and before a release that changes them. The rules behind the expected results are in ADR 0006 (Share modes), ADR 0007 (deletes and renames), ADR 0009 (Conflicted copies), ADR 0011 (names) and ADR 0043 (one writer at a time).

Work in a folder called `cross` on the Volume, and use throwaway content, because some checks deliberately make a save fail. The Office checks need Word and Excel on Windows, and OnlyOffice on Linux.

## 1. Set up

**Server.** Both machines need to reach the same Worker. With a deployed Worker, add a Volume such as `cross-test` to `FLAREFS_VOLUMES` in your deployment's Wrangler config, with a `users` list naming the email each tester signs in with, and deploy from `server/`. Afterwards, take it out again and redeploy.

**Clients.** Build both clients from `client/`, on the branch under test:

```sh
CGO_ENABLED=0 go build -o flarefs ./cmd/flarefs
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o flarefs.exe ./cmd/flarefs
```

Copy `flarefs.exe` to the Windows machine. It needs WinFsp: if it's missing, run `winget install WinFsp.WinFsp`. The Linux machine needs `fusermount3`, from the `fuse3` package.

**Upgrading on Windows, before a release.** A deployment updates its server before its clients, so check that a machine can go from the last release's client to the new one. CI checks this on Linux, from the last two releases (`TestUpgrade`, in `client/README.md`), but against `wrangler dev` with a stand-in identity provider rather than a deployed Worker, and not on Windows, which keeps the sign-in and the **Device** ID in places of its own. Use a Windows account that has never run a newer client than the last release, such as a new user account, as a newer one may have moved or changed what the client keeps:

1. With the new server deployed, sign in and mount with the last release's client, using the commands below. Save a file on the mount, then unmount.
2. Mount with the new client, without running `flarefs login` again. It mounts, and the file has what you saved. If the release's entry in [operating.md](../operating.md#upgrading-from-older-versions) says to do something first, do that.

**Mount on Linux.** Leave this terminal running, and do the checks in a second one:

```sh
mkdir -p ~/flarefs
./flarefs login https://<worker>
./flarefs mount https://<worker> cross-test ~/flarefs --log-level debug 2> flarefs-linux.log
```

In the second terminal, run `mkdir ~/flarefs/cross; cd ~/flarefs/cross`. The Linux commands below assume you're in that folder.

**Mount on Windows.** In PowerShell, leave this window running, and open a second one for the checks:

```powershell
.\flarefs.exe login https://<worker>
.\flarefs.exe mount https://<worker> cross-test X: --log-level debug 2> flarefs-windows.log
```

In the second PowerShell window, run `cd X:\cross`.

**Seeing changes.** Each side sees the other's changes within about a second: the clients get change notifications, and the Windows client passes them on to Explorer, which refreshes on its own (#90). PowerShell commands always see the latest state.

## 2. Basics

| # | Linux | Windows | Expected |
|---|---|---|---|
| A1 | `echo "from linux" > hello.txt` | `Get-Content hello.txt` | `from linux` |
| A2 | `cat hello-win.txt` | First: `Set-Content hello-win.txt "from windows"` | `from windows` |
| A3 | `head -c 100M /dev/urandom > big.bin; sha256sum big.bin` | `Get-FileHash big.bin` | The same hash (Windows prints it in upper case). |
| A4 | `sha256sum big-win.bin` | First: `$b = [byte[]]::new(100MB); [Random]::new().NextBytes($b); [IO.File]::WriteAllBytes("X:\cross\big-win.bin", $b); Get-FileHash big-win.bin` | The same hash. |
| A5 | `echo hi > "Café ñ résumé.txt"` | Open it from Explorer. | The name shows correctly, and the file opens with `hi`. |
| A6 | `mkdir sub; mv hello.txt sub/moved.txt; rm big.bin` | `Get-ChildItem -Recurse` | `sub\moved.txt` is there, and `hello.txt` and `big.bin` are gone. |
| A7 | `ls` | First: in Explorer, rename `hello-win.txt` to `renamed.txt`, and delete `big-win.bin`. | Linux shows the rename and the delete within about a second. |

## 3. Names (ADR 0011)

| # | Linux | Expected |
|---|---|---|
| B1 | `touch 'a:b.txt'`, `touch CON.txt`, `touch 'dot.'`, `touch 'space '` | Each fails with `Invalid argument`, because Windows can't open those names. |
| B2 | `echo one > Case.txt; echo two > case.txt; ls \| grep -i case; cat Case.txt` | One file, `Case.txt`, containing `two`: names that differ only in case are the same file, as on Windows. Windows shows the same single file. |

## 4. Share modes: Windows holds the file

In these checks, PowerShell opens a file and holds it with a chosen Share mode, which says what other opens may do while it's held. First, on Linux: `echo base > share.txt`.

**C1. A Windows open that shares only reading.** On Windows: `$f = [IO.File]::Open("X:\cross\share.txt", "Open", "ReadWrite", "Read")`. Then on Linux:

| Linux | Expected |
|---|---|
| `cat share.txt` | `base`. Reading is shared. |
| `echo x >> share.txt` | `Device or resource busy` |
| `rm share.txt` | `Device or resource busy` |
| `mv share.txt moved.txt` | `Device or resource busy` |
| `flarefs holders https://<worker> cross-test cross/share.txt`, with the client you built | One holder: the Windows user's email, the Windows machine's name and `writing`. |

Then on Windows run `$f.Close()`, and on Linux run `echo x >> share.txt` again. It works now.

**C2. A Windows open that shares everything.** On Windows: `$f = [IO.File]::Open("X:\cross\share.txt", "Open", "Read", "ReadWrite, Delete")`. Then on Linux:

| Linux | Expected |
|---|---|
| `echo y >> share.txt` | Works. |
| `rm share.txt; ls` | Works. The name goes at once, so `ls` no longer lists it (ADR 0007). |

Then on Windows run `$f.Close()`, with no error, and `Test-Path X:\cross\share.txt`, which prints `False`.

**C3. A file replaced while Windows has it open.** On Linux: `echo old > replaced.txt; echo new > next.txt`. On Windows: `$f = [IO.File]::Open("X:\cross\replaced.txt", "Open", "Read", "ReadWrite, Delete")`. Then:

1. On Linux, run `mv next.txt replaced.txt; cat replaced.txt`. It prints `new`.
2. On Windows, run `Get-Content replaced.txt`. It fails with "being used by another process", because Windows could otherwise mix up the two files' content (ADR 0006).
3. On Windows, run `$f.Close()`, then `Get-Content replaced.txt` again. It prints `new`. If it's still refused, try again a moment later, as Windows can take a little longer to let go of the old file.

**C4. A Windows open that only reads, and denies deleting.** C1's open also writes, and only one machine at a time can write a file (ADR 0043), so that alone would refuse its `rm`. Here only the **Share mode** can (ADR 0007). On Linux: `echo base > viewed.txt; echo new > other.txt`. On Windows: `$f = [IO.File]::Open("X:\cross\viewed.txt", "Open", "Read", "ReadWrite")`. Then on Linux:

| Linux | Expected |
|---|---|
| `rm viewed.txt` | `Device or resource busy` |
| `mv other.txt viewed.txt` | `Device or resource busy` |
| `cat viewed.txt other.txt` | `base`, then `new`. Both files are as they were. |

Then on Windows run `$f.Close()`, and on Linux run `mv other.txt viewed.txt; cat viewed.txt`. It prints `new`.

## 5. Share modes: Linux holds the file

A Linux open has no Share mode of its own. An open that writes registers a **Handle** that shares reading, writing and deleting, so its **Share mode** never blocks another open. But only one machine at a time can write a file (ADR 0043), so it blocks another machine from opening the file for writing, deleting it or replacing it. It also blocks a Windows open that denies writing.

**D1. Linux holds the file for writing.** On Linux: `echo base > held.txt; exec 3<>held.txt`. This keeps `held.txt` open for reading and writing on file descriptor 3. Then on Windows:

| Windows | Expected |
|---|---|
| `[IO.File]::Open("X:\cross\held.txt", "Open", "Read", "ReadWrite, Delete").Close()` | Works. This open shares everything. |
| `[IO.File]::Open("X:\cross\held.txt", "Open", "Read", "Read")` | Fails with "being used by another process". This open denies writing, and Linux is writing. |
| `[IO.File]::Open("X:\cross\held.txt", "Open", "ReadWrite", "ReadWrite, Delete")` | Fails with "being used by another process". This open asks to write, and Linux is writing. |
| `Remove-Item held.txt` | Fails, because Linux is writing the file. |

Then:

1. On Linux, run `cat held.txt`. It still prints `base`.
2. On Linux, run `exec 3>&-` to close the file.
3. On Windows, run `Remove-Item held.txt` again. It works now.
4. On Linux, run `ls`. It no longer lists `held.txt`.

**D2. Linux holds the file only for reading.** This is the deliberate difference from NTFS (ADR 0006). On Linux: `echo base > read.txt; exec 4<read.txt`. On Windows: `[IO.File]::Open("X:\cross\read.txt", "Open", "ReadWrite", "None").Close()` works, even though it shares nothing. An open that only reads and shares everything doesn't register with the server, so other machines don't see it. Then on Linux: `exec 4<&-`.

## 6. Office on both

**E1. Word first, then OnlyOffice.**

1. On Windows, create `Cross.docx` in Word, type a line, and save it. Leave Word open.
2. On Linux, run `ls -a`. You should see `~$Cross.docx`, Word's lock file.
3. On Linux, run `rm Cross.docx`. It fails with `Device or resource busy`.
4. On Linux, open `Cross.docx` in OnlyOffice. It opens and shows Word's line, because reading is shared.
5. Type a line in OnlyOffice and save. The save fails, because Word's open denies writing and deleting.
6. Close OnlyOffice without saving, then close Word.
7. On Linux, run `ls -a`. `~$Cross.docx` has gone.
8. Reopen `Cross.docx` in Word. It has only Word's line, not a damaged file.

**E2. OnlyOffice first, then Word.** OnlyOffice keeps a document open for writing while it's being edited, and makes no lock file.

1. On Linux, open `Cross.docx` in OnlyOffice and leave it open. `ls -a` shows no lock file.
2. On Windows, open `Cross.docx` in Word. Word says the file is in use, without naming who has it, because there's no `~$` file to name them, and offers Read Only or Notify. Choose Notify.
3. Close OnlyOffice. Word says the file is now available, and opens it for editing.

**E3. Excel.** Repeat E1 and E2 with `Cross.xlsx`, Excel and OnlyOffice's spreadsheet editor.

## 7. Conflicts, read-only and folders

**F1. Conflicted copy.** The Linux client commits whenever a descriptor on the file is closed, including a copy of one. So keep one program writing, and don't use `echo >&5`: the shell copies descriptor 5 to run `echo`, and closing that copy commits.

While Linux is connected, Windows can't write the file (ADR 0043). So this check cuts Linux off for long enough that the server releases its **Handle** (ADR 0040).

1. On Linux, run `echo base > notes.txt; cat >> notes.txt`. Type `linux` and press Enter, then leave `cat` running. The line is written to the file, but not committed.
2. On Windows, run this. `Open` fails with "being used by another process", because Linux is writing:

   ```powershell
   $f = [IO.File]::Open("X:\cross\notes.txt", "Append", "Write", "ReadWrite, Delete")
   ```

3. Disconnect the Linux machine from the network, at the machine itself rather than over SSH.
4. On Windows, run the same line again every 30 seconds or so until it works. The server keeps the file for Linux for 90 s after it notices that the connection has gone, so it takes at least that long. Then run:

   ```powershell
   $w = [IO.StreamWriter]::new($f); $w.WriteLine("windows"); $w.Close()
   ```

5. Reconnect the Linux machine, and wait until its log says `reconnected`.
6. On Linux, press Ctrl-D to end `cat`, which may report an error, as its save didn't reach the file. Then run `ls; cat notes*`.

**Expected:** `notes.txt` holds `base` and `windows`. Beside it is `notes (<Linux hostname>'s conflicted copy <date time>).txt`, which holds `base` and `linux`. Linux's save started from the version before Windows' save, so it became a **Conflicted copy** rather than overwriting it. The Linux log has a WARN line naming the copy.

**F2. Read-only, both ways.**

1. On Linux, run `echo x > ro.txt; chmod a-w ro.txt`.
2. On Windows, run `(Get-Item ro.txt).IsReadOnly`. It prints `True`.
3. On Windows, run `Add-Content ro.txt y`. It fails with access denied.
4. On Windows, run `Set-Content ro2.txt x; attrib +r ro2.txt`.
5. On Linux, run `ls -l ro2.txt`. It shows `-r--r--r--`.
6. On Linux, run `echo y >> ro2.txt`. It fails with `Permission denied`.
7. On Linux, run `chmod u+w ro.txt ro2.txt`.
8. On Windows, run `(Get-Item ro.txt).IsReadOnly; (Get-Item ro2.txt).IsReadOnly`. Both print `False`.

**F3. Renaming a folder with a file open inside.** Renames follow the platform's rules (ADR 0007).

1. On Linux, run `mkdir -p docs2/inner; echo x > docs2/inner/open.txt; exec 6<>docs2/inner/open.txt`.
2. On Windows, run `Rename-Item docs2 docs3`. It fails with access denied, because a Windows rename of a folder is refused while another machine has a file open inside it.
3. On Linux, run `exec 6>&-`.
4. Run `Rename-Item docs2 docs3` again on Windows. It works now.

Now the reverse:

1. On Windows, open `X:\cross\docs3\Doc.docx` in Word. Create it if it doesn't exist, type a line, and save.
2. On Linux, run `mv docs3 docs4`. It works, because a Linux rename isn't stopped by files open inside the folder.
3. In Word, type another line and save. Word asks where to save, because the folder it opened from has been renamed under it. That's a consequence of ADR 0007, not a bug.

## 8. The web app

Skip this if the deployment has no web app. Open the **Volume** in a browser, and go to `cross`. Each change shows on both machines within about a second.

| # | In the browser | Expected on both machines |
|---|---|---|
| G1 | Upload a file. | It's there, with the same hash as the original. |
| G2 | Make a folder, and move the file into it. | The file is in the folder, and gone from `cross`. |
| G3 | Rename the file. | It has the new name. |
| G4 | Delete the file. | It's gone. |

## 9. Restart a client

1. On Windows, run `Get-ChildItem X:\cross`, then press Ctrl-C in the client's window.
2. On Linux, run `echo x > while-away.txt; rm renamed.txt`.
3. On Windows, mount again with the same command, but with `2>> flarefs-windows.log` to keep the first log. `Get-ChildItem X:\cross` lists `while-away.txt`, and not `renamed.txt`.

Then do the same the other way round: unmount on Linux, make and delete a file on Windows, and mount on Linux again. Before unmounting, run `cd` in any Linux shell whose current folder is on the mount.

## 10. Unmount and check the logs

Press Ctrl-C in each client's window, with no files open. Each client logs `unmounted`, and the mount goes: `~/flarefs` is empty again, and X: is gone.

Look for `level=WARN` and `level=ERROR` lines in `flarefs-linux.log` and `flarefs-windows.log`. The only ones expected are F1's, in the Linux log:

- `connection lost`, and a `reconnect failed` for each try while it was disconnected
- that `notes.txt` can't be written through its open any more, as another machine changed it or its **Handle** was lost
- the **Conflicted copy**'s name

## Runs

- 2026-12-04: every check passed, with the client fixes in the pull request that added this test. Before them, D1 found that Linux could still read a file Windows had made delete pending, and kept listing it after it was removed.
