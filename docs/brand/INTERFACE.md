# FlareFS interface rules

How the web app, its admin page, the Worker's own pages and the page that `flarefs login` ends on look, behave and speak. `GUIDELINES.md` covers the logo. The design was agreed in #851, and the app is moving to it one issue at a time, so a page that isn't there yet isn't a reason to depart from these rules.

Follow them for anything someone sees in `web/`, in `server/src/pages.ts` or in `client/internal/oauth/page.go`. If a change needs something they don't cover, or has to break one, say so in its PR.

## 1. Principles

- **A plain page under a Deep Ink header.** Colour marks what matters: what can be pressed, what's chosen, what needs care.
- **Files first.** Someone who only wants their files never has to learn how FlareFS works.
- **Never lose someone's place or work.** A dropped connection keeps the page and what was typed.
- **WCAG 2.2 AA**, in light and dark, at a desktop's and a phone's size, by keyboard alone.
- **Small.** The app is Preact with one hand-written stylesheet. No framework, and nothing loaded from another site.

## 2. Colour

Use a colour by its role, as a CSS variable, and never by its value in a component. Light and dark follow the browser's setting.

| Role | For | Light | Dark |
|---|---|---|---|
| `--page` | The page and dialogs | `#ffffff` | `#0f1829` |
| `--raised` | Notices, and boxes set apart from the page | `#f4f6f9` | `#18243c` |
| `--ink` | Text | `#16233b` | `#eef2f9` |
| `--muted` | Text that matters less | `#55607a` | `#a9b4c9` |
| `--line` | Lines between rows. Decoration only | `#dbe0e9` | `#2b3954` |
| `--edge` | Edges of fields and buttons | `#76819a` | `#7e8ba6` |
| `--select` | A chosen row | `#e6ebf5` | `#26375a` |
| `--hover` | Under the pointer | `#f4f6f9` | `#18243c` |
| `--action`, `--on-action` | A main button, and its text | `#16233b`, `#ffffff` | `#ffc233`, `#16233b` |
| `--focus` | The focus ring | `#16233b` | `#ffc233` |
| `--danger`, `--on-danger` | What can't be undone, errors, and text on that red | `#b3261e`, `#ffffff` | `#ff9a90`, `#16233b` |
| `--warn-bg`, `--warn-ink` | A warning's box, and its text | `#fff4d6`, `#4a3500` | `#3a2f12`, `#ffe3a1` |
| `--ok` | The edge of a notice that something was done | `#1b6b45` | `#7fd6a8` |

Contrast, measured. Text needs 4.5:1, and edges, icons and the focus ring need 3:1.

| Pair | Light | Dark |
|---|---|---|
| `--ink` on `--page` | 15.7 | 15.8 |
| `--ink` on `--select` | 13.1 | 10.5 |
| `--muted` on `--page` | 6.3 | 8.5 |
| `--muted` on `--select`, its worst case | 5.3 | 5.7 |
| `--on-action` on `--action` | 15.7 | 9.7 |
| `--danger` on `--page` | 6.5 | 8.7 |
| `--danger` on `--hover` | 6.0 | 7.6 |
| `--on-danger` on `--danger` | 6.5 | 7.7 |
| `--warn-ink` on `--warn-bg` | 10.6 | 10.5 |
| `--edge` on `--page` | 3.9 | 5.2 |
| `--edge` on `--raised` | 3.6 | 4.5 |
| `--ok` on `--raised` | 6.0 | 8.9 |

`--line` is 1.3:1 in light and 1.5:1 in dark, so nothing may depend on seeing it. Measure any new pair before using it.

**Three things keep their colours in both palettes:**

- **The header:** Deep Ink, with the reversed logo and white text. Its button edges are `#8d9ab3` (5.5:1), and its focus ring is Flare Gold.
- **The admin strip:** Deep Ink text on Flare Gold (9.7:1), so an admin always knows where they are.
- **The selection bar:** the same pair, with a 1 px Deep Ink edge, as gold alone is too faint against white.

Flare Gold is never text or an icon on a light page, nor a line that someone has to see. As decoration, it may be the edge of a warning, and of an upload that needs an answer. It's 1.6:1 on white and 1.5:1 on `--warn-bg`, so the words carry the meaning, and nothing is lost if the edge isn't seen.

Colour is never the only sign of something. A chosen row also has its tick, and an error has its words.

## 3. Type

Noto Sans, regular and semibold, from the site's own files (Latin only, 27 KB together). Names in other scripts fall back to the system's fonts.

| Use | Size | Weight |
|---|---|---|
| Page heading | 1.6rem, or 1.35rem on a phone | Semibold |
| Dialog heading | 1.25rem | Semibold |
| Heading in a page | 1.1rem | Semibold |
| Text | 15px, line height 1.45 | Regular |
| Fields | 16px, so that phones don't zoom in | Regular |
| Second line of a row on a phone, and details for support | 0.87 to 0.9rem | Regular |

- Every page has one level-one heading, and lines of text stay under 75 characters.
- Sentence case everywhere, and no labels in capitals.
- A key is the one thing shown in a fixed-width font.

## 4. Space, shape and movement

- The page is at most 1080 px wide, and the Worker's pages 34rem.
- Below 700 px it's the phone layout: tables become rows with a second line, dialogs come up from the bottom, and a dialog's buttons share its width.
- Corners: 6 px for buttons, fields and notices, 12 px for dialogs and the selection bar.
- Shadows only on what floats: dialogs, the selection bar and the upload list.
- Things to press are at least 36 px high, and 40 px or more for an icon, a tick box's label or a row.
- Movement only answers what someone did, for at most 0.2 seconds, and not at all for those who ask for less.
- Icons are 20 px outlines in the text's colour, drawn in the app's own SVG. One without words beside it has a name for screen readers.

