# Notes for the final triage of #851

Working notes from the design session, to be turned into the issue's outcome. Not posted to the issue yet.

## Agreed with the maintainer (2026-12-27)

1. **Mock-ups live in `docs/design/`** while the design is worked on. Once it's built, only the rules and pictures are kept.
2. **Direction:** A (Deep Ink header over a neutral page), with the gold selection bar from C. The folder tabs of C were turned down.
3. **Admin page:** the same components as the file browser, with a clearly marked header.
4. **Locked in the listing is left out of this design.** A listing doesn't say which files are **Locked**, so it needs a change on the server and an issue of its own. Read-only can be shown now, from the entry's attributes.
5. **#822 and #324 wait for this design. #773 can go ahead,** as it mostly removes buttons. Both were marked as blocked by #851 on GitHub on 2026-12-27.

## Faults found (for `fix` issues)

Seen in the app at `acaab4f`, on a local Worker with invented data.

1. A dropped connection clears the listing, the selection and any open dialog, with what was typed in it. Only the listing comes back.
2. Keyboard focus is lost on opening a **Volume** or folder, on going back, and on stepping into a folder in the Move dialog.
3. After a delete, focus lands on **Upload**, so Enter opens the file chooser.
4. The **Volume**'s ID shows in place of its label while connecting and reconnecting.
5. "Loading…", "Connecting…" and the number selected aren't announced to a screen reader.
6. When the start page can't load, it shows "the server answered 500" and offers no way to try again.
7. Rename, Move and Delete scroll out of view in a long folder.
8. **Sign out** wraps onto a line of its own on a phone.
9. The Worker's own pages are light only.
10. Text fields' borders have a contrast of 1.26:1 in light and 1.45:1 in dark. WCAG 1.4.11 asks for 3:1.

axe found no WCAG failures, only a missing level-one heading on most pages.

## Suggestions (for `feat` issues)

- No header or logo, and signing out only from the start page.
- Selected rows aren't highlighted, Shift-click doesn't select a range, and Escape doesn't clear the selection.
- Checkboxes are 13 px and links 18 px high, which is small for a finger.
- Each upload conflict is answered separately, and **Replace** is offered for a file that can't be replaced.
- 3,000 items load in about a second, with no filter or search.
- A dialog's main button looks the same as Cancel.
- The delete dialog names "the FlareFS client", which people on the web may not have.

## Measured for the font decision

Noto Sans, Latin only, as WOFF2: 13.1 KB for regular and 13.5 KB for semibold, or 37.7 KB for one variable file. The app's script is 47.5 KB compressed. Names in other scripts would fall back to the system's fonts.

## A file's dialog (asked for on 2026-12-27, a future feature)

Clicking a file's name opens a dialog about it, where now it opens or downloads the file. **Open** (for what a browser can show) and **Download** move into the dialog, and the listing keeps its download button. The maintainer accepted the extra click. The name stays a link to the file, so Ctrl-click and middle-click open it directly, as they do now. This changes how the app works, so it's a `feat` of its own, apart from the restyle.

| Part | What it needs |
|---|---|
| Size, dates, read-only, and the actions | Nothing new: the listing has them |
| Preview of an image | The download route already sends images inline. Each preview reads the whole file, so a limit on size needs weighing |
| Last saved by, and on which machine | `ListGenerations` already gives them for the current **Generation**, where they were recorded |
| Earlier versions, and restoring one | #324, which has the brief. The dialog would be where a file's history lives. Its brief leaves out who saved each version, which the server now gives |
| Locked, by whom and where | Nothing new on the server: `ListHolders` gives each holder, their machine and **Share mode**, and a **Viewer** may call it. An issue of its own |

- A **Viewer** gets no changes, earlier versions or names of who saved the file, as `GLOSSARY.md` says a **Viewer** can't see who saved what. A **Viewer** is told who has a file open, and on which machine, as an **Editor** is: ADR 0043 lets whoever can read a file look that up, and the server allows it. (Decided by the maintainer in the review of #853, in place of an earlier answer to leave the name out.)
- "Earlier versions" is what the page says for **Generation history**. The glossary avoids "versions" as a term, so the interface's wording rules should say that this is on purpose.
- The brand guide says never to put gold on white. The maintainer accepted Deep Ink text on gold (9.7:1) for the selection bar and the admin strip, with a thin (1 px) Deep Ink edge on the bar. Add a line to the guide's rule for this.

## The mock-ups

