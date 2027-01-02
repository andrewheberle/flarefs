# Unattended callers use service accounts the operator issues

Status: built, replaced in part by ADR 0053. Decided 13 December 2026.

ADR 0034 signs every person in through the Worker's OAuth server, and the clients' shared token goes in #338. That leaves no way in for callers with no person to sign in: `flarefs backup` on a schedule (ADR 0028), CI jobs and scripts that mount a **Volume**, and agents that can't complete a browser sign-in. ADR 0028 gave backups a token of their own, a Worker secret, to become a role once identity existed. So the operator issues **Service accounts**, each with a key, and backups use one too (#340).

- **Issued through the admin routes.**
  - `/v1/admin/service-accounts`, behind the admin token, issues an account, lists accounts, issues a new key on one, and revokes one or one of its keys. Nothing needs a redeploy or `wrangler secret put`.
  - Each issue, new key and revocation writes one structured line to the Worker's logs. Nothing records when a key was last used, as that would cost a KV write per use.
- **A key is a long-lived, opaque bearer token.**
  - It starts `flarefs_sa_`, so secret scanners can recognise it, then names its account's **Device**, as `flarefs_sa_<Device ID>_<secret>`, so a client needs only the key. It's shown once, when it's issued. KV keeps only its hash, beside the OAuth server's tokens.
  - The Worker checks it as it checks an OAuth token: KV reads of the key and its account, cached in the isolate for up to 60 seconds, except when it opens a **Session**. Reading the account means revoking it stops every key it holds, even one issued at the same time.
  - The OAuth library has no `client_credentials` grant, and a key held in a CI secret can't follow a refresh token as it rotates. A static key suits both.
- **Named apart from people.** An account is the **Principal** `svc:<name>`, which can't be mistaken for an email. A **Volume**'s `users` list names it as it is, and the list's wildcard for everyone who signs in doesn't include it, so a new account reaches only the **Volumes** that name it.
- *To be amended by ADR 0054, not built yet (#1082, #1085):* accounts, and the lists that name them, will be kept in the **Deployment store**, so putting one on a **Volume** won't need a deploy. Keys will stay in KV.
- **Scopes say what a key reaches.** An account holds one or more of:
  - `client`: `/v1`, as a native client, mounting the **Volumes** that list it;
  - `mcp`: `/mcp` (ADR 0035), read-only, as an MCP client;
  - `backup`: the export and chunks a **Backup** reads (ADR 0028), and nothing else. It's always an account's only scope, so a backup key stays read-only.

  A scope says what a key reaches, and ADR 0053's roles say whether its account may change a **Volume**: one on `viewers` only reads. There's no scope for restoring. A restore into a new **Volume** stays an operator command behind the admin token (ADR 0028). Restoring single files into an existing one saves them through an ordinary **Session**, so it takes a person's sign-in or a key with the `client` scope.
- **One Device for each account.** An account gets a **Device** ID when it's issued, and its `Hello` must name it, as `flarefs login`'s tokens do. A CI runner that starts afresh each run then reuses the account's cache key (ADR 0024) instead of writing a new one in each **Volume** on every run, so rows written grow with accounts, not runs.
- **Every key expires,** at a time set when it's issued, at most a year away and a year by default. An account holds at most two live keys. Renewing it issues a new key with the same name and **Device**, so the operator swaps the secret where it's used, then revokes the old key, with no gap.
- **Revoked as a Grant is.** Revoking a key or an account has each **Volume**'s object record it and close the **Sessions** it opened, then deletes it from KV, as ADR 0034 does for **Grants**.
- **The client takes a key from its environment.** A mount and `flarefs backup` read it from `FLAREFS_SERVICE_KEY` or a file named by `--service-key-file`, and the key names its **Device**. `flarefs login` and the per-user config file never hold one, so a person's sign-in and a robot's key stay apart.

## Considered options

- **Accounts listed in the Worker's config,** with a secret each. Each change would need a redeploy or `wrangler secret put`, and revocation wouldn't close open **Sessions**.
- **A `client_credentials` grant written in front of the OAuth library,** trading a secret for hour-long access tokens. It's hand-written token code, which ADR 0034 avoided, for no gain over a key checked the same way.
- **A Grant issued by the operator, with a refresh token.** Refresh tokens rotate, so one stored as a CI secret goes stale after its first use.
- **Keeping ADR 0028's backup token as a secret of its own.** A second kind of credential, with no expiry, no list and no revocation short of a new secret.
- **Accepting any Device ID.** Each fresh CI runner would write a new cache key row in each **Volume** it opens, without end.
- **Keys that never expire.** A forgotten key would work for as long as the deployment.
- **Recording when each key was last used.** A KV write per use, or per minute in each isolate, growing with traffic. The Worker's logs already show use.

## Consequences

- **ADR 0028's backup token becomes a `backup` service account,** and #222 is built that way.
- **ADR 0034's shared token goes only after this is built,** so automation has a way in when #338 removes it.
- **ADR 0035's MCP server also takes keys with the `mcp` scope.** A tool call's **Session** isn't a **Device**, so its Hello names none and it adds no cache key row, but it carries the account's **Device**, so revoking the key or the account closes and refuses it.
- **Cost:** a few KV writes a month for issuing, renewing and revoking, and two reads a minute in each isolate while a key is in use, a few thousand a month for a daily **Backup** and a handful of CI runs a day. Each account adds one cache key row in each **Volume** it opens. Agents cost what ADR 0035 already counts. All of it is far inside the included amounts.
- **Built in #340:** the server's accounts and the `client` scope, the client's key, and the `mcp` scope after #337.
