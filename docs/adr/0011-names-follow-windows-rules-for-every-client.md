# Names follow Windows' rules for every client

Status: built. Decided 3 December 2026.

Windows and Linux clients share **Volumes**, so every client gets Windows' name rules, enforced by the server. Names are stored as typed, and two names in a folder are the same when their keys match: the name in Unicode NFC, then upper-cased one character at a time, keeping any character whose upper case is longer than one character, so that `Straße` and `STRASSE` stay different, as they do on NTFS. The server refuses names Windows can't open, from any client: `CON`, `PRN`, `AUX`, `NUL`, `COM1`-`COM9`, `LPT1`-`LPT9`, `COM¹`-`COM³`, `LPT¹`-`LPT³`, `CONIN$` and `CONOUT$` with or without an extension, a trailing dot or space, the characters `< > : " / \ | ? *` and the control characters U+0000-U+001F, and names longer than 255 UTF-16 code units.

## Considered Options

- **Case-sensitive names for Linux clients:** Linux could create `a.txt` and `A.txt` in one folder, and Windows clients couldn't tell them apart.
- **Upper-casing the whole name with JavaScript's `toUpperCase`,** as spike S2 did: it applies full case mapping, so `ß` becomes `SS`, and names NTFS keeps apart collide.
- **No Unicode normalisation, exactly as NTFS:** the NFC and NFD spellings of one name would be two files, and Linux and macOS tools produce both. Normalising is stricter than NTFS, but it only ever refuses a name; it never confuses two files.

## Consequences

- The key is stored with every folder entry, so changing these rules means rebuilding the keys in every **Volume**.
- Linux users can't create names containing `:` or `?`, as on a Windows file share.

## Amended 2026-12-28, more device names and no more characters (#921)

- **`COM¹`-`COM³`, `LPT¹`-`LPT³`, `CONIN$` and `CONOUT$` are reserved too.** [Microsoft's page](https://learn.microsoft.com/en-us/windows/win32/fileio/naming-a-file) lists the ones with a superscript digit. It doesn't list `CONIN$` and `CONOUT$`, but Python's [`ntpath`](https://github.com/python/cpython/blob/main/Lib/ntpath.py) counts them as reserved. `COM0` and `LPT0` are in neither list, so they stay allowed.
- **No more characters are refused,** such as the C1 controls, line separators and the controls that change the direction of text. NTFS takes them, and real names hold them: direction marks are typed in Hebrew and Arabic names, C1 controls are left when an old tool unpacks an archive, and others come with pasted text.
- **A new rule strands files that already break it.** Every call checks each name in its path, so an existing file or folder with a refused name can't be opened, renamed or deleted, and nor can anything inside such a folder. That's accepted for the device names above, as some versions of Windows can't open those files anyway, and [operating.md](../operating.md#upgrading-from-older-versions) says how to find them before the upgrade.
