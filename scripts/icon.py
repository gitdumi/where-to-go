# Builds internal/web/src/icon.svg: "wd" over "wg" as Sora ExtraBold outlines.
# Needs fonttools and brotli (pip install fonttools brotli). Usage:
#   python scripts/icon.py internal/web/static/fonts/sora-latin.woff2 > internal/web/src/icon.svg
# then render the PNGs with rsvg-convert (see the icons in internal/web/static/icons).
import sys
from fontTools.ttLib import TTFont
from fontTools.varLib.instancer import instantiateVariableFont
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.pens.boundsPen import BoundsPen
from fontTools.pens.transformPen import TransformPen

font = TTFont(sys.argv[1])
if 'fvar' in font:
    font = instantiateVariableFont(font, {"wght": 800})
gs = font.getGlyphSet()
cmap = font.getBestCmap()

def row(text):
    x = 0; parts = []
    for ch in text:
        name = cmap[ord(ch)]
        parts.append((name, x))
        x += gs[name].width
    bp = BoundsPen(gs)
    for name, dx in parts:
        gs[name].draw(TransformPen(bp, (1,0,0,1,dx,0)))
    return parts, bp.bounds  # xmin,ymin,xmax,ymax (y up)

rows = [row("wd"), row("wg")]
GAP = 70  # font units between the rows' ink
# y-down layout: row1 ink top at 0
layout = []
y = 0
for parts, (x0,y0,x1,y1) in rows:
    base = y + y1          # baseline in y-down coords: top of ink + ascent of ink
    layout.append((parts, x0, x1, base))
    y = base - y0 + GAP    # bottom of ink (descender) + gap
total_h = y - GAP
total_w = max(x1-x0 for _,x0,x1,_ in layout)
TARGET = 300
s = TARGET / max(total_w, total_h)
ox = 256; oy = 256 - total_h*s/2
paths = []
for parts, x0, x1, base in layout:
    rx = ox - (x1+x0)/2*s   # centre each row on its ink
    for name, dx in parts:
        pen = SVGPathPen(gs)
        gs[name].draw(TransformPen(pen, (s,0,0,-s, rx+dx*s, oy+base*s)))
        paths.append(pen.getCommands())
d = " ".join(paths)
print(f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">
  <!-- "wd" over "wg" in Sora ExtraBold (outlines, so no font is needed), in the
       title's Rose Pine gradient on the Moon background. Generated from
       internal/web/static/fonts/sora-latin.woff2. -->
  <defs>
    <linearGradient id="g" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0" stop-color="#c4a7e7"/>
      <stop offset="0.3" stop-color="#eb6f92"/>
      <stop offset="0.55" stop-color="#f6c177"/>
      <stop offset="0.8" stop-color="#9ccfd8"/>
      <stop offset="1" stop-color="#3e8fb0"/>
    </linearGradient>
  </defs>
  <rect width="512" height="512" fill="#232136"/>
  <path fill="url(#g)" d="{d}"/>
</svg>''')
