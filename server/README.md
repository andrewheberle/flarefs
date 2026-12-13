# FlareFS server

The Worker and the **Volume** Durable Object (design review §6). Terms in bold are in the repo's `GLOSSARY.md`.

## Run it locally

Needs Node 26 (`.node-version`).

```sh
npm ci                     # also runs `wrangler types`
echo "FLAREFS_TOKEN=$(openssl rand -hex 32)" > .dev.vars
npx wrangler secrets-store secret list flarefs-dev | grep -q flarefs-master-key ||
  npx wrangler secrets-store secret create flarefs-dev --name flarefs-master-key \
    --value "$(openssl rand -base64 32)" --scopes workers
npm run dev                # wrangler dev, with SQLite on disk under .wrangler/
```

`.dev.vars` is git-ignored; the token must be at least 32 characters. The third command makes the master key that wraps each **Volume**'s key (ADR 0023) in the Secrets Store that wrangler emulates under `.wrangler/`, under the store and name `wrangler.jsonc` binds, unless there's one already. Without `--remote` it stays local. Creating it again would replace it, and the local **Volumes**' keys, wrapped by the old one, would no longer open: to start over with a new key, delete `.wrangler/state` too. Without it, uploads and downloads fail with 503. The tests seed their own key (`test/secrets.ts`), as do the client's integration tests and the web app's end-to-end tests, each in the state of the `wrangler dev` it starts. The **Volumes** served are listed in `FLAREFS_VOLUMES` in `wrangler.jsonc`. A client opens a **Session** with a WebSocket upgrade to `/v1/volumes/<volume ID>/session`, sending `Authorization: Bearer <token>`, then exchanges binary `flarefs.v1` messages from `../proto`. File content moves as chunks over plain HTTP, with the same token: `PUT` and `GET` `/v1/volumes/<volume ID>/chunks/<sha256>`, with the hash in lowercase hex and uploads of up to 1 MiB (ADR 0020). The Worker checks each upload, and the **Volume**'s object puts it to R2 and records it. Locally, chunks go to an emulated R2 bucket under `.wrangler/`.

Chunks are encrypted at rest (ADR 0023). The **Volume**'s object seals each chunk with AES-256-GCM before it puts it to R2, under a key derived from the **Volume**'s key, and names it `vol/<volume ID>/c/<HMAC of its SHA-256>`. The Worker opens chunks as it serves them, with the **Volume**'s key, which it asks the object for once an isolate. The edge cache holds them sealed. Chunks stored before ADR 0023 are in plaintext under `vol/<volume ID>/c/<sha256>`, and still download. A migration pass after each garbage collection run seals up to 100,000 of them under their keyed names, and logs a `chunk migration` line with how many it sealed and how many remain. Each plaintext object is kept 31 days after its chunk is sealed, for a point-in-time restore to before then, and a later pass deletes it.

Garbage collection runs once a day in each **Volume**'s object, in batches of alarms, and only while the object is awake (ADR 0022). Its mark finds which chunks nothing references, and since when. At the run's end it condemns them: they count as missing for a new reference until uploaded again. A chunk condemned for more than 30 days and a day's margin is deleted from R2, then its row. Counting from the condemnation, rather than from when the chunk lost its last reference, means a point-in-time restore never brings back a deleted chunk's row as live. A failed delete is tried again by the next run. At most once every 7 days, a run also lists the **Volume**'s chunk prefix in R2. It deletes objects without a row once they're more than 8 days old, past the bucket lock below. It also counts rows whose object is missing and objects of the wrong size, and logs each wrong-sized object as a `garbage collection listing` error. Each run also trims the `changes` log to 30 days. Each run logs a `garbage collection` line with its number, what the mark found, the chunks condemned, revived by uploads and deleted, the objects listed, deleted and kept, the missing and wrong-sized ones, the deletes that failed and the `changes` rows trimmed.

The Worker also serves the web app (`../web`) from `../web/dist` through Workers Static Assets, but only on the web hostname, and the web routes are off until `FLAREFS_WEB` is set (see "Web access" below). `../web/README.md` runs the app locally, with a stand-in identity provider.

