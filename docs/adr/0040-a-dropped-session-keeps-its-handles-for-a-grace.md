# A dropped Session keeps its Handles for a grace, and its client resumes it

Status: built, replaced in part by ADRs 0048 and 0055. Decided 17 December 2026.

A **Session**'s **Handles** are released as soon as its WebSocket closes, and the client registers them again when it reconnects (#85). A Wi-Fi blip, a laptop roaming between access points or a VPN re-dial therefore releases every document the client has open. Another machine can open one mid-edit, and the client loses any **Handle** another **Session** took meanwhile to a **Conflicted copy**. Since ADR 0043 a file has one writer at a time, so the lock that goes is the right to write the file at all. A Worker deploy restarts every **Volume**'s object, and drops every **Session** the same way. The design review planned a grace period for Phase 3 (§4.4), much like SMB's durable handles.

- **A dropped Session keeps its Handles for 90 s.** That covers the client's ~10 s to notice a silent drop and its default 30 s `--reconnect-timeout`, with room for a Wi-Fi roam or a VPN re-dial. It's a fixed server constant. `FLAREFS_SESSION_GRACE`, from 1 to 90 seconds, can only shorten it, for tests. During the grace the **Session**'s **Handles** take part in **Share mode** checks, renames and deletes exactly as if it were connected, so a second machine still gets Office's "locked for editing", and a **Delete pending** file stays until the grace ends.
- **Only a Session holding a Handle gets a grace.** One holding none ends at once, as before: a browser tab, an idle mount, most **Sessions** at a deploy. It has nothing to keep, and its client gets a new **Session** with nothing to register again. So a closed tab, or a laptop shut with nothing open, costs no alarm. A tab that's replacing a file with an upload does hold one (ADR 0025).
- **Which ends start a grace.** A close with any code but 1000, and a WebSocket error. The client drops a connection it has given up on without a close frame, which the object sees as code 1006. These release at once:
  - a close with code 1000, which the client sends at unmount;
  - a revoked sign-in, which closes the WebSocket with 1008;
  - a 4401 close, from either end, since the sign-in has ended (ADR 0041) and the **Session** can't resume;
  - a **Session** the MCP server holds for one tool call (ADR 0035), which can't resume.
- **An object restart gives a grace too.** When the object starts, a connected **Session** with no WebSocket (after a deploy, an eviction or a crash) gets a grace from the restart, rather than ending. One already in a grace keeps it. A deploy no longer drops every open document's lock.
- **A client resumes its Session in its Hello.**
  - `HelloResult` gives a resume secret: 32 random bytes, new at every Hello, which the client keeps in memory only. The object keeps only its SHA-256, in the **Session**'s row, beside the **Device** its Hello named.
  - A reconnecting client's `Hello` carries a resume: the previous **Session**'s ID, its secret, and the server **Handles** the client still holds.
  - The object resumes the **Session** only if the row exists, isn't past its grace, its secret matches the one the last `HelloResult` gave, or the one the last resume used, which the client still holds if that resume's `HelloResult` was lost, until the resumed **Session**'s first message shows the client has the new one, and it's the **Principal**'s the Worker authenticated now, on the same **Device** if it had one. The **Grant** may differ, after a sign-in again while offline or a later expiry. The resumed **Session** takes the new upgrade's **Grant**, **Device**, expiry and `renews_sign_in`, as a renewal does (ADR 0041). A revoked **Grant** can't resume, since the Worker refuses its upgrade and the object checks its revoked keys.
  - In one transaction, the object then marks the **Session** connected, ends its grace, records the new secret's hash and the used one's, and releases each of its **Handles** not in the client's list. That covers **Handles** closed while it was down and an `Open` whose reply was lost, which would otherwise hold a lock until unmount. It pushes what that changed, and answers with the same **Session** ID and `resumed` set.
  - Otherwise it starts a new **Session**, with `resumed` unset, and leaves the old one its grace.
  - A resume of a **Session** whose old WebSocket the object still thinks open, after a half-open drop it hasn't noticed, is allowed. The old WebSocket is detached first, so its close doesn't end the **Session**, then closed with 1000.
