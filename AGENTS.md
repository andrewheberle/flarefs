# AGENTS.md

## Project overview

FlareFS is a multi-user file system on Cloudflare. A Go client (WinFsp on Windows, go-fuse on Linux) mounts a **Volume** served by a TypeScript Worker, with one Durable Object per **Volume** and file content in R2. `README.md` gives the shape; `docs/design-review.md` gives the design and the plan.

## Repository layout

- `client/`: the Go module for the client. All packages live under `internal/`, so the module has no importable Go API. A public package becomes part of the semver promise, so add one only when asked.
- `server/`: the TypeScript Worker and the **Volume** Durable Object, deployed with wrangler.
- `web/`: the web app (ADR 0025), in TypeScript and Preact, built with Vite into `web/dist/`, which the Worker serves through Workers Static Assets on the web hostname only (ADR 0026).
- `proto/`: the API schema, generated into Go and TypeScript with buf. Each consumer has its own `buf.gen.yaml` (`server/buf.gen.yaml`, `client/buf.gen.yaml`, `web/buf.gen.yaml`), `npm run generate` in `server/` runs them all, and the generated code is committed.
- `docs/spikes/`: what each finished spike found, with its raw results. See **Spikes** below.
- `.claude/skills/`: the skills agents use to work on this repo. The rest of `.claude/` is local.

