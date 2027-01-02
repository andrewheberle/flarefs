# A Session holds its Handles after a drop for a named length, and 90 seconds is the only one

Status: not built yet, except the 90 seconds (ADR 0040) and the rules that exist already. Decided 2 January 2027.

When a connection drops, its **Session** keeps its **Handles** for 90 seconds (ADR 0040), so the files they're on stay **Locked** to everyone else. Editing in the browser on a phone that puts the tab to sleep, or working through a long outage, could ask for more. ADR 0040 turned down a longer or adjustable time, because a machine that crashed would keep its files **Locked** for longer. That still holds. So this ADR says what has to be true before any **Handle** is held for longer, who pays for it, and what the 90 seconds become: the simplest case of the same rules (#1033).

**It adds no length, and builds nothing.** A dropped connection keeps its **Handles** for 90 seconds, as now. Keeping a file through a drop in the web app (#1002) needs no more than that.

In this ADR, a **Hold** is the time a **Volume** keeps a **Handle** after its **Session**'s connection drops. What ADR 0040 calls the grace is the 90-second **Hold**.

## Who holds a Handle, and for how long

- **The Session stays the holder, and each Handle has a named length.**
  - The lengths are a short list, fixed in the server. It has one entry, "dropped connection, 90 seconds", which every **Handle** gets.
  - A later feature can add a length of its own, with its reason and the maintainer's decision, and asks for it when it opens the file.
  - *Why:* one document can then be held for longer without everything else that's open on that **Device** being held too.
  - *The catch:* one **Session** can have **Handles** whose **Holds** end at different times, which is more to build and test when the second length comes.
- **No Hold lasts more than 24 hours after the connection drops,** whatever is added later, and for **Service accounts** too. It's a limit, fixed in the server, and not a length to use.
  - *Why:* a mount that can't renew its sign-in stops answering 24 hours after that sign-in expired (ADR 0041), unless it's a **Service account**'s. A file shouldn't stay **Locked** for days for a machine that may never come back.
  - *The catch:* something that needs days, such as checking a document out for a week, needs this ADR changed.
- **Working offline keeps nothing Locked past the 90 seconds.** It rests on a check instead: the client opens the file again when it's back, and saves to it only if it has the same ID and **Generation**. Otherwise a mount saves a **Conflicted copy**.
  - *Why:* most laptops that go quiet are shut, flat or forgotten, and the server can't tell those from one in use on a plane.
  - *The catch:* two people can change the same document during a long outage, and someone has to merge the two by hand.

## What a longer Hold has to bring with it

The first feature to add a length over 90 seconds builds all of this first, or with it, and measures its cost (see **Cost**). At 90 seconds, waiting is quicker than ending a **Hold** by hand, so only #457's part is worth building now.

- **Three ways to end a Hold early, and no others.** They're besides the client giving up the **Handle** itself.
  1. **The same person ends it from anywhere,** such as from home for a laptop left at work.
  2. **An operator ends it,** for that one file.
  3. **Revoking the sign-in, or taking the person off the Volume, ends it at once,** even when they're already disconnected. Today that frees a disconnected **Session**'s files only when its 90 seconds run out.
  - *Why:* a **Hold** of hours is too long to wait out. Other users can't end one: they see who has the file, and ask them or an operator.
  - *Ending one loses no work.* The client finds out when it comes back, and saves through the same check as after working offline. If the person's access has ended, they can't come back, and what was saved to a mount stays on the **Device** (ADR 0044).
  - *The catch:* if the person is away and no operator answers, a colleague waits until the **Hold** ends by itself.
- **Everywhere that shows who has a file also shows that the holder is disconnected,** since when, and until when at the latest. That's the MCP server's `get_info`, `flarefs holders`, the client's log, and the web app if it comes to name holders, which it doesn't today. #457 is the first part: it shows that the holder is disconnected, and how long is left or until when. "Since when" comes with the first longer length, as the server doesn't store it today.
  - *Why:* "**Locked** by Kim, disconnected 10 minutes ago, until 14:30 at the latest" tells a colleague whether to wait or to call.
  - *The catch:* everyone on the **Volume**, **Viewers** included, can see roughly when someone's machine went offline.

## What a longer Hold may use

- **For the longer lengths only, a client may keep its proof on disk.** The proof is the resume secret of ADR 0040. It's kept where the client keeps its sign-in (ADR 0031), and works only with the same **Principal** and **Device**. For the 90 seconds it stays in memory.
  - *Why:* over hours, a restart or an update is likely, and a client that lost its proof would be refused its own files until the **Hold** ended.
  - *A browser doesn't keep one,* as it has no such place. A page that's reloaded opens the file again.
  - *The catch:* it's one more secret on disk. How it's stored is decided with the first feature that needs it.

## What follows from rules there already are

The first three hold for the 90 seconds today, and all four for any length added later.

- **After a Rollback, no Hold from before it counts.** Finishing the **Rollback** removes every **Session** and **Handle** (ADR 0027).
- **Coming back needs a sign-in that's valid then,** and the person has the **Role** they have then. Someone made a **Viewer** meanwhile gets a mount's **Handle** back, but can't **Commit** through it (ADR 0053).
- **Closing the file, signing out or closing the tab releases the Handle at once,** so no **Hold** starts, or one that's running ends. *The catch:* the server has to hear of it. If the client is cut off when that happens, the **Hold** goes on until the client comes back without the **Handle**, or it ends some other way.
- **Older clients and servers keep the 90 seconds.** A client asks for another length only from a server that says it has it.

## Left for later

- Which feature gets the first longer length, and how long it is. The likeliest is the browser editor on a phone, after #801's test.
- How an operator ends a **Hold**: a command, the web app or both.
- How a **Volume** tells someone taken off it from someone just added. For some minutes after a deploy its object can have an older config than the Worker, so ADR 0041 lets the **Session** of someone its list doesn't have keep its **Handles** for the 90 seconds while the Worker decides. A longer **Hold** has to end at once for the first person without ending for the second. Once the **Deployment store** is built (ADR 0054, #1082), it tells each **Volume** of a removal itself, which may settle this.

## Considered options

- **The person as the holder, on any Device.** They could carry on from another machine, but two of their own machines could then both think that they have the file.
- **A longer time for the whole Session.** It's simpler, but it keeps every open file **Locked**, and not only the one that matters. ADR 0040's reason against a longer time applies to it in full.
- **Holding files for someone working offline.** A report would stay **Locked** to the whole office for the length of a flight, and as long for each laptop that was only shut.

## Cost

This ADR changes no billable usage. These figures for the design are worked out from ADR 0040's and the README's, for its example office. They aren't measured, and the first feature to add a length has to measure them.

- **The 90 seconds cost what they do now:** about 1,100 Durable Object requests and 15,000 rows written a month.
- **A longer Hold should add nothing while it waits,** as no connection is open. One that runs out costs one alarm, as now, however long it was. Its length can go in the row that opening the file writes already, so it should add no rows, unless finding the next **Hold** to end needs an index or a second write when a **Session**'s **Holds** end at different times.
- **Ending one by hand** is one request and a few rows each time.
