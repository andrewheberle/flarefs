# FlareFS server

The Worker and the **Volume** Durable Object (design review §6). Terms in bold are in the repo's `GLOSSARY.md`.

## Run it locally

Needs Node 26 (`.node-version`).

```sh
npm ci                     # also runs `wrangler types`
echo "FLAREFS_TOKEN=$(openssl rand -hex 32)" > .dev.vars
npm run dev                # wrangler dev, with SQLite on disk under .wrangler/
```

`.dev.vars` is git-ignored; the token must be at least 32 characters. The **Volumes** served are listed in `FLAREFS_VOLUMES` in `wrangler.jsonc`. A client opens a **Session** with a WebSocket upgrade to `/v1/volumes/<volume ID>/session`, sending `Authorization: Bearer <token>`, then exchanges binary `flarefs.v1` messages from `../proto`. File content moves as chunks over plain HTTP, with the same token: `PUT` and `GET` `/v1/volumes/<volume ID>/chunks/<sha256>`, with the hash in lowercase hex and chunks of up to 4 MiB (design review §3.2.6). Locally, chunks go to an emulated R2 bucket under `.wrangler/`.

## Scripts

| Script | What it does |
|---|---|
| `npm run lint` | `tsc`, ESLint and `buf lint` |
| `npm test` | vitest on workerd, with real SQLite |
| `npm run build` | bundles the Worker into `dist/` without deploying |
| `npm run generate` | regenerates `src/gen`, and the client's `../client/internal/gen`, from `../proto` (needs Go too); commit the result |
| `npm run dev` | runs the Worker locally |