## Deploy

Deploys are made by hand for now: deploy each release from its tag (`git switch --detach v<version>`). A CI deploy on release tags is #204. Real account config, meaning the **Volume** list, the domain, the bucket name and the Secrets Store's ID, stays out of git in `wrangler.production.jsonc`, which is git-ignored. The token is a Worker secret, and the master key a Secrets Store secret. Run these from `server/`, logged in with `npx wrangler login`:

1. Create the chunk bucket near the **Volumes**' users, with a location hint (`oc` for Oceania): `npx wrangler r2 bucket create <bucket> --location oc`.
   Then lock each chunk for 7 days after it's written, so that no one can delete it, or empty the bucket, before a **Backup** has it (ADR 0030): `npx wrangler r2 bucket lock add <bucket> --name chunks-7-days --prefix vol/ --retention-days 7`. Keep the retention under 31 days, or garbage collection can't delete. Give any S3 access to the bucket an API token scoped to it alone. An existing deployment adds the lock the same way.
2. Copy `wrangler.production.example.jsonc` to `wrangler.production.jsonc`. Set the bucket name, the custom domain and the **Volumes**. The domain must be in a zone on the same account. The Worker is served only from the custom domain: `*.workers.dev` and preview URLs are turned off.
3. Make the master key, and keep a copy outside Cloudflare, such as in a password manager. **Losing it loses every Volume's content**, and only the copy recovers it. Then put it in the Secrets Store:
   - Make it into a file kept outside the repository: `openssl rand -base64 32 | tr -d '\n' > <master key file>`.
   - Find the account's store with `npx wrangler secrets-store store list --remote`. An account has at most one, so create it only if there's none: `npx wrangler secrets-store store create <name> --remote`.
   - Create the secret: `npx wrangler secrets-store secret create <store ID> --name flarefs-master-key-1 --scopes workers --remote`, and paste the file's line at its prompt. `--value` would leave the key in the shell's history.
   - Set the store's ID and the secret's name in `secrets_store_secrets` in `wrangler.production.jsonc`.
   - Never edit the secret's value: **Volume** keys wrapped by the old value would no longer open. Rotating the master key adds a new secret instead (see "Rotating the master key" below).
4. Deploy: `npx wrangler deploy --config wrangler.production.jsonc`. Check the bindings it lists, or run it with `--dry-run` first.
5. Set the token, at least 32 characters, from a file kept outside the repository: `openssl rand -hex 32 | tr -d '\n' > <token file>`, then `cat <token file> | npx wrangler secret put FLAREFS_TOKEN --config wrangler.production.jsonc`. Wrangler fails to read the secret from a `<` redirect, so pipe it in. Clients take the same file with `--token-file`.
6. Set the admin token, for the operator's routes (ADR 0027), the same way: `openssl rand -hex 32 | tr -d '\n' > <admin token file>`, then `cat <admin token file> | npx wrangler secret put FLAREFS_ADMIN_TOKEN --config wrangler.production.jsonc`. It must differ from the clients' token, which can't reach those routes. Without it, they answer 404. Keep the file only where the operator works.
7. Make each new **Volume**'s first request from near its users. Its object is created where that request comes from (ADR 0003): a mount, or a chunk `PUT`, which records the chunk in the **Volume**'s object.

A new custom domain answers within a minute or two. A machine that looked the name up before the deploy may have the miss cached for up to the zone's negative TTL (30 minutes on Cloudflare's default), and until then `curl --resolve <domain>:443:<address>` reaches it.

To deploy a new version, repeat step 4, after updating `wrangler.production.jsonc` with any change to `wrangler.jsonc` besides the account config. Build the web app first (`npm ci && npm run build` in `../web`), from the same tag, as the deploy uploads `../web/dist`; without a build it uploads no app. A deployment from before chunks were encrypted needs step 3 done before it deploys a version that encrypts them: without the master key bound, every chunk upload and download fails with 503.

## Rotating the master key

