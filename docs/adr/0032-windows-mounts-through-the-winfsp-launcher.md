# Windows mounts through the WinFsp Launcher

Status: built, replaced in part by ADR 0044. Decided 7 December 2026.

On Linux, a systemd user unit keeps a **Volume** mounted (`contrib/systemd/`). Windows needs the same for a person signed in to their own machine: their **Volumes** at drive letters from sign-in, with no console window, restarted after a crash. FlareFS already serves each **Volume** at `\\flarefs\<volume-id>`, which is the `\\class\instance` form the WinFsp Launcher and its network provider use. So the client registers as a Launcher class, and users map **Volumes** with Windows' own "Map network drive", or `net use X: \\flarefs\<volume-id> /persistent:yes`, ticking "Reconnect at sign-in". Shared machines, with several people signed in at once, are out of scope.

- **The registration** is `HKLM\SOFTWARE\WOW6432Node\WinFsp\Services\flarefs`:
  - `Executable` is `flarefs.exe`, and `CommandLine` passes the remote name (`%1`, as `\flarefs\<volume-id>`) and the drive letter (`%2`).
  - `RunAs="."` runs the client as the user who mapped the drive, so the drive letter is theirs alone, and the client reads their credential and folders.
  - `Recovery=1` starts a client that crashed again.
  - `Security` is `D:P(A;;RP;;;WD)`, which lets any user start a mount. The Launcher gives the user who starts an instance stop and query rights on it alone, so users stop only their own mounts.
  - `Credentials` is 0: the credential comes from `flarefs login` (ADR 0031).
  - The MSI adds and removes it (ADR 0033), and a PowerShell script in `contrib/windows/` does for the zip.
- **The client as a Launcher child:**
  - It finds the user's folders, for its cache, config and logs, with `KnownFolderPath`, from its token, as the Launcher gives it SYSTEM's environment.
  - It logs to a file, `logs\<volume>.log` under its cache folder, rotated by size, since session 0 has no console and the Launcher's `Stderr` value is one path for every user.
  - At start, a network failure is retried for up to `--reconnect-timeout`, since "Reconnect at sign-in" can run before the network is up, and the Launcher doesn't restart a client that fails to start. A refusal of the credential, or an unknown **Volume**, fails at once. This applies however the client is started. (Note, January 2027: since ADR 0044, a person's sign-in that's refused at the start leaves the mount up, **Signed out**. A refused **Service account** key still fails.)
  - On a disconnect, or at shutdown, the Launcher sends Ctrl-Break, waits 5 s, then kills the client. A save still running then is lost to the **Volume**, and becomes a **Recovered copy** at the next mount (ADR 0014).
- **A mount is reachable only by its user.** The UNC path is machine-wide while the mount runs, so the file system's security descriptor allows only the mounting user, SYSTEM and Administrators, rather than Everyone.
- **Checked by spike S6 first** (#253). Four things here come from reading WinFsp's source, not its documentation, and need a real sign-in, which CI can't script:
  1. whether a `RunAs="."` child in session 0 can read the user's Credential Manager entry, and gets the user's folders from `KnownFolderPath`. If not, the credential goes in a file under `%LocalAppData%`, protected with DPAPI;
  2. whether "Reconnect at sign-in" starts the client through the Launcher;
  3. whether the drive comes back after signing out and in, when the old sign-in's client may still be running in session 0. If not, the client stops itself when its user's logon session ends;
  4. whether a mount stops cleanly within the 5 s.

  S6 found 2 and 3 as expected, the folders in 1, and a clean stop in 4 with no save running, in December 2026 (`docs/spikes/s6-winfsp-launcher/FINDINGS.md`). Reading Credential Manager is checked with `flarefs login` (#258).

## Considered options

- **A Scheduled Task at sign-in,** running as the user. Microsoft's documentation conflicts on whether "restart on failure" covers a long-running process that exits, and a console program shows a window, unless it's built for Windows 11 24H2's `consoleAllocationPolicy`.
- **The Run key or the Startup folder.** No restart, a visible console window, and Windows may delay the start.
- **A Windows service,** native through x/sys's `svc` or wrapped by NSSM, WinSW or Shawl. It runs as LocalSystem, so its drive letter is global, every user shares its credential, cache and **Device**, and it can't read a user's Credential Manager entry. It might suit shared machines later.
- **A tray app,** as sshfs-win-manager has. It's a project of its own, with a GUI in Go without cgo, and Explorer's dialogs already mount and unmount. It's left until the built-in route proves too awkward. (Note, January 2027: ADR 0044 has since taken it up. It isn't built yet, #444.)

## Consequences

- **WinFsp is a requirement of the installer,** as it already is of the client, and registering the class needs an administrator.
- **One mount of a Volume per machine.** The Launcher keys instances by class and instance machine-wide, so a second mount of the same **Volume** still needs `flarefs mount --unc-name` run by hand.
- **A save running at shutdown has 5 s,** against the systemd unit's 30.
- **Any user can take a Volume's instance name first.** `Security` can't tie an instance name to a user, so one account can start `\\flarefs\<volume-id>` before its owner does. That instance runs with the first account's own credential, and its security descriptor opens it only to that account, so the owner's mount is refused rather than their files exposed. On a machine with one person, that's accepted.
- **Built under #252:** S6 (#253), the mount limited to its user (#254), the retry at start (#255), the log file (#256), the folders (#257), `flarefs login` and the config (#258, ADR 0031), then the client as a Launcher child with `contrib/windows/` (#259).
