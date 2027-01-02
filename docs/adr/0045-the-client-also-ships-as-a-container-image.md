# The client also ships as a container image, on Chainguard's static base

Status: built. Decided 19 December 2026.

**Backups** (ADR 0028) are likely to run on an unattended server, where a container is often the easiest thing to deploy, so each release also pushes `ghcr.io/andrewheberle/flarefs` ([#223](https://github.com/andrewheberle/flarefs/issues/223)). GoReleaser builds it from the release's own Linux binaries, for amd64 and arm64.

- **One image holds the whole client,** with `flarefs` as its entrypoint, rather than one for **Backups**. The office's shared cache ([#152](https://github.com/andrewheberle/flarefs/issues/152)) could run from it too. Mounting a **Volume** from it isn't supported: the base has no `fusermount3`, and a mount in a container needs extra privileges.
- **The base is `cgr.dev/chainguard/static`, pinned by digest.** The client is one static binary (`CGO_ENABLED=0`), so it needs CA certificates and nothing else. Renovate updates the digest weekly as a `fix(deps)` commit, a schedule and a type the shared preset `github>andrewheberle/renovate-config` sets. `renovate.json` in this repo has it automerge once the required checks pass. It also exempts image digests from the minimum age it sets for most other updates, as the digest of a tag such as `latest` has no release time to count from ([#918](https://github.com/andrewheberle/flarefs/issues/918)). So a base update ships in the next release, as a Go toolchain update does (ADR 0008).
- **It runs as user 65532,** and never needs root. It writes only to the folder it's given, so it works with a read-only root filesystem.
- **It runs one command and exits.** The host schedules it, so a run's exit status reaches whatever raises the alert. There's no option to stay up and repeat.
- **`latest` moves only once the release is published.** GoReleaser pushes just the version's tag, such as `v0.8.0`, early in the release workflow. The MSI is built and signed after that (ADR 0033), and a failure there would leave `latest` on a version that was never released. So a job after the publish moves it, to the same digest. It moves for 0.x releases too, though they're pre-releases on GitHub. A run for a release that isn't the newest leaves it where it is.
- **It's signed like the other assets:** an SBOM, a keyless cosign signature on the digest, and a build provenance attestation.

## Considered options

- **distroless, wolfi-base and Docker Hardened Images.** The author's other projects compared these and chose the same base: distroless/base carries a glibc and openssl that a static binary never uses, wolfi-base adds a shell and a package manager, and Docker's need a login to pull.
- **Installing the `.deb` in a Debian image,** which could mount with FUSE. It's far larger, has more to patch, and a mount in a container is little use outside it.
- **A repeat option, such as `--every 24h`,** for hosts with only Compose. A container that stays up hides a failed run in its log. It can be added if someone needs it.

## Consequences

- Releases whose only change is the base image are expected, and each one covers the whole repo, Windows installers included. The release PR is merged by hand, so they can collect there.
- Re-running a failed release pushes the version's tag again, with a new digest. The release is still a draft then, so nothing published pointed at the old one. A published release's tag is never pushed again.
- The version's tag can be pulled for some minutes before its release is published, or for good if the release is abandoned.
- The release workflow needs `packages: write`, `docker/setup-buildx-action` and `docker/login-action`.
