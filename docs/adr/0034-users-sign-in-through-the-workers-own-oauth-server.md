# Users sign in through the Worker's own OAuth server, with one OIDC provider

Native clients share one bearer token, browsers sign in through Cloudflare Access (ADR 0026), and an MCP server (#275) needs an OAuth 2.1 server, as every remote MCP client signs in that way. Access could be that server, through its Managed OAuth, but it's free only up to 50 users, and then $7 a month for each user who has signed in. For an office of 60 that's $420 a month, against the README's $31 for everything else. So the Worker becomes its own OAuth server, and every client signs in through it, with identity coming from one OIDC provider the deployment names (#295).

- **No passwords in FlareFS.**
  - Each deployment names one OIDC provider and its issuer, such as Entra ID (single tenant), Google, Okta, or Access acting as an OIDC provider.
  - The Worker's `/authorize` signs the user in there, with PKCE and a nonce, and checks the ID token with `jose`.
- **The Worker is the OAuth server.**
  - It's built on `@cloudflare/workers-oauth-provider`, which supplies what MCP clients need: OAuth 2.1 with PKCE, discovery (RFC 8414 and RFC 9728), audience checks (RFC 8707), refresh tokens, revocation, dynamic client registration and client ID metadata documents.
  - Its tokens are opaque, stored as hashes in Workers KV, so checking one is a KV read. The Worker caches a checked token in the isolate for up to 60 seconds, except when it opens a **Session**, which outlives that minute and so always reads KV. *Amended by ADR 0046:* a native client's chunk requests carry a **Chunk pass** from their **Session** instead, checked without KV, and downloads may outlast a revocation by up to the token's hour.
  - A **Session** lasts no longer than its sign-in would. *Superseded by ADR 0041:* rather than ending when the token that opened it expires, at its first call or change after that, a **Session** renews its sign-in over its own WebSocket, and is answered only for that once its token has expired.
  - Access tokens last 1 hour and refresh tokens 30 days, rotated and renewed while in use. A revocation takes effect within the cache's 60 seconds whatever a token's lifetime, so a shorter one would only add KV writes.
- **Each refresh asks the provider again.**
  - At sign-in, the Worker also asks the provider for a refresh token (`offline_access`, or Google's `access_type=offline`), and keeps it encrypted in the **Grant**, never in the tokens it issues.
  - Each hourly refresh first uses it at the provider. A provider refuses it once the user is disabled or removed, as Entra ID and Google do. The refresh then fails with `access_denied`, so the client gets no new token, and its **Sessions** end when the last one expires: leaving the organization ends FlareFS access within the hour, with no step in FlareFS.
  - A refusal leaves the **Grant** in place, as it can also mean two refreshes of the same **Grant** raced, such as two mounts on one **Device**, and the provider rotated its token for the other. The client retries once, which then uses the rotated token, and signs in again if it's refused again. The **Grant** of someone really refused goes when it expires unused, or an operator revokes it.
  - *Amended by #528:* refreshes of one **Grant** on a **Device** take turns. The OAuth server accepts a **Grant**'s previous refresh token as well as its current one, and makes the token presented the previous one, so two processes refreshing with the same token both succeed, and the first one's new token is dead. If that's the one left stored, every process on the **Device** fails at its next refresh. So the client refreshes holding a lock for that server's sign-in in its credential store, from reading the stored sign-in to storing the refreshed one, which a login or logout for the server takes too, while other servers' sign-ins aren't held up, and a process that waited for the lock takes up the refreshed sign-in instead of refreshing again. A client from before #528 doesn't take the lock, so it can still race one that does.
  - If the provider can't answer within 10 seconds, the refresh fails with `temporarily_unavailable` and the **Grant** is kept, so the client tries again rather than signing in again.
  - A provider that gives no refresh token isn't asked again: its users keep access until their **Grants** expire unused, or are revoked, so offboarding includes revoking them.
- **A user is a verified email.**
  - The **Principal** is the ID token's `email`, in lower case, with `sub` recorded beside it.
  - A token with `email_verified: false` is refused. One without the claim is accepted, as Access leaves it out.
  - The config's issuer must match exactly, and Entra's multi-tenant issuers (`common`, `organizations`, `consumers`) are refused. In a multi-tenant Entra app, another tenant can set any email on its users ("nOAuth"). The provider's email field must be one its admins control, and the setup docs say so.
- **Each Volume lists who may use it, for every client.** ADR 0026's per-**Volume** list applies to native clients and MCP too, checked at `Hello`, and becomes `users`. A **Volume** without a list is used by no one. ADR 0053 adds a second list, `viewers`, for those who only read.
- **Clients, and what their tokens reach.**
  - `flarefs login` (ADR 0031) and the web app are pre-registered first-party clients. MCP clients register themselves.
  - Each token is for one resource: `/v1` for native clients, the web app's, or `/mcp`. An MCP token can't open a **Session** on `/v1`.
  - `flarefs login` uses the authorization code flow on a loopback address, and with no browser prints the URL and reads back the address the browser reached, as `gh` and `claude mcp login` do.
  - A third-party client gets a consent page naming it, remembered per **Principal** and client. The Worker's pages carry the brand from `docs/brand/`, inlined, with no scripts and no framing.
- **A Grant can be revoked.** Each sign-in is a **Grant**, tied to the **Principal** and the client, and for `flarefs login` to the **Device** ID, which the client claims and doesn't prove (ADR 0024). Admin routes list **Grants** and revoke one, a **Device**'s, or a **Principal**'s, closing the **Sessions** each revocation covers, as a WebSocket outlives its token. Each **Volume**'s object first records the revoked keys for two hours, past the life of their last tokens, and refuses a **Session** with one. KV is only eventually consistent, so it may still show a revoked token for a while, but the object's storage isn't.
- **The browser signs in the same way.** The web hostname is a client of the OAuth server and keeps the **Grant**'s tokens in its own `__Host-` cookies. ADR 0026's `Origin` checks stay, and Access is no longer needed.
- **The shared token goes.** Native clients accept it beside OAuth for one release, then the Worker refuses it. The admin routes keep their own admin token.

## Considered options

- **Access's Managed OAuth for every client.** The least code, but a per-seat fee past 50 users, it was in beta, it describes no device flow or client ID metadata documents, and it's unclear whether it serves RFC 9728's metadata, which MCP clients look for.
- **An OAuth server written by hand,** stored in a **Volume**'s object or a Durable Object of its own. No dependency and no KV, but authentication is where hand-written code is riskiest, as ADR 0026 found when it chose `jose`.
- **The device authorization grant (RFC 8628)** for `flarefs login`, as #295 suggested. Neither the library nor any MCP client supports it, so it would be ours alone to build and secure, and the loopback flow with paste-back covers machines without a browser.
- **Identifying users by `iss` and `sub`.** It survives an email change, but means nothing to someone editing a **Volume**'s list.
- **Requiring `email_verified`.** It would lock out Access as a provider. Checking the issuer stops the case it guards against.
- **Several providers at once.** It needs a page to pick one, and a person could arrive as two **Principals**. One provider can become a list later without breaking anything.
- **15-minute access tokens.** About 430k KV writes a month for 50 **Devices** mounted around the clock, against about 110k for an hour, with revocation no faster.
- **Revoking the Grant at the provider's refusal.** It drops a **Grant** at once, but a race between two refreshes would revoke one that's still good, closing every mount on the **Device**. Telling the two apart needs refreshes of a **Grant** to take turns through a Durable Object, about 36k requests a month and a slower refresh, for a **Grant** that ends within the hour either way.
- **Trusting a Grant until it expires,** without asking the provider again. Someone disabled at the provider would keep access for up to 30 days after their last use, unless an operator remembered to revoke them here.
- **A fixed 30-day lifetime for every Grant,** so each sign-in goes back to the provider monthly. It needs no refresh token, but every mount would stop each month until `flarefs login` ran again, against ADR 0031's one interactive sign-in.

## Consequences

- **ADR 0026's use of Access is superseded.** Its hostname split, its `Origin` checks and its per-**Volume** lists stay.
- **ADR 0031's Phase 3 plan for `login`** is this, rather than Access's managed OAuth.
- **Workers KV is a new meter:** about 70k writes and 0.4M reads a month for the README's office, mostly refreshes and token checks, and under 1 MB, all within the included amounts. The Access row leaves the cost table.
- **Each refresh is a call to the provider,** about 36k a month for the README's office. They're outbound requests, which Cloudflare doesn't bill, and a refresh waits on the provider, so it's slower and fails while the provider is down.
- **`@cloudflare/workers-oauth-provider` is a new dependency,** and the Worker gains the `global_fetch_strictly_public` compatibility flag, which it needs for client ID metadata documents. Its only outbound `fetch` calls are to other sites.
- **Credentials for unattended use,** such as scheduled **Backups**, are **Service accounts** (ADR 0036), built in #340 before the shared token goes.
- **Built in #334 to #338,** under #275.
