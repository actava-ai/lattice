#!/usr/bin/env python3
"""Draw the README's architecture figure, docs/img/architecture{,-on-ink}.svg,
and the strip of providers campaigns run on, docs/img/providers{,-on-ink}.svg.

    python3 scripts/build_architecture.py docs/img

Generated, never edited by hand: a light and a dark
file for GitHub's <picture>, house tokens only, square corners, no shadows,
and one accent, the path from lattice to the remote fleets. Logos are the
files in docs/img/logos, inlined as they are published; a black mark takes
the theme's text colour.
"""

import re
import sys
from pathlib import Path

W, H = 1200, 860
FONT = "-apple-system, BlinkMacSystemFont, 'Segoe UI', Helvetica, Arial, sans-serif"

THEMES = {
    "architecture.svg": dict(text="#161616", sub="#525252", line="#8D8D8D", hair="#C6C6C6", panel="#F4F4F4", box="#FFFFFF", accent="#0033CC"),
    "architecture-on-ink.svg": dict(text="#F4F4F4", sub="#A8A8A8", line="#8D8D8D", hair="#525252", panel="#1E1E1E", box="#161616", accent="#8AA4FF"),
}

# name, file, black mark (takes the text colour)
HARNESSES = [
    ("Claude Code", "claude-code.svg", False),
    ("Codex", "codex.svg", True),
    ("Copilot", "copilot.svg", True),
    ("Antigravity", "antigravity.svg", False),
    ("Vibe", "vibe.svg", False),
    ("Pi", "pi.svg", False),
    ("Hermes", "hermes.svg", True),
]


class Fig:
    def __init__(self, t, logos):
        self.t, self.logos, self.out, self.n = t, logos, [], 0

    def add(self, s):
        self.out.append(s)

    def text(self, x, y, s, size=13, color=None, weight=400, anchor="start"):
        s = s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")
        self.add(f'<text x="{x}" y="{y}" font-size="{size}" font-weight="{weight}" fill="{color or self.t["text"]}" text-anchor="{anchor}">{s}</text>')

    def rect(self, x, y, w, h, fill=None, stroke=None, width=1, dash=None):
        d = f' stroke-dasharray="{dash}"' if dash else ""
        self.add(f'<rect x="{x}" y="{y}" width="{w}" height="{h}" fill="{fill or "none"}" stroke="{stroke or self.t["line"]}" stroke-width="{width}"{d}/>')

    def arrow(self, pts, label=None, accent=False, at=None, both=False):
        color = self.t["accent"] if accent else self.t["line"]
        width = 2.5 if accent else 1.25
        mark = "acc" if accent else "arr"
        p = " ".join(f"{x},{y}" for x, y in pts)
        start = f' marker-start="url(#{mark}-s)"' if both else ""
        self.add(f'<polyline points="{p}" fill="none" stroke="{color}" stroke-width="{width}" marker-end="url(#{mark})"{start}/>')
        if label:
            x, y = at
            self.text(x, y, label, 12, self.t["accent"] if accent else self.t["sub"], 600 if accent else 400)

    def logo(self, name, x, y, size, mono=False):
        src = self.logos.get(name)
        if src is None:
            raise SystemExit(f"missing logo {name}")
        vb = re.search(r'viewBox="([^"]+)"', src).group(1)
        root = re.match(r"\s*(<\?xml[^>]*>\s*)?<svg([^>]*)>", src)
        inner = src[root.end(): src.rindex("</svg>")]
        inner = re.sub(r"<title>.*?</title>", "", inner, flags=re.S)
        self.n += 1
        inner = re.sub(r'id="([^"]+)"', lambda m: f'id="f{self.n}-{m.group(1)}"', inner)
        inner = re.sub(r"url\(#([^)]+)\)", lambda m: f"url(#f{self.n}-{m.group(1)})", inner)
        fill = re.search(r'\bfill="([^"]+)"', root.group(2))
        group = fill.group(1) if fill else None
        if mono:
            inner = re.sub(r'fill="(#000|#000000|black|currentColor)"', f'fill="{self.t["text"]}"', inner)
            if group in (None, "#000", "#000000", "black", "currentColor"):
                group = self.t["text"]
        g = f' fill="{group}"' if group else ""
        self.add(f'<svg x="{x}" y="{y}" width="{size}" height="{size}" viewBox="{vb}"><g{g}>{inner}</g></svg>')

    def frame(self, x, y, w, h, title, note=None):
        self.rect(x, y, w, h, self.t["panel"], self.t["hair"])
        self.text(x + 20, y + 30, title, 15, weight=650)
        if note:
            self.text(x + w - 20, y + 30, note, 12.5, self.t["sub"], anchor="end")

    def box(self, x, y, w, h, title, lines, logo=None, mono=False, dash=None, stroke=None, width=1):
        self.rect(x, y, w, h, self.t["box"], stroke or self.t["line"], width, dash)
        tx = x + 18
        if logo:
            self.logo(logo, x + 18, y + 16, 26, mono)
            tx = x + 54
        self.text(tx, y + 35, title, 15, weight=650)
        for i, s in enumerate(lines):
            self.text(x + 18, y + 64 + i * 19, s, 12.5, self.t["sub"])


