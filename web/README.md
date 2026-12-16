# FlareFS web app

A file manager in the browser for a **Volume** (ADR 0025), served by the Worker on a hostname of its own (ADR 0026), where users sign in through the Worker's own OAuth server (ADR 0034). It's a single-page app in Preact, built with Vite into `dist/`, which the Worker serves through Workers Static Assets. Terms in bold are in the repo's `GLOSSARY.md`.

It's read-only for now: a start page of the **Volumes** the user may use, folders with breadcrumbs, sorting by name, date or size, and live updates, and downloads. Listings leave out dotfiles and files with Windows' hidden attribute until "Show hidden files" is ticked. Like the Go client, it opens a **Session** over the WebSocket and speaks `flarefs.v1`, but it isn't a **Device**: it sends no device ID, and keeps nothing beyond the page's memory except that choice, in the browser's `localStorage`. Downloads are plain links to the Worker's download route. The Worker keeps the sign-in in cookies the app can't read: when `/api/volumes` answers 401, the app sends the browser to `/login`, which comes back to the same page, and it asks for `/api/volumes` before each **Session** it opens, which also renews the sign-in. `../docs/deploying.md`, step 11, sets up the hostname and signing in.

## Run it locally

Needs Node 26 (`.node-version`), and `npm ci` in `../server` as well as here. The end-to-end tests are the quickest way to see it work:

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
| `npm test` | vitest: the app's protocol handling, listings and live updates against a fake **Session**, sorting, hidden files and routes |
| `npm run build` | builds the app into `dist/` |
| `npm run e2e` | builds, then runs Playwright against `wrangler dev` with a stand-in identity provider |

`dist/.assetsignore` is the one file of `dist/` in git: it keeps the folder there before a build, as `wrangler` refuses to start without the Worker's assets directory. Vite copies it back from `public/` after emptying `dist/`.

`src/gen` is generated from `../proto` by `buf.gen.yaml`. Regenerate it with `npm run generate` in `../server`, and commit the result.
