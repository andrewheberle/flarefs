# FlareFS web app

A file manager in the browser for a **Volume** (ADR 0025), served by the Worker on a hostname of its own (ADR 0026), where users sign in through the Worker's own OAuth server (ADR 0034). It's a single-page app in Preact, built with Vite into `dist/`, which the Worker serves through Workers Static Assets. Terms in bold are in the repo's `GLOSSARY.md`.

It has a start page of the **Volumes** the user may use, folders with breadcrumbs, sorting by name, date or size, and live updates, downloads, and uploads. Listings leave out dotfiles and files with Windows' hidden attribute until "Show hidden files" is ticked. Like the Go client, it opens a **Session** over the WebSocket and speaks `flarefs.v1`, but it isn't a **Device**: it sends no device ID, and keeps nothing beyond the page's memory except that choice, in the browser's `localStorage`. Downloads are plain links to the Worker's download route. Moves and deletes can take several items at once. New folders, renames, moves and deletes go through the **Session** as a Windows client's do (ADR 0007): a rename or delete opens a **Handle** with delete access, never replaces anything, and is refused, shown as **Locked**, while a file is open elsewhere without sharing delete. The server doesn't push a **Session** its own changes, so the app applies them to the listing from the replies. Deleting a folder first lists everything inside, so the confirmation can count it, hidden items included, then deletes only what it counted. The Worker keeps the sign-in in cookies the app can't read: when `/api/volumes` answers 401, the app sends the browser to `/login`, which comes back to the same page, and it asks for `/api/volumes` before each **Session** it opens, which also renews the sign-in. An open **Session** renews its sign-in in place (ADR 0041) through `POST /v1/volumes/<volume>/session/renew`, as the app can't see its token to send `Renew`: the Worker renews the cookies if the access token expires within 5 minutes, and the **Volume**'s object renews the **Session**, after checking it's the cookie's **Principal**'s and **Grant**'s, and answers with the new expiry. The app renews before a call within 5 minutes of the expiry, which `HelloResult` gives, and once more after a call refused with `CODE_SIGN_IN_EXPIRED`. The server withholds pushes from an expired **Session**, so while the tab is visible a timer renews too; a hidden tab renews nothing, and renews at once when shown past the margin. A renewal that says the sign-in has ended sends the browser to `/login`, and one that says changes were missed (`caches_stale`) loads the folder again. `../docs/deploying.md`, step 11, sets up the hostname and signing in.

When the connection drops, the page stays as it was, with its listing dimmed, until the next **Session** has read the folder again. The selection and an open dialog stay too, and nothing can be changed meanwhile. A change that was under way may or may not have been made: the dialog says so, and never repeats it by itself. If the browser is signed in as someone else by then, the listing, the selection and the dialog are cleared.

Files to upload are chosen, or dragged onto a folder. Uploads work as the Go client's saves do. `src/chunker.ts` cuts a file into exactly the chunks the Go chunker does, so that they deduplicate against what **Devices** commit. The app asks the **Volume** which it lacks, sends those to `/v1/volumes/<volume>/chunks/<sha256>`, and then makes them the file's content in one call: a `CreateFile` for a new file (ADR 0050), or a **Commit** to one it replaces. Until then nothing has changed, so an upload that's cancelled or cut off leaves the folder as it was, and trying it again sends only what's left. A name that's taken stops the upload to ask whether to replace the file or keep both, and to ask again if the file has changed by the time the user chooses, and a file open elsewhere shows as **Locked**, with an offer to upload a copy beside it. Uploads go on as the user moves between a **Volume**'s folders, and stop when they leave the **Volume** or the page, which asks first where the browser lets it. An upload can't be cancelled once that call is sent. If the connection drops before the answer, the app checks by itself once it has reconnected: it compares what's at the file's path with what it sent, and shows the upload as done, or as failed and ready to try again. If something else is there by then, such as the file with someone's later changes, it can't tell, and says the file may not have been uploaded. If the browser is signed in as someone else when a dropped **Session** reconnects, nothing that was waiting is uploaded as them until they try it again. Whole folders can't be uploaded. An uploaded file's modified time is when it was uploaded.

The two chunkers are kept in step by `../client/internal/work/testdata/chunks.json`: recipes for content, with the chunks the Go chunker cuts it into, which both packages' tests check. The Go chunker's cuts are fixed, so it changes only to add a case: run `go test ./internal/work -run TestChunkVectors -update` in `../client`.

## Run it locally

Needs Node 26 (`.node-version`), with npm 11.16 or later, which Node 26.3 and later come with, and `npm ci` in `../server` as well as here. The end-to-end tests are the quickest way to see it work:

```sh
npm ci
npx playwright install chromium   # once
npm run e2e                       # builds dist/, then starts wrangler dev and a stand-in identity provider
```

To click around by hand, run the same stand-in identity provider, `node e2e/provider.ts`, on `http://127.0.0.1:8790`. It signs in whoever `/as?email=<email>` last named, `alice@example.com` at first, with no page of its own. Then build the app (`npm run build`) and start `wrangler dev` in `../server` with the settings that `playwright.config.ts` passes, which make `localhost` the web hostname and `127.0.0.1` the native one and the OAuth server's. Open `http://localhost:8788`, which signs you in through the stand-in.

## Scripts

| Script | What it does |
|---|---|
| `npm run lint` | `tsc` and ESLint |
| `npm test` | vitest: the app's protocol handling, staying connected, listings, live updates, changes and uploads against a fake **Session** and chunk store, the chunker, sorting, hidden files and routes |
| `npm run build` | builds the app into `dist/` |
| `npm run e2e` | builds, then runs Playwright against `wrangler dev` with a stand-in identity provider, and a second `wrangler dev` on port 8789 whose access tokens last a minute, for the test of renewing a **Session**'s sign-in |

`dist/.assetsignore` is the one file of `dist/` in git: it keeps the folder there before a build, as `wrangler` refuses to start without the Worker's assets directory. Vite copies it back from `public/` after emptying `dist/`.

`public/_headers` gives the app's files the Worker's policy, `nosniff` and `Referrer-Policy`, for when it doesn't run first (`run_worker_first` in `../server/wrangler.jsonc`). Change both together: an end-to-end test checks that each header in the file is what the Worker sends. `Strict-Transport-Security` comes only from the Worker. The build fails if it leaves a source map in `dist/`, as everything there is served.

`src/gen` is generated from `../proto` by `buf.gen.yaml`. Regenerate it with `npm run generate` in `../server`, and commit the result.
