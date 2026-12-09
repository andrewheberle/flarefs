# Share modes are checked only against other Sessions, and opens that can't conflict skip the check

An open that could conflict registers a **Handle** with the **Volume**'s object, which applies Windows' **Share mode** rule against the **Handles** of *other* **Sessions** only. WinFsp's kernel already checks a **Session**'s own opens, after the client's Open returns. An open that only reads and shares read, write and delete doesn't register at all. That covers Explorer thumbnails and previews, and antivirus scanning, so browsing costs no **Handle** round trips.

## Considered Options

- **Registering every open:** exactly like NTFS, but a round trip (~65-75 ms from Perth) for every thumbnail, preview and scan. In spike S3, browsing a 50-file folder registered no **Handles** with this rule.

## Consequences

- **A deliberate deviation from NTFS:** an open that skips registration isn't blocked by another machine's deny-read open. In spike S3 this accounted for all 120 differences from NTFS in 12,288 pairs of opens.
- **An open that skips registration can miss another Session's change:** the client answers it from its metadata cache, which learns of other **Sessions**' changes only when the server pushes them. In a connected **Session** the gap is about as long as a push takes to arrive, since the server replies to a call before pushing its changes to the others. While the connection is down it lasts until the client reconnects, including the up to about 10 s it takes to notice a silent drop (a 5 s ping, with 5 s for the answer, and a ping at once when a call has waited 2 s for its reply).
- **While disconnected, opens that skip registration keep answering from the cache (#144):** for as long as the **Session** is down, however long, so Explorer stays browsable through a network blip. Their answers can be stale until the reconnect clears the caches: a file deleted or renamed by another **Session** still opens, a new one doesn't, and a **Delete pending** file still opens. This is deliberate, not a side effect.
- **A close returns before the server has released its Handle:** Cleanup sends the release without waiting for the reply, saving a round trip on every close (#125). Other **Sessions** can open the file at the same moment as before, when the server processes the release, but the closing application is told the file is closed up to one network hop before that. So another **Session**'s open made at once in reply to the close can still be refused with a **Sharing violation**; this **Session**'s own later calls reach the server after the release.
- Because the kernel checks after the server, an open the kernel refuses arrives as a Close with no Cleanup. The client must then release the **Handle** it just registered.
