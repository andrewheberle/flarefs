# Word and Excel files are edited in the browser, on a hostname of the editor's own

> **Decided, but nothing is built or distributed yet.** The editor is AGPL and FlareFS is MIT, so the work waits for the licensing advice (#832), which may change this ADR. What's marked *subject to the advice* is likeliest to change. The one exception is keeping a file open through a dropped connection (#1002), which has none of the editor's code and helps uploads too.

ADR 0025 left editing out of the web app. Spike S8 (#602, `docs/spikes/s8-office-in-browser/FINDINGS.md`) then found that Euro-Office, as CryptPad builds it, opens, edits and saves Word and Excel files in the browser with no editor server. So the web app will offer that editor, in a frame from a hostname of its own, for one person at a time. This replaces ADR 0025's "no editing", and builds on ADRs 0026, 0040, 0043 and 0053. #833 is the work, and its triage notes have the measurements that aren't in S8's findings.

## What it edits, and for whom

- **`.docx`, `.docm`, `.xlsx` and `.xlsm`,** each saved to its own extension. Word's and Excel's own macros (VBA) are kept, and never run in the browser.
- **One person at a time.** Editing a document together would be a later ADR.
- **Off until the operator deploys the editor and sets its hostname,** then on for every **Volume** that's on the web. As in ADR 0026, it takes a deliberate change, though one for the whole deployment rather than for each **Volume**, and nobody serves AGPL software without choosing to. Removing that one setting turns editing off.
- **Only an Editor can edit.** A **Viewer** (ADR 0053) can't edit, and can open a file read-only.
- **Phones and tablets may edit,** with the editor's desktop interface. A real tablet must open a 1 MB document within 15 seconds, with the editor cached, before editing is released. Making it comfortable on a phone is #801.

## Hosting

*Subject to the advice.*

- **A second Worker, with only static files and no bindings,** serves the editor on a sibling of the web app's hostname, with no sign-in. It has no code and no access to R2, KV or a **Volume**, so there's nothing on it to steal.
- **A setup command** fetches CryptPad's pinned releases, checks their hashes, leaves out what isn't needed, and deploys them. FlareFS's repo and releases hold none of the editor's code.

## Isolation

- **The web app frames the editor in a sandbox** that can't navigate the page or open windows.
- **They talk over a private message channel,** set up after checking the other side's origin. Each has that origin fixed in its config, and never takes it from a URL, as S8's harness did. The channel carries one document at a time.
- **What comes back is untrusted.** The web app holds it to a size limit, and checks that it's the same type of file.
- **The editor's own macros are off.** ONLYOFFICE documents can carry JavaScript macros, which the editor would otherwise offer to run on its own origin.
- **The web app's policy stays as it is, except for allowing that frame.** The editor's pages have the looser Content Security Policy in S8's findings, which Euro-Office needs: inline scripts, `eval` and WebAssembly.
- **The sign-in stays out of reach.** Its cookies are `__Host-` and `HttpOnly`, so the browser never sends them to the editor's hostname, and the Worker refuses changes and **Sessions** from any other origin.

**A known gap, accepted: WebRTC.** A script that got into the editor could send the open document out over WebRTC. In a test in Chromium, the editor page's policy didn't stop it, and nor did a sandboxed frame (#833). The page removes WebRTC before the editor loads, which a determined script could get around. So for a hostile document, the protection is the security fixes below. Such a script could also change the open document before it's saved, but not reach the sign-in or the user's other files.

## Opening

- **The editor opens in a new browser tab, with its own Session.**
- **Files it would damage are refused for editing.** The web app reads the file's parts first, and refuses:
  - Office 2016 charts, comments on a point rather than a range, digital signatures, Excel 4 macro sheets and embedded fonts, all of which the editor loses without a warning;
  - password-protected files, which it can't open;
  - files over 10 MB, or with more than 40 MB of text and cells once unzipped. Over 3 MB of either, the web app warns that it may take a while. Both count, as 1 MB of pure text opened more slowly than 8.7 MB of mostly photos. These numbers are where it starts, and tests on real devices set the final ones.
- **Anything else is tried,** and refused if the editor fails to open it, as it did with 6 of 8 files that had EMF or WMF pictures.
- **Read-only, in the editor's own read-only mode,** for a **Locked** file, any file for a **Viewer**, and files refused for editing. That mode works in the pinned build, for Word and Excel. It says when the file has a newer **Generation**. When it can't show something, such as an Office 2016 chart, a notice says so, with a **Download** button. Files with a password, or over the limit, offer only the download.
- **It asks for a name the first time someone edits,** for their comments and tracked changes. It suggests the part of their email before the `@`, and remembers the name in that browser. Emails don't go into documents, which may be sent outside.

## Saving

- **The file is Locked from opening to closing,** by a **Handle** with write access that the tab's **Session** holds (ADR 0043). So a document open in desktop Word is **Locked** in the browser, and the reverse. Others see the edits as each save is **Committed**.
- **It saves by itself, as Office on the web does:** 1 minute after the first unsaved change, and every minute while edits continue, or 10 times as long as the last save took if that's longer. It also saves when the user presses Save, closes the editor, or puts the tab in the background if the browser allows it time. Nothing is saved while nothing has changed. The editor shows "Saved", "Saving" or "Not saved", with the time.
- **The conversion runs in the background.** Typing pauses during a save, though no keys were lost in the tests. In the background, the longest pause on a PC fell from 1.8 s to 1.0 s for a 1 MB document of pure text (#833). So the interval isn't lengthened for it.
- **"Go back to how it was when I opened it"** saves the content it opened as the file's newest **Generation**. It's how the user undoes what autosave has saved, as the web app can't restore from history yet (#324).
- **Every save is checked before it replaces the file.** If a kind of part has gone that isn't known to be harmless, the file is left as it is, autosave stops, and the app says what's missing and offers to save a copy. Autosave then goes on in that copy. A list of files to refuse isn't enough by itself, as each batch of test files has added to it.
- **The "remove personal information" settings are put back** from the original, as the editor drops them: Word's `w:removePersonalInformation` and `w:removeDateAndTime`, and Excel's `filterPrivacy`. Otherwise people's names would go back into files without anyone being told. S8's other changes are accepted: lost layout options for older documents, and old-style Excel notes that become threaded comments.

## A lost connection, a conflict or a crash

- **Back within 90 s,** the web app resumes its **Session** with the **Handle** listed (ADR 0040), and nothing changes for the user.
- **Later, and the file has the same ID and Generation,** it opens the file for writing again and carries on. It compares the ID too, as a desktop save can rename a new file into place.
- **Otherwise it says so at once, and autosave stops.** The user can save a **Conflicted copy** beside the file, and autosave goes on in that. A save never replaces someone else's.
- **Being signed out keeps the editor open,** and the user signs in from another tab. The server releases the **Handle** at once when a sign-in ends (ADR 0040), so someone else can take the file meanwhile. What follows is then as for a drop of more than 90 s.
- **While there are unsaved edits, the app checks its connection regularly.** Otherwise it might learn of a silent drop only when it saves.
- **A tab that crashes, or is closed before a last save lands, loses the edits since the last autosave.** The browser keeps no drafts: ADR 0025 has it keep no **Volume** content beyond the page's memory, and it may be a borrowed computer.

## Updates and security

- **FlareFS follows CryptPad's releases.** A FlareFS release pins each one, once a test in CI has opened, edited and saved files with it and found nothing new lost.
- **Editing isn't released until three fixes from [ONLYOFFICE 10.0](https://www.onlyoffice.com/blog/2026/10/security-fixes-onlyoffice-10) are in:** for script injection from a hyperlink in a Word file, from a font or style name in tracked changes, and in Excel's function arguments window. CryptPad's pinned build, `v9.3.2+3` and its newest on 2 January 2027, has none of them.
- **Its other fixes don't hold the release.** The editor's macros are off, so ways out of their sandbox don't matter here. The converter's memory errors stay inside WebAssembly in the browser, where they can crash it or spoil the document being converted, but not reach the rest of the page by themselves. That's reasoning, not a test.
- **Later holes get a FlareFS advisory,** and an operator can turn editing off meanwhile.

## Considered options

- **SuperDoc,** which only edits Word files. It turned some charts into pictures, restyled text, and lost the edit to a file with a picture in a comment. Its 2.x releases depend on a package that isn't open source.
- **An editor server, over WOPI.** It would see decrypted documents, against ADR 0023's boundary, and cost US$8-16 a month for each operator plus any editor licence.
- **The editor on the web app's own hostname.** It needs inline scripts and `eval`, which the web app's policy refuses, and a script that got into it could act as the signed-in user.
- **A separate domain for the editor.** Browsers may run sibling hostnames in one process, which this would avoid, but each operator would need another domain.
- **The main Worker serving the editor's files.** If no browser cached anything, each open would be about 67 Worker requests and as many R2 reads, about 17k of each a month at the guess under **Cost**. It would also put the editor beside the **Volumes'** bindings.
- **The editor's files in FlareFS's repo or releases.** FlareFS would then distribute AGPL code itself.
- **Building Euro-Office from source.** Fixes could come sooner, but it's a large job to repeat for each one.
- **Saving only when the user presses Save,** as desktop Word does on a mount. It's about 1k DO requests a month rather than 24k, but people expect autosave, as in Office on the web, and a crash would lose everything since the last save.
- **Keeping drafts in the browser or on the server.** It would save the last minute's work after a crash, but leave **Volume** content on a computer that may be borrowed. Encrypted drafts could be a later ADR.
- **Refusing files with the "remove personal information" settings.** It's safe too, but putting the settings back is simple and keeps those files editable.
- **Refusing files with macros or pivot tables.** S8's samples survived, and desktop Office ran the macros and refreshed the pivot table. It tried only a few small files, so the check before opening can refuse either if a later one breaks.
- **On by default, or a setting for each Volume.** The first has operators serve AGPL software without choosing to. The second can wait until someone needs it.
- **Waiting for the advice, or a tablet, before deciding.** Most of this doesn't depend on either, and the tablet check means more on the real thing.

## What isn't known yet

- **The licensing advice (#832):** how the editor is distributed, where the page that runs it lives and under which licence, its notices and source link, the names FlareFS may use, which fonts and dictionaries ship, whether the setup command may apply a small security fix itself, and whether FlareFS must be relicensed.
- **Real devices.** No tablet has been tried. The phone in S8's checks opened files well within 15 seconds, but the final size limits need the tests planned in #801. On a PC slowed four times, as a rough stand-in for a phone, 1 MB of pure text took 57 s to open.
- **Whether Chrome can close the WebRTC gap.** Since version 152, its [`Connection-Allowlist` header](https://developer.chrome.com/blog/connection-allowlist-announcement) blocks WebRTC by default. It hasn't been tried with the editor, and it's only in Chromium browsers. Using it isn't decided.
- **How to serve `x2t.wasm`.** At 38 MB it's over the [25 MiB limit](https://developers.cloudflare.com/workers/platform/limits/) for a static asset. Compressed, or in parts, it fits. #1004 settles it.
- **When a phone locks a file:** as it opens, as here, or only when the user starts to edit (#801).
- **An Editor made a Viewer while editing.** Their next save is refused (ADR 0053). What the app then does with the unsaved edits isn't decided.
- **Files nobody has tried.** S8 and the triage used 58 test files and two of the maintainer's own. The check of each save sees parts that have gone, not changes inside one.

## Consequences

- **A forgotten tab keeps its file Locked,** as a forgotten Word does. `flarefs holders` says whose it is. A tab that crashes keeps its file **Locked** for 90 s, from its own user too.
- **A conflict leaves two files to merge by hand.** It's likeliest on phones and sleeping laptops, which drop connections in the background.
- **Security fixes arrive late:** when CryptPad ships them, then when the operator deploys again. The isolation has to hold meanwhile.
- **Operators have one more Worker to deploy and update,** and download about 625 MB each time.
- **Some files that would have been fine are refused,** and an old document could lay out slightly differently after an edit. An office on Excel 2019 or earlier will see odd author names on notes.

## Cost

This ADR changes no billable usage. The README's table gains the feature's when it's built.

The estimate below is for the README's office, at **10 edits a month for each of its 25 people, which is a guess,** rather than the 100 that S8's findings took from the README's uploads. Each is 30 minutes, saving every minute. That's 250 edits and 7,500 saves, at about 3 chunks a save, as a saved document shares few with the last one. DO duration, rows read and Worker CPU weren't estimated.

| Meter | Added a month | Against the README's office |
|---|---|---|
| DO requests | about 24k, nearly all chunk uploads | 0.88M becomes about 0.90M of the included 1M |
| Worker requests | about 24k | 0.2% of the included 10M |
| R2 Class A and Class B | about 23k and 1k | 2.3% and under 0.1% of the included amounts |
| DO rows written | up to about 0.25M, counting their removal later | 0.5% of the included 50M |
| R2 storage | about 4 GB of new chunks | about $0.07 a month for each month's worth that history keeps |
| Static assets | the editor's files | [free](https://developers.cloudflare.com/workers/static-assets/billing-and-limitations/) |

DO requests are the meter to watch: at 50 edits a month each, they would use up the included 1M. Conversion and the checks run in the browser, and cost nothing.
