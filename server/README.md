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

Chunks are encrypted at rest (ADR 0023). The **Volume**'s object seals each chunk with AES-256-GCM before it puts it to R2, under a key derived from the **Volume**'s key, and names it `vol/<volume ID>/c/<HMAC of its SHA-256>`. The Worker opens chunks as it serves them, with the **Volume**'s key, which it asks the object for once an isolate. The edge cache holds them sealed. Chunks stored before ADR 0023 stay in plaintext under `vol/<volume ID>/c/<sha256>`, and still download, until migration seals them (#190).

The Worker also serves the web app (`../web`) from `../web/dist` through Workers Static Assets, but only on the web hostname, and the web routes are off until `FLAREFS_WEB` is set (see "Web access" below). `../web/README.md` runs the app locally, with a stand-in for Cloudflare Access.

## Deploy

Deploys are made by hand for now: deploy each release from its tag (`git switch --detach v<version>`). A CI deploy on release tags is #204. Real account config, meaning the **Volume** list, the domain, the bucket name and the Secrets Store's ID, stays out of git in `wrangler.production.jsonc`, which is git-ignored. The token is a Worker secret, and the master key a Secrets Store secret. Run these from `server/`, logged in with `npx wrangler login`:

1. Create the chunk bucket near the **Volumes**' users, with a location hint (`oc` for Oceania): `npx wrangler r2 bucket create <bucket> --location oc`.
2. Copy `wrangler.production.example.jsonc` to `wrangler.production.jsonc`. Set the bucket name, the custom domain and the **Volumes**. The domain must be in a zone on the same account. The Worker is served only from the custom domain: `*.workers.dev` and preview URLs are turned off.
3. Make the master key, and keep a copy outside Cloudflare, such as in a password manager. **Losing it loses every Volume's content**, and only the copy recovers it. Then put it in the Secrets Store:
   - Make it into a file kept outside the repository: `openssl rand -base64 32 | tr -d '\n' > <master key file>`.
   - Find the account's store with `npx wrangler secrets-store store list --remote`. An account has at most one, so create it only if there's none: `npx wrangler secrets-store store create <name> --remote`.
   - Create the secret: `npx wrangler secrets-store secret create <store ID> --name flarefs-master-key-1 --scopes workers --remote`, and paste the file's line at its prompt. `--value` would leave the key in the shell's history.
   - Set the store's ID and the secret's name in `secrets_store_secrets` in `wrangler.production.jsonc`.
   - Never edit the secret's value: **Volume** keys wrapped by the old value would no longer open. Rotating the master key adds a new secret instead (#189).
4. Deploy: `npx wrangler deploy --config wrangler.production.jsonc`. Check the bindings it lists, or run it with `--dry-run` first.
5. Set the token, at least 32 characters, from a file kept outside the repository: `openssl rand -hex 32 | tr -d '\n' > <token file>`, then `cat <token file> | npx wrangler secret put FLAREFS_TOKEN --config wrangler.production.jsonc`. Wrangler fails to read the secret from a `<` redirect, so pipe it in. Clients take the same file with `--token-file`.
6. Make each new **Volume**'s first request from near its users. Its object is created where that request comes from (ADR 0003): a mount, or a chunk `PUT`, which records the chunk in the **Volume**'s object.

A new custom domain answers within a minute or two. A machine that looked the name up before the deploy may have the miss cached for up to the zone's negative TTL (30 minutes on Cloudflare's default), and until then `curl --resolve <domain>:443:<address>` reaches it.

To deploy a new version, repeat step 4, after updating `wrangler.production.jsonc` with any change to `wrangler.jsonc` besides the account config. Build the web app first (`npm ci && npm run build` in `../web`), from the same tag, as the deploy uploads `../web/dist`; without a build it uploads no app. A deployment from before chunks were encrypted needs step 3 done before it deploys a version that encrypts them: without the master key bound, every chunk upload and download fails with 503.

## Web access

Browsers use a file manager on a hostname of its own, signed in through Cloudflare Access (ADRs 0025 and 0026). It's read-only for now: a start page of the user's **Volumes**, folders that update as other **Sessions** change them, and downloads. Native clients keep the bearer token on the existing hostname, which stays outside Access.

On the web hostname, the Worker checks the Access JWT on every request: its signature against the team's published keys, its audience, issuer and expiry. It reads it from the `Cf-Access-Jwt-Assertion` header, or else the `CF_Authorization` cookie, which carries the same token, so a request that reaches the Worker without the header, such as a WebSocket upgrade, still works. The JWT's email names the user. Each **Volume** is on the web only for the emails in its `web` list, or for everyone Access lets in if the list holds `"*"`; a **Volume** without a list isn't on the web at all. A WebSocket upgrade, or any request other than `GET` or `HEAD`, must come with the web hostname as its `Origin`. The web hostname serves:

- `GET /api/volumes`: the signed-in email and the **Volumes** it may use;
- `/v1/volumes/<volume ID>/session`: a **Session**, as for native clients, with the email as its principal;
- `GET /v1/volumes/<volume ID>/files/<file ID>`: a file's current **Generation**, with `Range` and an `ETag`, never cached, and as an attachment unless it's a PDF, a raster image, audio, video or plain text;
- everything else: the app.

To turn it on for a deploy:

1. Choose a hostname in a zone on the same account, such as `flarefs-web.example.com`, and add it to `routes` in `wrangler.production.jsonc` as a second custom domain, as the example shows.
2. In the Zero Trust dashboard, add a self-hosted Access application covering the whole hostname, with a policy for who may sign in and any identity provider, such as Entra ID or a one-time PIN. Copy its Application Audience (AUD) tag. The team domain is `https://<team>.cloudflareaccess.com`, under the Zero Trust settings.
3. Set `FLAREFS_WEB` in `wrangler.production.jsonc` to `{ "hostname": "<hostname>", "teamDomain": "https://<team>.cloudflareaccess.com", "audience": "<AUD tag>" }`, and give each **Volume** to put on the web a `web` list of emails, or `["*"]`. Add the `assets` block from the example too.
4. Build the app (`npm ci && npm run build` in `../web`) and deploy as in step 4 above.

The Access application must cover the web hostname before the deploy that sets `FLAREFS_WEB`: until then, the Worker refuses every request there, as none carries a JWT.

## Scripts

| Script | What it does |
|---|---|
| `npm run lint` | `tsc`, ESLint and `buf lint` |
| `npm test` | vitest on workerd, with real SQLite |
| `npm run build` | bundles the Worker into `dist/` without deploying |
| `npm run generate` | regenerates `src/gen`, the client's `../client/internal/gen` and the web app's `../web/src/gen` from `../proto` (needs Go too); commit the result |
| `npm run dev` | runs the Worker locally |
