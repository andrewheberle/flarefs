# FlareFS web app

A file manager in the browser for a **Volume** (ADR 0025), served by the Worker on a hostname of its own behind Cloudflare Access (ADR 0026). It's a single-page app in Preact, built with Vite into `dist/`, which the Worker serves through Workers Static Assets. Terms in bold are in the repo's `GLOSSARY.md`.

It's read-only for now: a start page of the **Volumes** the user may use, folders with breadcrumbs, sorting by name, date or size, and live updates, and downloads. Like the Go client, it opens a **Session** over the WebSocket and speaks `flarefs.v1`, but it isn't a **Device**: it sends no device ID, and keeps nothing beyond the page's memory. Downloads are plain links to the Worker's download route. `../server/README.md`, "Web access", sets up the hostname and Access.

## Run it locally

Needs Node 26 (`.node-version`), and `npm ci` in `../server` as well as here. The end-to-end tests are the quickest way to see it work:

```sh
npm ci
npx playwright install chromium   # once
npm run e2e                       # builds dist/, then starts wrangler dev and a stand-in for Access
```

To click around by hand, run the same stand-in for Access, `node e2e/access.mjs`, which publishes a key at `http://127.0.0.1:8790/cdn-cgi/access/certs` and signs JWTs at `/sign?email=<email>`. Then build the app (`npm run build`) and start `wrangler dev` in `../server` with the web settings that `playwright.config.ts` passes, which make `localhost` the web hostname and `127.0.0.1` the native one. Open `http://localhost:8788` with the JWT from `/sign` in a `CF_Authorization` cookie for `localhost`.

## Scripts

| Script | What it does |
|---|---|
| `npm run lint` | `tsc` and ESLint |
| `npm test` | vitest: the app's protocol handling, listings and live updates against a fake **Session**, sorting and routes |
| `npm run build` | builds the app into `dist/` |
| `npm run e2e` | builds, then runs Playwright against `wrangler dev` with a stand-in for Access |

`dist/.assetsignore` is the one file of `dist/` in git: it keeps the folder there before a build, as `wrangler` refuses to start without the Worker's assets directory. Vite copies it back from `public/` after emptying `dist/`.

`src/gen` is generated from `../proto` by `buf.gen.yaml`. Regenerate it with `npm run generate` in `../server`, and commit the result.
