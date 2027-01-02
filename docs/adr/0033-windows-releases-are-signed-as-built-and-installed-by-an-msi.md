# Windows releases are signed as they're built, and installed by an MSI that needs WinFsp

Status: built. Decided 12 December 2026.

The Windows client ships as an unsigned zip, so SmartScreen warns about `flarefs.exe`, and each user installs WinFsp and registers the WinFsp Launcher class by hand (ADR 0032). So releases Authenticode-sign the client while it's built, before anything is archived or checksummed, and add an MSI that installs it, registers the class, and refuses to install without WinFsp. ssh-ca-client already builds and signs an MSI this way; this follows it, signing earlier and on Linux.

- **Signing:**
  - Azure Artifact Signing, with the account and certificate profile ssh-ca-client uses, so both projects build one publisher's SmartScreen reputation.
  - jsign does it, on Linux, from a GoReleaser post-build hook, so the zip's `flarefs.exe` (amd64 and arm64) is the signed one, and `checksums.txt`, the SBOMs and the attestation cover what users run. jsign signs the MSI too, so the release needs no Windows runner.
  - Only jobs in the `release` environment, which deploys from `v*` tags alone, can reach the signing identity, through a federated credential for that environment. Pull requests build and test an unsigned MSI.
- **The MSI:**
  - Built with wixl, from msitools, in the same pinned Debian container in CI and in releases. It's amd64 only, as wixl 0.106 can't target ARM64; Windows on ARM keeps the zip.
  - Installs for the machine, into `C:\Program Files\FlareFS\`, which only administrators can change and which goes on the machine's `PATH`. It holds `flarefs.exe`, `LICENSE.txt` and `NOTICE.txt`, with no shortcuts and nothing to choose.
  - Registers the Launcher class with the values ADR 0032 lists, and removes it on uninstall. The script in `contrib/windows/` stays for the zip.
  - Refuses to install without WinFsp, naming `winget install WinFsp.WinFsp`.
  - Gives `flarefs.exe` its version explicitly, as wixl doesn't read a file's version, and an upgrade without one keeps the old exe. So the exe carries a version resource, made by `go-winres` at build time from the release's version, and the build checks the two match.
  - Leaves each user's cache, logs, config and token when uninstalled.

## Considered options

- **Signing only the MSI's exe,** as ssh-ca-client does: its exes are signed after GoReleaser has archived and uploaded them, so the zip keeps an unsigned one.
- **Signing on Windows between build and archive.** GoReleaser can only take prebuilt binaries, or split a run across machines, in its paid Pro edition, and running all of it on Windows moves the deb, rpm and SBOM steps onto a platform they're less proven on.
- **A code-signing certificate of our own, or SignPath's free tier for open source.** A certificate's key needs an HSM or a cloud key store, and costs more each year than Artifact Signing, which is already paid for. SignPath would be a second signer, with its own approval step, beside ssh-ca-client's.
- **Bundling WinFsp.** wixl can't build a bundle, and an MSI can't run another MSI. A bootstrapper would need WiX on Windows, and bring WinFsp's licence into our release.
- **Stopping mounts before an upgrade,** with a custom action. It could cut a save short, which ADR 0014 then turns into a **Recovered copy**. Instead, Windows Installer replaces the exe that running mounts hold open at the next restart.
- **Signing a pull request's MSI.** It would let code from a pull request run with the signing identity.

## Consequences

- **The first signing run is the first release after this.** The release stays a draft until every asset is in it, so a failure is re-run, or fixed forward with a new version.
- **An upgrade with Volumes mounted needs a restart,** or the drives disconnected, before the new exe runs.
- **The upgrade test counts pre-releases,** as every release is one while the version is 0.x, and skips the upgrade until a release has an MSI.
- **jsign and go-winres are new dependencies,** a release tool and a build tool, both outside the client's code.
- **Signing costs nothing more,** with a few signatures per release against Artifact Signing's 5,000 a month. No Cloudflare meter moves.
- **Built in #202,** which #203 folded into.