In `client/`, `cmd/flarefs` holds the commands, and `internal/` the packages behind them. The main ones are `volume` (a mounted **Volume**), `winfsp` and `gofuse` (each platform's side of a mount), `session` (the connection), `meta` and `data` (the metadata and content caches), `work` (**Working copies**) and `gen` (the generated code). In `server/src/`, `worker.ts` takes each request, `volume/` is the Durable Object, `mcp/` the MCP server, and `gen/` the generated code.

## Checking a change

A change is complete when the checks for every area it touches pass:

- `client/`, run from `client/`:
  - `gofmt -s -l .` prints nothing
  - `go vet ./...` and `GOOS=windows go vet ./...`
  - `golangci-lint run --build-tags integration,bench,posix` and `GOOS=windows golangci-lint run --build-tags integration,bench,posix`
  - `go test -race ./...`
  - `go build ./...`
  - For a change to a command, its options or its help: `go test ./cmd/flarefs -run TestCommandPages -update`, which regenerates the commands' pages in `docs/cli/`. Commit them with the change. `go test ./...` fails when a page is out of date, but after an edit to a page alone it can repeat an earlier pass, so add `-count=1`.
  - On Linux, for a change to how the client talks to the server or saves files: `go test -tags integration -count=1 -timeout 30m ./internal/integration/`. It needs FUSE and `npm ci` in `server/`, and starts its own `wrangler dev` (`client/README.md`).
  - The same change, or one to how the server handles a client's calls (its SQL included), also runs the scenario suite: `go test -tags integration,bench -count=1 -timeout 30m -run TestScenarios ./internal/integration/`. It has the same needs, and fails when an action's server calls, chunk bytes, or rows read or written differ from its committed budget. When the difference is the change's intent, rewrite the budgets with `FLAREFS_BENCH_UPDATE=1`, make the Windows ones from CI's results (`client/internal/scenario/scenarios/README.md`), and commit both.
- `server/`, run from `server/`: `npm run lint`, `npm test` and `npm run build`. Use the `package.json` scripts rather than calling the tools directly. For a change to how it handles a client's calls, also the scenario suite above.
- `web/`, run from `web/`: `npm run lint`, `npm test` and `npm run build`. For a change to the app, or to the Worker's web routes, also `npm run e2e`, which needs `npm ci` in `server/` and Playwright's Chromium (`web/README.md`).
- `proto/`: `npm run generate` from `server/` (it needs Go as well as Node, for the client's code), with its output committed, then the `server/`, `client/` and `web/` checks (`npm run lint` runs `buf lint`). CI also refuses breaking changes against `main`'s schema.
- A spike: the commands in its README, which its CI workflow also runs.
- `.claude/skills/`, run from the repo's root. The Skills workflow runs them too, with the version of Claude Code it pins.
  - `claude plugin validate --strict .claude/skills`, Claude Code's own check of the skills
  - `python3 -m unittest discover .claude/skills`, for what the validator lets through (`.claude/skills/test_skills.py`)
  - `python3 -m unittest discover .claude/skills/lanes/scripts && python3 -m unittest discover .claude/skills/coderabbit-loop/scripts`
- `.github/scripts/`, run from the repo's root: `python3 -m unittest discover .github/scripts`

New behaviour needs a test. A bug fix needs a test that fails without the fix.

## Investigating performance

Work a performance issue from measurements. Reproduce it on a client mounted with `--trace-file` and `--metrics-addr` (`client/README.md`): the trace shows where one slow call spends its time, and the metrics show how often and how slow across many. Measure again after the change, the same way, and put the before and after in the PR, with the scenario suite's counts and times from before and after.

## Weighing cost

Weigh every change on its running cost, as well as its technical merit and need. The single cost model is the README's **Estimated running cost** table. It lists each billable meter, where FlareFS incurs it, and the usage against the included amount, for an office with 1 TiB of files. Count usage within an included amount as cost too: the amounts are per account and shared, and a single change can use one up.

- In a design session (grilling, an ADR, a plan), make cost its own question whenever a change touches a meter: requests, alarms, duration, rows read or written, stored data, or R2 operations. Estimate the change against the README's office, and put the numbers beside each option.
- Give every PR description a cost paragraph. It either says billable usage doesn't change, or names the meters that move, with their before and after.
- In a PR that moves a meter, update the README's table and its assumptions too.
- Scale writes with what changed, not with the size of a **Volume**. In a Durable Object, a row written costs a thousand times a row read, so a design that rewrites every row on a schedule is the one that blows the bill.

## Documentation and Logging conventions
- Avoid the use of em dash in documentation, logs and messages unless the additional emphasis is explicitly required. For ranges and compound words always use plain hyphens.

## Go conventions (`client/`)

- Go version: `go 1.26.0` in `client/go.mod`. It is the minimum Go that builds the client, and moving it changes `GODEBUG` defaults. So it moves only when asked, after reviewing that Go version's `GODEBUG` changes.
- Go toolchain: the `toolchain` line pins the Go that CI and releases use (ADR 0008). Renovate updates it; change it by hand only when asked.
- Build with `CGO_ENABLED=0`. The Windows client reaches WinFsp through go-winfsp without cgo (ADR 0005).
- Logging: log through `log/slog`, with structured key/value attributes.
- Logs leave the machine: assume every log line goes to a third-party service, such as Grafana Cloud, as it does with `--logs` or when a **Volume**'s Device settings turn the push on (ADR 0029). There it is kept under that service's retention, readable by whoever has access to it, and can't be recalled. So review each new log line and each attribute added to one for what it reveals.
  - A file's name goes into a log line or error text only through `tracing.Quote` (ADR 0024).
  - A value that's only for the machine's own diagnostics, such as a local path, a chunk hash or a cache key, goes in as `logattr.Local(key, value)`. The local log shows it as it is, and a push the Device settings started sends `<redacted>` in its place.
  - Error text isn't redacted, so keep such values out of the errors you log where you can, or log them as `logattr.Local` attributes instead.
  - Never log a secret: a token, a key, a header's value or a file's content.
- Tracing: give work that waits on the server, the network or the disk a span through `internal/tracing`. A file's name reaches a span only through `tracing.SetName` or `tracing.SetTarget`, and error text only through `tracing.Quote`, which keep it to the extension unless the mount has `--trace-names`.
- Metrics: series are defined in `internal/metrics`, the one package that imports Prometheus. Other packages keep counts as atomics behind a `Stats` method, and take durations through a small `Observer` interface of their own. Label values come from small fixed sets: never a file name, ID, Handle or chunk hash. Dashboards query series by name and labels, so rename or relabel a series only when the task asks for it, as a breaking change (`feat(client)!:`).
- Errors: wrap them with `fmt.Errorf("doing x: %w", err)` and return them. Log an error and carry on only at the top level, or where the parent holds a `*slog.Logger`.
- Context: pass `context.Context` as the first parameter of anything doing I/O, and respect cancellation.
- Concurrency: guard shared state with `sync.RWMutex` or channels.
- Interfaces: define them where they're consumed, and keep them small. Decorators (caching, metrics) wrap the interface rather than change the implementation.
- Tests: table-driven, with `t.Run` subtests. Use fakes that implement the package's interfaces, and keep unit tests off the network and external services.
- Run `go mod tidy` after any dependency change.

## TypeScript conventions (`server/`, `web/`)

These apply to both packages, except where they name the Worker or workerd. In `web/`, packages bundled into the app go in `dependencies`, and tools in `devDependencies`. Node's types are only for its config, the end-to-end tests and their stand-in identity provider (`web/e2e/provider.ts`); the app itself runs in the browser.

- Use npm only, with one `package-lock.json` per package.
- Install scripts: a dependency's runs only if `allowScripts` in that `package.json` allows it, and none is allowed today. `npm ci` and `npm install` fail with `ESTRICTALLOWSCRIPTS` for a package with one that isn't listed, as `strict-allow-scripts=true` in the `.npmrc` beside it says. npm before 11.16 ignores that setting, so `devEngines` in `package.json` has it refuse to install. Refuse a new one by adding `"<package>": false` by hand, as the `npm install-scripts` command that the error suggests only finds installed packages. Then install again, as the failed install left nothing behind, and run the checks. If they fail without the script, ask before changing it to `true`, and say why in the PR.
- Node version: 26, for tooling only, as workerd runs the Worker. Change it only when asked.
- TypeScript: 6.0, because typescript-eslint doesn't support 7 yet. Use only options TypeScript 6 doesn't deprecate, so the move to 7 stays a drop-in; that move is a task of its own.
- `compatibility_date` in `server/wrangler.jsonc` changes the Worker's runtime behaviour. It moves only when asked, after reading the compatibility flag changes between the old and new dates.
- Put packages bundled into the Worker in `dependencies`, and tools (wrangler, vitest, typescript, eslint, the Workers types) in `devDependencies`. Renovate commits updates to `dependencies` as `fix(deps)`, which releases, and to `devDependencies` as `chore(deps)`, which doesn't.
- `strict` mode is on. Fix type errors in the code; `tsconfig.json` stays as strict as it is.
- A request header that carries a credential needs a name Workers Logs redact: one containing `auth`, `jwt`, `key`, `secret` or `token`. Workers Logs keep other headers' values in full.
- Tracing: describe a request with attributes on its automatic span, through `src/tracing.ts` in `server/`, the one module that uses `tracing` from `cloudflare:workers`. It takes values from small fixed sets, counts and sizes, and never a file name, chunk hash, token, **Principal** or error text. Add a span of its own only for a wait no automatic span shows, and check it on a deployment, as `wrangler dev` records spans that Cloudflare doesn't: traces are billed by volume, a span another call ends loses its attributes, and one around SQLite reads 0 ms.
- Metrics: record them only through the one server module that holds the Analytics Engine layout (ADR 0052), by name. Values come from small fixed sets, counts, sizes and waits, and the **Volume**'s ID is the only identifier: never a **Principal**, **Device**, file name, chunk hash or error text. Never move or reuse a position in the layout. Dashboards query metrics by position and value, so rename one or one of its values, or change what it means, only when the task asks for it, as a breaking change (`feat(server)!:`). Adding one isn't breaking.
- Use `unknown` and narrow it, rather than `any`. Use non-null assertions (`!`) and `as` casts only where there's no alternative, with a comment explaining why.
- Model variants as discriminated unions, and narrow on the discriminant. Make exhaustive checks with a `never` default case.
- Use `import type` for type-only imports.
- Prefer `const`, small pure functions, and explicit return types on exported functions.
- Trust boundaries: validate data that crosses one before using it. That covers request bodies, env vars, config, storage and `JSON.parse` output. Protobuf messages decoded by generated code have a known shape, but their values still need checking (IDs, sizes, names). A validation library is a new dependency, so ask first.
- ESLint uses a flat config (`eslint.config.ts`), with ignores in its global `ignores` entry. Disable a rule inline only with a comment giving the reason, and never project-wide to pass a check.
- Exported functions and types get TSDoc comments. Cross-reference with `{@link Symbol}`, so references survive renames.
- Tests: vitest on workerd through `@cloudflare/vitest-plugin` (formerly `@cloudflare/vitest-pool-workers`), with real SQLite and R2 bindings. Unit tests mock at the module boundary instead of making network calls.

## Spikes

- A running spike is a throwaway harness in `spikes/<name>/`, its own module. The convention and test rules above don't apply to it, but it must pass its own CI workflow.
- `client/`, `server/` and `proto/` neither import from nor copy out of `spikes/`. What a spike taught carries over through its `FINDINGS.md` and the ADRs.
- Once a spike is finished, its `FINDINGS.md` and raw results move to `docs/spikes/<name>/`, and its code and CI workflow are deleted. The findings of finished spikes (S1-S4) change only when asked.

## Commits, pull requests and releases

- PRs are squash merged with the PR title as the commit message and no body. So the PR title must be a conventional commit (`feat:`, `fix(client):`, `feat!:`), and the PR title check enforces it.
  - Types: the standard ones plus `spike`.
  - Scopes: `client`, `server`, `web` or `proto`. Spike PRs are titled `spike(s4): …`.
  - Only `feat`, `fix`, `perf`, `revert` and breaking changes trigger a release.
- The PR description doesn't reach the commit.
- A `!` in the PR title marks a breaking change. A PR that needs a footer, such as `BREAKING CHANGE:` or `Release-As:`, ends its description with a commit override block, which release-please reads from the merged PR. The block holds the full commit message, with the footer as its last paragraph:

  ```
  BEGIN_COMMIT_OVERRIDE
  feat(proto)!: identify files by ID in every call

  What changed and why.

  BREAKING CHANGE: what users must do.
  END_COMMIT_OVERRIDE
  ```

  A PR that carries more than one releasable change takes the highest-impact type in its title, and lists one commit per change in the block, separated by blank lines:

  ```
  BEGIN_COMMIT_OVERRIDE
  fix(server): refuse a rename onto a file with an open Handle

  feat(client): answer repeated lookups of missing names from the cache
  END_COMMIT_OVERRIDE
  ```
- Write `BEGIN_COMMIT_OVERRIDE` only as the first line of that block. release-please treats whatever follows it as the commit message, even mid-sentence and without `END_COMMIT_OVERRIDE`, and leaves a commit it can't parse out of the changelog. In prose, call it a commit override block.
- GitHub links `#N` to issue or PR N. So write `#N` only for those, and number anything else in plain text ("S4", "step 3").
- Attribution in commit messages and PR descriptions is the `Co-Authored-By:` trailer (commits) and the "Generated with Claude Code" line (PRs) only. Leave out Claude session links: no `Claude-Session:` trailer and no `claude.ai/code/session_…` URL.
- Releases:
  - release-please (`release-please-config.json`, `.release-please-manifest.json`) keeps a `chore(release): vX.Y.Z` PR open, with the version bump and the `CHANGELOG.md` entry derived from the conventional commits on `main`. One version covers `client/`, `server/` and `proto/`.
  - Merging the release PR creates the `vX.Y.Z` tag and a draft GitHub release.
  - release-please owns `CHANGELOG.md` and `.release-please-manifest.json`. Leave them to it.
  - Tags come only from release-please. Never create, delete, move or force-push one; fix forward with a new version instead.

## Boundaries

- Keep secrets out of git: tokens, `.env` and `.dev.vars` files, and real **Volume** or Cloudflare account config.
- Keep each change to its task, with no drive-by refactors or renames. When you notice an unrelated problem, mention it in your summary and leave it as it is.
- Ask before adding any dependency: a Go module, an npm package (dev-only ones included) or a GitHub Action. Prefer the standard library and the platform. Upgrade a major version only as a task of its own.
- Regenerate generated files with their generator, rather than editing them.
- Change CI and release config (`.github/`, the release-please files, `renovate.json`) only when the task is about them.

## Agent skills

### Issue tracker

GitHub Issues on `andrewheberle/flarefs`. One issue blocks another only through GitHub's dependency link, never through its text. See `docs/agents/issue-tracker.md`.

### Triage labels

The five default labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Lanes

Several agents work on this repo at once, each on files no other is changing. See `docs/agents/lanes.md` before writing an agent brief, which needs a **Touches** list, and before starting an issue that isn't already yours.

### Interface

Before changing what someone sees in `web/`, in the Worker's own pages (`server/src/pages.ts`) or on the page that `flarefs login` ends on (`client/internal/oauth/page.go`), read `docs/brand/INTERFACE.md`. Follow it, and say in the PR where the change departs from it.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.
