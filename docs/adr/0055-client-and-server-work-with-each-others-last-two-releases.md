# Client and server work with each other's last two releases, and the server is upgraded first

Status: partly built. The rule applies, and old clients are tested against the new server. What's still to come is #691, #812 and #1087 to #1090. Decided 2 January 2027.

The client and the server are released together, under one version, but nobody upgrades them at the same moment. The operator deploys the Worker, each machine gets its client in its own time, and a running mount keeps the version it started with until it's restarted. The apt repository offers only the newest release, so a client can also be ahead of its server without anyone choosing that. Nothing said which pairs work, or which side to upgrade first, and ADR 0040 said that a mismatched pair isn't supported. This is the rule (#1069). [operating.md](../operating.md#which-versions-work-together) tells it to operators.

- **Upgrade the server first, then the clients.** A client that goes first still works, without whatever its server doesn't have yet.
- **A server works with the last two releases' clients, and a client with the last two releases' servers.** So any client and server at most two releases apart work together. Every published release counts, patch releases and today's 0.x pre-releases too.
- **It promises that they work together, not fixes.** Only the latest release gets those (`SECURITY.md`). An older client keeps its bugs, those that can damage files included, until it's upgraded.
- **Anything older may work, until it's too old.**
  - The server's code is to name the oldest client that it accepts, which an operator can raise, and the client that it recommends (#1089, not built yet). Today the server refuses no client for its version.
  - The limit in the code is never one that refuses a client this promise covers. It's raised only when an older client can't work properly with the server, or could lose or damage files.
- **A client doesn't refuse a server for being old.** It goes without what that server can't do. The one exception is a server that sends no cache key, and only v0.1.0's sends none: the client refuses to mount, as it won't cache files unencrypted (ADR 0024).
- **The protocol number stays at 1 while every change is an addition.** It's checked for equality, so a new number would refuse every client already released, and optional fields have kept older clients working so far. A new field or call is ignored, refused or left unused by a side that doesn't know it, and each side has to cope with the other lacking it. So a call or field is never removed or given another meaning while the promise covers a release that uses it.
- **It doesn't cover going back to an older server.** A release can upgrade a **Volume**'s database so that the one before can't open it, as v0.11.0, v0.11.1 and v0.11.2 each did. Recording which releases can be gone back to is #1090, not built yet.
- **A 0.x release can still make breaking changes,** to commands, settings and the Worker's config. If one ever has to break this promise, that's the maintainer's decision, and its `CHANGELOG.md` entry and its entry in [operating.md](../operating.md#upgrading-from-older-versions) say so, with what to do.
- **The promise is looked at again for 1.0,** and may then be a length of time.

The web app needs no rule, as its server serves it.

## How it's checked

- **Old clients with the new server:** `TestUpgrade` mounts the last two releases' clients against it on every change to either, and upgrades them.
- **The schema:** CI refuses a breaking change to `proto/` against `main`'s. It can't see a change in what a call does, and lets a field go if its number is reserved, so both are for whoever writes and reviews the change, as `AGENTS.md` says.
- **The new client with older servers:** not in CI yet (#1088). In a trial for #1069, `main`'s client passed eight of the integration tests against v0.11.1's server.

These are also not built yet:

- Each side telling the other its version as they connect, for the logs (#691), and the version of each **Device**'s client in the operator's list (#812). Until then, an operator can't see from the server which machines are behind.
- Answering a call that the server doesn't know with "unimplemented" (#1087). Today it's "bad message", the same as for a message with no call in it.

## Considered options

- **Supporting only a matching pair,** as ADR 0040 had it. The apt repository alone breaks that, as it moves clients when their machines are upgraded, and not when the Worker is deployed.
- **A promise of months rather than releases.** It would suit someone back from leave better, but would mean testing many more versions on every pull request. This promises only what's tested, or is about to be.
- **A client that refuses, or warns about, an old server.** It would stop mounts that work. The catch of not doing it is that a fix that needs both sides can be missing without the client saying so. When a feature can't work, the command that needs it is to say that the server may be older (#1087, not built yet).
- **Never refusing a client, unless the operator asks for it.** That was the first answer in #1069. The maintainer then decided that the server's code has a limit of its own too, for clients that are too old for it (#1089).

## Consequences

- **Two releases can cover less than a week.** Releases have come days apart, and v0.11.1 and v0.11.2 within a day of each other. Someone back from leave can be further behind than what's promised. Theirs may still work, and upgrading puts it right.
- **An operator should deploy promptly,** as clients from the apt repository don't wait for them.
- **A change that needs both sides is built for a side that lacks it,** and that stays until neither of the last two releases needs it.
- **Cost:** none. Only documents change.