`mockups/index.html` holds every screen drawn in the agreed style. The file browser's 33 are done, and the maintainer approved them on 2026-12-27. The admin page's (`admin.js`) were approved the same day. The Worker's own pages (`signin.js`) were approved the same day. Nothing is left to draw.

How the review's faults are answered in them:

| Fault | In the mock-ups |
|---|---|
| 1. A dropped connection clears the page | The listing stays, dimmed, under a notice, and changes are turned off. The app should keep the selection and any open dialog too, which isn't drawn |
| 2. Focus lost on moving | Focus goes to the new page's heading |
| 3. Focus on Upload after a delete | Not drawn. It should go to the heading or the next row |
| 4. The ID in place of the label | The label shows throughout, as the check before connecting already gives it |
| 5. Nothing announced | Loading, the connection and the number selected are status messages |
| 6. No way to try again | **Try again** on the start page and the listing |
| 7. Actions scroll away | The gold bar stays at the foot of the window |
| 8. Sign out wraps | It has a place in the header |
| 10. Faint field borders | `#76819a` in light and `#7e8ba6` in dark |

Fault 9 is answered by the Worker's pages, which follow the browser's light or dark setting.

Changes to how the app works, all accepted by the maintainer on 2026-12-27:

1. **Sign-in ended:** the app goes straight to signing in now. The mock-up asks first, only when uploads would be lost.
2. **Leaving while uploading:** the app's own dialog, in place of the browser's, when moving within the app. Closing the tab still gets the browser's.
3. **Admin** is a button in the start page's header, for admins only (#819 says a link on the start page).
4. **Uploads that need an answer** come first, with a count.

### The admin page

Differences from the briefs, all accepted by the maintainer on 2026-12-27:

1. **An old sign-in (#820, #821):** one notice at the top with one **Sign in again** button, and the change buttons gone until then. The brief has every change button say it.
2. **Grants opens with everyone (#821).** The maintainer asked on 2026-12-27 for a paged list of people, narrowed by any part of an email, so that someone whose surname isn't known can be found. The same field takes a **Device** ID. #821 has such a list out of scope, so it has to change. The server's part is #852: no route lists everyone yet, though the keys in KV give each email and its number of **Grants**. Only emails can be searched, as names aren't kept.
3. **What an account can do (#820)** is one choice of four, so `backup` can't be picked with another scope.
4. **A key close to expiring** is marked with the days it has left. The mark appears once 30 days or fewer are left. The mock-up's example has 18.

What building them needs:

- **#821 needs #852, a change on the server.** Besides the list of people, the Grants route gives `client` as the client's ID, which says nothing to a person. It has to say whether it's a computer, the web app or an agent, and an agent's name, which the agent chose for itself, so the page says "calls itself".
- The page can't tell which **Grant** is its own browser's, so the dialog says that a web **Grant** of one's own may be.
- An account whose keys have all gone stays in the list, and is shown as unusable.
- Room for **Devices**, **Device settings** and **Guest links**: three tabs fill a phone's width, so more would wrap onto a second row.

### The Worker's own pages

**Details for support** (asked for by the maintainer on 2026-12-27): someone who calls their helpdesk needs something to report, without being scared by it. So where something fails, a friendly message and a button come first. Below them, small and muted, are a reference, the time in UTC and a short technical reason.

- **It's always shown,** not folded away, so that a screenshot has it. In the app it has a **Copy details** button. The Worker's pages run no script, so there one click selects it all.
- **The reference is the request's Ray ID,** without the data centre's code at its end. `docs/operating.md` already uses it to find a request's trace. Cloudflare's docs say that the logs keep it as `$metadata.rayId` for each request, "when available", and don't say that each log line has it. So the Worker should also write it in the log line of the refusal or error itself, with the same short reason as the page. To try on a deployment: that it's in the request the Worker gets, and matches what the browser gets.
- **An unexpected error gets the same page.** Today the browser gets Cloudflare's error page, or the bare words "Server misconfigured".
- **When nothing answered there's no Ray ID,** so only the time and the reason are shown. The app also can't read the Ray ID of its own WebSocket connection, so a listing or a change that fails over that needs the server to send a reference, such as when the connection opens.
- **The reason comes from a fixed list.** Never a token, a file's name, an email, or text from the address, which anyone can write.
- **Not shown where nothing failed:** a name that's taken, a folder that's gone, a Volume that isn't theirs, or signing out.

Differences from today, all accepted by the maintainer on 2026-12-27:

1. **Noto Sans, from a file of its own.** Decided on 2026-12-27, after first being drawn with the system's font. The files are 13.1 KB and 13.5 KB, fetched once by each browser and then kept. Building them into the pages would send them every time, as those pages are never cached. It needs:
   - `font-src 'self'` in the pages' policy.
   - A long lifetime for the app's files with a hash in their name, which `serveApp` doesn't set today. That would also save checking the script and styles again on each visit.
   - The font on the API's hostname too, for the consent page and the sign-in errors there. Only the web hostname serves the app's files (ADR 0026), so this is a small exception to it, for the fonts alone. A browser keeps a copy for each hostname.
   - **Cloudflare Fonts was weighed and turned down.** It only rewrites links to Google Fonts in a page, to serve them from the site's own zone. It puts its styles inside the page, which both the app's policy and the Worker's pages' refuse, each operator would have to turn it on for their zone, and where it can't act the page falls back to Google. Files of our own give the same result with a stricter policy.
2. **Consent says more:** that the agent can also read earlier versions and deleted files where the person can edit, that it can't change anything, whose emails it could see, and that it chose its own name and nobody has checked it. Today's page says none of these. #854 limits how long a name can be.
3. **Signed out** says that the person may still be signed in to the account they used, as signing out of FlareFS doesn't end that.
4. **Each ending has a button,** where today it's a link, and says what to do next.

The sign-in page is #822's, with its wording. The words may need checking against its brief when it's built.

`flarefs login` ends on a page of the client's own (`client/internal/oauth/page.go`), which copies the Worker's look. It isn't part of #851, but should follow, so that the two don't drift apart.

The delete dialog's wording about restoring needs changing again once #324 is built.

## For step 5: what goes beyond the restyle

The maintainer asked on 2026-12-27 for the split into issues to say which parts of the mock-ups need follow-up issues. These don't block other work, and nothing waits for them except where the table says so. Each takes the design into account when it's built, and links to its mock-up.

| In the mock-ups | Follow-up |
|---|---|
| A click on a file opens its dialog, with size, dates, folder and actions | New `feat`. The app has all it needs |
| Preview of an image in that dialog | New `feat`, after the dialog. Needs a limit on size |
| Last saved by, and on which machine | New `feat`, after the dialog. The server already gives it |
| Earlier versions in that dialog, and restoring one | #324, whose brief needs the dialog, and who saved each version |
| **Locked** in the dialog, with who has the file open and where, for an **Editor** and a **Viewer** | New `feat`, after the dialog. `ListHolders` already gives it |
| **Locked** in the listing | New `feat`, with a server part, as a listing doesn't say it |
| The app asks before signing in again, when uploads would be lost | New `feat` |
| The app's own dialog on leaving a **Volume** while uploading | New `feat` |
| Uploads that need an answer come first, with a count | New `feat` |
| Everyone with a **Grant**, found by part of an email, and what each client is | #852 (server). #821's page needs it, so #821 waits for it |
| A key close to expiring is marked | Part of #820, from 30 days before |
| The rest of the admin page | #819, #820 and #821, with their briefs updated |
| The sign-in page, with **Keep me signed in** | #822, whose brief needs the mock-up |
| The Worker's other pages: dark mode and the new look | Part of the restyle. Dark mode is fault 9, so it's a `fix` |
| **Details for support** on the Worker's pages, with a page for unexpected errors | New `feat` on the server, with the way to look one up in `docs/operating.md` |
| **Details for support** in the app | New `feat`, after the server's. Uploads that fail should give them too, which isn't drawn |
| Noto Sans, on the app and the Worker's pages, with a long lifetime for files with a hash in their name | Part of the restyle |
| What the consent page says | New `feat`, as it tells people more about what they allow |
| The page that `flarefs login` ends on | New `feat` for the client, after the Worker's pages |

The review's faults and the restyle itself are split separately, as `fix` and `feat`.

**How later work finds the design:** the rules are in `docs/brand/INTERFACE.md`, and `AGENTS.md` now says to read them before changing what someone sees. They stand by themselves, as the mock-ups go out of date once the app is built.

**No ADR is needed from this session.** Serving a font from the site's own files is easy to undo. How the admin page's code is kept apart was decided in #814, and #819 already amends ADR 0025 for it. The one exception to ADR 0026, the fonts on the API's hostname, belongs with the change that makes it.

## The prototypes

The three first directions, and the one picked with the file's dialog, were throwaway, so they aren't in this folder.