Rotating the master key re-wraps each **Volume**'s key with a new master key. It never re-encrypts a chunk, so it takes one call per **Volume** however much they hold (ADR 0023). Each master key is a new secret: editing a secret's value would change it in every Worker at once, and strand the **Volume** keys the old value wraps. Run these from `server/`:

1. Make the new key, and keep a copy outside Cloudflare, as for the first: `openssl rand -base64 32 | tr -d '\n' > <new master key file>`.
2. Create it as a new secret, with the next number in its name, and paste the file's line at the prompt: `npx wrangler secrets-store secret create <store ID> --name flarefs-master-key-2 --scopes workers --remote`.
3. In `wrangler.production.jsonc`, bind the new secret as `FLAREFS_MASTER_KEY`, and the old one as `FLAREFS_MASTER_KEY_PREVIOUS`:
   ```jsonc
   "secrets_store_secrets": [
     { "binding": "FLAREFS_MASTER_KEY", "store_id": "<store ID>", "secret_name": "flarefs-master-key-2" },
     { "binding": "FLAREFS_MASTER_KEY_PREVIOUS", "store_id": "<store ID>", "secret_name": "flarefs-master-key-1" }
   ],
   ```
   Then deploy. A **Volume**'s object that finds its key wrapped by the previous master key re-wraps it with the current one the first time it needs it, and logs a line saying so. Clients notice nothing.
4. Finish the rotation for every **Volume**, including those nobody is using, with the master key report:
   ```sh
   curl -X POST -H "Authorization: Bearer $(cat <admin token file>)" https://<domain>/v1/admin/master-keys
   ```
   It wakes each **Volume** the Worker serves, which re-wraps its key if it needs to, and answers with each one's state:
   - `current`: wrapped by the current master key. `rewrappedFrom` names the old key if this call re-wrapped it.
   - `none`: the **Volume** has no key yet. Its first chunk will make one, under the current master key.
   - `error`: neither bound master key wraps it, or its object couldn't be reached. `master` is the ID of the master key that wraps it, or empty if the object couldn't be reached, and `error` says what went wrong. Nothing about it is changed.

   `remaining` counts the errors. Run it again until it's 0. A master key's ID is the first 8 bytes of an HMAC under it, in hex, so a `master` that matches neither bound key means a **Volume** was wrapped by an older key still. Bind that one as `FLAREFS_MASTER_KEY_PREVIOUS` and run the report again. An empty `master` says nothing about keys: run the report again once the object can be reached.
5. Once `remaining` is 0, remove the `FLAREFS_MASTER_KEY_PREVIOUS` binding and deploy. Then delete the old secret: find its ID with `npx wrangler secrets-store secret list <store ID> --remote`, and run `npx wrangler secrets-store secret delete <store ID> --secret-id <ID> --remote`. Keep its copy outside Cloudflare as long as any **Backup** taken before the rotation (ADR 0028) is kept, as those need it.

FlareFS uses one of the account's 100 secrets, or two during a rotation.

## Web access

Browsers use a file manager on a hostname of its own, signed in through the Worker's own OAuth server (ADRs 0025, 0026 and 0034; see "Signing in" below). It's read-only for now: a start page of the user's **Volumes**, folders that update as other **Sessions** change them, and downloads. Native clients keep the API hostname.

The Worker plays the web app's side of signing in: it's a first-party client of its own OAuth server, made the first time someone signs in, with no consent page. `/login` sends the browser to `/authorize` on the API hostname, then to the identity provider, and back to `/login/callback` on the web hostname, which exchanges the code for the **Grant**'s tokens. It keeps them in `__Host-` cookies, `HttpOnly`, `Secure` and `SameSite=Lax`, where the app's script can't read them: the access token for its hour, and the refresh token for 30 days, beside the client ID they were issued to. Requests that bring the same refresh token to one isolate share a single refresh, so a page's or two tabs' requests don't rotate it apart; ones that reach different isolates can still, which at worst sends the browser to sign in again at the next renewal. Their tokens are only for the web hostname, so they can't open a **Session** on the API hostname, nor a native client's on the web hostname. When the access token has gone, the next request that isn't a WebSocket upgrade renews both, asking the identity provider again as every refresh does, so the app asks for `/api/volumes` before each **Session** it opens. A sign-in the provider refuses to renew is signed out. `POST /logout` closes the **Sessions** the **Grant** opened, revokes it, and clears the cookies; the app's "Sign out" button posts it. Each sign-in in another browser is a **Grant** of its own, and the admin routes below list and revoke them like any other.

