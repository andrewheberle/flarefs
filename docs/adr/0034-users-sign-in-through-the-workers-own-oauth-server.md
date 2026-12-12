# Users sign in through the Worker's own OAuth server, with one OIDC provider

Native clients share one bearer token, browsers sign in through Cloudflare Access (ADR 0026), and an MCP server (#275) needs an OAuth 2.1 server, as every remote MCP client signs in that way. Access could be that server, through its Managed OAuth, but it's free only up to 50 users, and then $7 a month for each user who has signed in. For an office of 60 that's $420 a month, against the README's $31 for everything else. So the Worker becomes its own OAuth server, and every client signs in through it, with identity coming from one OIDC provider the deployment names (#295).

- **No passwords in FlareFS.**
  - Each deployment names one OIDC provider and its issuer, such as Entra ID (single tenant), Google, Okta, or Access acting as an OIDC provider.
  - The Worker's `/authorize` signs the user in there, with PKCE and a nonce, and checks the ID token with `jose`.
- **The Worker is the OAuth server.**
  - It's built on `@cloudflare/workers-oauth-provider`, which supplies what MCP clients need: OAuth 2.1 with PKCE, discovery (RFC 8414 and RFC 9728), audience checks (RFC 8707), refresh tokens, revocation, dynamic client registration and client ID metadata documents.
  - Its tokens are opaque, stored as hashes in Workers KV, so checking one is a KV read. The Worker caches a checked token in the isolate for up to 60 seconds.
  - Access tokens last 1 hour and refresh tokens 30 days, rotated and renewed while in use. A revocation takes effect within the cache's 60 seconds whatever a token's lifetime, so a shorter one would only add KV writes.
- **A user is a verified email.**
  - The **Principal** is the ID token's `email`, in lower case, with `sub` recorded beside it.
  - A token with `email_verified: false` is refused. One without the claim is accepted, as Access leaves it out.
  - The config's issuer must match exactly, and Entra's multi-tenant issuers (`common`, `organizations`, `consumers`) are refused. In a multi-tenant Entra app, another tenant can set any email on its users ("nOAuth"). The provider's email field must be one its admins control, and the setup docs say so.
- **Each Volume lists who may use it, for every client.** ADR 0026's per-**Volume** list applies to native clients and MCP too, checked at `Hello`, and becomes `users`. A **Volume** without a list is used by no one. Roles, such as read-only users, wait for Phase 3.
- **Clients, and what their tokens reach.**
  - `flarefs login` (ADR 0031) and the web app are pre-registered first-party clients. MCP clients register themselves.
  - Each token is for one resource: `/v1` for native clients, the web app's, or `/mcp`. An MCP token can't open a **Session** on `/v1`.
  - `flarefs login` uses the authorization code flow on a loopback address, and with no browser prints the URL and reads back the address the browser reached, as `gh` and `claude mcp login` do.
  - A third-party client gets a consent page naming it, remembered per **Principal** and client. The Worker's pages carry the brand from `docs/brand/`, inlined, with no scripts and no framing.
- **A Grant can be revoked.** Each sign-in is a **Grant**, tied to the **Principal** and the client, and for `flarefs login` to the **Device** ID. Admin routes list **Grants** and revoke one, a **Device**'s, or a **Principal**'s, closing the **Sessions** each revocation covers, as a WebSocket outlives its token.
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

## Consequences

- **ADR 0026's use of Access is superseded.** Its hostname split, its `Origin` checks and its per-**Volume** lists stay.
- **ADR 0031's Phase 3 plan for `login`** is this, rather than Access's managed OAuth.
- **Workers KV is a new meter:** about 110k writes a month for the README's office, mostly refreshes, tens of thousands of reads and a few MB, all within the included amounts. The Access row leaves the cost table.
- **`@cloudflare/workers-oauth-provider` is a new dependency,** and the Worker gains the `global_fetch_strictly_public` compatibility flag, which it needs for client ID metadata documents. Its only outbound `fetch` calls are to other sites.
- **Credentials for unattended use,** such as scheduled **Backups**, are left to #340.
- **Built in #334 to #338,** under #275.