## 5. Parts

**Header.** The logo, who's signed in, and at most two buttons. On a phone the email goes. **Admin** is on the start page's header, for admins only.

**Where you are.** The folders above, as links, then this one as the heading. On the admin page, the strip has the sections, and someone's **Grants** have a way back to the list.

**Buttons.** One main button at most in any place, filled. Others have an edge. One that leads to something that can't be undone has red text, and the one that does it, in its dialog, is filled red. In the selection bar, **Delete** is filled Deep Ink with white text instead, as red on gold is only 4.05:1. A button that can't be used now is turned off if it's soon to be back, and left out if the person can never use it.

**Links.** Whatever leads to a place with its own address is a link, so that Ctrl-click and middle-click open it in a new tab: a **Volume**, a folder, a file's name, the folders above, and the admin page's sections. A button does something.

**The list of files.** Rows highlight when chosen, Escape clears the choice, and what can be done with it is in the selection bar at the foot of the window.

**Dialogs.** The heading asks the question or names the thing. Focus starts in the first text field, or on the dialog. Escape and **Cancel** close it, and focus goes back to what opened it. The main button is last.

**Confirming what can't be undone:**

- The dialog says what stops, and what doesn't.
- The button names the act, such as **Revoke key**, never **OK** or **Yes**.
- To revoke a whole **Service account**, or everything of one person's, the admin types its name or their email first. Revoking one key, one **Grant** or one **Device** takes one button.

**A secret shown once** stays until the person ticks that they've saved it. Escape doesn't close it.

**Notices** sit above what they're about, with a coloured edge: grey to inform, gold to warn, green for done. A done notice says what was done, and gets the focus.

**Loading.** Words, with grey shapes where the content will be. Never a spinner alone.

**Nothing here.** Say what's empty, and what to do about it if they can do anything.

**Uploads.** The ones that need an answer come first, with a count.

**Focus** goes to the new page's heading on moving, and to the results after a search. After something is removed, it goes to the notice or the next row, never to a button that does something else.

**Nothing covers the focus.** What has the focus is scrolled clear of anything that floats or sticks, such as the toolbar, the selection bar and the upload list, however tall it is at the time. Browsers don't do this by themselves, and axe can't detect it (WCAG 2.4.11).

**Screen readers** are told of loading, the connection, how many are chosen, and what was done, as status messages. Only what needs someone at once is an alert.

## 6. When something fails

In this order:

1. **What happened,** in plain words, and not as the person's fault.
2. **What to do,** as a button where there's one: **Try again**, **Sign in again**.
3. **Details for support,** small and muted, for someone to send to their helpdesk:
   - A **reference**: the request's Ray ID, without the data centre's code. The Worker writes the same one in its log line. When nothing answered, there's none, and it's left out.
   - The **time**, in UTC.
   - A **short reason**, such as "Sign-in refused (access_denied)".

- Show the details in full, never folded away, as people send a screenshot. The app adds **Copy details**. The Worker's pages run no script, so one click selects them.
- The reason comes from a fixed list. Never a token or key, an email, a file's name, or text taken from the address, which anyone can write.
- Leave the details out where nothing failed: a name that's taken, a folder that's gone, a **Volume** that isn't theirs, or signing out.
- An error the Worker didn't expect gets the same page, never a bare status.

## 7. Words

- Short, plain and calm. Say "couldn't", not "failed to". No "Oops", no "please", no exclamation marks.
- A button says what it does, with a verb first: **Upload**, **New folder**, **Delete 3 items**. The same word is used all the way through: **Revoke** leads to "Revoked".
- Say what someone can do next. If they can do nothing, say who can: "whoever runs FlareFS".
- `GLOSSARY.md`'s terms, but not all of them to everyone:

| In the glossary | To someone using files | To an admin |
|---|---|---|
| **Volume** | Volume | Volume |
| **Generation**, **Generation history** | Earlier versions | |
| **Locked** | Locked, with why: "as it's open elsewhere" | |
| **Editor**, **Viewer** | "You can view this Volume but not change it" | Can edit, can view |
| **Session** | Not used. Say "connected" or "connection" | Session |
| **Grant**, **Device**, **Service account** | Not used | As they are, with a line that explains them |
| Garbage collection | Not used | Clean-up |

The glossary avoids "versions" as a term, as the code and docs need one name for a **Generation**. The interface says "earlier versions" on purpose, as that's what people look for.

- "There's no bin here", as people expect one: say how long a deleted file can be got back, and how.
- Dates as "27 Dec 2026, 4:12 pm" in the person's own time, and UTC only in details for support.

## 8. The pages around signing in

The Worker's own: signing in, giving an agent access, signing out and errors. The client's: the page that `flarefs login` ends on. They have the same header, colours and type, but no script, as their security policy forbids it.

- **Giving access** says what the agent could read, whose emails it could see, that it can't change anything, and where the access goes. It always says that nobody has checked the name the agent gave itself, even when its address is known.
- **Signed out** says that the account used to sign in may still be signed in.

## 9. Checking a change

- At 1280 and 390 px wide, in light and dark.
- By keyboard alone: everything can be reached, and focus is always visible and never lost.
- With Tab and with Shift+Tab, through a list longer than the window, with files chosen and with uploads showing: nothing that floats or sticks covers what has the focus.
- With axe, for WCAG 2.2 AA and its best practices. The end-to-end tests are the place for it.
- With a very long name, an empty list, thousands of items, a dropped connection, and as a **Viewer**.
