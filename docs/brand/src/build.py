"""Rebuilds the lockups and the reversed symbol from symbol/flarefs-symbol.svg and the
outlined wordmark (word-outlined.svg, made from word.svg with Inkscape's text-to-path).
Run it from this folder: python3 build.py"""
import re
INK, GOLD, WHITE = "#16233B", "#FFC233", "#FFFFFF"
word = re.search(r'\sd="([^"]+)"', open("word-outlined.svg").read()).group(1)
sym = re.search(r'\sd="([^"]+)"', open("../symbol/flarefs-symbol.svg").read()).group(1)
def svg(vb, body, bg=None):
    rect = f'<rect x="{vb.split()[0]}" y="{vb.split()[1]}" width="{vb.split()[2]}" height="{vb.split()[3]}" fill="{bg}"/>' if bg else ""
    return f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="{vb}"><title>FlareFS</title>{rect}{body}</svg>\n'
def S(fill, t=""):  return f'<path fill="{fill}" fill-rule="evenodd" transform="{t}" d="{sym}"/>' if t else f'<path fill="{fill}" fill-rule="evenodd" d="{sym}"/>'
def W(fill, t):     return f'<path fill="{fill}" transform="{t}" d="{word}"/>'
s = 104/129
h_t = f"matrix({s:.4f} 0 0 {s:.4f} {272-16.2*s:.2f} {188-200*s:.2f})"
s2 = 72/129
v_t = f"matrix({s2:.4f} 0 0 {s2:.4f} {200-597.539*s2/2-16.2*s2:.2f} {316-200*s2:.2f})"
out = {
 "flarefs-horizontal.svg": svg("0 0 778 256", S(INK)+W(INK,h_t)),
 "flarefs-horizontal-reversed.svg": svg("0 0 778 256", S(GOLD)+W(WHITE,h_t), INK),
 "flarefs-horizontal-white.svg": svg("0 0 778 256", S(WHITE)+W(WHITE,h_t)),
 "flarefs-stacked.svg": svg("0 24 400 316", S(INK,"translate(72 0)")+W(INK,v_t)),
 "flarefs-stacked-reversed.svg": svg("0 24 400 316", S(GOLD,"translate(72 0)")+W(WHITE,v_t), INK),
 "flarefs-wordmark.svg": svg("8 56 614 152", W(INK,"translate(0 0)")),
 "flarefs-symbol-reversed.svg": svg("0 0 256 256", S(GOLD), INK),
}
for k,v in out.items():
    open(("../symbol/" if "symbol" in k else "../lockups/")+k,"w").write(v)
import re as _re
for n in ("flarefs-horizontal-reversed","flarefs-stacked-reversed"):
    open(f"../lockups/{n}-transparent.svg","w").write(_re.sub(r'<rect [^>]*/>','',out[n+".svg"],count=1))

# Social preview card: the reversed horizontal lockup and the tagline on Deep Ink.
# The master is 1280x640 (GitHub's social preview); the 1200x630 Open Graph card
# is a centred crop of it. The lockup's ink is x 24-754, y 48-208, so X (half the
# folder height) is 80. The lockup is centred across, the block sits a little
# above the middle, and the tagline's cap height starts X below the folder.
# To change the tagline, edit tagline.svg and run this again: with Inkscape on
# the PATH it outlines the tagline and exports the PNGs.
import os, shutil, subprocess
inkscape = shutil.which("inkscape")
here = os.path.dirname(os.path.abspath(__file__))
def run(*args):
    subprocess.run([inkscape, *args], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
if inkscape:
    run(f"{here}/tagline.svg", "--export-text-to-path", "--export-plain-svg", f"--export-filename={here}/tagline-outlined.svg")
TAG = "#C5CBD6"  # Deep Ink lifted towards white: quieter than the name, 9.6:1 on ink
tag = re.search(r'\sd="([^"]+)"', open("tagline-outlined.svg").read()).group(1)
logo = f'<g transform="translate(251 132)">{S(GOLD)}{W(WHITE,h_t)}</g>'
tagline = f'<path fill="{TAG}" transform="translate(640 383)" d="{tag}"/>'
os.makedirs("../social", exist_ok=True)
social = {
 "flarefs-social.svg": svg("0 0 1280 640", logo+tagline, INK),
 "flarefs-social-og.svg": svg("40 5 1200 630", logo+tagline, INK),
}
for k,v in social.items():
    open("../social/"+k,"w").write(v)
if inkscape:
    for k,(w,h) in {"flarefs-social": (1280,640), "flarefs-social-og": (1200,630)}.items():
        run(f"{here}/../social/{k}.svg", "--export-type=png", f"--export-width={w}", f"--export-height={h}", f"--export-filename={here}/../social/{k}.png")
else:
    print("Inkscape isn't on the PATH: tagline-outlined.svg and the social PNGs were not rebuilt")