Each **Volume** is on the web only for the emails in its `users` list, or for everyone who signs in if the list holds `"*"`; a **Volume** without a list isn't on the web at all. A WebSocket upgrade, or any request other than `GET` or `HEAD`, must come with the web hostname as its `Origin`. The web hostname serves:

- `/login`, `/login/callback` and `POST /logout`: signing in and out;
- `GET /api/volumes`: the signed-in email and the **Volumes** it may use, or 401 if the browser isn't signed in;
- `/v1/volumes/<volume ID>/session`: a **Session**, as for native clients, with the email as its principal;
- `GET /v1/volumes/<volume ID>/files/<file ID>`: a file's current **Generation**, with `Range` and an `ETag`, never cached, and as an attachment unless it's a PDF, a raster image, audio, video or plain text. Without a sign-in, it sends the browser to sign in and back;
- everything else: the app, without a sign-in, as its files hold nothing of the user's and browsers fetch its manifest without cookies. The app sends a browser that isn't signed in to `/login`.

To turn it on for a deploy:

1. Turn signing in on, as "Signing in" below describes. The web app needs nothing more at the identity provider: it signs in through the Worker's own callback.
2. Choose a hostname in a zone on the same account, such as `flarefs-web.example.com`, and add it to `routes` in `wrangler.production.jsonc` as a second custom domain, as the example shows.
3. Set `FLAREFS_WEB` in `wrangler.production.jsonc` to `{ "hostname": "<hostname>" }`, and give each **Volume** to put on the web a `users` list of emails, or `["*"]`. Add the `assets` block from the example too. The web hostname's origin takes the scheme and port of `FLAREFS_OIDC`'s `origin`.
4. Build the app (`npm ci && npm run build` in `../web`) and deploy as in step 4 above.

The web hostname refuses every request while `FLAREFS_WEB` is set without `FLAREFS_OIDC`, though native clients carry on, so turn signing in on first. A deployment that used Cloudflare Access for the web hostname (ADR 0026) can remove its Access application once this is deployed, and drop `teamDomain` and `audience` from `FLAREFS_WEB`, which are now ignored.

## Signing in

Users sign in through the Worker's own OAuth server, which takes who they are from one identity provider the deployment names (ADR 0034). Native clients (#335), the web app (see "Web access" above) and MCP clients (ADR 0035) use its tokens; until #338, native clients may still send the shared token instead. Signing in is off until `FLAREFS_OIDC` is set.

- **The provider.** Any OpenID Connect provider will do, such as Entra ID, Google, Okta, or Cloudflare Access acting as one. The Worker signs users in with the authorization code flow, PKCE and a nonce, and checks the ID token's signature, issuer, audience and expiry. The Principal is its `email`, in lower case. A token saying `email_verified: false` is refused; one without the claim is accepted, as Access's are. **The provider's email field must be one its admins control, not its users**: whoever can set an email there can sign in as that person. So Entra ID must be a single-tenant app, and its `common`, `organizations` and `consumers` issuers are refused.
- **Who may use a Volume.** Each **Volume**'s `users` list names the emails that may use it, or `"*"` for everyone who signs in, and applies to every client that signs in and to browsers. A **Volume** without one is used by no one who signs in; the shared token reaches every **Volume** until #338. `web` is the list's earlier name, read the same way, with a warning, until #338.
- **Tokens.** Access tokens last an hour, and refresh tokens 30 days, renewed while in use. The tokens, **Grants** and clients are kept in Workers KV, tokens only as hashes. The Worker trusts a token it has checked for up to a minute, so a revoked token can still fetch chunks that long, though it can't open a **Session**, which is always checked afresh. A **Session** ends when the token that opened it expires, and the client reconnects with a renewed one. **Each refresh asks the identity provider again**, with a refresh token the Worker asked it for at sign-in (`offline_access`, or Google's `access_type=offline`) and keeps encrypted in the **Grant**. Once the provider refuses it, as it does for a user who's been disabled or removed, the refresh fails, so their **Sessions** end within the hour. The **Grant** stays, as a refusal can also come from two refreshes racing, until it expires unused or is revoked here. While the provider can't answer, refreshes fail and are tried again. A provider that gives no refresh token isn't asked again, and its users keep access until their **Grants** expire unused, 30 days after their last refresh: with one, offboarding someone includes revoking their **Grants** here (below). Either way, take them off the **Volumes**' `users` lists.
- **Clients.** `flarefs login` reads `GET /v1/login` for the issuer, its client ID and the resource, then signs in with its **Device** ID, and its **Grant** works only on that **Device**. MCP clients register themselves, by dynamic client registration or a client ID metadata document, and see a consent page before signing in. Their tokens are only for `/mcp`, and can't open a **Session**.