- **Held Commits are un-held at the drop.** A **Commit** held for its chunks (ADR 0021) has nowhere to send its reply once the connection has gone. The client commits again after it resumes, through its kept **Handle**, so the **Commit** lands on the file itself.
- **One alarm serves graces, garbage collection and migration passes.** Each sets it only sooner, never later, so none postpones another. The alarm ends each **Session** past its grace (releasing its **Handles** and removing files waiting for them), pushes what that changed, runs garbage collection's next batch if a run is in progress, and sets itself for the earliest of what's next. A batch may then run early, when a grace ends first, which is harmless. A resume moves the alarm off a grace that no longer needs it, or deletes it, unless a run needs it, so a reconnect within its grace costs no alarm.
- **Holders show a graced Session's holds unchanged.** It does hold its files. Showing it as disconnected is #457.
- **The client and server are released together.** An older client sends no resume, so it gets a new **Session**, and its own graced **Session** refuses it its files until the grace ends, losing them to **Conflicted copies**. FlareFS is before v0, so a mismatched pair isn't supported. (Note: [ADR 0055](0055-client-and-server-work-with-each-others-last-two-releases.md) has since promised that each works with the other's last two releases.)

## Considered options

- **A grace for every dropped Session.** Costs an alarm for each closed browser tab and each idle mount that never comes back, for **Sessions** with nothing to keep.
- **A configurable grace, per Volume or per operator.** 90 s suits every client FlareFS has. A longer one keeps a crashed machine's locks longer, and a shorter one loses them on a VPN re-dial. Only tests need it shorter. (Note: that stands for the 90 seconds every dropped connection gets. [ADR 0056](0056-the-session-holds-a-handle-after-a-drop-for-a-named-length.md) says what would have to be true before one file could be held for longer.)
- **Keeping held Commits through the grace.** Their reply can't reach the client, which commits again anyway.
- **Requiring the same Grant to resume.** A sign-in again while offline, which `flarefs login` does, would then lose the client's locks.
- **Ending a Device's graced Sessions when it starts a new one.** It would keep an older client, or one that restarted, from being refused its own files. With client and server released together, only a restarted client gains, and it lost its open files' state when it restarted anyway. (Note: they're still released together, but needn't be upgraded together, as ADR 0055 says.)
- **Liveness from `getWebSocketAutoResponseTimestamp()`,** as the design review sketched. The client already notices a silent drop by its own ping and gives up on the connection, and the object sees the WebSocket close. The alarm is needed only for a grace that runs out.

## Consequences

- A Wi-Fi drop or a deploy shorter than 90 s keeps a client's documents locked, and its edits land on the files themselves.
- A machine that loses its network for good, or is shut with a document open, holds its files for 90 s more before another machine can write them.
- A client restarted within the grace, whose secret has gone with it, is refused its own files for the rest of the grace, as another **Session** would be.
- Pushes made while a **Session** was disconnected are missed, so a resumed client clears its caches, as after any reconnect. Catching up with `ChangesSince` is left for later. (Note: ADR 0048 has since decided how a client catches up, in its `Hello`, and keeps its caches.)
- A revoked sign-in's graced **Session** waits out its 90 s, holding its files, though it can't resume.

## Cost

Against the README's office, billable usage moves little, and rows written fall.

- **Rows written.** A drop writes 1 row, the grace, and a resume 1 more, plus 1 deleted for each **Handle** the client no longer lists. Before, a drop deleted the **Session**'s row and each of its `handles` rows, and the reconnect wrote the **Session** and every **Handle** again. Since ADR 0041 **Sessions** no longer drop hourly at their token's expiry, so drops are the real network ones.
- **DO requests.** An alarm runs only for a **Session** holding **Handles** whose grace expires: a laptop shut or moved with a document open. Allowing two a person each working day, that's about 1.1k a month, against the 0.88M of 1M the README counts. The resume's `Hello` is a message on the new WebSocket, as before.
