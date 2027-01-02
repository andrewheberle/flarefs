# The client's Go toolchain is pinned in go.mod, with a release per update

Status: built. Decided 3 December 2026.

The client is built with `CGO_ENABLED=0`, so the Go standard library ships inside every binary, and its security fixes reach users only through a release. So builds, tests, lint and releases use the Go toolchain named by the `toolchain` line in `client/go.mod`, read by `actions/setup-go` through `go-version-file`, rather than whatever `stable` is when a workflow runs. Renovate updates the `toolchain` line as a `fix(deps)` commit, a type the shared preset `github>andrewheberle/renovate-config` sets, so every toolchain update ships as a release. Patch updates carry Go's security fixes. So `renovate.json` in this repo has them automerge once the required checks pass, without the minimum age it sets for most other updates ([#918](https://github.com/andrewheberle/flarefs/issues/918)). Minor updates are merged by hand, as they can bring new vet and lint findings. This is the decision in ssh-ca-client's ADR 0001 and onms-grpc-receiver's ADR 0005.

The `go` line (`go 1.26.0`) is the minimum Go that builds the client. It moves only when a newer Go's language features or `GODEBUG` defaults are wanted, after reading that version's `GODEBUG` changes in its release notes. Renovate leaves it alone, as it treats `go 1.26.0` as `^1.26.0`. All of the client's packages are under `internal/`, so the `go` line sets no minimum for importers.

Lint and vet run on the pinned toolchain only, on Linux and on Windows, because each platform adapter builds only for its own OS.

Spikes are never shipped, so they have no `toolchain` line. None is a Go module today, and Renovate leaves their dependencies as pinned.

## Considered Options

- **`go-version: stable` in every workflow**: no updates to merge. But the compiler changes without any commit or changelog entry. A Go release that lands between pull request CI and the release run ships a binary built by a compiler CI never tested, and rebuilding a tag later uses a different compiler. A Go security fix reaches users only when something else happens to trigger a release.
- **Renovate bumping the `go` line**, with no `toolchain` line: one line, always the current Go. But the `go` line also sets the language version and the default `GODEBUG` settings, so every minor bump would change how the client behaves, as well as which compiler builds it. With the two kept apart, an automerged security patch never changes runtime defaults.
- **Pinning `go-version` in each workflow**: the same effect, with one copy per workflow to keep in step, and local builds wouldn't follow it. `go` itself honours the `toolchain` line.

## Consequences

- **A required build check must exist before the first `toolchain` line lands.** `renovate.json` automerges toolchain patch updates once the required checks pass. With no build check required, they would merge untested. The build workflows and their required checks are #51.
- The `fix` override in the preset is load-bearing (see its ADR 0001). Without it, toolchain updates would be `chore(deps)` commits that never release, and the pinned toolchain would fall behind Go's security fixes, which is worse than `stable`.
- golangci-lint refuses to lint for a Go version newer than the one its own binary was built with, and it takes that version from the `toolchain` line. So a minor toolchain update fails lint until golangci-lint releases a matching build: one more reason minor updates wait for a person.
- Expect about one toolchain update a month, plus a minor update every six months. Each one releases a new version of the whole repo, because `client/`, `server/` and `proto/` share one version, even though only the client changes.
