# FlareFS logo guidelines

## 1. The logo

**Idea:** a folder with a lens flare cut through it, meaning your files, lit up on every machine.

The flare is a hole, not a drawing on top. Whatever sits behind the logo shows through it, so the symbol stays one solid shape in every colour.

| Version | File | Use it for |
|---|---|---|
| Horizontal (primary) | `lockups/flarefs-horizontal.svg` | README header, web app header, docs |
| Stacked | `lockups/flarefs-stacked.svg` | Square spaces: avatars with the name, square posts, title slides |
| Social card | `social/flarefs-social.svg` | Link previews: GitHub's social preview (1280 × 640), and the Open Graph and X cards (`flarefs-social-og`, 1200 × 630) |
| Symbol | `symbol/flarefs-symbol.svg` | Avatars, app icon, anywhere the name is already nearby |
| Symbol, small-size cut | `symbol/flarefs-symbol-small.svg` | Anything under 32 px: favicon, tray icon, small Explorer icon |
| Wordmark | `lockups/flarefs-wordmark.svg` | Only where the symbol is already shown separately |

Every version comes in colour, black, white and reversed (Flare Gold symbol and white name on Deep Ink). Use the SVGs wherever you can, and the PNGs only where SVG isn't accepted.

## 2. Clear space

Keep a clear zone of **X** on every side, where **X is half the height of the folder**. The zone grows and shrinks with the logo. Nothing else (text, edges, other logos) goes inside it.

## 3. Minimum size

| Version | Screen | Print |
|---|---|---|
| Horizontal | 120 px wide | 25 mm wide |
| Stacked | 64 px wide | 15 mm wide |
| Symbol | 32 px | 8 mm |
| Small-size cut | 16 px | 5 mm |

## 4. Colour

| Name | HEX | RGB | CMYK | Nearest Pantone* |
|---|---|---|---|---|
| Deep Ink (primary) | `#16233B` | 22 35 59 | 63 41 0 77 | 533 C |
| Flare Gold (accent) | `#FFC233` | 255 194 51 | 0 24 80 0 | 123 C |

\* The Pantone matches are approximate. Check them against a swatch book before printing.

**Approved pairs**

- Deep Ink on white or a light background (contrast 15.7:1)
- Flare Gold symbol with a white name on Deep Ink (gold on ink is 9.7:1)
- White on Deep Ink, or on any dark photo area
- Deep Ink text on Flare Gold, in the interface only (9.7:1): the admin strip, the selection bar, and main buttons in dark mode (`INTERFACE.md`)
- Black on white, for one-colour print

**Never put Flare Gold on white.** At 1.6:1 the contrast is too low. Gold is only for use on Deep Ink or other dark backgrounds. In the interface, what's read on a gold bar or button is the Deep Ink on it, and the bar that floats over a white page has a Deep Ink edge. Gold may also be the edge of a warning there, as decoration only.

The gold is a yellow-gold on purpose. Keep it away from Cloudflare orange (`#F38020`), so the logo isn't read as Cloudflare's own.

## 5. Typography

- **Wordmark:** Noto Sans Bold, tracking −4/180 em, converted to outlines. Always use the artwork files; don't retype the name.
- **Docs and web app:** Noto Sans, with the system UI stack (`system-ui, -apple-system, "Segoe UI", sans-serif`) as the fallback.
- **Licence:** Noto Sans is under the SIL Open Font License, which allows logo use.

## 6. Don'ts

- Don't stretch, squash, rotate or skew the logo.
- Don't recolour it outside the two brand colours.
- Don't fill in the flare, or put a different shape in its place.
- Don't add shadows, outlines, gradients or glows.
- Don't change the size or spacing between the symbol and the name.
- Don't use the full symbol below 32 px. Use the small-size cut instead.
- Don't put the logo on a busy background without a solid Deep Ink panel behind it.
- Don't put a cloud next to it or draw one into it.

## 7. Masters

The SVGs in this kit are the master files, and every other file is exported from them. `src/build.py` rebuilds the lockups and the social card from `symbol/flarefs-symbol.svg`, the outlined wordmark and the outlined tagline.
