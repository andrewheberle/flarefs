# FlareFS logo kit

The logo is a folder with a lens flare cut through it. `GUIDELINES.md` says how to use it: clear space, minimum sizes, colours, and what not to do.

- `symbol/`: the symbol in colour, black, white, Deep Ink, Flare Gold, reversed and the small-size cut. Also the square avatar, favicon and app icon, as SVG and as PNGs at 64, 512 and 1024 px.
- `lockups/`: the horizontal, stacked and wordmark-only versions in colour, black, white, Deep Ink and reversed, as SVG with 1200 px PNGs. The `-reversed-transparent` files are for dark backgrounds, such as GitHub's dark theme.
- `web/`: the full web icon set, with `favicon.ico`, `favicon.svg` (gold in dark mode), PNG icons, `site.webmanifest` and `head-snippet.html`. The web app ships only the favicons and `apple-touch-icon.png` (`web/public/`). A manifest behind Cloudflare Access would be fetched without cookies and get the sign-in page.
- `src/`: `build.py` rebuilds the lockups and the reversed symbol from `symbol/flarefs-symbol.svg` and the outlined wordmark, `word-outlined.svg`. That file is `word.svg` (Noto Sans Bold, SIL Open Font License) after Inkscape's text-to-path.

The SVGs are the masters, and the PNGs are exported from them.
