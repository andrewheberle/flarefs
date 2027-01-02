# Operating FlareFS

Running a FlareFS server once it's deployed: new releases, **Volumes** and access, rotating the master key, and the logs to watch. [deploying.md](deploying.md) sets the server up, and the commands here take the same variables (`API_HOST`, `BUCKET`, `SECRETS_DIR`) and run from `server/` in the same way. Terms in bold are in the repo's [GLOSSARY.md](../GLOSSARY.md).

## Deploying a new release

1. Read the release's `CHANGELOG.md` entry, and "Upgrading from older versions" below, for anything to do before it deploys. Deploy before the clients upgrade ("Which versions work together", below).
2. Check out the tag, and see what changed in the Worker's config since the release you run:
   ```sh
   git fetch --tags && git switch --detach v<version>
   git diff v<old version> v<version> -- wrangler.jsonc wrangler.production.example.jsonc
   ```
   Carry any change besides the account config into `wrangler.production.jsonc`.
3. Install the packages, build the web app if you serve it, and deploy:
   ```sh
   npm ci
   (cd ../web && npm ci && npm run build)    # only with the web app
   npx wrangler deploy --config wrangler.production.jsonc --dry-run
   npx wrangler deploy --config wrangler.production.jsonc
   ```

The deployed version isn't a secret. The source is public, and the web app's files, which anyone who can reach the web hostname can fetch without signing in, are the same for every deployment of a release. So don't count on hiding it: deploy new releases promptly instead. The app is deployed without source maps.

## Adding a Volume

Add it to `FLAREFS_VOLUMES` in `wrangler.production.jsonc`, with its `id`, `label` and `users` list, and `viewers` if some should only read, and deploy. Its Durable Object is created where its first request comes from (ADR 0003), so make the first mount from near its users, or give it a `locationHint` first.

## Access and offboarding

Who may use a **Volume** is its `users` list, and its `viewers` list for those who only read (Editors and Viewers, below): emails, or `"*"` for everyone who signs in. Change the lists and deploy.

Adding or removing someone applies to new **Sessions**, and to every chunk and web request, as soon as the Worker runs the new config. For a **Session** that's already open, it applies when the **Volume**'s object next wakes with the new config, or when the **Session** renews its sign-in, about hourly while in use. By Cloudflare's documentation, an object can take some minutes after a deploy to run the new config. An idle **Volume**'s object wakes for the next call, and applies the list before answering it. A **Service account**'s **Session** doesn't renew, so for one the change applies when the object wakes.

The **Session**'s connection is then closed, and its client reconnects through the Worker. The mount of someone no longer on either list stays up with **No access** (ADR 0044): it refuses every call, so it reads nothing more, even from its cache (on Linux, a file that's already open can still be read from the kernel's cache for a moment), and any locks it held are freed within 90 seconds. Saves it couldn't make stay on that machine. If you put them back on the list, the mount goes on by itself, with no restart or new sign-in, within about a minute of being used once the Worker runs the new config, and makes those saves. A **Service account**'s mount does the same. The mount of someone who's on it carries on with the files it has open. The web app reconnects too, but an upload under way there may have to be tried again.

To end someone's **Sessions** at once, revoke their **Grants** (below), or the **Service account** or its key, once the deploy has finished. That closes their open connections and frees those **Sessions**' locks at once. If a connection has already closed, as above or because it dropped, its locks are still freed within 90 seconds. Someone still on another **Volume**'s list then signs in again for it.

If the object can't read `FLAREFS_VOLUMES`, it logs an error and closes no **Session** over the list, but native clients' **Sessions** can't renew until a deploy corrects it.

Signing in gives each client a **Grant**. Access tokens last an hour and refresh tokens 30 days, renewed while in use. Each renewal asks the identity provider again, so a user the provider has disabled or removed loses access within the hour. A provider that gives no refresh token isn't asked again, and its users keep access until their **Grants** expire unused, 30 days after their last renewal.

That goes for what a mount has cached too. Once its sign-in has expired, a mount has it renewed before it answers anything, and is **Signed out** if that's refused. Two kinds of mount go on answering from what they've cached for longer:

- **A mount that can't renew its sign-in,** because it can't reach the server or the server can't reach the identity provider, goes on until 24 hours after its sign-in expired, so at most 25 hours after its last renewal. Then everything on it fails, as on a lost connection, until it can renew. This limits only the client as it ships: someone who controls the machine can copy files beforehand, set its clock back or change the client.
- **A mount with a Service account's key** that can't reach the server goes on with no limit, so that unattended jobs get through an outage. If the machine may be in the wrong hands, revoking the key ends the mount only once it's back online. Once it can reach the server, an expired key is refused at the mount's next call.

A mount renews its **Session**'s sign-in in place as its token is renewed (ADR 0041), so it keeps the files it has open, and their locks, through each hour. A **Session** whose token has expired can do nothing until it renews, but a **Device** left on, connected and idle, with a document open, keeps that document **Locked** after its user is disabled at the provider: until it sleeps or disconnects, or, once 30 days have passed since its token expired, until the **Volume** next pushes a change to its **Sessions**, which ends that one. Revoking by the user's email or the **Device**'s ID (step 2 below) frees those locks at once, even after the **Grant** has expired unused, 30 days after its last renewal.

To offboard someone:

1. Disable them at the provider.
2. Revoke their **Grants** by their email, which closes all their **Sessions** at once. Don't rely on revoking by `device` for this, as they may have signed in under other **Device** IDs. Without step 1, they could sign in again. If they signed in within the last few minutes, list their **Grants** again a few minutes later, and revoke any that appear, as KV can take a minute or more to show a new one.
3. Take them off every **Volume**'s `users` and `viewers` lists, and deploy. Do it after step 2, as taking someone off `viewers` makes them an Editor where `users` has `"*"`, until their **Sessions** end.

The operator lists and revokes **Grants** with the admin token:

```sh
ADMIN="Authorization: Bearer $(cat "$SECRETS_DIR/admin-token")"
# A Principal's Grants, or those made on a Device
curl -G -H "$ADMIN" "https://$API_HOST/v1/admin/grants" --data-urlencode "principal=alice@example.com"
curl -H "$ADMIN" "https://$API_HOST/v1/admin/grants?device=<device ID>"
# Revoke one Grant, all of a Principal's, or all made on a Device
curl -G -X DELETE -H "$ADMIN" "https://$API_HOST/v1/admin/grants" --data-urlencode "principal=alice@example.com" -d "grant=<grant ID>"
curl -G -X DELETE -H "$ADMIN" "https://$API_HOST/v1/admin/grants" --data-urlencode "principal=alice@example.com"
curl -X DELETE -H "$ADMIN" "https://$API_HOST/v1/admin/grants?device=<device ID>"
```

Keep `-G` and `--data-urlencode` for an email. In a URL, a `+` means a space, so `alice+files@example.com` put there as it is finds nobody and revokes nothing.

Every **Volume** refuses new **Sessions** with a revoked **Grant** from then on, even while KV, which is only eventually consistent, still shows its tokens. Uploads with it are refused at once too. Downloads can go on for a while:

- **From a mount, with `FLAREFS_CHUNK_PASS_KEY` set:** for up to an hour, until the **Chunk pass** it holds expires (ADR 0046).
- **From a mount without it:** for a minute or two, as for a **Service account**'s key (below).
- **From the web app:** for a minute or two, of any file on the **Volume**.

A mount's sign-in can download only chunks whose hashes it learned from a **Session** while one was open, so nothing its user couldn't already read.

So when offboarding someone, step 3 matters as well as step 2: once the Worker runs the new config, a **Volume** that no longer lists them refuses all their downloads, whatever they still hold. A **Volume** whose list is `"*"` doesn't, and takes a **Chunk pass** until it expires. If that hour matters, put a new `FLAREFS_CHUNK_PASS_KEY` ([deploying.md](deploying.md#7-set-the-secrets)). That ends every **Chunk pass**, which leaves only the minute or two, and other people's mounts carry on with their sign-ins.

The answer counts the **Grants** revoked and the **Sessions** closed. Revoking by `principal` alone, or by `device`, also closes **Sessions** whose **Grant** has expired, so it can close some when `revoked` is 0. It leaves **Service accounts**' **Sessions**, which are revoked as below. Revoking one `grant` closes only the **Sessions** it opened, and does nothing once it has expired, so use `device` or `principal` then. The exception is a **Grant** from `flarefs login`, which has a **Device**: revoking it also revokes that person's others from `flarefs login` on the same **Device**, and closes their **Sessions**, as `flarefs logout` does. That includes a `flarefs login` that's still being finished there, which is listed as a **Grant** too, for up to 10 minutes.

**Who changed what stays after they leave.** Each file's history records who saved each version and who deleted each file, by the email or `svc:<name>` they signed in with and the **Device** and machine they used, and keeps the names files leave by a rename or a move for 30 days, with who and when (#366), except those of a file that was never saved and leaves no history ([using.md](using.md#history-and-restoring-files), #714). Every **Editor** of the **Volume** sees who saved a file's versions and who deleted it, through `flarefs history` and the MCP tools, for as long as the history is kept: 30 days after a delete, and for a file that's there, up to 180 days, except that its 10 newest earlier versions are kept however old they are. The names files left aren't shown there yet, but **Backups** hold them. Offboarding someone leaves their email in that history. **Backups** keep all of it for as long as their snapshots, encrypted. None of it goes into the logs.

### Which step to use

