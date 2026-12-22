# Mounting Volumes on Windows through the WinFsp Launcher

This keeps a **Volume** mapped at a drive letter on Windows, the counterpart of `../systemd/` on Linux (ADR 0032). The client registers with the WinFsp Launcher as the `flarefs` class. Windows' own "Map network drive", or `net use`, then mounts `\\flarefs\<volume-id>`: the Launcher starts `flarefs.exe` as the user who mapped the drive, with no console window, starts it again if it crashes, and stops it when the drive is disconnected. With "Reconnect at sign-in", the drive comes back at each sign-in. Terms in bold are in the repo's `GLOSSARY.md`.

It's for a machine one person uses. Shared machines, with several people signed in at once, aren't supported.

## Setting it up

The MSI from a release does steps 1 and 2: it installs `flarefs.exe` in `C:\Program Files\FlareFS` and registers the class, so after installing WinFsp and then the MSI, start at step 3. Steps 1 and 2 are for the `.zip`, such as on Windows on ARM, which has no MSI (ADR 0033).

1. Install [WinFsp](https://winfsp.dev), such as with `winget install WinFsp.WinFsp`, and put `flarefs.exe` in a folder only administrators can change, such as `C:\Program Files\FlareFS`. The Launcher runs it as every user who maps a drive. The release `.zip` doesn't hold the script, so download `flarefs-launcher.ps1` from this folder at the release's tag, such as `https://raw.githubusercontent.com/andrewheberle/flarefs/v<version>/client/contrib/windows/flarefs-launcher.ps1`, and run `Unblock-File .\flarefs-launcher.ps1` so PowerShell runs a downloaded script.
2. In PowerShell run as an administrator, register it:

   ```powershell
   .\flarefs-launcher.ps1 -Executable 'C:\Program Files\FlareFS\flarefs.exe'
   ```

   Without `-Executable`, it uses `flarefs.exe` beside the script, or else the one on `PATH`. Running it again replaces the registration. It writes `HKLM\SOFTWARE\WOW6432Node\WinFsp\Services\flarefs`, with the values ADR 0032 lists.
3. As the user, not as an administrator, sign in to the server, which also makes it the default server (`docs/using.md` at the repo's root, "Signing in"):

   ```powershell
   & 'C:\Program Files\FlareFS\flarefs.exe' login https://flarefs.example.com
   ```

   Or just `flarefs login ...` if the folder is on `PATH`.

   The mount can't prompt, so a mount with no stored sign-in fails, and its log says to run `flarefs login`.
4. Map the **Volume**, with "Map network drive" in Explorer, the folder `\\flarefs\<volume-id>` and "Reconnect at sign-in" ticked, or with:

   ```powershell
   net use X: \\flarefs\<volume-id> /persistent:yes
   ```

   A drive letter is needed: `net use \\flarefs\<volume-id>` with none fails.

Disconnecting the drive, in Explorer or with `net use X: /delete`, unmounts the **Volume**. Other flags for a **Volume**, such as `cache-size`, go in its section of the config file, `%AppData%\flarefs\config.json`, as the Launcher passes only the **Volume** and the drive letter. A `unc-name` there must be the **Volume**'s ID, or left out.

## Logs

The client logs to `%LocalAppData%\flarefs\logs\<volume-id>.log`, moving it to `<volume-id>.log.1` at 10 MiB, unless the **Volume**'s section in the config file sets `log-file`. A mount that fails to start writes why there as a `mount failed` line, as the Launcher keeps nothing the client prints.

## Things to know

- **A save has 5 s at shutdown.** When the drive is disconnected, or Windows signs out or shuts down, the Launcher asks the client to stop, then ends it 5 s later. A save still running then doesn't reach the **Volume**, and the changes become a **Recovered copy** at the next mount (ADR 0014). The systemd unit gives a save 30 s.
- **One mount of a Volume per machine.** The Launcher keeps one instance of `\\flarefs\<volume-id>` for the whole machine. A second mount of the same **Volume** needs `flarefs mount` run by hand, with its own `--unc-name`, its own `--cache-dir` and a service key. A `flarefs login` for the second cache folder would replace the first mount's sign-in, as Windows keeps one for each server.
- **Only you can stop your mount.** Any user may start a mount, and only the user who started one can stop it. Its files open only to that user, SYSTEM and Administrators.

## Removing it

With the MSI, uninstall FlareFS from Settings' Installed apps, which removes the registration too. With the `.zip`:

```powershell
.\flarefs-launcher.ps1 -Uninstall
```

Run it as an administrator. Mounts already running carry on until they're disconnected. `flarefs logout <server-url>` revokes and removes a user's stored sign-in.
