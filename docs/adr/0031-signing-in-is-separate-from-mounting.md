# Signing in is separate from mounting

Status: built, replaced in part by ADRs 0034 and 0044. Decided 7 December 2026.

A mount has to start unattended: from systemd, from Windows' "Reconnect at sign-in" (ADR 0032), or after a crash. On Windows, a process the WinFsp Launcher starts runs in session 0, where it can't show a prompt or open a browser on the user's desktop. So `flarefs mount` never prompts. A new command, `flarefs login <server>`, run by the user in their own session, stores a credential for that server per user. Every mount reads it from there.

- **Where the credential is kept:**
  - on Windows, in Credential Manager, as a generic credential of this user on this machine;
  - on Linux, in a file of mode 600 under the user's config folder.
- **What it holds:**
  - At first, it was the shared bearer token, pasted in, with `--token-file` and `FLAREFS_TOKEN` kept as the stopgap they always were. #338 removed all three, so only a sign-in is stored.
  - This was to become a sign-in through Cloudflare Access in Phase 3, ideally its managed OAuth. `login` now signs in through the Worker's own OAuth server instead (ADR 0034). It stores the access token and a refresh token, so only the first sign-in is interactive and mounts refresh what they need.
- **A per-user config file** sits beside the credential: `%AppData%\flarefs\config.json` on Windows, and `~/.config/flarefs/config.json` on Linux.
  - It holds the default server, which `login` writes, and an optional section per **Volume** with its server and flags, such as `--cache-size` or `--metrics-addr`.
  - `flarefs mount` reads it whenever it runs. Arguments given on the command line override it, so a mount configured entirely by flags keeps working.
  - It's JSON, so it needs nothing beyond the standard library. Telemetry flags may come from the server instead, as **Device** settings (ADR 0029).
- **The systemd unit moves onto them.** `contrib/systemd/` drops its per-**Volume** `.env` and `.token` files, and runs `flarefs mount <volume> <mountpoint>`, with the rest from the config, so both platforms are set up the same way.

## Considered options

- **Prompting at mount,** for example through the WinFsp Launcher's own credential prompt (`Credentials=1`). It saves a password in Credential Manager under the UNC name and passes it on stdin. It fits a static secret of up to 256 characters, not a sign-in through a browser, and nothing like it exists for systemd.
- **A credential per Volume,** as the systemd unit has today. A person signs in to a server, not to each **Volume** on it.
- **A config format other than JSON,** such as TOML, which reads better by hand. It would be a new dependency.

## Consequences

- **`login` runs once per server per user,** before the first mount, and again only when the credential is revoked or the refresh token expires.
- **A mount that finds no credential fails at once,** saying to run `flarefs login`. So does one that finds a shared token an earlier version stored, which the server no longer takes (#338). One whose credential the server refuses to renew, at the start or later, stays mounted instead, **Signed out**, until its user signs in again (ADR 0044). Unattended callers with no person to sign in mount with a **Service account**'s key instead (ADR 0036).
- **Built in #258,** under #252.
