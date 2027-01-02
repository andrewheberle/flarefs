# FlareFS server

The Worker and the **Volume** Durable Object (design review §6). Terms in bold are in the repo's `GLOSSARY.md`.

To run FlareFS on your own Cloudflare account, follow [docs/deploying.md](../docs/deploying.md), then [docs/operating.md](../docs/operating.md) for new releases, access and rotating the master key. This README is for working on the server.

## Run it locally

Needs Node 26 (`.node-version`), with npm 11.16 or later, which Node 26.3 and later come with.

```sh
npm ci                     # also runs `wrangler types`
echo "FLAREFS_ADMIN_TOKEN=$(openssl rand -hex 32)" > .dev.vars
npx wrangler secrets-store secret list flarefs-dev | grep -q flarefs-master-key ||
  npx wrangler secrets-store secret create flarefs-dev --name flarefs-master-key \
    --value "$(openssl rand -base64 32)" --scopes workers
npm run dev                # wrangler dev, with SQLite on disk under .wrangler/
```

`.dev.vars` is git-ignored, and the operator's token must be at least 32 characters. The third command makes the master key, in the Secrets Store wrangler emulates under `.wrangler/`, unless there's one already. Without it, uploads and downloads fail with 503. Creating it again would replace it, and the local **Volumes**' keys, wrapped by the old one, would no longer open: to start over with a new key, delete `.wrangler/state` too.

The **Volumes** served are listed in `FLAREFS_VOLUMES` in `wrangler.jsonc`. Signing in is off locally unless you set `FLAREFS_OIDC`, so a client mounts the `dev` **Volume** with the key of the **Service account** `dev`, which its `users` list names. With the server running, issue it once, and give the key that `key.key` holds to the client in `FLAREFS_SERVICE_KEY`:

```sh
curl -X POST -H "Authorization: Bearer $(sed -n 's/^FLAREFS_ADMIN_TOKEN=//p' .dev.vars)" \
  http://127.0.0.1:8787/v1/admin/service-accounts -d '{"name": "dev", "scopes": ["client"]}'
```

The tests seed their own master key (`test/secrets.ts`), as do the client's integration tests and the web app's end-to-end tests, each in the state of the `wrangler dev` it starts. `../web/README.md` runs the web app locally, with a stand-in identity provider.

## How the server works

