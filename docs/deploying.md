# Deploying FlareFS

This guide sets up a FlareFS server on your own Cloudflare account, from nothing to a mounted **Volume**: a Worker on a custom domain, one Durable Object per **Volume**, file content in an R2 bucket, and users signing in through your identity provider. Terms in bold are in the repo's [GLOSSARY.md](../GLOSSARY.md). Once it runs, [operating.md](operating.md) covers new releases, adding **Volumes**, access, and rotating the master key.

Deploys are made by hand from a release tag. This repo's CI doesn't deploy the Worker (#204), and a guide to deploying it from a private repo of your own is planned (#677).

## Before you start

You need:

- A Cloudflare account on the **Workers Paid** plan. The Free plan's 100,000 Durable Object requests a day are enough to try FlareFS, not to run an office on it, and past them the web app answers 429. On Free, also delete the `limits` line from the config in step 6, as Cloudflare is expected to refuse the deploy with it. Large files can't be downloaded from the web app there: a download stops partway, at about 250 MiB or sooner.
- R2 turned on for the account, which takes a payment method even within its free tier.
- A zone on the same account for the server's hostname, such as `flarefs.example.com`, with no DNS record of that name yet. The web app, if you want it, takes a second hostname in a zone on the account.
- An OpenID Connect identity provider you administer, such as Entra ID, Google or Cloudflare Access. Users sign in through it (ADR 0034).
- Node 26.3 or a later 26, with the npm it comes with (11.16 or later), git, `openssl` and `curl`, on Linux, macOS or WSL.

FlareFS keeps its master key in the Secrets Store, which Cloudflare still calls an open beta. It uses one of the account's 100 secrets, or two while a rotation runs.

## 1. Get the release and set the variables

Check out the release you're deploying, install the server's packages, and sign wrangler in to the account:

```sh
git clone https://github.com/andrewheberle/flarefs.git
cd flarefs
git switch --detach v<version>
cd server
npm ci
npx wrangler login
```

Every later command runs from `server/`, and takes these variables. Set them in the shell you deploy from, and again in any new one:

```sh
API_HOST=flarefs.example.com        # the server's hostname, which clients use
BUCKET=flarefs-chunks               # the R2 bucket for file content
SECRETS_DIR=~/flarefs-secrets       # outside the repository, for the key and token files
umask 077 && mkdir -p "$SECRETS_DIR"
```

The files in `$SECRETS_DIR` are the deployment's secrets. Keep them only where the operator works, and back up the master key (step 4) somewhere outside Cloudflare.

## 2. Create the chunk bucket

Create the bucket near the **Volumes**' users, with a location hint (`oc` for Oceania; the others are `wnam`, `enam`, `weur`, `eeur` and `apac`). The hint counts only when the bucket is first made.

```sh
npx wrangler r2 bucket create "$BUCKET" --location oc
```

Then lock each chunk for 7 days after it's written, so that no one can delete it, or empty the bucket, before a **Backup** has it (ADR 0030):

```sh
npx wrangler r2 bucket lock add "$BUCKET" chunks-7-days vol/ --retention-days 7
```

Keep the retention under 31 days, or garbage collection can't delete what it should. If anything else needs S3 access to the bucket, give it an API token scoped to this bucket alone.

## 3. Create the KV namespace

The OAuth server keeps its clients, **Grants** and tokens in Workers KV, the tokens only as hashes:

```sh
npx wrangler kv namespace create flarefs-oauth
```

Note the `id` it prints, for step 6.

## 4. Make the master key

The master key wraps each **Volume**'s own key, which encrypts its chunks (ADR 0023).

> **Losing the master key loses every Volume's content.** Keep a copy outside Cloudflare, such as in a password manager. Only that copy recovers it.

Make the key into a file:

```sh
openssl rand -base64 32 | tr -d '\n' > "$SECRETS_DIR/master-key-1"
```

Find the account's Secrets Store. An account has at most one, so create it only if the list is empty:

```sh
npx wrangler secrets-store store list --remote
npx wrangler secrets-store store create flarefs --remote    # only if there's none
```

Note the store's ID, then create the secret and paste the file's one line at its prompt. Don't use `--value`, which would leave the key in the shell's history.

```sh
cat "$SECRETS_DIR/master-key-1"; echo
npx wrangler secrets-store secret create <store ID> --name flarefs-master-key-1 --scopes workers --remote
```

Never edit the secret's value later: the **Volume** keys the old value wraps would no longer open. A new master key is a new secret, as [operating.md](operating.md#rotating-the-master-key) describes.

## 5. Register the Worker at your identity provider

Register the Worker as a web application at the provider, with:

- the redirect URI `https://<API_HOST>/oauth/callback`, with your hostname in place of `<API_HOST>`;
- the `openid` and `email` scopes. The Worker also asks for a refresh token (`offline_access`, or Google's `access_type=offline`), so that it can check with the provider each hour that a user still has access.

Note the provider's issuer, the client ID and the client secret, and put the secret in a file:

```sh
read -rs -p 'Client secret: ' secret && printf '%s' "$secret" > "$SECRETS_DIR/oidc-client-secret"; unset secret; echo
```

> **The provider's email field must be one its admins control, not its users.** The Worker trusts the ID token's `email`, so whoever can set an email there can sign in as that person.

For the common providers:

- **Entra ID:** an app registration for "Accounts in this organizational directory only", with a Web redirect URI and a client secret. The issuer is `https://login.microsoftonline.com/<tenant ID>/v2.0`. Add the optional `email` claim to the ID token, and make sure your admins set every user's email. The `common`, `organizations` and `consumers` issuers are refused.
- **Google:** an OAuth client of type "Web application". The issuer is `https://accounts.google.com`.
- **Cloudflare Access:** a SaaS application using OIDC, with the redirect URI above. Its issuer is shown there. Each person who signs in takes an Access seat.

## 6. Write the config

The account's config stays out of git, in `wrangler.production.jsonc`, which is git-ignored. Start from the example:

```sh
cp wrangler.production.example.jsonc wrangler.production.jsonc
```

Then fill in, as its comments point out:

- `r2_buckets`: the bucket from step 2.
- `kv_namespaces`: the namespace's ID from step 3.
- `secrets_store_secrets`: the store's ID from step 4. The secret's name is already `flarefs-master-key-1`.
- `routes`: `API_HOST` as the first custom domain. The Worker is served only there: `*.workers.dev` and preview URLs stay off.
- `FLAREFS_VOLUMES`: each **Volume**, with:
  - `id`: 1-63 lower-case letters, digits or dashes. Clients mount it by this ID, and it can't change later.
  - `label`: the name users see, up to 32 characters.
  - `users`: the emails that may use it, or `["*"]` for everyone who signs in, and any **Service accounts**, as `svc:<name>`, which `"*"` doesn't include ([operating.md](operating.md#service-accounts)). They can read and change everything. A **Volume** without `users` or `viewers` is used by no one who signs in.
  - `viewers` (optional): those who may only read, with entries of the same form ([operating.md](operating.md#editors-and-viewers)).
  - `size` (optional): the **Volume size**, which caps its **Used space**, the total size of its live files (ADR 0037). Give it in bytes, or with a KiB, MiB, GiB or TiB suffix, such as `"500 GiB"`. Without one, only its database limits what the **Volume** holds ([operating.md](operating.md#how-much-a-volume-holds)). Changing it is a deploy, and each **Session** gets the new size when it next connects. A size below what's used is accepted: the **Volume** is then full until users free space, but files can still shrink and be deleted.
- `FLAREFS_OIDC`: `origin` is `https://` and `API_HOST`, and `provider` takes the issuer and client ID from step 5.

The web app is optional and comes last (step 11). Until then, delete the parts the example marks as the web app's: the second route, `FLAREFS_WEB` and the `assets` block.

On the Free plan, delete `limits` (Before you start, above). Leave everything else as the example has it. It matches the release's `wrangler.jsonc`.

## 7. Set the secrets

Set the Worker's secrets before its first deploy, so that the deploy comes up working. Each is read from its file, through a pipe because wrangler can't read a secret from a `<` redirect.

```sh
openssl rand -hex 32 | tr -d '\n' > "$SECRETS_DIR/admin-token"
cat "$SECRETS_DIR/admin-token" | npx wrangler secret put FLAREFS_ADMIN_TOKEN --config wrangler.production.jsonc
cat "$SECRETS_DIR/oidc-client-secret" | npx wrangler secret put FLAREFS_OIDC_CLIENT_SECRET --config wrangler.production.jsonc
openssl rand -hex 32 | tr -d '\n' > "$SECRETS_DIR/chunk-pass-key"
cat "$SECRETS_DIR/chunk-pass-key" | npx wrangler secret put FLAREFS_CHUNK_PASS_KEY --config wrangler.production.jsonc
```

The first `secret put` finds no Worker yet, and asks to create one: answer yes. It makes an empty Worker with no routes, which step 8 replaces.

The admin token opens the operator's routes (ADR 0027), which answer 404 without it. Clients' tokens and keys can't reach them.

`FLAREFS_CHUNK_PASS_KEY` is optional, and must be at least 32 characters if set. It signs the **Chunk passes** that let a mount's chunk requests skip checking its sign-in in KV, which from far off can add about 300 ms to the first save or read after a pause (ADR 0046). Only clients that send passes gain from it: those released with it, or since. Without it, chunk requests are checked as before. A new value, put the same way, can replace it at any time: a client sending passes has its chunk requests checked the old way until its sign-in next renews, within the hour.

## 8. Deploy

Check the bindings wrangler lists, then deploy:

```sh
npx wrangler deploy --config wrangler.production.jsonc --dry-run
npx wrangler deploy --config wrangler.production.jsonc
```

A new custom domain answers within a minute or two. A machine that looked the name up before the deploy may have the miss cached for up to the zone's negative TTL (30 minutes on Cloudflare's default). Until then, `curl --resolve "$API_HOST:443:<address>"` reaches it.

## 9. Check it works

```sh
# Signing in is on: this names your provider's issuer.
curl "https://$API_HOST/v1/login"
# A request without a sign-in is refused: this prints 401.
curl -o /dev/null -w '%{http_code}\n' "https://$API_HOST/v1/"
# The admin token works: each Volume shows "none" until its first chunk.
curl -X POST -H "Authorization: Bearer $(cat "$SECRETS_DIR/admin-token")" "https://$API_HOST/v1/admin/master-keys"
```

To watch the Worker's logs while you try things, run `npx wrangler tail --config wrangler.production.jsonc`. The example config also keeps the logs, and traces of a tenth of the requests, for seven days: [operating.md](operating.md#logs-and-traces) says where to find them, what they hold, and when to trace more.

## 10. Make the first mount from near the users

A **Volume**'s Durable Object is created where its first request comes from, and stays there (ADR 0003). So make each new **Volume**'s first mount from near its users, or give it a `locationHint`, such as `"oc"`, in `FLAREFS_VOLUMES` before its first request.

Install the client (the repo's [README.md](../README.md#installing)), then sign in and mount, as [using.md](using.md) describes:

```sh
flarefs login https://<API_HOST>
flarefs mount <volume ID> <mountpoint>
```

Save a file on the mount, then run the master key report from step 9 again. The **Volume** now shows `current`, which means its key was made and wrapped by the master key.

## 11. Optional: the web app

Browsers can use a file manager on a hostname of its own, signed in through the same provider (ADRs 0025 and 0026). It needs no more at the provider.

1. Choose the hostname, in a zone on the same account: `WEB_HOST=flarefs-web.example.com`.
2. In `wrangler.production.jsonc`, add back the web app's parts from the example: `WEB_HOST` as the second route, `FLAREFS_WEB` as `{ "hostname": "<WEB_HOST>" }`, and the `assets` block. Each **Volume** is on the web for everyone on its lists: those on `users` can upload, rename, move and delete there as well as download, and those on `viewers` only download.
3. Build the app from the same tag, then deploy:
   ```sh
   (cd ../web && npm ci && npm run build)
   npx wrangler deploy --config wrangler.production.jsonc
   ```
4. Open `https://<WEB_HOST>` and sign in. The start page lists the **Volumes** your email may use.

Once a browser has opened the web app over HTTPS, it uses only HTTPS for the web hostname, and for `API_HOST` once it has signed in there, for a year after the last visit. The Worker sends `Strict-Transport-Security` for those hostnames alone, so the zone needs no setting for it, and its other hostnames aren't affected.

The web hostname refuses every request while `FLAREFS_WEB` is set without `FLAREFS_OIDC`.

## 12. Optional: agents read documents

The MCP server's `read_file` and `read_generation` can return the text of PDF, Word (`.docx`), Excel (`.xlsx`, `.xlsm`) and OpenDocument text (`.odt`) files, converted to Markdown by Workers AI's `toMarkdown` (ADR 0035). It's off until the Worker has an AI binding: without one, agents are told that this server doesn't read documents, and everything else reads as before.

**Documents then leave the Worker for Workers AI.** Each document an agent reads is sent whole to Workers AI on the same Cloudflare account, every time it's read, under a fixed name rather than its own. Cloudflare's [Workers AI data usage](https://developers.cloudflare.com/workers-ai/platform/data-usage/) page says it doesn't retain inputs or outputs after the request, doesn't use them to train models, and doesn't make them available to other customers. The text then goes to the agent's app, as any file it reads does. FlareFS stores none of it, and logs only each document's format, sizes and how long it took.

1. In `wrangler.production.jsonc`, add back the `ai` block from the example: `"ai": { "binding": "AI" }`.
2. Deploy:
   ```sh
   npx wrangler deploy --config wrangler.production.jsonc
   ```
3. Ask an agent to read a PDF or Word file on a **Volume**. The answer ends with a note that it was converted by Workers AI.

To turn it off, delete the block and deploy again. `wrangler.jsonc` leaves it out, so `wrangler dev` and the tests need no Cloudflare account.

Cloudflare says `toMarkdown` is free for most formats, and names only images as using paid models. FlareFS never sends it an image file, and in a test with real documents, some with pictures, no Neurons were used. If it ever charged, the first 10,000 Neurons a day are free, then $0.011 for 1,000 (README, "Estimated running cost").

## Troubleshooting

| What you see | What it means |
|---|---|
| `wrangler deploy` fails on the KV namespace or the Secrets Store | An ID in `wrangler.production.jsonc` is still the example's placeholder (step 6). |
| Every request answers 500, "Server misconfigured" | The config or a secret is wrong. `wrangler tail` shows a `refusing requests: bad configuration` line that names it, such as a missing `FLAREFS_OIDC_CLIENT_SECRET`, or a **Volume** that still gives a `web` list. |
| Only the web hostname answers 500 | `FLAREFS_WEB` is set without `FLAREFS_OIDC`. |
| The hostname doesn't resolve | Wait out the negative DNS cache, or use `curl --resolve` (step 8). |
| `/v1/admin/...` answers 404 | `FLAREFS_ADMIN_TOKEN` isn't set. |
| Saving a file fails, and the master key report says `error` with "isn't bound to a Secrets Store secret" or "must be 32 random bytes in base64" | The master key isn't bound, or isn't the key from step 4: check the store ID and the secret's name in `secrets_store_secrets`. |
| The provider refuses the sign-in with a redirect URI error | The registered URI must be exactly `https://<API_HOST>/oauth/callback`. |
| The sign-in is refused after the provider | The ID token says `email_verified: false`, has no email, or comes from an Entra `common`, `organizations` or `consumers` issuer (step 5). |
| Signed in, but a **Volume** isn't found | The email isn't in that **Volume**'s `users` or `viewers` list. Emails are compared in lower case. |