| Step | What it stops | When to use it |
|---|---|---|
| Take someone off a **Volume**'s `users` or `viewers` list | Their use of that **Volume**, from every client. Their sign-ins still work for other **Volumes**. | They should lose one **Volume** and keep others. If either list has `"*"`, see [Editors and Viewers](#editors-and-viewers) first. |
| Revoke by `principal` | All their sign-ins, on every **Device**, in the web app and for agents, until they sign in again | Offboarding, with the other steps above, or when you can't tell which sign-in to revoke |
| Revoke by `device` | Every `flarefs login` sign-in made on that **Device**, whoever made it, until someone signs in there again | [A lost or stolen machine](#a-lost-or-stolen-machine) |
| Revoke one `grant` | The one sign-in that **Grant** is for: a person's on one **Device**, in one browser or for one agent | Ending one browser's or agent's access, and leaving the rest |

None of these revokes a **Service account**'s key: see [Service accounts](#service-accounts).

### A lost or stolen machine

If its user stays, leave them on the lists, and cut off the machine:

1. At the identity provider, end the user's sign-in sessions, and change their password if it may be known. Revoking doesn't stop a new sign-in, and the machine's browser may still be signed in there. The user may have to sign in again on their other machines too.
2. Revoke by `device`. To find the ID, list the user's **Grants** by `principal` before you revoke any, as revoked and expired ones aren't listed. That gives **Device** IDs without machine names, but `flarefs history --json` gives both for each version of a file saved from the machine. Each user account on the machine is a **Device** of its own, so revoke each that used FlareFS. If you can't tell which ID it is, revoke by `principal`, and have them sign in again on their other machines.
3. If they used the web app or an agent (MCP) on it, revoke by `principal` too, as those sign-ins belong to no **Device**. That signs them out everywhere, so they have to sign in again on their other machines.
4. If a **Service account**'s key was kept on it, [revoke that key](#service-accounts).

If someone signed in on it within the last few minutes, check their **Grants** again later, as when offboarding.

What's left on the machine:

- **Its caches stay sealed** once its client has stopped, as the server no longer gives out the key that opens them, unless someone with access to the **Volume** signs in as that **Device** (ADR 0024). A client that's still running has the key in memory.
- **Changes not yet saved to the Volume stay there.** Only such a sign-in, normally on that machine, can read them again.
- **Downloads can go on for a while,** as described under [Access and offboarding](#access-and-offboarding). The user stays on the lists, so if that matters, put a new `FLAREFS_CHUNK_PASS_KEY`.

### Editors and Viewers

Everyone on `users` is an **Editor**, who can read and change everything. Those on `viewers` are **Viewers**: they read the current content of everything on the **Volume**, from a mount, the web app or an agent, and change nothing. They can't see earlier **Generations**, deleted files, or who saved or deleted a file either, though they can see who has one open. The server refuses them, whatever client they use (ADR 0053).

```jsonc
{ "id": "main", "label": "Main", "users": ["alice@example.com"], "viewers": ["bob@example.com", "svc:nightly-backup"] }
```

- **A name beats `"*"`.** With `"users": ["*"]` and `"viewers": ["bob@example.com"]`, everyone who signs in is an Editor except Bob. So taking Bob off `viewers` there makes them an Editor, rather than keeping them out: to do that, follow the steps for offboarding (above). With `"viewers": ["*"]`, everyone can read, and only those named in `users` can change anything.
- **An entry in both lists is a config error,** and the Worker refuses every request until it's fixed. The log line names it.
- **To change someone's role,** move their entry from one list to the other, and deploy. It applies to their open **Sessions** within minutes, once the **Volume**'s object runs the new config, and they needn't do anything. If the object can't read `FLAREFS_VOLUMES`, it refuses everyone's changes until a deploy corrects it.
- **An Editor made a Viewer** keeps the files they have open, and any locks, until they close them, but the server refuses what they save. A program can go on writing to a file it has open, as that's kept on the **Device** first, so have them save and close their work before the change.
- **A Viewer can lock a file.** Opening a document in a program that refuses others' writes keeps Editors from saving it until it's closed. `flarefs holders` shows who has it open.
- **A Viewer's Service account can take a Backup,** with the `backup` scope. That's an exception, as a **Backup** includes the history, with who saved and deleted what. It's encrypted, and can't be read without the master key, so an account that only takes **Backups** is best as a Viewer.

Making someone a Viewer doesn't take back what they've already read, and they can still see some of the past:

- a file they have open stays at the version they opened, until they close it;
- content they've read may still be in their **Device**'s cache;
- whoever knows an old chunk's exact hash can download it while the history keeps it, and a client learns the hashes of the files it reads;
- a deleted file that's still open somewhere can be read by whoever knows its ID;
- a modified client can learn that something changed in the last 30 days, before they had access, and which parts of a file changed, but not old content, old names or who made those changes.

**Before adding the first `viewers`,** deploy v0.11.0 or later, and add the list in a second deploy at least an hour later (Upgrading from older versions, below).

**A Worker from before v0.11.0 ignores `viewers`,** so if one is deployed again, Viewers lose access, unless `users` has `"*"`, which takes them for Editors. It can't open a **Volume** used since the upgrade, for anyone (Upgrading from older versions, below), so going back isn't a way to undo a change of roles.

## Service accounts

A CI job, a script or a scheduled **Backup** has no person to sign in, so it uses a **Service account** (ADR 0036): the **Principal** `svc:<name>`, with a key the operator issues. Name the account in the `users` list of each **Volume** it should reach, or in `viewers` if it only reads, as `"svc:<name>"`, and deploy; `"*"` doesn't include service accounts in either.

An account holds one or more scopes:

- `client`: mounts the **Volumes** that list it, as a native client.
- `mcp`: reads them through the MCP server, with the key as a bearer header (using.md, "Agents: the MCP server"). It works whether or not signing in is on.
- `backup`: reads a **Volume**'s export and its chunks, both encrypted, for `flarefs backup` (Backups, below), and nothing else. It's always an account's only scope.

Names are 1-32 lower-case letters, digits or dashes. Each account gets a **Device** ID when it's issued, and its keys name it, as `flarefs_sa_<device ID>_<secret>`, so a client takes its **Device** from the key and the key works only as that **Device**. A client gives the key in `FLAREFS_SERVICE_KEY` or a file named by `--service-key-file` (using.md, "Scripts, CI and servers: a service key"). A new key can be refused for a minute or so in other locations, until KV shows it there, and a client exits at once when its key is refused, so wait a minute before relying on it. A key expires after `days`, a year at most and by default, and is shown only once, in the answer that issues it:

```sh
ADMIN="Authorization: Bearer $(cat "$SECRETS_DIR/admin-token")"
# Issue an account and its first key
curl -X POST -H "$ADMIN" "https://$API_HOST/v1/admin/service-accounts" \
  -d '{"name": "ci", "scopes": ["client"], "days": 365}'
# List accounts, with their Devices and their keys' IDs and expiries
curl -H "$ADMIN" "https://$API_HOST/v1/admin/service-accounts"
```

To renew a key before it expires, issue the account a second key, which has the same name and **Device**, and swap it in wherever the old one is kept. A running mount keeps the key it started with, so restart each one that uses the key, such as with `systemctl restart flarefs-service@<volume ID>`, and check that it mounts with the new key. Only then revoke the old one, which ends any mount still using it, with status 77, which the example unit doesn't restart. Such a mount refuses every call as soon as the server refuses its key, reads of what it has cached included. On Linux it unmounts and exits only once its files are closed. Changes it hadn't saved stay on that machine, for the next mount there with a working key of the same account. An account holds at most two live keys, so a third is refused until one is revoked or expires.

```sh
# Issue another key on the account
curl -X POST -H "$ADMIN" "https://$API_HOST/v1/admin/service-accounts/ci/keys" -d '{"days": 365}'
# Revoke one key, or the whole account and every key it holds
curl -X DELETE -H "$ADMIN" "https://$API_HOST/v1/admin/service-accounts/ci/keys/<key ID>"
curl -X DELETE -H "$ADMIN" "https://$API_HOST/v1/admin/service-accounts/ci"
```

Revoking closes the **Sessions** the keys opened at once, and every **Volume** refuses new ones with them, as for a **Grant**. Uploads with them are refused at once too. A revoked key can still download chunks, or take an export if its scope is `backup`, for a minute or two: KV can take a minute or more to show the deletion everywhere, and each Worker trusts a key it has checked for up to a minute more. It gets no **Chunk pass**, so the hour above doesn't apply. Each issue, new key and revocation writes one line to the Worker's logs, without the key. Nothing records when a key was last used; the Worker's logs show its requests.

## Rotating the master key

Rotating the master key re-wraps each **Volume**'s key with a new master key. It never re-encrypts a chunk, so it takes one call per **Volume** however much they hold (ADR 0023). Each master key is a new secret: editing a secret's value would change it in every Worker at once, and strand the **Volume** keys the old value wraps.

1. Make the new key, and keep a copy outside Cloudflare, as for the first:
   ```sh
   openssl rand -base64 32 | tr -d '\n' > "$SECRETS_DIR/master-key-2"
   ```
2. Create it as a new secret, with the next number in its name, and paste the file's line at the prompt:
   ```sh
   npx wrangler secrets-store secret create <store ID> --name flarefs-master-key-2 --scopes workers --remote
   ```
3. In `wrangler.production.jsonc`, bind the new secret as `FLAREFS_MASTER_KEY`, and the old one as `FLAREFS_MASTER_KEY_PREVIOUS`, then deploy:
   ```jsonc
   "secrets_store_secrets": [
     { "binding": "FLAREFS_MASTER_KEY", "store_id": "<store ID>", "secret_name": "flarefs-master-key-2" },
     { "binding": "FLAREFS_MASTER_KEY_PREVIOUS", "store_id": "<store ID>", "secret_name": "flarefs-master-key-1" }
   ],
   ```
   A **Volume**'s object that finds its key wrapped by the previous master key re-wraps it with the current one the first time it needs it, and logs a line saying so. Clients notice nothing.
4. Finish the rotation for every **Volume**, including those nobody is using, with the master key report:
   ```sh
   curl -X POST -H "Authorization: Bearer $(cat "$SECRETS_DIR/admin-token")" "https://$API_HOST/v1/admin/master-keys"
   ```
   It wakes each **Volume** the Worker serves, which re-wraps its key if it needs to, and answers with each one's state:
   - `current`: wrapped by the current master key. `rewrappedFrom` names the old key if this call re-wrapped it.
   - `none`: the **Volume** has no key yet. Its first chunk will make one, under the current master key.
   - `error`: neither bound master key wraps it, its last **Rollback** can't be finished, or its object couldn't be reached. `master` is the ID of the master key that wraps it, or empty if the object couldn't be reached or a **Rollback** is waiting, and `error` says what went wrong. Nothing about it is changed.

   `remaining` counts the errors. Run it again until it's 0. A master key's ID is the first 8 bytes of an HMAC under it, in hex, so a `master` that matches neither bound key means a **Volume** was wrapped by an older key still. Bind that one as `FLAREFS_MASTER_KEY_PREVIOUS` and run the report again. An empty `master` says nothing about the **Volume**'s key. If `error` names a **Rollback** marker, see "A Volume kept shut by its Rollback's marker", below. Otherwise run the report again once the object can be reached.
5. Once `remaining` is 0, remove the `FLAREFS_MASTER_KEY_PREVIOUS` binding and deploy. Then delete the old secret:
   ```sh
   npx wrangler secrets-store secret list <store ID> --remote      # for the old secret's ID
   npx wrangler secrets-store secret delete <store ID> --secret-id <secret ID> --remote
   ```
   Keep the old key's copy outside Cloudflare until each folder you keep **Backups** in has had a run that started after step 4 finished and exited with 0. Until then, restoring from that folder needs the old key. After it, the new key opens every snapshot there, old ones included (ADR 0028).

## Logs and traces

`"observability"` in the config turns on two records of what the Worker does, each kept by Cloudflare for seven days:

- `"logs"`: [Workers Logs](https://developers.cloudflare.com/workers/observability/logs/workers-logs/) have the lines the Worker logs, and one event for each request, WebSocket message, call to a **Volume**'s object and alarm.
- `"traces"`: [traces](https://developers.cloudflare.com/workers/observability/traces/) split each of those into spans, which show how long it waited on R2, KV, the edge cache or a **Volume**'s object. They don't show the time spent in the object's SQLite database: Cloudflare makes no spans for it, and the Worker's clock stands still meanwhile. The object's CPU time, on the same span, is the nearest there is.

`"observability": { "enabled": true }` alone turns on the logs only. A deployment made from an older example config has just that, so copy the block from `wrangler.production.example.jsonc` and deploy to get traces. A deploy replaces what the dashboard has set, so set both here.

Both are under the Worker's **Observability** tab in the Cloudflare dashboard, and can be read with the [telemetry query API](https://developers.cloudflare.com/workers/observability/query-builder/#query-telemetry-via-the-rest-api).

**How much to trace.** `"head_sampling_rate"` is the share of requests recorded, from 0 to 1. The example traces a tenth, which is enough to see what's usually slow, but has only a one in ten chance of catching a slow request that happens once. Set it to 1 on a small deployment, or while looking into a problem. Cloudflare bills logs and traces together by volume, so on a large deployment tracing everything costs more: the README's **Estimated running cost** has the numbers. Leave the logs at 1, or lines you need, such as those below, go missing.

**Finding a slow request.** The Worker adds to Cloudflare's own spans what each was for, in attributes the query builder can filter and group by:

| Attribute | On the span of | Says |
|---|---|---|
| `flarefs.call` | a WebSocket message | which call it was, such as `commit` or `lookup` |
| `flarefs.refusal` | a WebSocket message | why the call was refused, such as `CODE_NOT_FOUND`, if it was |
| `flarefs.chunks` | a `commit` message | how many chunks the **Commit** was held for, if it reached the object before they were uploaded |
| `flarefs.bytes` | a chunk's `PUT` or `GET` | the chunk's length |
| `flarefs.auth` | a chunk's `PUT` or `GET` | `pass` if a **Chunk pass** let it in, or `token` if its token or key was checked, which can wait on KV |
| `flarefs.cache` | a chunk's `GET` | `hit` if it came from the edge cache, or `miss` |
| `flarefs.result` | the `storeSealedChunk` call to the **Volume**'s object | `created`, `existed`, `deleting`, `revoked`, or `stale key` if the chunk was sealed under a key the **Volume** no longer has, and is sent again |
| `flarefs.phase` | an alarm | what garbage collection was doing: `mark`, `sweep`, `move extents`, `migrate chunks`, or `none` |

For slow saves, look at the spans whose `flarefs.call` is `commit`. One with `flarefs.chunks` was held until its chunks were uploaded, and nearly all of its time is that wait, so look at the chunks' `PUT`s next.

When several chunks are uploaded at once, Cloudflare can put the **Volume**'s object's spans for one, its `r2_put` among them, in the trace of another. So a `PUT`'s trace may have no `r2_put`, or several. The `PUT`'s own span is still right, and an `r2_put`'s size, 29 bytes more than its chunk's `flarefs.bytes`, says which it belongs to.

To go from a client's trace to the Worker's, take the Ray ID on the client's `chunk PUT` or `chunk GET` span (`http.response.header.cf-ray`), without the data centre's code at its end, and look for it in the Worker's `cloudflare.ray_id`.

**What they hold.** Treat both as personal data. Anyone with access to the account's observability data can read them:

- Traces give the names of the KV keys the Worker uses, and the OAuth server's keys (ADR 0034) contain the user's email address.
- The logs name the **Principal** too: in lines such as a sign-in's or a restore's, and in the event for each **Session** that connects. That event also has the **Device**'s ID, if there is one, an ID for the **Grant** (not the one that listing **Grants** shows) or the ID of the **Service account**'s key, and the client's IP address. Most of an agent's tool calls open a **Session** too, whose event has all of these but the IP address.
- The line for each restore gives the machine's name and the file's extension too.
- Listing or revoking **Grants** by email puts the email address in the URL the logs record.
- Both give each request's city and the **Volume**'s ID.

**Sending them elsewhere.** `"destinations"` in either block exports it to an OpenTelemetry service, such as Grafana Cloud, and `"persist": false` beside it stops Cloudflare keeping a copy: see [Cloudflare's guide](https://developers.cloudflare.com/workers/observability/opentelemetry-export/). An export sends those email addresses to that service, under its own retention and access.

**Joining a client's traces.** A client that's tracing sends its trace context, as [W3C Trace Context](https://www.w3.org/TR/trace-context/), with each chunk it uploads or downloads. Cloudflare ignores it unless you turn on [Cloudflare Traces](https://developers.cloudflare.com/observability/traces/) for your domain and set its **Incoming trace context** to accept. The spans of Cloudflare's edge can then join the client's trace. Cloudflare Traces is apart from the Worker's `"traces"` above. Leave **Incoming trace context** at Reject, the default, unless you're looking into a problem, and set it back afterwards.

From [Cloudflare's docs](https://developers.cloudflare.com/observability/traces/configuration/), as of 2026-12-24:

- The setting applies to the whole domain, not only to FlareFS.
- Cloudflare doesn't verify who sent the context, and says to treat a joined trace as untrusted. It follows that anyone who can reach the hostname can add spans to a trace.
- The traces Cloudflare stores count towards your observability usage.
- The Worker's own spans [stay in a separate trace](https://developers.cloudflare.com/observability/traces/spans/#workers-runtime-spans) when it serves static assets, as it does for the web app. Find them by Ray ID, as above.

Seen on one deployment, which serves the web app, on 2026-12-24:

- The caller's "sampled" flag overrode the domain's sampling rate for the edge's spans: at 10%, all 10 requests sent with it were recorded. The one looked at closely had 9 edge spans. A client that's tracing sets the flag, unless its `OTEL_TRACES_SAMPLER` says to sample less. So while the setting is on, every chunk request of such a client is recorded at your cost, and so is any request that anyone else who can reach the hostname sends with it.
- In the one request checked for it, the edge's spans joined the caller's trace and the Worker's didn't, as Cloudflare's docs say.

Not tested: whether the flag overrides the Worker's own `"head_sampling_rate"` too, how large the edge's spans are, and a real client's trace, as those requests were sent by hand.

To see the edge's spans in the client's trace, send both to the same OpenTelemetry service. The Worker's spans are in a trace of their own there too, found by Ray ID.

## Logs to watch

`npx wrangler tail --config wrangler.production.jsonc` follows the Worker's logs live. These lines are worth watching:

- `refusing requests: bad configuration`: the config or a secret is wrong, and every request answers 500 until it's fixed. The line says which.
- `garbage collection`: one per **Volume** a day, with what the run found and deleted (ADR 0022). A delete that failed is logged as a `garbage collection delete` error, and tried again by the next run. A `garbage collection batch` error is tried again a minute later.
- `garbage collection listing` errors: an object in R2 of the wrong size, found by the listing of the bucket at most once a week. That's a damaged chunk (ADR 0030).
- `a chunk was found lost`: a download found a chunk missing from R2, or damaged there, and files that use it can't be read until it's back. The `garbage collection` line counts those still lost as `lost`, and then asks clients that hold them to upload them. If any stay lost after a day, repair them from a **Backup** (Repairing lost chunks, below).
- `too many chunks are lost to heal from clients`: over 1,000 are, so clients aren't asked. Repair them from a **Backup**. Find out why first, such as objects deleted by hand.
- `repaired a lost chunk`: one for each chunk `flarefs repair` put back, by its name in R2.
- `chunk migration`: chunks stored before encryption (v0.2.0) being sealed, with how many remain.
- `extent list migration`: files' extent lists stored before they were shared (ADR 0039) being moved to the new format, with how many of their pages remain. An `extent list migration batch` error ends the pass, and the next run's goes on from there.
- `left names out of a Backup`: a great many files, usually tens of thousands, were renamed or moved shortly before a run of a **Backup**, or 30 days before it, and the names they left didn't all fit. `names` is how many were left out, in `parts` records. The run's snapshot lacks those old names, but its files and their history are complete. The next run's has those still kept by then, if it starts two hours or more after the renames. The line can repeat if a request is tried again.
- `released a Handle whose Session no longer exists`: as a **Volume**'s object started, it found a file or folder held open by a **Session** that had ended, and let it go, one line for each such **Handle**. Until then, other machines may not have been able to open it for writing. If someone had already deleted it, it's removed now, as it would have been when it was closed. `file` is its ID, and its name is left out on purpose. You needn't do anything about it. v0.11.2 and earlier could leave such a **Handle** behind, so a few lines soon after upgrading from one, or after a **Rollback** to a time before that, are expected. Any later one is a fault in FlareFS, so please [report it](https://github.com/andrewheberle/flarefs/issues).
- `re-wrapped the Volume's key`: a rotation reaching a **Volume**.
- `checking for a Rollback` errors: the **Volume** can't tell whether its last **Rollback** has finished, so it opens no **Session**. Each names the **Volume** and what went wrong. If `error` names a **Rollback** marker, see "A Volume kept shut by its Rollback's marker", below.
- `restored a Generation`: one for each file `flarefs history` restored, whether an earlier **Generation** or a deleted file. It covers only those: files put back from a **Backup** with `flarefs restore --to-volume` look like any other save. To keep these lines past seven days, export the logs (Sending them elsewhere, above). It has:
  - **Who:** the **Principal**, the **Device** (`null` for a sign-in without one) and the machine's name, as the client reported it.
  - **Which file:** `file` is the ID of the file restored into, as `flarefs history` shows it, and `extension` is its name's extension, such as `*.docx`, or `*` if it has none. The rest of the name, and the path, are left out on purpose, as a name that's been logged or exported can't be taken back. Only what clearly is an extension counts, by the same rule as the client's logs ([using.md](using.md#diagnostics)): up to 10 letters (A to Z) and digits after the name's last dot, a few longer ones such as `.webmanifest` and `.c++`, and one of those short ones followed by `-wal`, `-shm`, `-journal`, `~` or `#`, as in `*.sqlite-wal`. So `Dr. Smith payroll` is logged as `*`. A short part of a name can still show: `payroll.smith` is logged as `*.smith`.
  - **What changed:** `generation` is the file's new **Generation**, `superseded` the one it replaced (`null` for a file never saved to before, such as a new one), and `from` the one restored, as `<id>:<generation>`.
  - **Where it went:** `into` is `existing file`, `deleted file's old path`, or `another file`, such as a new one beside it. For a file restored within 15 seconds of its delete, `deleted file's old path` means the same name in the same folder, even if that folder was renamed or moved in the meantime.
- `restored a folder`: one for each deleted folder `flarefs history` made again, with its attributes and times: the one asked for (`asked` is `true`), or one on the way to a restored file or folder. It has who, as above, `folder`, the new folder's ID, and `from`, the deleted one's, and neither the name nor the path.
- `mcp tool call`: one per agent's call to the MCP server, with the **Principal**, the OAuth client (none for a **Service account**'s key), the tool, the **Volume**, the file's ID, the result and how long it took, and no file names (ADR 0035). An agent's **Grant** is listed and revoked like any other.

## Rolling a Volume back

A **Rollback** returns a whole **Volume** to a moment in the last 30 days (ADR 0027). It's for damage across many files at once, such as ransomware working through one machine's mount. It undoes everyone's work since that moment, so for a few files, use `flarefs history` instead ([using.md](using.md)).

```sh
ADMIN="Authorization: Bearer $(cat "$SECRETS_DIR/admin-token")"
# To a time, which needs its zone: Z, or an offset such as +08:00
curl -X POST -H "$ADMIN" "https://$API_HOST/v1/admin/volumes/<volume ID>/rollback" -d '{"time": "2026-12-19T09:00:00Z"}'
```

**Choosing the time.** Your time is turned into a bookmark, a place in the log Cloudflare keeps of the **Volume**'s changes. Cloudflare's docs say only that it's "approximately" your time. When checked on a real **Volume** in December 2026, there was a place to go back to about once a minute, and each **Rollback** went to the last one at or before its time: up to a minute early, and never late.

- Pick the last moment before the damage began. You lose up to a minute of changes before it, and a later time risks keeping some of the damage.
- Times less than a minute apart can give the same bookmark. Compare the `bookmark` in each answer.
- A new **Volume** can't go back to its first minute or so: the answer is a 502 saying the time "is before this database existed".
- Check the files afterwards, as Cloudflare doesn't promise any of this. If it landed wrong, roll back to the `undo` bookmark, then try another time. One file can also be caught part way through a save.
- An undo doesn't depend on a time: its bookmark is exactly the state just before the **Rollback**.

The answer gives the bookmark the **Volume** went back to, the `undo` bookmark and the **Volume**'s new **Incarnation**. Keep `undo`: for 30 days, it takes the **Volume** back to just before the **Rollback**, and gives an undo bookmark of its own.

```sh
curl -X POST -H "$ADMIN" "https://$API_HOST/v1/admin/volumes/<volume ID>/rollback" -d '{"bookmark": "<undo bookmark>"}'
```

- **What clients do:** every **Session** closes, and mounts reconnect by themselves. Files open at the time have to be opened again, and unsaved changes become **Recovered copies** ([using.md](using.md#saving-conflicts-and-recovered-copies)).
- **What doesn't go back:** the **Volume**'s encryption key, each **Device**'s cache key, and revoked **Grants** and keys, so someone offboarded since stays out. The `users` and `viewers` lists are the Worker's config, which a **Rollback** doesn't touch. **Device settings** do go back with the rest, so set them again if you changed them since the time you go back to.
- **Storage:** for 31 days after a **Rollback**, garbage collection deletes none of the **Volume**'s chunks, so that the undo finds every one. Replaced content takes up storage for that much longer.
- **A 502** means the **Rollback** didn't begin, such as for a time before the **Volume** existed, or when the master key can't be read. If the master key can't be read, nothing has changed. If the logs have a `rolling back a Volume` line for it, it did begin, and the line has its `undo` bookmark.
- **A 500 with an `undo` bookmark** means the route couldn't confirm the **Rollback**. The **Volume** finishes it by itself within seconds, or when it's next used, and opens no **Session** until it has. Look for the log line `gave a rolled back Volume its new Incarnation`, and check the files.

Each **Rollback** logs `rolling back a Volume` with its undo bookmark before it restores, then `rolled back a Volume` with everything the answer has, or the error `a Rollback isn't confirmed`. If `curl` fails without an answer, the undo bookmark is in those lines.

### A Volume kept shut by its Rollback's marker

A **Rollback** leaves a marker in the chunk bucket, at `rollback/<volume ID>`, signed with a key derived from the master key. The **Volume** finishes the **Rollback** from it, and applies only a marker that's signed, made for this **Volume**, and newer than the last **Rollback** it finished. One that fails a check changes nothing, but the **Volume** stays shut until you deal with it: no **Session** opens, and uploads, **Backups** and new **Rollbacks** fail. Downloads that are already allowed, such as from the web app, can go on. Each attempt logs an error that says which check failed, such as `checking for a Rollback` for a mount:

| The error says | What it means |
|---|---|
| `is signed under master key <ID>, but ...` | The master key that signed it isn't bound |
| `has no MAC` | It isn't signed, such as one from before v0.11.1 |
| `MAC is wrong` | It was changed, or belongs to another **Volume** |
| `is from an older Rollback than the last one finished` | A later **Rollback** has finished since |

1. **If the master key isn't bound,** bind the one the error names as `FLAREFS_MASTER_KEY_PREVIOUS`, and deploy. The **Volume** then finishes by itself. If another key is bound there already, first finish that rotation for the other **Volumes** with the master key report, as their keys may still need it. Run the master key report until `remaining` is 0 before you remove the binding (Rotating the master key, above).
2. **Otherwise, look in the logs** for the **Volume**'s last `rolling back a Volume`. If `rolled back a Volume` or `gave a rolled back Volume its new Incarnation` follows it, or there was never a **Rollback**, keep a copy of the marker and delete it from the bucket. The **Volume** opens at the next try. Two things to check first:
   - **The logs may not go back far enough,** as Workers Logs are kept for seven days. If the **Volume** was rolled back before the oldest line you have, and you can't tell that it finished, go to step 3, with the `bookmark` from the route's answer.
   - **The marker also keeps the chunks that an undo needs.** If the last **Rollback** was less than 31 days ago and you may still want to undo it, do that right after deleting the marker, as garbage collection can delete them from then on.
   ```sh
   npx wrangler r2 object get "<bucket>/rollback/<volume ID>" --file marker.json --remote
   npx wrangler r2 object delete "<bucket>/rollback/<volume ID>" --remote
   ```
3. **If neither line follows it,** the **Rollback** may not have finished. Ask people to stop saving to the **Volume** until this is done, as the second **Rollback** undoes anything saved before it. If you've rotated the master key since the time gone back to, the restored **Volume**'s key is still wrapped by the old one. So first bind the old master key as `FLAREFS_MASTER_KEY_PREVIOUS`, as in step 1, making its secret again from your copy if you deleted it. Without a copy of it, stop here and keep the marker, as only the marker has the **Volume**'s key under a master key you still have. Copy and delete the marker as in step 2, then at once roll back again, to the `bookmark` in that `rolling back a Volume` line. Then revoke again any **Grants** and keys you revoked shortly before the first **Rollback**. If you bound an old master key, run the master key report until `remaining` is 0 before you remove it. This loses:
   - the cache keys of **Devices** first seen since the time gone back to, and with them any unsaved changes on those **Devices**;
   - the **Volume**'s own key, if it was made after that time, and with it the content saved under it. The marker holds that key, wrapped by the master key, so keep the copy.

## Device settings

A **Volume** can give each **Device** that mounts it its telemetry settings (ADR 0029), so a fleet sends traces, metrics and logs over OTLP without setting up each machine. Nothing is sent until you set something. Each **Volume** has a set of its own, for every **Device**, and a **Device** can have a set of its own that wins over it, field by field. A **Device** applies them from its next mount, and only where its machine hasn't set its own: a flag, a `config.json` key or an `OTEL_*` variable on the machine always wins.

Only a client that knows about **Device settings** applies them, and an older one ignores them all. A client applies all of them: `traces`, `metrics` and `logs`, with the `endpoint`, `headers` and `traceMinDurationMs`. A mount started with `--trace-names` takes neither traces nor logs from them, as both would then name files, and logs a warning saying so: its machine sends them only by its own `--trace` or `--logs`.

A set is a JSON object, with any of these fields:

- `traces`, `metrics` and `logs`: `true` or `false`, to export each one or not;
- `endpoint`: the OTLP/HTTP endpoint, an `https` URL without credentials in it, to which each signal's path is added, as for `OTEL_EXPORTER_OTLP_ENDPOINT`;
- `headers`: the headers to send to that endpoint, such as its credentials, by name;
- `traceMinDurationMs`: what `--trace-min-duration` would be, in milliseconds.

```sh
ADMIN="Authorization: Bearer $(cat "$SECRETS_DIR/admin-token")"
# Send every Device's traces and metrics to Grafana Cloud
curl -X PUT -H "$ADMIN" "https://$API_HOST/v1/admin/volumes/<volume ID>/device-settings" \
  -d '{"traces": true, "metrics": true, "endpoint": "https://otlp-gateway-prod-au-southeast-1.grafana.net/otlp", "headers": {"Authorization": "Basic <base64 of instance ID:token>"}}'
# Give one Device logs as well
curl -X PUT -H "$ADMIN" "https://$API_HOST/v1/admin/volumes/<volume ID>/device-settings/<device ID>" -d '{"logs": true}'
# Show the Volume's set, and the Devices it has seen or has settings for
curl -H "$ADMIN" "https://$API_HOST/v1/admin/volumes/<volume ID>/device-settings"
# Remove one Device's set, or the Volume's
curl -X DELETE -H "$ADMIN" "https://$API_HOST/v1/admin/volumes/<volume ID>/device-settings/<device ID>"
curl -X DELETE -H "$ADMIN" "https://$API_HOST/v1/admin/volumes/<volume ID>/device-settings"
```

- **A `PUT` replaces the whole set** it names. An invalid one is refused with a 400 saying why, and changes nothing.
- **Header values are never shown.** Each `GET` and `PUT` answer gives every header's name, with `"<set>"` for its value. To change one, `PUT` the whole set again.
- **The endpoint and its headers go together.** Headers go only to the endpoint they were set with: a **Device**'s set that gives an endpoint gets none of the **Volume**'s headers, and a machine that sets its own endpoint or headers uses neither from the settings.
- **The Devices listed** are those that have said `Hello` to the **Volume**, with when each first did, and those you've given a set of their own. You can set a **Device**'s before its first mount. Its ID is in the `device-id` file in `~/.local/state/flarefs` on Linux (`$XDG_STATE_HOME/flarefs` if `XDG_STATE_HOME` is an absolute path), or `%LocalAppData%\flarefs\state` on Windows, one for each user account on a machine, and the admin route that lists **Grants** shows the **Device** of each sign-in.
- **A Device's own set applies to all its mounts of the Volume,** whatever their `--cache-dir`. In earlier versions each cache folder was a **Device** of its own. So if you gave one with a `--cache-dir` its own set, that set no longer applies once its machine is upgraded, and the mount takes the machine's set, or else the **Volume**'s. Check both before the upgrade, above all where one sends logs.
- **Anyone who can mount the Volume can read the headers,** as each `Hello` carries them. A **Device**'s own set isn't private to it either: a sign-in claims its **Device** ID without proving it, so anyone who can use the **Volume** and knows the ID can read that set's headers. Give the endpoint a token that can only write telemetry.
- **A Rollback takes them back too** (Rolling a Volume back, above), and **Backups** don't hold them, so a **Volume** brought back from a **Backup** starts with none.

Each change logs `changed Device settings`, with the **Volume**, the **Device** (`null` for the **Volume**'s set) and the fields that changed, never a header's value. When a set is created or removed, `set` says which, as for an empty set, which changes no field. While a **Rollback** is under way, a `PUT` or `DELETE` fails, as the restore would undo it: try again once it's done.

## Backups

A **Backup** is a copy of a **Volume** outside the account (ADR 0028), for losing the account or the bucket. `flarefs backup run` takes one into a local folder, on Linux or Windows, or into an S3-compatible bucket (Backups in a bucket, below). `flarefs backup list` shows what it holds, `flarefs backup verify` checks it, and `flarefs restore` gets files back out. `flarefs backup prune` deletes old snapshots from a folder, which a run never does.

A **Backup** holds each file's history as the **Volume** has it, with who saved each version and who deleted each file, and the names files left in the last 30 days, except any a burst of renames left no room for (`left names out of a Backup`, in Logs to watch, above), so it keeps those for as long as it keeps the snapshot, encrypted like the rest. A run after the first exports only what changed.

1. Issue a **Service account** with the `backup` scope (above), and add `svc:<name>` to the **Volume**'s `viewers` list, or `users`. As a Viewer it can take a **Backup**, and never change the **Volume** (Editors and Viewers, above).
2. On a machine outside Cloudflare, make a folder for this **Volume** alone. On a disk of its own, use a folder on the disk rather than where it's mounted: if the disk isn't mounted, the folder isn't there, and the run fails instead of filling the system disk.
3. Run it, with the key in a file that only the account running it can read, as the client logs a warning if everyone on the machine can:
   ```sh
   flarefs backup run --service-key-file /etc/flarefs/backup-key "https://$API_HOST" <volume ID> /mnt/backups/<volume ID>
   ```

The first run copies every chunk, and can take days. Stop it when you like, as the next run goes on from there. `--limit-rate 5Mi` keeps it to 5 MiB a second, and `--concurrency` sets how many chunks it downloads at once, 8 by default. Later runs copy only new chunks. For 1 TiB of files, allow about 1.4 TB for the chunks, and 1 GB for each snapshot. A run of that size needs about 1.5 GB of memory.

**Run it daily** (below). The bucket lock (deploying.md step 2) keeps a new chunk for only 7 days, and a run logs a warning if the last complete snapshot is older than that. Alert on its exit status:

- 0: the snapshot is complete.
- 65: the snapshot is finished, but some chunks were missing or damaged. The snapshot's manifest names them all, and the log the first ten. The next run tries again those the **Volume** still needs. The earlier snapshot stays marked incomplete, and may go on lacking a chunk that only it needs. If it keeps happening, look for lost chunks (Logs to watch, above). While chunks from before v0.2.0 are still being sealed, it's expected.
- 77: the server refused the key. A key lasts a year at most, so renew it before then.
- 78: the server URL isn't one the client can use, such as an `http://` one, or the systemd unit has no server or folder set.
- 1: anything else, such as no connection, a full disk, a bucket that can't be used, or another run using the folder or bucket.

**If the server can't be reached,** a run logs a warning with the reason, and tries again. One that hasn't had an answer yet gives up after 30 seconds, or at once if the server's host name isn't found, as a mistyped address never recovers. So a scheduled **Backup** that starts during an outage of over 30 seconds fails, and the next run catches up. Once the server has started to answer, a run outlasts an outage of up to about 10 minutes. `flarefs repair` does the same.

**If a bucket can't be reached,** a run logs a warning too, `a request to the bucket failed: trying again`, as does every command that uses a **Backup** in a bucket. It gives a short reason, such as `the bucket answered 503 Service Unavailable (SlowDown)` or `connection refused`. There's one as an outage starts, and another every 5 minutes while it lasts. A service that's busy can refuse a request now and then, so a few of these in a run that finishes need no action. A command gives up on a bucket that hasn't answered yet after 30 seconds, or at once if its host name isn't found, as for the server. But unlike for the server, an error counts as an answer, even a `503 Service Unavailable`, as a busy bucket can give those. Once it has answered, a command outlasts an outage of up to about 10 minutes, and one that's silent at the end of that can take a minute more.

**Keep the master key.** Nothing in the folder can be read or restored without it, so keep its copy outside Cloudflare, and not in the same folder. Someone with the folder alone can still see some of the **Volume**'s shape, such as how many files there are and their sizes, which ADR 0028 lists.

**See what's in it** with `flarefs backup list <folder>`, which lists the snapshots, newest first, and needs no key. An incomplete one lacks some chunks, an unfinished one is still being copied, or was interrupted, and an unreadable one has a damaged manifest.

With a path as well, it lists the files there in the newest complete snapshot, with their sizes and times. `/` is the whole **Volume**, and `--snapshot <ID>` picks another finished snapshot, which can be an incomplete one:

```sh
flarefs backup list --master-key-file "$SECRETS_DIR/master-key-1" /mnt/backups/<volume ID> /Projects
```

Names are encrypted, so this needs the master key, from a file or `FLAREFS_MASTER_KEY`. The wrong one gives an error with the ID of the one it needs, as the master key report shows them. **Use the master key only where you work as the operator, never on the machine that takes the daily Backup:** copy or mount the folder there instead. Listing takes no lock and changes nothing, so a read-only copy will do, and it can run during a **Backup**. It can't tell if someone who can write to the folder swapped in an older snapshot's records, so limit who can.

**Get files back** with `flarefs restore`, which writes a file, or a folder and everything in it, into a local folder that exists. It needs only the **Backup** and the master key, so it works when the Cloudflare account is gone. Use the key where you would to list files (above):

```sh
mkdir restored
flarefs restore --master-key-file "$SECRETS_DIR/master-key-1" /mnt/backups/<volume ID> /Projects/Plan.docx --to-folder restored
```

`/` restores the whole **Volume**. The files come from the newest complete snapshot unless `--snapshot <ID>` names another. Add `--dry-run` first to see what it would write, and which files lack chunks. It checks that each chunk is there at the right size, but doesn't read it, so a damaged one can still turn up in the restore.

- It never overwrites: if anything it would write in that folder is there already, it writes nothing. After a restore that was stopped, use a new folder. On a disk without hard links, such as FAT, or a mounted **Volume**, let nothing else write to that folder during the restore: a file made under the same name at the very moment a restored one gets it could be replaced.
- It checks each file as it goes, and skips one it can't restore, such as one whose chunk is missing or damaged, with a `Skipped` line saying why. An earlier snapshot may still have that file whole.
- Files keep the times they were written, but not their attributes or the times they were created. On Linux they're readable only by the user who restores them, so change their owner or permissions before handing them on. On Windows they get the permissions of the folder they're restored into, so make sure first that only the right people can read it.
- It exits with 0 once everything is restored, 65 if it skipped any files, and 1 for anything else. A problem with the folder it restores to, such as a full disk, stops it.

**Put files back into the Volume** with `--to-volume` in place of `--to-folder`. It saves them to the **Volume** the **Backup** is of, or another, as a mount would:

```sh
flarefs login "https://$API_HOST"
flarefs restore --master-key-file "$SECRETS_DIR/master-key-1" /mnt/backups/<volume ID> /Projects --to-volume --dry-run
flarefs restore --master-key-file "$SECRETS_DIR/master-key-1" /mnt/backups/<volume ID> /Projects --to-volume
```

- **A file that's there** gets the restored content as its next **Generation**, so `flarefs history` can undo it ([using.md](using.md)), and keeps the attributes it has now. One that already has the same content is left alone.
- **A file that's gone** comes back at its path, with any folders it needs, but without its old history. It gets the attributes it had, such as read-only and hidden, and the times it was created and written. Nothing is deleted, so files made since stay.
- `--beside` leaves the old file or folder as it is, and restores to a new one beside it, named like `Plan (restored 20270102T030405Z).docx` after the snapshot. It never adds to one that's there, so after a restore that was stopped or skipped files, delete or rename the new folder before running it again.
- **It skips** a file that's open elsewhere for writing, or in a way that conflicts, one that's read-only, one that changes while it's being restored, and one with a missing or damaged chunk that the **Volume** lacks too. The exit statuses are as above, with 77 if the server refuses a service key, and 78 if the server URL isn't one the client can use, such as an `http://` one. Run it again to try the skipped files again: those it restored are left alone.
- **It stops** if the **Volume** reaches its size. A dry run can't tell that it will.
- **It restores 8 files at once,** and uploads up to 8 chunks at once for all of them. `--concurrency` changes both, from 1 to 64. It uses up to 1 MiB of memory for each chunk.
- **If it's killed, or loses the server for good,** files it was just making can be left empty, up to as many as it restores at once. Run it again to fill them in. Read-only files it had just restored can be left writable.
- **If the Volume is rolled back while it runs,** it stops with `the Volume was rolled back while this ran, so files it restored may be gone`, and exits with 1. First check that the files are still wanted, as the **Rollback** may have been made to undo this very restore. Then run it again:
  - For a restore of `/`, add `--into-existing`, and `--snapshot` with the ID of the same snapshot, which the first line it printed gives.
  - With `--beside`, delete or rename the new file or folder first, if it's still there.
  - Files it was restoring at the moment the **Volume** went back to can be left empty, up to as many as it restores at once. Running it again fills them in, except with `--beside`, which starts afresh. Read-only files it had just restored by then can be left writable, and running it again doesn't change that.

  A dry run stops in the same way, and says that what it found may be out of date. A **Rollback** in the last moments of a restore can go unnoticed, so after making one, check what a restore that was running at the time brought back.
- **Only chunks the Volume lacks are uploaded.** For content the **Volume** still has, such as in its history, that's none.

It signs in as `flarefs history` does, so the person, or the **Service account** with the `client` scope, has to be on the **Volume**'s `users` list: a Viewer can't restore, and a `backup` key won't do.

It restores to the **Volume** the **Backup** is of, on the server it was first taken from, unless `--volume` or `--server` names another. So it can fill a test **Volume** from a production **Backup**. The **Volume** must exist already, and gets an upload of each chunk it lacks, which for another **Volume** is usually all of them. It doesn't check that a **Volume** is the one that was backed up, so read the `Restoring to` line it prints before it starts, or do a dry run first.

A service key needs both `--server` and `--volume`. Their names in the **Backup**'s folder aren't protected, so someone who can write to the folder could otherwise have the key and the files sent elsewhere.

To restore a whole **Volume**, see below.

### Backups in a bucket

`<folder>` can also be `s3://<bucket>/<prefix>` in `flarefs backup run`, `list` and `verify`, `flarefs restore` and `flarefs repair`. The bucket then holds the same files as a folder would. File names and content can't be read without the master key, but anyone who can read the bucket sees each snapshot's manifest, with the server, the **Volume**, times and counts, and the rest of the **Volume**'s shape that ADR 0028 lists. **Backups** in buckets have been tried on real Cloudflare R2 and Backblaze B2 buckets (December 2026), but **not yet on Amazon S3**, whose steps below come from its documentation. The automated tests use [versitygw](https://github.com/versity/versitygw), a small S3-compatible server.

```sh
export AWS_ENDPOINT_URL_S3=https://s3.us-west-004.backblazeb2.com AWS_REGION=us-west-004
export AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=...
flarefs backup run --service-key-file /etc/flarefs/backup-key "https://$API_HOST" <volume ID> s3://<bucket>/<volume ID>
```

- **Credentials** come only from those two variables and, for temporary ones, `AWS_SESSION_TOKEN`. There are no flags for them, as flags show in the process list, and `~/.aws` isn't read. They never reach a log.
- **The endpoint and region** can also be flags, `--s3-endpoint` and `--s3-region`. For Amazon S3, give only the region. An `http://` endpoint is taken only on the same machine.
- **Use a prefix, or a bucket, for each Volume.** The prefix needn't exist, but a run refuses one that holds anything else.

#### Setting up the bucket

FlareFS never locks an object or changes a lock: the bucket does it, by a rule you set. Without one, someone who steals the credentials can delete the **Backup**. Set the bucket up with an account the machine that takes the **Backup** has no credentials for, and give that machine a key for this bucket alone.

| | Amazon S3 | Backblaze B2 | Cloudflare R2 |
| --- | --- | --- | --- |
| Endpoint | None: give only the region | `https://s3.<region>.backblazeb2.com` | `https://<account ID>.r2.cloudflarestorage.com`, region `auto` |
| Protection | Object Lock with a default retention, which turns versioning on | Object Lock, turned on when the bucket is made, with a default retention | A bucket lock rule |
| Lifecycle | Delete noncurrent versions after a set time, such as 180 days, and incomplete multipart uploads after 7 | Keep prior versions for a set time, such as 180 days, and cancel unfinished large files after 7 | None needed |
| What the key may do | `s3:ListBucket` on the bucket; `s3:GetObject`, `s3:PutObject` and `s3:DeleteObject` on its objects | `listBuckets`, `listFiles`, `readFiles`, `writeFiles` | A token with **Object Read & Write** for the bucket |
| What it must not have | `s3:DeleteObjectVersion`, `s3:PutObjectRetention`, `s3:BypassGovernanceRetention`, or any permission that changes the bucket | `deleteFiles`, `bypassGovernance`, `writeFileRetentions`, `writeBuckets` or `writeBucketRetentions` | An **Admin** permission |

On B2, with its `b2` command line tool:

```sh
b2 bucket create --file-lock-enabled <bucket> allPrivate
b2 bucket update --default-retention-mode governance --default-retention-period "<n> days" <bucket>
b2 key create --bucket <bucket> <name> listBuckets,listFiles,readFiles,writeFiles
```

On R2, the empty `""` has the rule cover every object:

```sh
npx wrangler r2 bucket lock add <bucket> <rule name> "" --retention-days <n>
```

- **The key has to be able to tell that a file isn't there.** Without `listBuckets`, B2 answers `403 AccessDenied: Cannot access bucket` for one, so the first run fails. By its documentation, S3 does the same without `s3:ListBucket`. FlareFS doesn't take a 403 for a missing file, as a bucket that refuses to be read looks the same.
- **On S3 and B2, a stolen key can hide chunks but not destroy them.** Its deletes and overwrites leave the earlier version, which the lifecycle rule keeps for its set time. You have to notice within that time, and bring the versions back:
  - A weekly `flarefs backup verify` notices a chunk that was hidden, but not one that was overwritten. Only `--read` does, so run it well within the set time: every 3 months, if versions are kept for 180 days. On S3 each costs about $120 for 1 TiB of files.
  - It can't notice a snapshot whose manifest was hidden, as nothing else names it. So compare `flarefs backup list` with your schedule too: there should be a snapshot for each day.
- **On R2, a stolen key can destroy every chunk older than the lock.** R2 keeps no versions, so once a chunk's lock ends, only the key protects it. A lock that never ends (`Indefinite`) closes that gap, but then nothing in the bucket can ever be pruned. Use a Cloudflare account other than the one FlareFS runs in: a **Backup** in the same one is lost with it.
- **A default lock ends while snapshots still need the chunk.** Each chunk is uploaded once and may be needed for years, but its lock counts from the upload. A longer lock covers more, and keeps what you may want to delete for as long.
- **A locked bucket keeps a few small files a run would remove,** in `locks/` and `snapshots/`. They do no harm. Runs remove the ones in `locks/` once they can.
- **A damaged chunk in a locked bucket** that refuses changes, as R2 does, can't be deleted for a run to download again until its lock ends, or ever if the lock doesn't end. Restore what needs it from another copy, or start a new **Backup** under another prefix. The same goes for a chunk with no checksum and a size no chunk can have, such as an empty one, copied there from a damaged folder: a run that needs it fails until the lock ends.
- **A damaged wrapped key in a locked bucket** that refuses changes can't be replaced either, so a run keeps the server's copy in a second file beside it, `keys/<master key ID>-<hash>.json`, and logs that once. Restoring and checking try each file for the master key, and log a warning naming any that's damaged. Copy all of `keys/` when you copy the **Backup**. An older client that reads such a copy tries only `keys/<master key ID>.json`: use a current one, or do a run into the copy, which mends that file.

#### Running it on a schedule

- **A run that was killed holds its lock for 30 minutes.** A bucket has no lock that goes when a program dies, so a run writes a small file there and renews it every 5 minutes. A run that starts sooner exits with 1, and the next one goes on from there. One that's stopped with Ctrl-C or by systemd removes its lock. A run that can't reach the bucket for 25 minutes stops itself, and two that start at the same moment may both stop.
- **It needs temporary space:** about 2 GB for 1 TiB of files, encrypted like the **Backup**, in the system's temporary folder or the one `--temp-dir` names. It's removed at the end. Listing a path, restoring and checking need about 1 GB. Where `/tmp` is in memory, use another: `--temp-dir /var/tmp`.
- **With systemd,** put the credentials in a file that only root can read, and set in the override:
  ```ini
  [Service]
  Environment=FLAREFS_BACKUP_FOLDER=s3://<bucket>/builds
  Environment="FLAREFS_BACKUP_FLAGS=--temp-dir /var/tmp"
  # AWS_ENDPOINT_URL_S3, AWS_REGION, AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, one to a line:
  EnvironmentFile=/etc/flarefs/backup-bucket
  ```
- **In a container,** `--read-only` leaves nowhere to write a temporary file, so mount a folder on a disk that the container's user can write to: `--mount type=bind,source=/var/tmp/flarefs-backup,target=/scratch` with `--temp-dir /scratch`. Give the variables with `--env-file`. In Kubernetes, use an `emptyDir` with a `sizeLimit` of a few GB, not `medium: Memory`, and `envFrom` with a Secret. Neither needs the `/backup` mount.

#### Starting from a folder's Backup

A **Backup** can be copied from a folder to a bucket or back with any tool, such as `aws s3 cp --recursive`, and runs then add to the copy. It saves downloading every chunk again. Copy it after a run that exited with 0, and with no run under way: a run into a bucket takes a chunk without a checksum as it is, where one into a folder downloads it again, so it wouldn't notice one that a power cut had damaged. For a bucket with a lock, the tool has to send a checksum with each upload, as the AWS CLI does.

#### What the bucket costs

FlareFS's own Cloudflare bill is the same wherever a **Backup** goes. The bucket's service bills you for the rest. For 1 TiB of files with a daily run and 42 snapshots kept, about 1,460 GB, it's estimated at ([#177](https://github.com/andrewheberle/flarefs/issues/177), December 2026):

| | Backblaze B2 | Cloudflare R2 | Amazon S3 Standard, `us-east-1` |
| --- | --- | --- | --- |
| Storage, a month | $10 | $27, at the price for 2027 | $34 |
| The first **Backup**, 6M uploads, once | $0 | About $23 | $30 |
| Daily runs, a month: 0.38M uploads and 0.18M listing calls | $0 | $0, within the 1M included | About $3 |
| Reading all 1.4 TB back | $0 | $0 | About $120 |

- Old versions, and snapshots beyond 42 while a bucket can't be pruned, add to the storage: about 1 GB for each snapshot, and the chunks only it needs.
- Each run also downloads about 1.9 GB, the last snapshot's records and the checksums, so about 55 GB a month. B2 and R2 don't charge for it, and it's within S3's free 100 GB a month if nothing else uses that.
- `flarefs backup verify` reads the records of every snapshot, about 40 GB for 42 of them, and with `--read`, every chunk. On S3, that's downloaded at about 9 cents a GB beyond the free amount.

Check the current prices: [B2](https://www.backblaze.com/cloud-storage/pricing), [R2](https://developers.cloudflare.com/r2/pricing/), [S3](https://aws.amazon.com/s3/pricing/).

### Checking a Backup

A run checks what it downloads, and that each chunk its own snapshot needs is there. It doesn't look at older snapshots, or notice a chunk that was damaged since. `flarefs backup verify` does, for every finished snapshot, or the one `--snapshot <ID>` names. It has three levels:

| Level | What it finds | How often |
| --- | --- | --- |
| `flarefs backup verify <folder>` | Manifests and records that are damaged or don't agree, and missing records, chunks, checksums and wrapped keys. It needs no key. | Weekly, after a run |
| with `--read` | Also chunks that are damaged. It reads every chunk the snapshots need, once each: about 1.4 TB for 1 TiB of files, so allow hours, or days from a slow disk. | Every 3 months, or as often as the disk allows |
| with the master key | Also a master key that doesn't open the **Backup**, records that don't open, and chunks of the wrong size. It opens 100 chunks, picked at random, and checks their content. | Every 3 months, with the restore drill (below), and after rotating the master key |

```sh
flarefs backup verify /mnt/backups/<volume ID>
flarefs backup verify --read --master-key-file "$SECRETS_DIR/master-key-1" /mnt/backups/<volume ID>
```

- **The machine that takes the daily Backup** can run the first two levels on a schedule, as they need no key. Use the master key only where you work as the operator, as for listing files (above). It has to be the newest one. With another, the error gives the ID of the one it needs.
- **It prints** each problem on a line of its own, after the ID of its snapshot, then a summary. A chunk that several snapshots need is named for each.
- **It exits** with 0 if it found no problems, 65 if it found any, and 1 if it couldn't check, such as with the wrong master key. Alert on anything but 0.
- **An incomplete snapshot counts as a problem** for as long as its chunks are missing, as it can't be restored whole. Such a chunk is marked `as it was when the snapshot was taken`. If that's expected, check a complete snapshot with `--snapshot`.
- **It takes no lock and changes nothing,** so it works on a read-only copy, and during a **Backup**. It leaves out a snapshot that isn't finished.
- **If a chunk is damaged,** delete it, and the next run downloads it again if the **Volume** still needs it. A locked bucket may refuse that (Setting up the bucket, above). Otherwise restore what you need from a snapshot that doesn't need that chunk, or from another copy of the folder.
- It can't tell if someone who can write to the folder or bucket removed a snapshot, or swapped in an older one's records.

### Pruning old snapshots

Each run adds a snapshot, so a folder only grows until you prune it. A **Backup** in a bucket can't be pruned yet ([#687](https://github.com/andrewheberle/flarefs/issues/687)), so a bucket goes on growing. `flarefs backup prune` deletes old snapshots, then every chunk that none of the others needs:

```sh
flarefs backup prune /mnt/backups/<volume ID> --dry-run
flarefs backup prune /mnt/backups/<volume ID>
```

- **It keeps** one snapshot for each of the last 30 days and the last 12 months, counting today and this month, in UTC. `--keep-daily` and `--keep-monthly` change that. For each day or month, it's the newest complete one, or the newest incomplete one if none is complete.
- **It always keeps** the newest complete snapshot, however old, and one that isn't finished. So a **Backup** that stopped running isn't pruned away.
- **What it deletes is gone for good.** That includes files deleted from the **Volume** so long ago that only an old snapshot had them. It prints each snapshot it keeps and deletes, with `--dry-run` too, which changes nothing.
- **Run it weekly or monthly,** after `flarefs backup verify` has found no problems, so that it doesn't delete an old snapshot while a newer one is damaged. It reads the records of every snapshot it keeps: up to about 40 GB for 1 TiB of files and the default schedule.
- **It needs no key,** so the machine that takes the daily **Backup** can run it. It can't run during a **Backup**: whichever starts second exits with 1.
- **If it can't read** a manifest, or the records of a snapshot it would keep, it deletes nothing, and says which file. Put that file back from another copy of the folder, or delete the snapshot's manifest to give it up.
- **A file that can't be deleted,** such as one that's locked or open, is left, and the log names the first ten. If it's a snapshot's manifest, its chunks stay too. The next prune tries again.
- **If it's interrupted,** run it again. What's left does no harm.
- **A wrapped key of an older master key** goes with the last snapshot that was made under it. If a copy of a locked bucket has several files for it, they all go. The newest one, which opens every snapshot, stays, and so does one that no snapshot names.
- **After a power cut on Windows,** a snapshot that was just deleted can show up again without its records or chunks. The next prune deletes it again.

It exits with 0 if it deleted all it meant to, 65 if some files couldn't be deleted, and 1 for anything else.

### Repairing lost chunks

A chunk is lost when its object in R2 is missing or damaged (ADR 0030). `flarefs repair` puts the **Volume**'s lost chunks back from its **Backup**, in place: no file, name or history changes, and no healthy chunk is written over. Use it when the logs show chunks that stay lost (Logs to watch, above). If the files themselves are wrong or gone, restore them instead.

```sh
flarefs repair --admin-token-file "$SECRETS_DIR/admin-token" --server "https://$API_HOST" /mnt/backups/<volume ID> --dry-run
flarefs repair --admin-token-file "$SECRETS_DIR/admin-token" --server "https://$API_HOST" /mnt/backups/<volume ID>
```

- **It needs the admin token,** and not the master key, as the chunks go back as they are, encrypted. Run it as the operator, and don't keep the admin token on the machine that takes the daily **Backup**.
- **`--server` has to be given.** The address in the **Backup**'s folder isn't protected, so someone who can write to the folder could otherwise have the admin token sent elsewhere. The **Volume** is always the one the **Backup** was taken from, and the command prints which before it starts, and stops if its key isn't the one in the **Backup**. There's no `--volume`: each **Volume**'s chunks are encrypted with a key of its own, so a **Backup** can't repair another. To put files into another **Volume**, use `flarefs restore --to-volume`.
- **It repairs only what the Volume knows is lost:** chunks that a download or garbage collection's listing has found. After objects were deleted by hand, wait for a listing that started after that, then run it again. The next listing starts at least 7 days after the last one did, with a garbage collection run, which a **Volume** nobody uses doesn't have. A run that listed logs `garbage collection` with `listing` as `true`, and `durationMs`, which says when it started.
- **It prints** how many chunks were lost and repaired, and how many are no longer lost, such as those a client healed meanwhile, how many the **Backup** lacks, and how many the bucket lock keeps. The bucket lock keeps a damaged object for 7 days after it was written, so run it again after that. If it stops partway, it prints the counts for the chunks it got to.
- **A chunk damaged in the Backup** counts as one it lacks, and the log names the first ten. If you have another copy of the folder, repair from that too.
- It can run during a **Backup**, and if it's interrupted, run it again.

It exits with 0 if none of the chunks it found is still lost, 65 if some are, 77 if the server refused the admin token, 78 if the server URL isn't one the client can use, and 1 for anything else. A dry run repairs nothing: 0 means that every chunk it found looks repairable, and 65 that the **Backup** can't repair some. It can't tell which chunks the bucket lock keeps, or the server would refuse.

### Bringing a whole Volume back

Do this after losing the account or the **Volume**, and once a quarter as a drill, so that you know the **Backup**, the master key and these steps work. To undo a recent mistake across a **Volume** that's still there, a **Rollback** (above) is quicker.

What comes back is every file and folder in the snapshot, except any that the restore skips (step 4). **Generation history** and deleted files don't, so keep the old **Backup** folder for as long as you may want them: `--snapshot <ID>` restores a file as it was in an older snapshot.

1. **Set the Backup's master key aside first,** and note where it is. Nothing else opens the **Backup**, and deploying again writes a new key to `$SECRETS_DIR/master-key-1`, over any that's there. If the master key was rotated, it's the newest one the **Backup** has had a run under:
   ```sh
   cp "$SECRETS_DIR/master-key-1" "$SECRETS_DIR/backup-master-key"
   BACKUP_KEY="$SECRETS_DIR/backup-master-key"
   ```
   Then, if the account is gone, deploy FlareFS to another ([deploying.md](deploying.md)).
2. Add an empty **Volume** (Adding a Volume, above), with you on its `users` list. Give it no size, or one larger than the files.
3. Sign in, and see what would be restored. The first line it prints is the snapshot's ID. Restore that one by name, so that a **Backup** that finishes meanwhile doesn't change which it is:
   ```sh
   flarefs login "https://$API_HOST"
   flarefs restore --master-key-file "$BACKUP_KEY" /mnt/backups/<old volume ID> / --to-volume --server "https://$API_HOST" --volume <new volume ID> --dry-run
   flarefs restore --master-key-file "$BACKUP_KEY" /mnt/backups/<old volume ID> / --to-volume --server "https://$API_HOST" --volume <new volume ID> --snapshot <ID>
   ```
   It restores 8 files at once, but a large **Volume** can still take days: 1 TiB needs two days at 6 MiB a second, whatever else it does. If the connection isn't busy, as with many small files, a higher `--concurrency` may be faster. Run it on a machine that stays on, near the **Backup**. If it stops, run it again with the same `--snapshot` and `--into-existing`, and it goes on from where it was. Another snapshot would leave a mix of the two, so to change snapshot, start again with an empty **Volume**. It needs `--into-existing` because `/` is otherwise restored only into an empty **Volume**, so that a mistyped command can't put old files over everyone's work.

   If it was killed, or the machine went down, up to 8 of the files it was restoring (or as many as `--concurrency` says) may have lost their read-only attribute. Running it again doesn't put that back, and a dry run can't tell which they are. So if that attribute matters, look at the files that should have it afterwards, and set it again where it's missing.
4. Look at what it printed. It exits with 65 if it skipped any files, and names them. Deal with each before anyone moves to the new **Volume**, as what was skipped is in neither it nor its **Backups**.

   One skipped because its name or path isn't allowed is skipped every time, such as a file in an old snapshot with a name that's been reserved since (Upgrading from older versions, below). On Linux, restore it with `--to-folder` and the same `--snapshot`, rename it, and copy it into the new **Volume** through a mount. The dry run doesn't warn of one in a folder that the restore would make.
5. Mount the new **Volume**, and open some files of each kind that matters.
6. Then, for a real recovery:
   - Put everyone on the new **Volume**'s `users` list, and have them mount it in place of the old one.
   - Take **Backups** of it into a new folder, as it has a key of its own and a run refuses the old one. The old schedule doesn't follow it: stop that, and set one up for the new **Volume** (Scheduling Backups, below), with its ID, its server and the new folder. On a new deployment, issue a new **Service account** key too. Check that its first run succeeds.

   For a drill, delete everything in the **Volume** through the mount, hidden files too, and check that it's empty before you unmount it. On Windows, a read-only file can't be deleted, so clear that first, with `attrib -r -h -s Z:\* /s /d` for a mount at `Z:`. Leave the **Volume** in `FLAREFS_VOLUMES`, so that garbage collection deletes its chunks, about 31 days later. It's then ready for the next drill.

**Cost.** Restoring 1 TiB in 2M files is estimated at about $20, once, nearly all of it for writing 5M chunks to R2. A drill's copy is stored too, until its chunks are deleted: about $20 a month for 1 TiB. For a large **Volume**, drill with one folder of it instead of `/`, and give the drill's **Volume** a size.

### Scheduling Backups

Each way below runs one **Backup** and exits, so whatever schedules it sees the exit status. Two runs never use a folder at once: the second exits with an error. For a bucket, see also Backups in a bucket, above.

**With systemd.** The `.deb` and `.rpm` install the `flarefs-backup@` service and a daily timer, neither enabled ([client/contrib/systemd](../client/contrib/systemd/flarefs-backup@.service), also in the `.tar.gz`). For the **Volume** `builds`, as root:

```sh
install -d -m 700 /etc/flarefs
install -m 600 /dev/stdin /etc/flarefs/backup-key   # paste the key, then Ctrl-D
mkdir /mnt/backups/builds
systemctl edit flarefs-backup@builds.service        # the settings below
systemctl start --no-block flarefs-backup@builds.service
systemctl enable --now flarefs-backup@builds.timer
```

```ini
[Unit]
OnFailure=backup-failed@%n.service

[Service]
Environment=FLAREFS_SERVER=https://flarefs.example.com
Environment=FLAREFS_BACKUP_FOLDER=/mnt/backups/builds
# Optional flags of "flarefs backup run":
Environment="FLAREFS_BACKUP_FLAGS=--limit-rate 5Mi"
```

`OnFailure=` starts a unit of your own when a run exits with anything but 0. This `/etc/systemd/system/backup-failed@.service` posts to a webhook:

```ini
[Unit]
Description=Report that %i failed

[Service]
Type=oneshot
ExecStart=/usr/bin/curl -fsS --max-time 30 -d "%i failed on %H" https://alerts.example.com/backups
```

It says nothing when the machine is off or the timer isn't enabled, so also check now and then that `systemctl list-timers 'flarefs-backup@*'` shows a recent run.

**In a container.** Each release after v0.7.0 is also the image `ghcr.io/andrewheberle/flarefs`, for amd64 and arm64 (ADR 0045), tagged with its version, such as `v0.8.0`, and as `latest`. A tag can be moved to another image, and this container is given a key and your **Backup**, so verify the release's image first, then run it by its digest. With the GitHub CLI, signed in:

```sh
gh attestation verify oci://ghcr.io/andrewheberle/flarefs:v<version> --repo andrewheberle/flarefs \
  --signer-workflow andrewheberle/flarefs/.github/workflows/release.yml \
  --source-ref refs/tags/v<version>
```

In a terminal, its first line is `Loaded digest sha256:<digest> for oci://...`, with the digest it checked. In a script it prints nothing, and exits with 0 if the image passed. Use the digest only if the command then says that verification succeeded. The same digest works on amd64 and arm64. To check the image's signature with cosign instead, see the repo's [README.md](../README.md#installing).

```sh
docker run --rm --read-only --user "$(id -u):$(id -g)" \
  --mount type=bind,source=/mnt/backups/builds,target=/backup \
  --mount type=bind,source=/etc/flarefs/backup-key,target=/run/secrets/backup-key,readonly \
  ghcr.io/andrewheberle/flarefs@sha256:<digest> \
  backup run --service-key-file /run/secrets/backup-key https://flarefs.example.com builds /backup
```

- **The user** must be able to write to the folder and read the key. Without `--user`, it's 65532, so give both to that ID: `chown 65532 /mnt/backups/builds /etc/flarefs/backup-key`. Keep to one user, as only a file's owner can read it.
- **Use `--mount`, not `-v`.** `-v` creates a folder that isn't there, so a disk that isn't mounted would go unnoticed. `--mount` fails.
- `docker run` exits with the run's own status, or 125 to 127 if the container didn't start. To schedule it, put the command in a service and timer of your own, as above, or in the host's scheduler.
- **To upgrade,** here or in Kubernetes, verify the new version's image and change the digest. A pinned container gets no fixes until you do.
- Mounting a **Volume** from the image isn't supported.

In Kubernetes, with the key in a Secret, and the digest from the check above:

```yaml
apiVersion: batch/v1
kind: CronJob
metadata:
  name: flarefs-backup-builds
spec:
  schedule: "0 2 * * *"
  concurrencyPolicy: Forbid # a first run can take days
  jobTemplate:
    spec:
      backoffLimit: 0 # the next day's run goes on from there
      template:
        spec:
          restartPolicy: Never
          securityContext:
            runAsNonRoot: true
            runAsUser: 65532
            runAsGroup: 65532
            fsGroup: 65532
            fsGroupChangePolicy: OnRootMismatch
          containers:
            - name: backup
              image: ghcr.io/andrewheberle/flarefs@sha256:<digest> # v<version>
              args:
                - backup
                - run
                - --service-key-file=/run/secrets/flarefs/backup-key
                - https://flarefs.example.com
                - builds
                - /backup
              securityContext:
                allowPrivilegeEscalation: false
                readOnlyRootFilesystem: true
                capabilities:
                  drop: [ALL]
              volumeMounts:
                - name: backup
                  mountPath: /backup
                - name: key
                  mountPath: /run/secrets/flarefs
                  readOnly: true
          volumes:
            - name: backup
              persistentVolumeClaim:
                claimName: flarefs-backup-builds
            - name: key
              secret:
                secretName: flarefs-backup-key
                defaultMode: 0440
```

Alert on the Job failing. Use a volume that supports file locks, and that other workloads don't write to.

**On Windows,** with Task Scheduler. As an administrator, in PowerShell:

```powershell
$exe = 'C:\Program Files\FlareFS\flarefs.exe'
$key = 'C:\ProgramData\FlareFS\backup-key'   # holds only the key
icacls $key /inheritance:r /grant 'SYSTEM:R' 'Administrators:F'
$action = New-ScheduledTaskAction -Execute $exe -Argument "backup run --service-key-file $key https://flarefs.example.com builds D:\Backups\builds"
$trigger = New-ScheduledTaskTrigger -Daily -At 2am
$settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -MultipleInstances IgnoreNew -ExecutionTimeLimit 0
Register-ScheduledTask -TaskName 'FlareFS backup builds' -Action $action -Trigger $trigger -Settings $settings -User SYSTEM
```

`-ExecutionTimeLimit 0` matters: by default a task is stopped after 3 days. The exit status is the task's `LastTaskResult`, from `Get-ScheduledTaskInfo 'FlareFS backup builds'`. The task keeps no log, so to see why one failed, run the same command by hand, as administrator.

The Windows client uses WinFsp. WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos, https://github.com/winfsp/winfsp

## Limits

### Fixed limits

No setting raises these.

| What | Limit |
|---|---|
| A file's or folder's name | 255 characters |
| A path | 32,767 characters from the **Volume**'s root, with one for each name's separator |
| A file | 400,000 chunks: about 100 GiB for most content |
| A download from the web app | about 65 GiB, an estimate |

- **Names and paths** are counted in UTF-16 code units, as Windows does, so an emoji usually counts as two or more.
- **The largest file depends on how its content cuts into chunks.** They average 256 KiB, and each is from 64 KiB to 1 MiB, except that a file's last can be smaller. So a file of up to 24 GiB always fits, and one over 390.625 GiB never does. [using.md](using.md#files-too-large-for-a-volume) says what users see when a file is too large.
- **A larger web download may stop partway** ([#1020](https://github.com/andrewheberle/flarefs/issues/1020)), and a file with smaller chunks stops sooner. Copy it from a mount instead. Without the `limits` line in the Worker's config, a download stops at about 2.4 GiB ("To v0.11.1" in [Upgrading from older versions](#upgrading-from-older-versions)).

Other limits are described with what they apply to:

- how long a file's **Generations**, its earlier versions, and deleted files are kept: [using.md](using.md#history-and-restoring-files)
- what an agent can read in one call: [using.md](using.md#agents-the-mcp-server)
- a **Service account**'s keys, and how long they last: [Service accounts](#service-accounts)
- a **Volume size**, which you can set: [deploying.md](deploying.md#6-write-the-config)

### How much a Volume holds

File content is in R2, which has no limit that matters here. But each **Volume**'s names, lists of chunks and history are in the database of one Durable Object, and Cloudflare limits that to [10 GB](https://developers.cloudflare.com/durable-objects/platform/limits/) on Workers Paid, or 1 GB on the Free plan. So what fits depends on how many files and chunks there are, and on how much history.

These totals are estimates, for a database of 9 GB, which leaves some room below the limit:

| Kind of **Volume** | Roughly holds |
|---|---|
| Mostly small files, of one chunk each | 24 million files with no history, or 13 million with one earlier **Generation** of each |
| A mix of about 550 KB a file, like the office in the README's [cost model](../README.md#estimated-running-cost) | 7 TiB in 14 million files with the history that model has, to 9 TiB in 18 million with none |
| Mostly very large files | 21 TiB, and less as their content is replaced |

They're worked out from these sizes, which were measured on a local **Volume** in January 2027, with names of about 23 characters. A deployed one should store the same rows, but wasn't measured.

| What | Bytes in the database |
|---|---|
| A file, besides its chunks | about 270 |
| A chunk, with its place in the file's list | about 100 |
| So a file of one chunk | about 370 |
| An earlier **Generation** of a small file, with one new chunk | about 310 |
| An earlier **Generation** of a file of 100,000 chunks, with one chunk changed | about 90,000 |
| A change, in the log that's kept for 30 days | about 55 |

Longer names, more history and many changes each leave less room.

**Nothing warns you yet as a database fills,** or stops it short of the limit ([#1067](https://github.com/andrewheberle/flarefs/issues/1067)). At the limit, saving and deleting files are both expected to fail, as both add rows, which Cloudflare then refuses. That's from a local test that refused such writes, as the real limit can't be reached in one. Deleting files before then doesn't help at once either, as their history is kept for 30 days, and their chunks' rows for longer. So split files over several **Volumes** well before one gets near these totals.

## Which versions work together

**Upgrade the server first, then the clients.** They don't have to change at the same moment, and a client that goes first still works, without whatever the server doesn't have yet.

- **What's promised:** a server works with the last two releases' clients, and a client with the last two releases' servers. Every published release counts, patch releases too. So a v0.11.2 server works with v0.11.0 and v0.11.1 clients, as well as its own release's.
- **Anything older may work,** but isn't tested, so upgrade it. No server refuses a client for its version today, and a client refuses only v0.1.0's server, as it sends no key to encrypt the client's cache with. But some old pairs have no way to sign in that both know, as the entries for v0.4.0 and v0.5.0 below show.
- **Deploy each release promptly.** The apt repository offers only the newest, so `apt upgrade` moves a machine's client to it whether or not you've deployed it. Releases have come days apart, so two of them can be less than a week.
- **A running mount keeps its old version until it's restarted,** even once the client on its machine is upgraded ([using.md](using.md#installing)). So restart mounts that stay up for weeks.
- **Only the latest release gets fixes.** The promise is that the two work together, not that an older one is safe to stay on.
- **Going back to an older server isn't covered.** A release can upgrade each **Volume**'s database so that older ones can't open it. From v0.11.0 on, the entries under "Upgrading from older versions", below, say when.
- **The steps in those entries still apply,** whichever versions you go between. A 0.x release can also change commands, settings and the Worker's config. If one ever has to break the promise itself, its `CHANGELOG.md` entry and its entry below say so, with what to do.

Some of what would help with this isn't built yet:

- The server's logs and its list of **Devices** don't show which version each client is ([#691](https://github.com/andrewheberle/flarefs/issues/691), [#812](https://github.com/andrewheberle/flarefs/issues/812)). `flarefs version` on the machine gives the installed one.
- A server answers a call it doesn't know with "bad message", rather than saying that it doesn't have it ([#1087](https://github.com/andrewheberle/flarefs/issues/1087)).
- CI tests older clients with each new server, but not a new client with older servers ([#1088](https://github.com/andrewheberle/flarefs/issues/1088)).
- A server can't refuse clients that are too old, or recommend a newer one ([#1089](https://github.com/andrewheberle/flarefs/issues/1089)).
- Nothing records which releases can be gone back to, besides the entries below, from v0.11.0 on ([#1090](https://github.com/andrewheberle/flarefs/issues/1090)).

ADR 0055 has the reasons.

## Upgrading from older versions

What a deployment does before it deploys a release newer than the one it runs, oldest first.

- **To v0.2.0:** chunks are encrypted. Make and bind the master key (deploying.md step 4, and `secrets_store_secrets` in the config) before deploying, or every chunk upload and download fails with 503. Chunks stored before then still download, and garbage collection seals them in the background, logging `chunk migration`.
- **To v0.4.0:** users sign in through the Worker. Create the KV namespace (deploying.md step 3), which the Worker binds whether or not signing in is on, and set `kv_namespaces`. A deployment with the web app must also turn signing in on (deploying.md step 5, `FLAREFS_OIDC` and `FLAREFS_OIDC_CLIENT_SECRET`), as the web hostname refuses every request without it. Then remove the Cloudflare Access application, and drop `teamDomain` and `audience` from `FLAREFS_WEB`. A **Volume**'s `web` list is now called `users`: the old name still works, with a warning, until v0.5.0.
- **To v0.5.0:** clients' shared token is no longer accepted (#338). Before deploying, on the release you run: turn signing in on if it's off (deploying.md step 5, `FLAREFS_OIDC` and `FLAREFS_OIDC_CLIENT_SECRET`), as `flarefs login` needs it; have every user run `flarefs login`; give each script, CI job and server that mounts a **Service account**'s key (see Service accounts above); rename each **Volume**'s `web` list to `users`, as the Worker refuses every request while one still gives `web`; and give a `users` list to each **Volume** that has neither, which only the shared token could reach, naming the people and `svc:` accounts that use it, as a **Volume** without one is open to no one. After deploying, delete the old secret with `npx wrangler secret delete FLAREFS_TOKEN --config wrangler.production.jsonc`: until then, the Worker logs a warning that it's set.
- **To v0.9.0:** the client has two breaking changes, so tell your users what to do before each upgrades theirs. Nothing in the Worker's config has to change.
  - **`http://` server addresses are refused,** except on the same machine, with exit status 78. Change them to `https://` in scripts, systemd units and `config.json`, then run `flarefs login` with the new address. A credential that was used over `http://` could have been read, so remove the old sign-in with `flarefs logout`, and revoke its **Grant** (Access and offboarding, above) or replace the **Service account**'s key (Service accounts, above).
  - **Mounts with a `--cache-dir` of their own, and an ordinary sign-in,** become the machine's one **Device**. Before upgrading, save and unmount them cleanly, as unsaved changes left in that folder can't be opened afterwards. Then run `flarefs login`. Mounts with the default cache folder or a service key carry on as before.
  - **`--cache-dir` is only for `mount` now.** Take it out of any script that gives it to `login`, `history` or `restore`, which refuse it.
  - **Check your Device settings** if you gave such a mount a set of its own: it no longer applies, and the mount takes the machine's set, or else the **Volume**'s (Device settings, above).
  - **The web app can change files now.** Everyone on a **Volume**'s `users` list can upload, rename, move and delete there, where before they could only download.
  - **Optional:** to get traces as well as logs, copy the `observability` block from `wrangler.production.example.jsonc` (Logs and traces, above, which says what they hold and cost).
- **To v0.11.0:** nothing in the Worker's config has to change. Upgrade the client on every Linux machine that mounts a **Volume** soon, as v0.9.0 and v0.10.0 can damage files there.
  - **You can't go back to an older release.** Each **Volume**'s database is upgraded the first time it's used after the deploy, and an older Worker then refuses to open it. Take a **Backup** first (Backups, above), which can be restored into a new **Volume** (Bringing a whole Volume back, above).
  - **On Linux, v0.9.0 and v0.10.0 can damage a file that's appended to within about a second of being saved,** on the machine that saved it (#726). It's rare, and gives no error. The appended data overwrites part of the file, often its start, instead of going on the end, and every machine gets the result. Windows clients aren't affected. The fix is in the client, so upgrade it and restart the machine's mounts: deploying the Worker doesn't fix it. Upgrading doesn't repair a file that's already damaged, but the version from before the append may still be in its history ([using.md](using.md)).
  - **History shows who changed each file.** From the deploy on, it records the email or **Service account** that saved each version and deleted each file or folder, and everyone on the **Volume**'s `users` list can see them. Tell your users before you deploy. Earlier versions and deletes show who as unknown. Who changed what stays after they leave (Access and offboarding, above).
  - **A mount stays up when its sign-in ends,** **Signed out**, where it used to unmount and exit. It refuses every call until someone runs `flarefs login` on that machine, and then goes on by itself. Change any script or monitoring that relies on the mount exiting. A mount with a **Service account**'s key still exits.
  - **`flarefs history --deleted` lists folders too.** With `--json`, a folder has no `generation` or `size`, and each line's `kind` says which it is. Check any script that reads it.
  - **Optional:** to give people or **Service accounts** read-only access, deploy with the config as it is, then add `viewers` in another deploy at least an hour later (Editors and Viewers, above). A **Volume**'s object can run the old release for some minutes after a deploy, and would let a newly added Viewer change files.
  - **Optional:** to let agents read PDF, Word, Excel and OpenDocument text files through the MCP server, add the `ai` block ([deploying.md](deploying.md#12-optional-agents-read-documents), which says what's then sent to Workers AI).
- **To v0.11.1:** add the `limits` line below to the Worker's config.
  - **You can't go back to v0.11.0 afterwards.** Each **Volume**'s database is upgraded, and older releases can't open it. Back up first if you want a way back (Backups, above).
  - **Finish every Rollback before you deploy,** and begin none until the deploy has settled, as a **Volume**'s object can run the old release for some minutes after it. The marker a **Rollback** leaves is signed from this release on, and one from before it that hasn't been finished isn't accepted. If you rolled a **Volume** back lately, look in the logs for `rolled back a Volume`, or `gave a rolled back Volume its new Incarnation`, after its last `rolling back a Volume`. If neither is there, or the logs don't go back that far and the route never confirmed it, mount the **Volume** or open it in the web app, which finishes the **Rollback**, and look again. Otherwise the **Volume** stays shut after the upgrade (A Volume kept shut by its Rollback's marker, above).
  - **Large files download whole from the web app.** Before you deploy, add this to `wrangler.production.jsonc`, beside `main`, as in `wrangler.production.example.jsonc`:

    ```jsonc
    "limits": { "cpu_ms": 300000, "subrequests": 1000000 },
    ```

    It raises what one request may use, and is for Workers Paid only. Without it everything else works, but a web download stops partway after about 10,000 chunks, at Cloudflare's default limit on calls a request. That's about 2.4 GiB at the average of 256 KiB a chunk, and less for a file with smaller ones. On the Free plan leave it out, as Cloudflare is expected to refuse the deploy with it: large downloads don't work there.

    A file over about 65 GiB may still stop partway ([#1020](https://github.com/andrewheberle/flarefs/issues/1020)), as Cloudflare allows a request at most 5 minutes of CPU time. That's an estimate from a 5 GB download, and it's less for a file with smaller chunks. Copy a file that large from a mount instead.

    A web download may fail for some minutes after the deploy, while a **Volume**'s object still runs the old release. Try it again.
  - **More names are reserved, as Windows reserves them for devices:** `COM¹`, `COM²`, `COM³`, `LPT¹`, `LPT²`, `LPT³`, `CONIN$` and `CONOUT$`, in upper or lower case, with or without an extension (ADR 0011). A file or folder that already has one can't be opened, renamed or deleted after the upgrade, and nor can anything inside such a folder. So rename it before you deploy, and ask the people who use the **Volume** not to make another. This finds them on a Linux mount, here at `~/flarefs`, with GNU `find`. Run it again just before you deploy, in case someone has:

    ```sh
    find ~/flarefs/ -regextype posix-extended -iregex '.*/((COM|LPT)(¹|²|³)|CON(I|ı)N\$|CONOUT\$)[^[:alnum:]./]*(\.[^/]*)?'
    ```

    It can also list a name that's still allowed, such as `COM¹_.txt`, which can stay as it is.

    A deleted file or folder can't be restored after the upgrade to a path that holds such a name, so restore and rename any you still need before it. Restoring a **Backup** into a **Volume** skips files at such a path, and lists them.
  - **A computer can't connect if its name holds a control character, a line or paragraph separator, or a character that changes the direction of text.** That's rare. Rename the computer before you deploy.
  - **A client that last mounted a Volume with v0.1.0** has to mount it once with v0.11.0 before it's upgraded to v0.11.1, with the same `--cache-dir`, to have any unsaved changes left there recovered. Later clients don't open what v0.1.0 left. They keep it where it is, and log a warning that a **Working copy** can't be read ([using.md](using.md#troubleshooting)).
  - **The client warns of a key file that everyone on its machine can read,** for `--service-key-file`, `--master-key-file` and `flarefs repair --admin-token-file`. It still uses the file, so nothing stops working. The warning says how to fix it, and so does [using.md](using.md#scripts-ci-and-servers-a-service-key).
- **To v0.11.2:** you can't go back to v0.11.1 afterwards. Each **Volume**'s database is upgraded the first time it's used after the deploy, and older releases can't open it. Back up first if you want a way back (Backups, above).
- **Any version:** a deployment made before the bucket lock was documented adds it as in deploying.md step 2.