- **Sessions.** A client opens a **Session** with a WebSocket upgrade to `/v1/volumes/<volume ID>/session`, then exchanges binary `flarefs.v1` messages from `../proto` with the **Volume**'s Durable Object (ADRs 0001 and 0004).
- **Chunks.** File content moves as chunks over plain HTTP: `PUT` and `GET` `/v1/volumes/<volume ID>/chunks/<sha256>`, with uploads of up to 1 MiB. The Worker checks each upload, and the **Volume**'s object puts it to R2 and records it (ADR 0020).
- **Chunk passes.** With `FLAREFS_CHUNK_PASS_KEY` set and signing in on, a **Session** a native client opens with an OAuth sign-in gets a **Chunk pass** in its `HelloResult` and each `RenewResult`; a **Service account**'s key gets none. A client that sends the pass in `X-FlareFS-Chunk-Pass-Token`, beside its bearer token, has its chunk requests checked with the secret alone, reading no KV. The client sends it on every chunk request once its **Session** has one. A pass that isn't valid, or whose **Principal** the **Volume** no longer lists, falls back to the bearer token, and the **Volume**'s object still refuses an upload from a revoked sign-in (ADR 0046). The Worker ignores a pass in the old `X-FlareFS-Chunk-Pass` header, which Workers Logs keep in full, so a v0.8.0 client, the one release that sends it, is checked by its bearer token (#548).
- **Encryption.** The Worker seals each uploaded chunk with AES-256-GCM under a key derived from the **Volume**'s key, which the master key wraps, and the object names it in R2 by an HMAC of its hash. The Worker opens chunks as it serves them. The edge cache holds them sealed, put there by uploads that store them as well as by downloads from R2 (ADR 0023).
- **Garbage collection.** Once a day, each **Volume**'s object finds the chunks nothing references, and deletes them from R2 30 days and a day after it condemns them. At most once a week it also lists the **Volume**'s objects in R2, to find strays and damage (ADRs 0022 and 0030).
- **MCP.** `/mcp` serves read-only tools to agents over Streamable HTTP, on the official `@modelcontextprotocol/server`, taking only OAuth tokens issued for `/mcp`. Each tool call opens a short-lived **Session** on the **Volume**'s object, as the user, so **Share modes** and the **Volume**'s list apply as for any client, and logs one line with no file names (ADR 0035). Connecting an agent is in [docs/using.md](../docs/using.md#agents-the-mcp-server).
- **Signing in.** The Worker is its own OAuth server, which takes who users are from the identity provider in `FLAREFS_OIDC`, and keeps clients, **Grants** and hashed tokens in Workers KV (ADRs 0034 and 0035). Native clients send a token from it or a **Service account**'s key: the shared token they once sent is refused (#338).
- **Roles.** `roleOf` in `src/config.ts` takes whether a **Principal** is an **Editor** or a **Viewer** of a **Volume** from its `users` and `viewers` lists. The object works it out for every call, from its own config, and each call's definition in `src/volume/calls/` says which role it needs: a new call that isn't in `calls/table.ts`, or doesn't state its role, doesn't compile (ADR 0053).
- **The web app.** The Worker serves `../web/dist` through Workers Static Assets, only on the hostname in `FLAREFS_WEB`, and signs browsers in as a first-party client of its own OAuth server, with the tokens in `HttpOnly` cookies (ADRs 0025 and 0026).
- **The operator's routes.** `/v1/admin/...` takes `FLAREFS_ADMIN_TOKEN`, and answers 404 without it (ADR 0027).
- **Rollbacks.** `POST /v1/admin/volumes/<volume ID>/rollback` has the **Volume**'s object go back to a time or a bookmark with its point-in-time recovery, restart, and take a new **Incarnation** (ADR 0027). `wrangler dev` has no point-in-time recovery, so the route works only on a deployed Worker. Using it is in [docs/operating.md](../docs/operating.md#rolling-a-volume-back).
- **Service accounts.** For callers with no person to sign in, such as CI jobs and scheduled **Backups**, the operator issues **Service accounts** through `/v1/admin/service-accounts` (ADR 0036). Each is the **Principal** `svc:<name>`, holds one or more scopes (`client`, `mcp`, `backup`) and a **Device**, and up to two live keys, which start `flarefs_sa_`, expire within a year, and are kept in Workers KV only as hashes. A key with the `client` scope opens **Sessions** and moves chunks on `/v1`, on the **Volumes** whose `users` or `viewers` list names its account; the `"*"` entry doesn't include it. Issuing, renewing and revoking are in [docs/operating.md](../docs/operating.md#service-accounts).
- **Exports for Backups.** `GET /v1/volumes/<volume ID>/backup/export` gives a **Service account**'s key with the `backup` scope the **Volume**'s metadata, as sealed records in pages (ADR 0028, `proto/flarefs/v1/export.proto`). Each page's `cursor` asks for the next, and the last page's `finished`, sent as `from` by a later export, gets only what changed since. A 410 means that one is too old, or the **Volume** was rolled back, and the next has to be full. `GET .../backup/chunks/<keyed name>` gives a chunk as R2 stores it, with the SHA-256 R2 keeps of it in `Repr-Digest`. A chunk still in plaintext from before v0.2.0 answers 404 until the migration seals it.

## Checking a Rollback by hand

Point-in-time recovery exists only on a deployed Worker, so the tests fake it (`test/rollback.test.ts`). After changing how a **Rollback** works (ADR 0027, `src/volume/rollback.ts`), check a real one and its undo on a deployed test **Volume**, from a Linux machine. Never use a **Volume** with real files. Use a separate Worker with its own bucket, KV namespace and master key, as deploying unreleased code to one that serves real **Volumes** can change their storage so that the last release refuses them.

1. Deploy the test Worker as in [docs/deploying.md](../docs/deploying.md), with its config and secrets kept out of git, and one **Volume**, `rollback-test`, with your email in its `users`. Without an identity provider, issue two **Service accounts** instead ([docs/operating.md](../docs/operating.md#service-accounts)), and give each mount below one's key with `--service-key-file` in place of signing in. Set `API_HOST` and `SECRETS_DIR` for the test Worker, then, from `client/`:
   ```sh
   CGO_ENABLED=0 go build -o flarefs ./cmd/flarefs
   ./flarefs login "https://$API_HOST"
   ADMIN="Authorization: Bearer $(cat "$SECRETS_DIR/admin-token")"
   ROLLBACK="https://$API_HOST/v1/admin/volumes/rollback-test/rollback"
   A=$(mktemp -d) B=$(mktemp -d) CACHE_B=$(mktemp -d) CONFIG_B=$(mktemp -d) STATE_B=$(mktemp -d)
   ./flarefs mount "https://$API_HOST" rollback-test "$A" 2> a.log &
   ```
2. Once it's mounted, save two files, then write the time to a third every second for four minutes, and choose a time in the middle. A new **Volume** can't go back to its first minute or so:
   ```sh
   echo one > "$A/kept.txt"; head -c 5M /dev/urandom > "$A/big.bin"; sha256sum "$A/big.bin"
   sleep 5; while :; do date -u +%Y-%m-%dT%H:%M:%SZ > "$A/clock.txt"; sleep 1; done & CLOCK=$!
   sleep 150; THEN=$(date -u +%Y-%m-%dT%H:%M:%SZ); sleep 90; kill "$CLOCK"
   echo two > "$A/kept.txt"; rm "$A/big.bin"; echo new > "$A/later.txt"
   ```
3. Mount as a **Device** first seen after that time, by giving it cache, config and state folders of its own, and kill it with a change unsaved. It signs in separately, as a sign-in belongs to one **Device**:
   ```sh
   XDG_CONFIG_HOME="$CONFIG_B" XDG_STATE_HOME="$STATE_B" XDG_CACHE_HOME="$CACHE_B" ./flarefs login "https://$API_HOST"
   XDG_CONFIG_HOME="$CONFIG_B" XDG_STATE_HOME="$STATE_B" XDG_CACHE_HOME="$CACHE_B" ./flarefs mount "https://$API_HOST" rollback-test "$B" 2> b.log & PID_B=$!
   # Once it's mounted. The writer never closes the file, as a close would save it:
   (echo "only on this machine"; exec sleep 60) > "$B/unsaved.txt" & WRITER=$!
   sleep 2; kill -9 "$PID_B"; kill "$WRITER"; fusermount3 -u "$B"
   cat "$A/unsaved.txt"   # prints nothing, as the change wasn't saved
   ```
4. Roll back, and keep the answer's `undo`:
   ```sh
   curl -X POST -H "$ADMIN" "$ROLLBACK" -d "{\"time\": \"$THEN\"}"
   ```
   Within a few seconds `$A` shows `kept.txt` holding `one` and `big.bin` with the hash from step 2, and no `later.txt`. `a.log` says the **Volume** was rolled back. Compare `cat "$A/clock.txt"` with `echo "$THEN"`: the clock should be up to a minute earlier, and never later. Note the difference on the PR or issue you're checking for, and if it's anything else, correct "Choosing the time" in [docs/operating.md](../docs/operating.md#rolling-a-volume-back).

   Then look at the marker the **Rollback** left in the test Worker's bucket, still from `client/`:
   ```sh
   (cd ../server && npx wrangler r2 object get "<bucket>/rollback/rollback-test" --pipe --remote)
   curl -X POST -H "$ADMIN" "https://$API_HOST/v1/admin/master-keys"
   ```
   The marker's `attempt` starts with the time the **Rollback** began, in milliseconds, and its `signed` has a `mac`, and a `masterId` that's the same as the **Volume**'s `master` in the report.
5. Mount the second **Device** again, with step 3's `mount` command. A **Recovered copy** of `unsaved.txt` appears, with "unsaved changes" in its name, holding `only on this machine`. The client could open it only because the **Device**'s cache key is the same as before.
6. Undo it:
   ```sh
   curl -X POST -H "$ADMIN" "$ROLLBACK" -d '{"bookmark": "<undo>"}'
   ```
   `kept.txt` holds `two` again, `later.txt` is back, and `big.bin` is gone. The answer has another **Incarnation**, and the marker another `attempt` and `mac`.
7. Check that the Worker's logs have one `rolled back a Volume` line for each **Rollback**, and no `checking for a Rollback` error. `npx wrangler tail` can miss some. Then unmount both with `fusermount3 -u`, and delete the test Worker, its bucket, its KV namespace and its master key.

## Scripts

| Script | What it does |
|---|---|
| `npm run lint` | `tsc`, ESLint and `buf lint` |
| `npm test` | vitest on workerd, with real SQLite |
| `npm run build` | bundles the Worker into `dist/` without deploying |
| `npm run generate` | regenerates `src/gen`, the client's `../client/internal/gen` and the web app's `../web/src/gen` from `../proto` (needs Go too); commit the result |
| `npm run dev` | runs the Worker locally |
