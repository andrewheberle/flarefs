# FlareFS logo kit

The logo is a folder with a lens flare cut through it. `GUIDELINES.md` says how to use it: clear space, minimum sizes, colours, and what not to do. `INTERFACE.md` has the rules for the web app, its admin page and the pages around signing in: colours by role, type, parts and wording.

- `symbol/`: the symbol in colour, black, white, Deep Ink, Flare Gold, reversed and the small-size cut. Also the square avatar, favicon and app icon, as SVG and as PNGs at 64, 512 and 1024 px.
- `lockups/`: the horizontal, stacked and wordmark-only versions in colour, black, white, Deep Ink and reversed, as SVG with 1200 px PNGs. The `-reversed-transparent` files are for dark backgrounds, such as GitHub's dark theme.
- `web/`: the full web icon set, with `favicon.ico`, `favicon.svg` (gold in dark mode), PNG icons, `site.webmanifest` and `head-snippet.html`. The web app ships the favicons, `apple-touch-icon.png`, `site.webmanifest` and its icons (`web/public/`), which the Worker serves without a sign-in, as browsers fetch a manifest without cookies.
- `social/`: the social card for link previews: the reversed horizontal lockup and the tagline on Deep Ink. `flarefs-social` is 1280 × 640, for GitHub's social preview, and `flarefs-social-og` is its 1200 × 630 crop, for Open Graph and X. Open `preview.html` to see it at the sizes link previews show it.
- `src/`: `build.py` rebuilds the lockups, the reversed symbol and the social card from `symbol/flarefs-symbol.svg` and the outlined wordmark, `word-outlined.svg`. That file is `word.svg` (Noto Sans Bold, SIL Open Font License) after Inkscape's text-to-path. The tagline works the same way: edit `tagline.svg` (Noto Sans Regular) and run `python3 build.py` from `src/`. With Inkscape on the PATH, it outlines the tagline into `tagline-outlined.svg` and exports the social PNGs.

The SVGs are the masters, and the PNGs are exported from them.
