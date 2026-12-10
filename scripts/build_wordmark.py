"""Build the lattice wordmark and mark as SVG (docs/img/lattice*.svg).

usage: python3 scripts/build_wordmark.py Figtree[wght].ttf docs/img

Writes lattice.svg (ink word, for light grounds), lattice-on-ink.svg (white
word, for dark grounds) and lattice-mark.svg (the cube alone, square, for
icons). The word is Figtree SemiBold, outlined, so the files need no font;
the dot of the i is replaced by the cube: the isometric unit cell,
ball and stick, seven atoms and nine bonds, in the ACTAVA gradient. The
proportions are the design canvas's: the cube is MARK_EM of the font size
tall and sits GAP_EM above the stem of the dotless i. Needs fontTools.
"""
import math
import os
import sys

from fontTools.pens.boundsPen import BoundsPen
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.pens.transformPen import TransformPen
from fontTools.ttLib import TTFont
from fontTools.varLib.instancer import instantiateVariableFont

WGHT = 600
TRACKING_EM = -0.01
MARK_EM = 0.34 * 20.2 / 18   # the canvas: 0.34em for 18 units of an atom-to-atom span of 20.2
GAP_EM = 0.08
STOPS = ["#FF6662", "#FF1A73", "#A72F7E"]
BOND_U, ATOM_U = 1.5, 2.1
C30 = math.cos(math.pi / 6)
ATOMS = [(0, -8), (8 * C30, -4), (8 * C30, 4), (0, 8), (-8 * C30, 4), (-8 * C30, -4), (0, 0)]
BONDS = [(0, 1), (1, 2), (2, 3), (3, 4), (4, 5), (5, 0), (6, 5), (6, 1), (6, 3)]
SPAN = 16 + 2 * ATOM_U     # the cube's height in its own units, atoms included
INK, PAPER = "#000000", "#FFFFFF"


def f(n):
    return f"{n:.2f}".rstrip("0").rstrip(".")


def cube_svg(cx, top, height, gid):
    """The cube's bonds and atoms, scaled to height, centred on cx, its top at top."""
    k = height / SPAN
    pts = [(cx + x * k, top + (y + SPAN / 2) * k) for x, y in ATOMS]
    bonds = "".join(f"M{f(pts[a][0])} {f(pts[a][1])}L{f(pts[b][0])} {f(pts[b][1])}" for a, b in BONDS)
    atoms = "".join(f'<circle cx="{f(x)}" cy="{f(y)}" r="{f(ATOM_U * k)}"/>' for x, y in pts)
    return (f'<g fill="url(#{gid})" stroke="url(#{gid})">'
            f'<path d="{bonds}" fill="none" stroke-width="{f(BOND_U * k)}" stroke-linecap="round"/>'
            f'<g stroke="none">{atoms}</g></g>')


def gradient(gid, x0, y0, x1, y1):
    stops = "".join(f'<stop offset="{f(i / 2)}" stop-color="{c}"/>' for i, c in enumerate(STOPS))
    return (f'<linearGradient id="{gid}" gradientUnits="userSpaceOnUse" x1="{f(x0)}" y1="{f(y0)}" '
            f'x2="{f(x1)}" y2="{f(y1)}">{stops}</linearGradient>')


def word(font):
    """The word's outline path in font units (y up flipped to y down), the
    dotless i's ink centre and stem top, and the word's advance."""
    gs, cmap, hmtx = font.getGlyphSet(), font.getBestCmap(), font["hmtx"]
    upm = font["head"].unitsPerEm
    pen, x, i_centre, i_top = SVGPathPen(gs), 0.0, 0.0, 0.0
    for ch in "lattıce":
        name = cmap[ord(ch)]
        gs[name].draw(TransformPen(pen, (1, 0, 0, -1, x, 0)))
        if ch == "ı":
            b = BoundsPen(gs)
            gs[name].draw(b)
            i_centre, i_top = x + (b.bounds[0] + b.bounds[2]) / 2, b.bounds[3]
        x += hmtx[name][0] + TRACKING_EM * upm
    return pen.getCommands(), i_centre, i_top, x


def wordmark(font, colour, title):
    upm = font["head"].unitsPerEm
    path, cx, stem_top, advance = word(font)
    asc = font["OS/2"].sTypoAscender
    desc = -font["OS/2"].sTypoDescender
    h = MARK_EM * upm
    top = -stem_top - GAP_EM * upm - h        # y down: the baseline is 0
    y0 = min(top, -asc) - 0.04 * upm
    width, height = advance + 0.08 * upm, desc + -y0 + 0.04 * upm
    x0 = -0.04 * upm
    k = h / SPAN
    g = gradient("lattice-cube", cx - 9 * k, top, cx + 9 * k, top + h)
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="{f(x0)} {f(y0)} {f(width)} {f(height)}" '
            f'role="img" aria-label="lattice"><title>{title}</title><defs>{g}</defs>'
            f'<path fill="{colour}" d="{path}"/>{cube_svg(cx, top, h, "lattice-cube")}</svg>\n')


def mark():
    side = 96
    pad = 10
    h = side - 2 * pad
    g = gradient("lattice-cube", side / 2 - h / 2, pad, side / 2 + h / 2, pad + h)
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {side} {side}" role="img" '
            f'aria-label="lattice"><title>lattice</title><defs>{g}</defs>'
            f'{cube_svg(side / 2, pad, h, "lattice-cube")}</svg>\n')


def main():
    if len(sys.argv) != 3:
        sys.exit(__doc__.split("\n\n")[1])
    font = instantiateVariableFont(TTFont(sys.argv[1]), {"wght": WGHT})
    out = sys.argv[2]
    files = {
        "lattice.svg": wordmark(font, INK, "lattice"),
        "lattice-on-ink.svg": wordmark(font, PAPER, "lattice, for a dark ground"),
        "lattice-mark.svg": mark(),
    }
    for name, svg in files.items():
        with open(os.path.join(out, name), "w") as fh:
            fh.write(svg)


if __name__ == "__main__":
    main()
