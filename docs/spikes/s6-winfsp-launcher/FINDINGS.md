# Spike S6: findings

Results of [#253](https://github.com/andrewheberle/flarefs/issues/253): does the WinFsp Launcher route in ADR 0032 work on a real sign-in? ADR 0032 inferred four behaviours from WinFsp's source rather than its documentation, and CI can't script a sign-in, so a person checked them by hand on 8 December 2026. The write-up is [#259's comment](https://github.com/andrewheberle/flarefs/issues/259), and the raw data is in `results/`. Terms in bold are in the repo's `GLOSSARY.md`.

No harness was built. The client itself, a build of `main` at 9378ec0, already had the two parts the harness was for: `--log-file` (#256) and the user's folders from the process token (#257). So the real client was registered as the Launcher class by hand, with fixed values, rather than a throwaway file system.

## Answer

**Go.** Every behaviour that could be checked works as ADR 0032 expects, so ADR 0032 stands unchanged and none of its fallbacks is needed. One check waits for `flarefs login`: whether the Launcher's child can read the user's Credential Manager entry. It moved to #258.

| Question | Result | Evidence |
|---|---|---|
| **1.** A `RunAs="."` child in session 0 gets the user's folders, and can read the user's Credential Manager entry | ✅ Folders. Credential Manager untested, moved to #258 | The cache folder was `C:\Users\<user>\AppData\Local\flarefs`, not the system profile's. Task Manager showed the client running as the signed-in user. |
| **2.** "Reconnect at sign-in" starts it through the Launcher, after a sign-out and after a reboot | ✅ Both. A slow network at sign-in untested | A **Volume** mapped with `net use ... /persistent:yes` mounted again after each. Starting before the network is up is #255's retry. |
| **3.** After a sign-out and sign-in the drive comes back, and the old instance isn't left in session 0 | ✅ | The old client logged `unmounted` at the sign-out, and a new one mounted at the sign-in, 11 s later. The client needn't stop itself when its logon session ends. |
| **4.** The stop request from a disconnect and a shutdown reaches it | ✅ Both, and a sign-out. The 5 s with a save running unmeasured | `net use /delete`, sign-out and restart each logged `unmounted`, which the client logs only when it stops cleanly. No save was running at the time. |
| **5.** `Recovery=1` restarts it after it's killed with Task Manager | ✅ | Two kills, each followed by a new `mount requested` with no `unmounted` before it. |

## Setup

- Windows 11 25H2, signed in as an ordinary user, one person on the machine.
- WinFsp 2026 (2.2.26323), the latest release at the time.
- The client built from `main` at 9378ec0, against a deployed server.
- The registration in `results/launcher.reg`:
  - `CommandLine` names the server and the **Volume** itself and passes only the drive letter (`%2`), since parsing the remote name (`%1`) is #259's work. The token came from `--token-file`, as `flarefs login` (#258) doesn't exist yet.
  - `RunAs="."`, `Recovery=1` and `JobControl=1`. `Credentials` was left out, which is 0.
  - `Security` is `D:P(A;;RPWPLC;;;WD)`, which lets everyone start, stop and query the class.
  - `StdErr` names one file for every user, as ADR 0032 notes. The client's own log went to `--log-file` under the user's cache folder.

## Timeline

`results/client.log` is the client's log file across the whole session, with the server's hostname and the user's folder replaced. In order:

| Time | What happened | Log |
|---|---|---|
| 09:43–09:52 | Mapping with `net use` and disconnecting with `net use /delete`, three times | Each `mounted` is followed by `unmounted` |
| 09:57:17, 09:58:44 | The client killed with Task Manager, twice | `mount requested` with no `unmounted` before it: `Recovery=1` started it again |
| 10:09–10:11 | More disconnects and mappings | `unmounted`, then `mounted` |
| 10:13:37 | Sign-out | `unmounted` |
| 10:13:48 | Sign-in | `mount requested`, then `mounted` 0.6 s later |
| 10:15:36 | Restart | `unmounted` |
| 10:15:54 | Sign-in after the restart | `mount requested`, then `mounted` 1.2 s later |

A start took 0.3–1.2 s from `mount requested` to `mounted`.

## Not checked

- **Credential Manager.** Nothing stores the credential there until `flarefs login` (#258), so the token came from a file. It's likely to work, as the child runs as the user who mapped the drive and read the token file in that user's profile, but Credential Manager entries are protected with DPAPI and need more than the account to read. #258 checks it through the Launcher. If it fails, ADR 0032's fallback is a file under `%LocalAppData%`, protected with DPAPI.
- **A slow network at sign-in.** #255 makes the client retry network failures at start for up to `--reconnect-timeout`, however it's started.
- **A save running when the stop request arrives.** The stop was clean each time, but nothing was being saved, so how much of the Launcher's 5 s a save needs wasn't measured. ADR 0014's **Recovered copy** covers a save cut off.
- **The client's session and logon session.** Task Manager showed the user, but the session ID and logon session weren't recorded, as the harness would have. The sign-out result makes the difference moot: the old instance stopped.
