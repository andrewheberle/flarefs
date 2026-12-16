# A Session renews its sign-in in place

ADR 0034 ends a **Session** when the token that opened it expires, at its first call or change after that, and the client reconnects with a renewed token. Access tokens last an hour, so every busy **Device** drops its WebSocket about hourly. The call that finds the token expired gets no answer, so a change it carried (an Open for write, a Rename, a **Commit**) fails with `ErrConnectionLost`, as the client can't tell whether the server applied it. And the reconnect releases the **Session**'s **Handles**, which the client registers again, losing any that another **Session** took meanwhile to a **Conflicted copy**. The web app's **Sessions** drop the same way.

ADR 0034's guarantee stays: a **Session** lasts no longer than its sign-in would, so someone disabled at the identity provider loses access with no step in FlareFS. What changes is how a **Session** outlives the token that opened it.

- **A Session renews over its own WebSocket.** A new `Renew` call carries a fresh access token, or for a **Service account** (ADR 0036) a key of the same account. The **Volume**'s object checks it as the Worker checks one at an upgrade, reading KV rather than any cache, and checks its own record of revoked keys. The token must be for the **Session**'s **Principal**, **Grant** and **Device**; a key, for its account and **Device**. The object then moves the **Session**'s expiry to the new token's. There's no reconnect, no `Hello` and no **Handle** registered again.
- **The client renews on demand, never on a timer.** Before it sends a call, if its token expires within `RefreshMargin` (5 minutes) or has expired, the client gets a renewed one and sends `Renew` just ahead of the call, without waiting for its reply. The object handles a WebSocket's messages in order, so the call needs no extra round trip. An idle mount sends nothing, so it wakes no object overnight, as today, when its token source refreshes only when asked for a token.
- **An expired Session is answered only for Renew.** Every other call, and a held **Commit** (ADR 0021) landing after the expiry, is refused with the new `CODE_SIGN_IN_EXPIRED` and not applied, and the WebSocket stays open. The client renews and sends the call once more. Pushes to an expired **Session**, of changes, `Usage` and lost chunks, are withheld, and its attachment records the last change it was sent.
- **Renewing catches up.** After a `Renew` succeeds, the object pushes the changes withheld since, from the `changes` log. Its reply carries the new expiry and the current `Usage`, and `caches_stale` if the log, kept 30 days, no longer reaches back that far, so the client clears its caches as after a reconnect.
- **Nothing ends an expired Session on a timer.** The object can't tell an idle **Session** that will renew from one that can't, since only a refresh asks the provider, and only the client refreshes. So an expired **Session** ends only:
  - when its WebSocket drops, like any other;
  - when its **Grant**, key or account is revoked, which closes it at once, as now;
  - when a `Renew` is refused, for a token that isn't valid, has been revoked, or is for another **Principal**, **Grant** or **Device**. The object closes the WebSocket with 4401 and releases the **Session**'s **Handles** at once, with no grace period.
- **A client whose refresh is refused** at the OAuth server, because the provider refused the user, closes its **Session** cleanly (code 1000), releasing its **Handles** at once.
- **4401 means the sign-in has ended,** not "reconnect with a renewed token". A **Session**'s grace period after a drop doesn't apply to it.
- **Older clients keep today's behaviour.** `Hello` gains `renews_sign_in`, which a client that renews sets. A **Session** without it is closed with 4401 at its first call or change after its token expires, as ADR 0034 has it, and never sees `CODE_SIGN_IN_EXPIRED`.

## Considered options

- **Reconnecting before the token expires,** opening the new WebSocket before closing the old, and resuming the **Session** on it. Still a full reconnect every hour for every busy **Device**, with two WebSockets at once, and it would need a resume that takes over a WebSocket still open.
- **Renewing through a Worker route,** which checks the token and tells the **Volume**'s object by RPC. A second path for the same thing, and the object would still have to match the request to the right **Session**.
- **Renewing on a timer,** whenever the token source renews. Every mounted **Device** would wake the object hourly, idle or not: for the README's office, 50 **Devices** at about 10 s awake each, up to about 36k GB-s a month, 9% of the included duration, in an office that's otherwise asleep overnight.
- **Ending an expired Session after a time,** such as at the daily garbage collection run. It would release the locks of a document left open overnight on an idle **Device** that would have renewed in the morning.
- **Closing an expired Session at its first push,** as ADR 0034 does. With renewal on demand, every idle mount would lose its locks the first time anyone changed anything after its token expired.
- **No expiry at all,** relying on revocation to end **Sessions**. A user disabled at the provider would keep an open mount until someone revoked their **Grant**, against ADR 0034's offboarding with no step in FlareFS.

## Consequences

- **ADR 0034's bullet on a Session's end is superseded.** Its guarantee holds: an expired **Session** can do nothing until a `Renew`, which needs a token that only a refresh, and so the provider, gives.
- **A departed user's locks can linger.** A **Device** left on, awake and connected, with a document open, keeps that document **Locked** after its user is disabled at the provider, until it sleeps, its **Grant** is revoked, or the **Grant** expires unused after 30 days. Revoking the **Grant** frees them at once, and the operating docs say so.
- **`proto` gains** `Renew` and its result, `renews_sign_in` in `Hello` and `CODE_SIGN_IN_EXPIRED`. All are additions, so the protocol version stays at 1.
- **Cost:** for each busy hour of each **Device**, one `Renew` message and a KV read replace a WebSocket upgrade (a Worker request and a DO request), its KV read, a `Hello`, a **Session** row written and removed, and a `handles` row deleted and written again for each open file. DO requests and rows written fall, KV reads stay about the same, and an idle hour costs nothing.
- **The web app renews the same way,** with its own token.
