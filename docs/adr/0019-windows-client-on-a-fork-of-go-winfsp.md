# The Windows client builds against a fork of go-winfsp

Status: built. Decided 5 December 2026.

The Windows client needs four things `github.com/winfsp/go-winfsp` doesn't have:
- **change notifications**, so Explorer shows other machines' changes;
- **normalized names from Create and Open**, which notifications on a case-insensitive file system need;
- **SetDelete**, so the client hears an application clear a file's delete flag as well as set it;
- **the open's Share mode** (ADR 0005).

Upstream has been slow to review outside PRs since October 2026, and the last two of these were reached with `reflect` and `unsafe` from the client. So the client builds against our fork, `github.com/andrewheberle/go-winfsp`, through a `replace` in `client/go.mod`. Each change also goes upstream, and the client goes back to upstream once it has merged and released them all (#90).

## Considered Options

- **Wait for upstream releases.** Change notifications would wait on an unknown timeline, and the workarounds would stay.
- **Keep the workarounds and call WinFsp's DLL from the client** for notifications too, through the unexported `FSP_FILE_SYSTEM` found by reflection. It works, but grows code that depends on go-winfsp's internals and WinFsp's private layouts, with no tests in go-winfsp to catch a change.
- **A fork under a module path of its own.** It needs no `replace`, but every resync would have to rewrite go-winfsp's internal imports, and no change would go upstream unaltered.

## Consequences

- **The fork's `flarefs` branch** is upstream `master` with one branch per change merged in:
  - `feat/notify` (winfsp/go-winfsp#33);
  - normalized names (winfsp/go-winfsp#32);
  - `feat/set-delete`;
  - `feat/create-request`.

  Each change is written as an upstream PR, with go-winfsp's own tests, and goes up from its branch.
- **`client/go.mod` pins a commit on `flarefs`** as a pseudo-version, moved by hand.
  - To resync, merge upstream `master` into `flarefs` and move the pin.
  - A change drops out of the fork once upstream merges it.
  - Renovate doesn't follow the fork.
- **No `go install …@version`:** Go refuses to install a module whose `go.mod` has a `replace`, so the client is installed from release builds or a clone.
- **The client uses no `reflect` or `unsafe` against go-winfsp.** One of its own bindings no longer sits in the client.
- **Going back to upstream** means dropping the `replace` once a release has everything the client uses. That needs no client change beyond the pin, because the fork adds only APIs upstream would have.
