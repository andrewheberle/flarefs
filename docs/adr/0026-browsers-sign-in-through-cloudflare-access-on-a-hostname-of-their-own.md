# Browsers sign in through Cloudflare Access on a hostname of their own

Status: built, replaced in part by ADR 0034. Decided 7 December 2026.

> Its use of Access is superseded by ADR 0034: browsers sign in through the Worker's own OAuth server. The hostname of their own, the `Origin` checks and the per-**Volume** lists stay. The lists now cover every client, not only the web, and ADR 0053 adds `viewers` to them.

Every client today authenticates with one shared bearer token, and Cloudflare Access is planned for Phase 3. A browser can't attach a bearer token to a link or a download, so web access (#209) needs another way in. It takes Cloudflare Access now, for browsers only, on a hostname of its own bound to the same Worker.

- **Access for the web, ahead of Phase 3.**
  - An Access application covers the web hostname, with any identity provider, such as Entra ID or a one-time PIN. Browsers are what Access handles natively: its cookie travels with every request, including the WebSocket upgrade to the same origin.
  - The Worker checks the JWT Access forwards, with the `jose` library rather than hand-written verification: its signature against the Access team's published keys, cached, plus the audience, issuer and expiry. The email in it becomes the **Session**'s principal.
  - This is the first slice of Phase 3's Access work, on the part Access handles best. Native clients keep the bearer token on the existing hostname until Phase 3 settles how they sign in.
- **A hostname of its own.** An Access application on the existing hostname would put a sign-in in front of the native clients' bearer-token requests. So the Worker picks how to authenticate by hostname: the Access JWT on the web hostname, the bearer token on the other. Once native clients are behind Access too, the two can become one hostname.
- **Per-Volume access, explicitly.**
  - The Access policy decides who can sign in at all.
  - Each **Volume** in the Worker's config can list the emails allowed to use it from the web, and `"*"` allows everyone who signs in.
  - A **Volume** with no list isn't on the web, so exposing one through the browser is always a deliberate change, and a policy written for one **Volume** doesn't open the others.
  - This is a small first version of Phase 3's per-**Volume** permissions, and it covered only the web at first. Since ADR 0034 it covers every client.
- **Requests from other sites are refused.** The browser sends Access's cookie with any request to the web hostname, so the Worker requires an `Origin` equal to the web hostname on every WebSocket upgrade and every request other than `GET` or `HEAD`.

## Considered options

- **A login page that takes the shared token** and sets a session cookie of the Worker's own. It works without Access, but means building a cookie-session system only to replace it in Phase 3, and gives no one their own identity.
- **Waiting for all of Phase 3's Access work.** Web access would wait on the open questions about native clients, which browsers don't share.
- **Access on the existing hostname,** with paths for the web. Native clients' requests would meet Access's sign-in before they reached the Worker.
- **Every signed-in user on every Volume,** or every Volume on the web unless it opts out. Both make exposing a **Volume** through the browser something that happens by default.
- **Verifying the JWT by hand with WebCrypto.** It needs no dependency, but `jose` is widely used and tested, and authentication is where hand-written code is riskiest.
