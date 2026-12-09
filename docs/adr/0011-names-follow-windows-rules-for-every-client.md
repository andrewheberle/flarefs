# Names follow Windows' rules for every client

Windows and Linux clients share **Volumes**, so every client gets Windows' name rules, enforced by the server. Names are stored as typed, and two names in a folder are the same when their keys match: the name in Unicode NFC, then upper-cased one character at a time, keeping any character whose upper case is longer than one character, so that `Straße` and `STRASSE` stay different, as they do on NTFS. The server refuses names Windows can't open, from any client: `CON`, `PRN`, `AUX`, `NUL`, `COM1`-`COM9` and `LPT1`-`LPT9` with or without an extension, a trailing dot or space, the characters `< > : " / \ | ? *` and control characters, and names longer than 255 UTF-16 code units.

## Considered Options

- **Case-sensitive names for Linux clients:** Linux could create `a.txt` and `A.txt` in one folder, and Windows clients couldn't tell them apart.
- **Upper-casing the whole name with JavaScript's `toUpperCase`,** as spike S2 did: it applies full case mapping, so `ß` becomes `SS`, and names NTFS keeps apart collide.
- **No Unicode normalisation, exactly as NTFS:** the NFC and NFD spellings of one name would be two files, and Linux and macOS tools produce both. Normalising is stricter than NTFS, but it only ever refuses a name; it never confuses two files.

## Consequences

- The key is stored with every folder entry, so changing these rules means rebuilding the keys in every **Volume**.
- Linux users can't create names containing `:` or `?`, as on a Windows file share.
