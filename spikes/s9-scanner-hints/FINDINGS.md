# Spike S9: what reads a FlareFS mount by itself

Spike S9 (#704) asks what reads a FlareFS-like mount that nobody asked to read, and whether a file attribute stops it. **It isn't finished:** what Defender and Windows Search do on an ordinary Windows 11 PC waits for the maintainer's run on a VM.

What CI has shown so far:

- **Both attributes take thumbnails away,** so neither meets the bar the maintainer set, that people notice nothing. That holds whatever the VM shows. It was a call to the shell's thumbnail interface on Windows Server 2025, not Explorer's window.
- **KDE's Baloo opens every file on a mount of type `fuse.flarefs`,** and reads at least the first 32 KiB of each. It skips the same mount with the type `fuse.sshfs`. KDE has Baloo on by default. Debian's package turns it off.
- **`updatedb` as root can't get into the mount.** Run by the mounting user it lists the names, and reads no content.
- **CI says nothing yet about Defender on a normal PC.** GitHub's image tells Defender not to scan network files, and CI ran with that setting. See **Defender** below.

## What reads a mount with no attribute

| Program | What it read | How it's known |
|---|---|---|
| Defender, real-time protection, on an open, a copy and a run | Nothing, **with network files left out of scanning, as GitHub's image has it**. On Windows 11 its service opened some files, and read none. | Run in CI, but not with Windows' own settings. Waits for the VM |
| Defender, custom scan of the drive and of `\\flarefs\s9` | Nothing, with the same setting. `MpCmdRun.exe` opened the root. | The same |
| Defender, full scan | Nothing, with the same setting, whether mapped drives were on or off for full scans. The local drives were excluded, so that a scan took under a minute | The same |
| Windows Search | Nothing in the minute the mount was left alone on Windows 11 Arm, where its service was running. The drive wasn't added to its list. | Run in CI. Adding the drive waits for the VM |
| Explorer's thumbnails | The pictures it's asked for | Run in CI, through the shell's interface |
| KDE's Baloo 6.13, as KDE sets it | **Opened all 85 files, and listed all 6 folders.** It read the first 32 KiB of each, or all of a smaller file | Run in CI, without its content plug-ins |
| The same, with the type `fuse.sshfs` | Nothing | Run in CI |
| The same, with `~/FlareFS/` left out of file search | Nothing | Run in CI |
| Baloo, as Debian's package sets it | Nothing: indexing is off | Run in CI |
| `updatedb` (plocate 1.1.23) as root, as its timer runs it | Nothing: the kernel keeps root out of the mount | Run in CI |
| `updatedb` as the mounting user | The names, in all 6 folders, and no content. With `fuse.flarefs` in `PRUNEFS`, nothing | Run in CI |
| GNOME's localsearch | Nothing, unless the mount or a folder in it is added to its list | Only read, in the source of 3.7.3, 3.8.2, 3.9.0 and `main` |

Windows: Server 2025 (26100) on x64 and Windows 11 Enterprise (26200) on Arm, with WinFsp 2.2 and Defender's platform 4.18.26100.4 (26110.10 in one run). Linux: Debian 13 in a container, with kernel 7.0. The first and the last of four Windows runs gave the same results, except that a full scan failed once in the first, as Defender's service could not be reached.

### Defender

GitHub's images turn most of Defender off ([the script](https://github.com/actions/runner-images/blob/main/images/windows/scripts/build/Configure-WindowsDefender.ps1)). CI turned real-time protection on, and a control shows that it worked: it stopped the EICAR test file on a local drive. On the mount it didn't, by drive letter or by UNC name.

That doesn't mean a mount isn't scanned. The image also sets `DisableScanningNetworkFiles`, and CI left it set. [Microsoft's page](https://learn.microsoft.com/en-us/powershell/module/defender/set-mppreference) says that Defender scans network files unless it is. A mount is a network drive, so each of these zeros is what that setting alone would give.

The custom scans ended in under a second with nothing read. Neither they nor the full scans had a control to show that they could find anything. On the Arm image real-time protection stayed on when it was asked to turn off, so only x64 compares on with off.

### Baloo

What it read here is the least it reads. The container didn't have Baloo's content plug-ins (`libkf6filemetadata-bin`), which a KDE desktop has and which read on into documents, pictures and music. So CI doesn't show how much of a larger file it reads, and searching by content found nothing, even in the local control file. The index itself shows that it ran each time: 98 files with the mount, and 6 or 7 without.

Even 32 KiB of each file is at least one chunk of about 256 KiB. For the README's office, with 2M files, that's at least 2M chunk downloads for each PC that indexes the **Volume** the first time.

## The attributes

CI mounted the same files with each attribute.

| | None | `RECALL_ON_DATA_ACCESS` | `OFFLINE` |
|---|---|---|---|
| Shown by a query by name, a query of an open file, and a folder listing | - | yes, in all three | yes, in all three |
| A copy on a local drive by `CopyFileEx`, `Copy-Item` or `copy` has it | - | no | no |
| A copy on a local drive by `robocopy` has it | - | no | **yes** |
| `robocopy /xa:O` skips the files | no | no | yes, all of them |
| The shell gives a picture's thumbnail | yes | **no**, error `0x8004b207` | **no**, error `0x8004b200` |

In each run the shell gave the thumbnail of a picture on a local drive. The local drive was the runner's `D:`, where its temporary folder is.

Asking for the thumbnail still read part of the picture with either attribute, so they don't stop that read entirely.

Whether either attribute stops Defender isn't known, as Defender read nothing without one.

## Recommendation

**Set no attribute.** An attribute is worth setting only if it stops reads nobody asked for and people notice nothing. Both take away thumbnails, so neither can pass, and step 2 on the VM isn't needed. `OFFLINE` would also stay on files that `robocopy` copies off the mount.

The VM's run is still worth doing, as it decides what the documentation has to say: whether a full scan reaches a mount at all. If its Explorer shows that thumbnails don't matter to the maintainer, or that CI's check was wrong, this is open again.

On Linux, document it, and ask KDE to recognise the type.

## Documentation, for `docs/using.md`

Draft. The Windows part comes from Microsoft's pages, and CI hasn't shown either command's effect on a mount.

> ### Keep scans off a mount
>
> A program that reads every file on a mount downloads the whole **Volume**, and pushes the files you use out of the local cache.
>
> **Windows.** To leave mapped drives out of Defender's full scans, run this in an elevated PowerShell:
>
> ```powershell
> Set-MpPreference -DisableScanningMappedNetworkDrivesForFullScan $true
> ```
>
> To leave one **Volume** out of the scans you or a schedule start, and keep the scan of each file you open:
>
> ```powershell
> Add-MpPreference -ExclusionPath '\\flarefs\<volume>\:{ScanTrigger:OnDemand}'
> ```
>
> Use the network path, not the drive letter. Keep real-time protection on: it's what catches an infected file that somebody else saved to the **Volume**.
>
> **Linux, KDE.** KDE's file search indexes your home folder, and reads a mount in it, such as `~/FlareFS`. Leave that folder out under File Search in System Settings, or put this in `~/.config/baloofilerc`:
>
> ```ini
> [General]
> exclude folders[$e]=$HOME/FlareFS/
> ```
>
> **Linux, `updatedb`.** The system's own run can't see into a mount. If you run `updatedb` as yourself, add `fuse.flarefs` to `PRUNEFS` in `/etc/updatedb.conf` to keep the names out.

CI tested the `baloofilerc` setting with the full path in place of `$HOME`.

## Request to KDE, for the maintainer to send

Draft, for [Solid](https://invent.kde.org/frameworks/solid). Nobody has contacted KDE.

> **Recognise `fuse.flarefs` as a network file system**
>
> FlareFS is a network file system for Linux and Windows. Its Linux client mounts through FUSE, with the type `fuse.flarefs`. Solid's fstab backend has a list of types that are network shares (`src/solid/devices/backends/fstab/fstabhandling.cpp`), with `fuse.sshfs`, `fuse.rclone` and `fuse.ceph` among them. `fuse.flarefs` isn't there, so Baloo takes a mount in the home folder for local files and indexes it, which downloads from every file on it.
>
> We ran baloo 6.13.0 on Debian 13 with the same FUSE mount under two types. With `fuse.flarefs`, `baloo_file_extractor` opened all 85 files. With `fuse.sshfs` it opened none.
>
> Could `fuse.flarefs` be added to that list?
