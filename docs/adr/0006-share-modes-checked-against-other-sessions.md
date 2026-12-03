# Share modes are checked only against other Sessions, and opens that can't conflict skip the check

An open that could conflict registers a **Handle** with the **Volume**'s object, which applies Windows' **Share mode** rule against the **Handles** of *other* **Sessions** only. WinFsp's kernel already checks a **Session**'s own opens, after the client's Open returns. An open that only reads and shares read, write and delete doesn't register at all. That covers Explorer thumbnails and previews, and antivirus scanning, so browsing costs no **Handle** round trips.

## Considered Options

- **Registering every open:** exactly like NTFS, but a round trip (~65–75 ms from Perth) for every thumbnail, preview and scan. In spike S3, browsing a 50-file folder registered no **Handles** with this rule.

## Consequences

- **A deliberate deviation from NTFS:** an open that skips registration isn't blocked by another machine's deny-read open. In spike S3 this accounted for all 120 differences from NTFS in 12,288 pairs of opens.
- Because the kernel checks after the server, an open the kernel refuses arrives as a Close with no Cleanup. The client must then release the **Handle** it just registered.