The OAuth server serves `/authorize`, `/oauth/callback`, `/oauth/token`, `/oauth/register`, `/.well-known/oauth-authorization-server` and `/.well-known/oauth-protected-resource/v1` (and `/mcp`) on the API hostname.

To turn it on for a deploy:

1. Create the KV namespace: `npx wrangler kv namespace create flarefs-oauth`, and set its ID in `kv_namespaces` in `wrangler.production.jsonc`, as the example shows.
2. Register the Worker as a web application at the provider, with the redirect URI `https://<hostname>/oauth/callback`, and the `openid` and `email` scopes. Note its issuer, client ID and client secret. For example:
   - **Entra ID:** an app registration for "Accounts in this organizational directory only", with a Web redirect URI and a client secret. The issuer is `https://login.microsoftonline.com/<tenant ID>/v2.0`. Add the optional `email` claim to the ID token, and make sure every user's email is set by your admins.
   - **Google:** an OAuth client of type "Web application". The issuer is `https://accounts.google.com`.
   - **Cloudflare Access:** a SaaS application using OIDC, with the redirect URI above. Its issuer is shown there. Each person who signs in takes an Access seat.
3. Set the client secret: `npx wrangler secret put FLAREFS_OIDC_CLIENT_SECRET --config wrangler.production.jsonc`.
4. Set `FLAREFS_OIDC` in `wrangler.production.jsonc` to `{ "origin": "https://<hostname>", "provider": { "issuer": "<issuer>", "clientId": "<client ID>" } }`, give each **Volume** a `users` list, and deploy as in step 4 above.

The operator lists and revokes **Grants** with the admin token. Revoking one also closes the **Sessions** it opened, on every **Volume**, and each **Volume** refuses new **Sessions** with it from then on, even while KV, which is only eventually consistent, still shows its tokens:

```sh
# A Principal's Grants, or those made on a Device
curl -H "Authorization: Bearer $(cat <admin token file>)" "https://<hostname>/v1/admin/grants?principal=alice@example.com"
curl -H "Authorization: Bearer $(cat <admin token file>)" "https://<hostname>/v1/admin/grants?device=<device ID>"
# Revoke one Grant, all of a Principal's, or all made on a Device
curl -X DELETE -H "Authorization: Bearer $(cat <admin token file>)" "https://<hostname>/v1/admin/grants?principal=alice@example.com&grant=<grant ID>"
curl -X DELETE -H "Authorization: Bearer $(cat <admin token file>)" "https://<hostname>/v1/admin/grants?principal=alice@example.com"
curl -X DELETE -H "Authorization: Bearer $(cat <admin token file>)" "https://<hostname>/v1/admin/grants?device=<device ID>"
```

## Scripts

| Script | What it does |
|---|---|
| `npm run lint` | `tsc`, ESLint and `buf lint` |
| `npm test` | vitest on workerd, with real SQLite |
| `npm run build` | bundles the Worker into `dist/` without deploying |
| `npm run generate` | regenerates `src/gen`, the client's `../client/internal/gen` and the web app's `../web/src/gen` from `../proto` (needs Go too); commit the result |
| `npm run dev` | runs the Worker locally |
