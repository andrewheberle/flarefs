# FlareFS server

The Worker and the **Volume** Durable Object (design review §6). Terms in bold are in the repo's `GLOSSARY.md`.

## Run it locally

Needs Node 26 (`.node-version`).

```sh
npm ci                     # also runs `wrangler types`
echo "FLAREFS_TOKEN=$(openssl rand -hex 32)" > .dev.vars
npm run dev                # wrangler dev, with SQLite on disk under .wrangler/
```

`.dev.vars` is git-ignored; the token must be at least 32 characters. The **Volumes** served are listed in `FLAREFS_VOLUMES` in `wrangler.jsonc`. A client opens a **Session** with a WebSocket upgrade to `/v1/volumes/<volume ID>/session`, sending `Authorization: Bearer <token>`, then exchanges binary `flarefs.v1` messages from `../proto`.

## Scripts

| Script | What it does |
|---|---|
| `npm run lint` | `tsc`, ESLint and `buf lint` |
| `npm test` | vitest on workerd, with real SQLite |
| `npm run build` | bundles the Worker into `dist/` without deploying |
| `npm run generate` | regenerates `src/gen` from `../proto`; commit the result |
| `npm run dev` | runs the Worker locally |