def machine(f):
    t = f.t
    f.frame(20, 20, 1160, 360, "This machine")
    f.box(40, 64, 300, 128, "Admiral", ["Your own Claude Code in the grid's", "left pane. One request becomes", "agents or a campaign."], logo="claude-code.svg")
    f.box(40, 220, 300, 128, "The grid", ["One tmux window: a live cell per", "agent and unit, spend, findings", "and each campaign's report."])
    f.box(420, 64, 320, 284, "lattice", [], stroke=t["accent"], width=2.5)
    for i, (head, sub) in enumerate([
        ("MCP tools", "what the admiral calls"),
        ("Campaigns", "units, needs, retries, budgets"),
        ("Scheduler", "this machine first, then a pool"),
        ("Account pool", "the least-loaded subscription or key"),
    ]):
        y = 128 + i * 54
        f.text(438, y, head, 13.5, weight=600)
        f.text(438, y + 19, sub, 12.5, t["sub"])
    f.box(820, 64, 340, 284, "Local fleet", ["Agents in tmux panes, and campaign", "units as processes when memory allows."])
    for i, (name, file, mono) in enumerate(HARNESSES):
        col, row = i % 4, i // 4
        x, y = 840 + col * 78, 162 + row * 86
        f.logo(file, x + 19, y, 32, mono)
        f.text(x + 35, y + 52, name, 12, t["sub"], anchor="middle")
    f.arrow([(340, 128), (414, 128)], "MCP", at=(358, 120))
    f.arrow([(420, 284), (346, 284)], "status", at=(358, 276))
    f.arrow([(740, 206), (814, 206)], "spawns", at=(752, 198))


def remote(f):
    t = f.t
    f.frame(20, 420, 1160, 250, "Remote fleets", "your own cloud account, chosen in lattice setup")
    providers = [
        ("Modal", "modal.svg", False, ["Sandboxes on a shared Volume v2."], None),
        ("Daytona", "daytona.svg", True, ["Sandboxes on a shared bucket volume;", "a unit's folder is copied to it."], None),
        ("E2B", "e2b.svg", True, ["Sandboxes syncing through a store", "the hub serves."], None),
    ]
    for i, (name, file, mono, lines, dash) in enumerate(providers):
        x = 40 + i * 380
        f.box(x, 464, 360, 186, name, lines, logo=file, mono=mono, dash=dash)
        for p in range(3):  # worker pods, each a few agents
            px = x + 18 + p * 112
            f.rect(px, 556, 100, 74, None, t["hair"], 1, dash)
            f.text(px + 10, 574, "worker pod", 11.5, t["sub"])
            for a in range(4):
                f.rect(px + 10 + a * 21, 588, 15, 15, None if dash else t["line"], t["line"], 1)
            f.text(px + 10, 621, "agents in tmux", 11, t["sub"])
    f.arrow([(580, 348), (580, 414)], "starts pods, assigns units", accent=True, at=(592, 388))


def workspace(f):
    t = f.t
    f.frame(20, 710, 1160, 130, "Shared workspace", "/lattice on the pool's volume or E2B hub, results copied home")
    cols = [
        ("runs/<id>/units/<unit>/", "each unit's work and summary.md"),
        ("feed/", "findings as units record them"),
        ("mail/", "messages between agents"),
        ("data/", "datasets you put there"),
    ]
    for i, (head, sub) in enumerate(cols):
        x = 40 + i * 285
        f.rect(x, 754, 270, 66, t["box"], t["line"])
        f.text(x + 16, 780, head, 13, weight=600)
        f.text(x + 16, 801, sub, 12, t["sub"])
    f.arrow([(600, 676), (600, 748)], "read and write", at=(612, 718), both=True)


def build(t, logos):
    f = Fig(t, logos)
    machine(f)
    remote(f)
    workspace(f)
    defs = []
    for mid, color in (("arr", t["line"]), ("acc", t["accent"])):
        defs.append(f'<marker id="{mid}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M0,0 L10,5 L0,10 z" fill="{color}"/></marker>')
        defs.append(f'<marker id="{mid}-s" viewBox="0 0 10 10" refX="1" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M10,0 L0,5 L10,10 z" fill="{color}"/></marker>')
    head = (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" font-family="{FONT}">'
            "<!-- Generated by scripts/build_architecture.py; do not edit by hand. Logos belong to their owners. -->"
            f'<title>lattice architecture</title><defs>{"".join(defs)}</defs>')
    return head + "".join(f.out) + "</svg>\n"


PROVIDERS = [("Modal", "modal.svg", False, None), ("Daytona", "daytona.svg", True, None), ("E2B", "e2b.svg", True, None)]


def strip(t, logos):
    """The providers strip: each logo and name, and a provider's note when it has one."""
    f = Fig(t, logos)
    for i, (name, file, mono, note) in enumerate(PROVIDERS):
        x = 8 + i * 200
        f.logo(file, x, 12, 32, mono)
        f.text(x + 44, 35, name, 20, weight=650)
        if note:
            f.text(x + 44 + len(name) * 13 + 8, 35, note, 14, t["sub"])
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 600 56" width="600" height="56" font-family="{FONT}">'
            "<!-- Generated by scripts/build_architecture.py; do not edit by hand. Logos belong to their owners. -->"
            "<title>Modal, Daytona, E2B</title>" + "".join(f.out) + "</svg>\n")


def main():
    out = Path(sys.argv[1] if len(sys.argv) > 1 else "docs/img")
    logos = {p.name: p.read_text() for p in (out / "logos").glob("*.svg")}
    for name, t in THEMES.items():
        (out / name).write_text(build(t, logos))
        prov = out / name.replace("architecture", "providers")
        prov.write_text(strip(t, logos))
        print(out / name, prov)


if __name__ == "__main__":
    main()
