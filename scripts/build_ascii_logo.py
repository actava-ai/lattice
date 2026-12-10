"""Build the terminal logo (internal/logo/art.go) from the lattice mark.

usage: python3 scripts/build_ascii_logo.py Figtree[wght].ttf > internal/logo/art.go

The line is "⬢ lattice": the cube's outline in the middle of the brand
gradient, then the word. The splash is the mark's cube, the
isometric unit cell drawn ball and stick, seven atoms and nine bonds, beside
the word, in two heights (SPLASHES): the splash and a medium one for a
narrower terminal. Each is drawn at SS times the size and shrunk to
quadrant blocks, two pixels across and two down in every cell, so a stem can
be half a column wide; a pixel is ground unless the drawing covers most of
it, so no grey fringe shows. A cube cell takes the nearest of BANDS colours
along the ACTAVA gradient, top left to bottom right, from the pixels it lights.
The word is Figtree Medium. Needs Pillow.
"""
import math
import sys

from PIL import Image, ImageDraw, ImageFont

SS = 8                      # supersampling: pixels drawn per pixel kept
STOPS = [(0xFF, 0x66, 0x62), (0xFF, 0x1A, 0x73), (0xA7, 0x2F, 0x7E)]
BANDS = 5                   # gradient colours a cube cell can take
SPLASHES = {"splashArt": 10, "mediumArt": 7}  # heights in rows; the cube spans all of one
CELL = 2.15                 # a cell's height in cell widths: terminals draw about 2.0 to 2.4
BOND_U, ATOM_U = 1.0, 1.8   # bond width and atom radius, in the mark's units
COVER = 0.45                # share of a pixel the drawing must cover to show
WORD_EM, WORD_WGHT = 1.0, 500  # the word's size, as a share of the splash's height, and weight
GAP = 3                     # columns between the cube and the word
CUBE_X = 1.15               # the cube's width over an isometric cell's, so it holds its own beside the word; atoms stay round

C30 = math.cos(math.pi / 6)
ATOMS = [(0, -8), (8 * C30, -4), (8 * C30, 4), (0, 8), (-8 * C30, 4), (-8 * C30, -4), (0, 0)]
BONDS = [(0, 1), (1, 2), (2, 3), (3, 4), (4, 5), (5, 0), (6, 5), (6, 1), (6, 3)]

# A cell's glyph from its four pixels: top left 8, top right 4, bottom left 2,
# bottom right 1.
QUADRANTS = {0: " ", 8: "▘", 4: "▝", 2: "▖", 1: "▗", 12: "▀", 3: "▄", 10: "▌", 5: "▐",
             9: "▚", 6: "▞", 14: "▛", 13: "▜", 11: "▙", 7: "▟", 15: "█"}


def lerp(a, b, t):
    return tuple(round(a[i] + (b[i] - a[i]) * t) for i in range(3))


def band_colour(k):
    t = k / (BANDS - 1)
    return lerp(STOPS[0], STOPS[1], t * 2) if t < 0.5 else lerp(STOPS[1], STOPS[2], t * 2 - 1)


def draw(rows):
    """The cube and the word as two coverage images, and the splash's width
    in cells, rows tall. Units: a cell is 1 wide and CELL tall, as a terminal
    draws it."""
    height = rows * CELL
    span = 16 + 2 * ATOM_U
    cube_w = height * (16 * C30 * CUBE_X + 2 * ATOM_U) / span
    font = ImageFont.truetype(sys.argv[1], round(height * WORD_EM * SS))
    font.set_variation_by_axes([WORD_WGHT])
    l, t, r, b = font.getbbox("lattice")
    width = math.ceil(cube_w) + GAP + math.ceil((r - l) / SS) + 1
    W, H = width * SS, round(height * SS)
    cube = Image.new("L", (W, H), 0)
    d = ImageDraw.Draw(cube)
    k = H / span
    pts = [(cube_w * SS / 2 + x * CUBE_X * k, H / 2 + y * k) for x, y in ATOMS]
    for a, z in BONDS:
        d.line([pts[a], pts[z]], fill=255, width=max(1, round(BOND_U * k)))
    for x, y in pts:
        rr = ATOM_U * k
        d.ellipse([x - rr, y - rr, x + rr, y + rr], fill=255)
    word = Image.new("L", (W, H), 0)
    ImageDraw.Draw(word).text(((math.ceil(cube_w) + GAP) * SS - l, (H - (b - t)) / 2 - t),
                              "lattice", font=font, fill=255)
    return cube, word, width, cube_w


def quadrants(n):
    """n rows of glyphs and, cell for cell, the role that colours each."""
    cube, word, width, cube_w = draw(n)
    pw, ph = width * 2, n * 2
    cs, ws = cube.resize((pw, ph), Image.BOX), word.resize((pw, ph), Image.BOX)
    on = COVER * 255
    rows, roles = [], []
    for row in range(n):
        g = o = ""
        for col in range(width):
            bits, bands, is_word = 0, [], False
            for dx, dy, bit in ((0, 0, 8), (1, 0, 4), (0, 1, 2), (1, 1, 1)):
                x, y = 2 * col + dx, 2 * row + dy
                if ws.getpixel((x, y)) >= on:
                    bits, is_word = bits | bit, True
                elif cs.getpixel((x, y)) >= on:
                    bits |= bit
                    bands.append((x + 0.9 * y) / (2 * cube_w + 0.9 * ph) * (BANDS - 1))
            g += QUADRANTS[bits]
            if bits == 0:
                o += " "
            elif is_word:
                o += "w"
            else:
                o += str(min(BANDS - 1, round(sum(bands) / len(bands))) + 1)
        rows.append(g)
        roles.append(o)
    return rows, roles


LINE = ("⬢ lattice", str(BANDS // 2 + 1) + " wwwwwww")


def go_art(name, rows, roles):
    width = max(len(r) for r in rows)
    out = [f"var {name} = art{{"]
    for field, lines in (("rows", rows), ("roles", roles)):
        out.append(f"\t{field}: []string{{")
        out += [f'\t\t"{r.ljust(width)}",' for r in lines]
        out.append("\t},")
    out.append("}")
    return "\n".join(out)


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__.split("\n\n")[1])
    print("// Code generated by scripts/build_ascii_logo.py; DO NOT EDIT.\n")
    print("package logo\n")
    print("// brandBands are the cube's colours along the ACTAVA gradient; role '1' is the first.")
    print("var brandBands = [...]string{" + ", ".join(
        '"#%02x%02x%02x"' % band_colour(k) for k in range(BANDS)) + "}\n")
    print(go_art("lineArt", [LINE[0]], [LINE[1]]))
    for name, n in SPLASHES.items():
        print("\n" + go_art(name, *quadrants(n)))


if __name__ == "__main__":
    main()
