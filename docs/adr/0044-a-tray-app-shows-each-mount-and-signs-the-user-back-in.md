# A tray app shows each mount and signs the user back in

A mount runs where its user can't see it: on Windows in session 0, as a WinFsp Launcher child (ADR 0032), and on Linux in a systemd user unit. When something needs the user, such as a sign-in the server refused to renew, the client says so only in its log file ("run `flarefs login <server>` to sign in again"), then unmounts and exits. On Windows that's `logs\<volume-id>.log` under the cache folder (#328), which the user has to know to open. The drive just disappears. So the client gains a tray app, `flarefs tray`, a separate process in the user's desktop session, which shows each **Volume**'s state and offers what the user can do about it. ADR 0032 left a tray app until the built-in route proved too awkward. A sign-in ending where no one can see it is that.

- **The mount stays up, Signed out, when its sign-in ends.** Before #445, a refused refresh unmounted. Instead:
  - The **Session** closes as ADR 0041 has it, releasing its **Handles**, and the mount stays mounted, **Signed out**.
  - Every call fails at once with access denied (`EACCES`, `STATUS_ACCESS_DENIED`), including reads the cache could answer, so a user whose sign-in ended reads nothing more.
  - A save keeps its **Working copy** on the **Device**, as a save to a full **Volume** does (ADR 0037). It's committed once the mount is signed in again, or becomes a **Recovered copy** at the next start (ADR 0014).
  - The mount reads the credential store again when the tray asks it to, and on a file system call at most once every 5 s, so a `flarefs login` in a terminal brings it back with no tray running. On finding a new sign-in for its server, it opens a new **Session** and goes on as after a reconnect. A file open for writing registers its **Handle** again, and its next save becomes a **Conflicted copy** if another **Session** took it meanwhile.
  - A refused **Service account** key still unmounts and exits, as no person can sign in for it.
  - *Amended by #445, building it:*
    - **The root's attributes are answered,** the one exception to refusing every call. The WinFsp network provider opens the root of a mount the Launcher has just started, for up to 15 s, and gives the drive up if it can't. They're the last known, or if there are none, a folder with the time the mount started. Listing the root is refused, and so is anything else done through an open of it. The **Volume**'s size and free space are also given, as last known, as they come with no call to refuse.
    - **A sign-in refused at the start** leaves the mount **Signed out** too, as a drive that Windows reconnects at sign-in would otherwise be gone before its user could do anything about it. The Device's cache key comes only with a **Hello** (ADR 0024), so such a mount unlocks its caches, recovers what a crash left and applies its **Device settings** (ADR 0029) at its first **Session**. With no sign-in stored at all, a mount still exits at once.
    - **`flarefs logout` leaves its mounts Signed out,** and `flarefs login` brings them back. A mount reads only the store, so whoever signs in on the same account is who it goes on as.
    - **The mount saves what it couldn't by itself,** once signed in again: every file that a program saved or closed meanwhile, without waiting for its next save. One changed elsewhere, or that can't be opened for writing, goes to a **Conflicted copy**.
    - **A write is refused like any other call,** including one from a page that a program changed through a mapping before the sign-in ended. A program that doesn't flush its mapping isn't told, so what it changed there is lost, and the log says so if the program had closed the file (ADR 0047).
    - **A call that finds a new sign-in waits for its Session,** as a call waits for a reconnect, and for as long at most. A new sign-in that the server turns away for good, such as one of a person not on the **Volume**'s `users` list, leaves the mount **Signed out** until another is stored.
- **Each mount serves a local channel,** for its own user only:
  - on Windows, a named pipe `\\.\pipe\flarefs-<user SID>-<volume>`, whose security descriptor allows only that user and SYSTEM, made through `golang.org/x/sys/windows`. A pipe made in session 0 can be opened from the user's desktop session;
  - on Linux, a Unix socket `$XDG_RUNTIME_DIR/flarefs/<volume>.sock`, of mode 600.

  It carries length-delimited protobuf messages from a new package, `proto/flarefs/local/v1`. A client gets a `Status` snapshot, with the **Volume**, server, mountpoint or drive letter and state, then a stream of events. It can send `CheckSignIn`, which asks the mount to read the credential store again. Changes follow the main API's rules, additions only, with `buf breaking` checking them, since an upgrade can leave an older mount running beside a newer tray (ADR 0033). The channel can carry file names in full, as the log file does, because only the user can read it. The rules for spans (`tracing.SetName`) cover data that leaves the **Device**, which this doesn't.
- **The tray is a subcommand of the same binary,** `flarefs tray`, and optional: no mount waits on it, and with none running everything works as before. One runs per desktop session, held by a `Local\` mutex on Windows and a lock file in `$XDG_RUNTIME_DIR` on Linux; a second start exits. It logs to `logs/tray.log` under the cache folder, rotated as a mount's log is, and has no metrics or traces.
- **It finds mounts by their channels,** listing the pipes or the socket folder. It adds the **Volumes** named in `config.json` (ADR 0031), and on Windows the persistent drive mappings to `\\flarefs\…` under `HKCU\Network`, that have no channel.
- **It shows each Volume as Connected, Offline, Signed out or Not mounted.** Offline means reconnecting. The tray icon shows the worst of them. Its menu lists each **Volume** with its state and these actions:
  - **Sign in**, for a server whose mounts are **Signed out**. The tray runs the same sign-in as `flarefs login` in its own process, through the browser and the callback on 127.0.0.1, then sends `CheckSignIn` to each of that server's mounts.
  - **Open**, the drive or mountpoint in Explorer or the file manager.
  - **Show log**, the mount's log file. A **Volume** that's Not mounted offers only this: mounting and unmounting stay with Explorer's "Map network drive" and systemd (ADR 0032).

  There's no window and no web view.
- **It notifies only when the user has something to do.** In this first version that's a sign-in ended, notified once per server, not once per **Volume**, since one sign-in covers them all, when the condition starts. The icon stays in its warning state until the condition clears. Other changes, such as going Offline, show only in the icon and menu. Clicking the notification signs in. A desktop that drops notification clicks loses nothing, as the menu offers the same action.
- **Libraries:**
  - `fyne.io/systray` draws the tray icon and menu on both platforms without cgo: `Shell_NotifyIcon` on Windows, and StatusNotifierItem over D-Bus on Linux.
  - `git.sr.ht/~jackmordaunt/go-toast` shows Windows notifications through WinRT, with `go-ole` and no cgo, and calls the tray back when one is clicked.
  - Linux notifications go to `org.freedesktop.Notifications` through `godbus`, already an indirect dependency, which handles `ActionInvoked`.
- **One `flarefs.exe` stays a console program.** An embedded manifest sets `consoleAllocationPolicy` to `detached`, so on Windows 11 24H2 and later the tray, started at sign-in or by a notification click, gets no console window, while the CLI in a terminal works as before. Older Windows ignores it, so there the tray calls `FreeConsole()` at its start, leaving a brief flash. If a check on real Windows finds `flarefs login` or the session-0 mount broken by the manifest, a second exe, `flarefsw.exe`, built from the same package with `-H windowsgui`, starts the tray instead.
- **Installed to start at sign-in:**
  - The MSI (ADR 0033) adds a Start menu shortcut, **FlareFS**, that starts `flarefs.exe tray`. It carries the notifications' app ID and activator class, so clicking a notification starts the tray if it isn't running. The MSI also registers that class under HKLM, and adds an HKLM `Run` value to start the tray at every sign-in, which a user can turn off in Task Manager's Startup apps.
  - The deb and rpm packages add `/etc/xdg/autostart/flarefs-tray.desktop`. Where the session bus has no notification service, the tray exits quietly.
- **Linux is best-effort.** KDE shows the tray. GNOME shows it only with the AppIndicator extension, which Ubuntu enables and other distributions don't, so there the notifications do the work.

## Considered options

- **Keeping the unmount at a sign-in's end,** with the tray mounting again after a sign-in. The drive vanishes from under open programs, a mount started by the Launcher needs the user to reconnect the drive, and a tray can't talk to a mount that has exited, just when it has most to say.
- **One endpoint served by the tray,** which mounts dial to push their events. Each mount would retry against a process that may never run, and a tray started late would miss what happened before.
- **HTTP and JSON over the same pipe or socket.** Standard library only, and `curl --unix-socket` can probe it, but nothing checks the schema across a mount and a tray of different versions.
- **Spawning `flarefs login` in a console window** from the tray. The sign-in happens in the browser anyway, and running it in the tray's own process lets the tray tell the mounts when it's done.
- **`gen2brain/beeep` for notifications.** It wraps `go-toast` and D-Bus notifications, but its one call, `Notify(title, message, icon)`, has no way to learn of a click. `go-toast/toast` runs PowerShell, with no click either, and doesn't build for Linux. `getlantern/systray` needs cgo and GTK on Linux.
- **A GUI-subsystem `flarefs.exe`** that attaches to its parent's console for CLI use. The shell doesn't wait for a GUI program, so the exit code is lost and `flarefs login`'s output and input interleave with the prompt.
- **Two exes from the start** (`flarefs.exe` and `flarefsw.exe`). Kept as the fallback: it works on every Windows, at the cost of a second signed file, and a second name to run by mistake.
- **A window, or a web view of the web app.** A tray icon, a menu and notifications cover what the user has to act on, and the web app (ADR 0025) is a browser away.
- **Notifying every change,** such as each reconnect. A notification that rarely needs anything gets turned off, taking the one that does with it.

## Consequences

- **ADR 0031's consequence that a mount ends with its sign-in is superseded.** A **Signed out** mount waits, refusing everything, until its user signs in again or it's unmounted. So a systemd unit's `Restart=` no longer applies to a sign-in's end.
- **ADR 0032's "tray app" option is taken up,** as an addition: mounting still goes through the Launcher and Explorer.
- **ADR 0033's MSI gains** the shortcut, the activator's registration and the `Run` value, and the release a manifest, which moves go-winres from `simply --manifest none` to a `winres.json`. A running tray holds the exe open as a mount does, so an upgrade still needs a restart or the tray stopped.
- **`fyne.io/systray` and `go-toast` are new dependencies** of the client, and `godbus` becomes a direct one.
- **CI can't drive a desktop.** The tray's logic sits behind small `Tray` and `Notifier` interfaces, with fakes in its tests. The channel is tested end to end in the integration suite on Linux and in the Windows job: a mount serving it, a refused refresh reported as **Signed out**, and a new sign-in resuming the mount. The tray icon, notification clicks and the console behaviour are checked by hand on Windows.
- **Rollbacks, a full Volume, Conflicted and Recovered copies and saves still uploading** are left to later versions. The channel's events are shaped to carry them, and the client already logs all but a **Rollback**, which it doesn't yet detect (#220).
- **Built under #444:** the **Signed out** mount (#445), the local channel (#446), the tray (#447), notifications (#448), the manifest (#449), the MSI (#450) and Linux autostart (#451).
- **Cost:** none. The tray makes no calls to the Worker, and the channel is local, so no meter moves. A **Signed out** mount sends nothing until it's signed in again.
