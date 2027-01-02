# Security policy

## Supported versions

Only the latest release gets security fixes, for both the client and the Worker. FlareFS is in beta and pre-1.0, so a fix ships in a new release rather than being backported. A client and server [work with each other's last two releases](docs/operating.md#which-versions-work-together), but that promise doesn't bring fixes to older releases. A 0.x release can still make breaking changes, so keep copies of anything that matters.

## Reporting a vulnerability

Report it privately through GitHub's [private vulnerability reporting](https://github.com/andrewheberle/flarefs/security/advisories/new), not in a public issue. Include what's affected (the client, on which platform, or the Worker), how to reproduce it, and the version (`flarefs version`, or the release tag the Worker was deployed from).

FlareFS is a personal project with one maintainer, so an answer may take a few days. Once a fix is released, the advisory is published with credit, unless you'd rather not be named.

## Verifying a release

Release checksums are signed with cosign and each asset has a build-provenance attestation; the README's "Installing" section shows how to check them.
