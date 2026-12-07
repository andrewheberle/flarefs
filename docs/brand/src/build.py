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
