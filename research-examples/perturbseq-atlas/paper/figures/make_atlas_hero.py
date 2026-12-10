"""Decorative hero for the website card: every perturbation report tied to the cell types it discusses.

Reads two ledgers of the release behind Fig 1 (releases/s3-main-full/ledgers): cell_types.jsonl, which links each
of the 2,043 reports with cell-type findings to the neuron groups it discusses (68 groups, 15,204 links), and
findings.jsonl, for each report's dominant finding type. The 68 groups sit on a ring, the busiest ones spread
evenly around it; each report is a dot at the mean position of its groups, weighted towards the rarer ones so
reports that share the common groups still separate, with a faint line to each group. No text: the card supplies the words and fades the image in from the left.

Run from research-examples/perturbseq-atlas:
    python3 paper/figures/make_atlas_hero.py [--workspace PATH]
The workspace (engine/workspace by default) holds the study's result files and is not in this repository.
"""

from __future__ import annotations

import argparse
import json
import math
import random
from collections import Counter, defaultdict
from pathlib import Path

from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parents[2]
OUT = Path(__file__).resolve().parent / "atlas-hero.png"

ACCENT, TEAL, DARK, MID = (168, 45, 92), (63, 143, 138), (122, 114, 119), (185, 177, 181)
MECHANISTIC = {
    "cross_perturbation_contrast", "convergent_module", "pathway_uncoupling", "cell_type_selectivity",
    "literature_direction_mismatch", "homeostatic_compensation", "disease_mechanism_refinement",
    "buffered_response", "biomarker_candidate",
}

W, H, SS = 1800, 1400, 3  # final size and supersampling for smooth lines


def read(path: Path) -> list[dict]:
    return [json.loads(line) for line in path.read_text().splitlines() if line.strip()]


def colour(types: Counter) -> tuple[int, int, int]:
    dominant = max(types.items(), key=lambda kv: (kv[1], kv[0]))[0]
    if dominant in MECHANISTIC:
        return ACCENT
    if dominant == "therapeutic_direction_warning":
        return TEAL
    return DARK if dominant == "other" else MID


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--workspace", type=Path, default=ROOT / "engine/workspace")
    ledgers = parser.parse_args().workspace / "releases/s3-main-full/ledgers"

    groups: dict[str, set[str]] = defaultdict(set)
    for r in read(ledgers / "cell_types.jsonl"):
        groups[r["unit_id"]].add(r["cell_type"])
    types: dict[str, Counter] = defaultdict(Counter)
    for r in read(ledgers / "findings.jsonl"):
        types[r["unit_id"]][r["finding_type"]] += 1

    counts = Counter(g for gs in groups.values() for g in gs)
    # Deal the groups, busiest first, into 8 interleaved arcs so no stretch of the ring holds all the big ones.
    by_size = [g for g, _ in counts.most_common()]
    hubs = [g for k in range(8) for g in by_size[k::8]]
    cx, cy, radius = W * SS / 2, H * SS / 2, H * SS * 0.44
    hub_xy = {g: (cx + radius * math.cos(2 * math.pi * i / len(hubs) - math.pi / 2),
                  cy + radius * math.sin(2 * math.pi * i / len(hubs) - math.pi / 2)) for i, g in enumerate(hubs)}
    weight = {g: math.log(len(groups) / n) for g, n in counts.items()}

    rng = random.Random(0)  # jitter only, so reports sharing the same groups do not sit on one point
    dots = []
    for unit, gs in sorted(groups.items()):
        total = sum(weight[g] for g in gs)
        mx = sum(weight[g] * hub_xy[g][0] for g in gs) / total
        my = sum(weight[g] * hub_xy[g][1] for g in gs) / total
        x = cx + (mx - cx) * 0.85 + rng.gauss(0, 12 * SS)
        y = cy + (my - cy) * 0.85 + rng.gauss(0, 12 * SS)
        dots.append((x, y, gs, colour(types[unit])))

    img = Image.new("RGBA", (W * SS, H * SS), (0, 0, 0, 0))
    lines = Image.new("RGBA", img.size, (0, 0, 0, 0))
    draw = ImageDraw.Draw(lines)
    for x, y, gs, _ in dots:
        for g in gs:
            draw.line((x, y, *hub_xy[g]), fill=(*MID, 22), width=2 * SS)
    img.alpha_composite(lines)

    draw = ImageDraw.Draw(img)
    r = 7 * SS  # the page shows the image at about a third of its size
    for x, y, _, c in sorted(dots, key=lambda d: d[3] == ACCENT):  # accent dots on top
        draw.ellipse((x - r, y - r, x + r, y + r), fill=(*c, 230))
    for g, (x, y) in hub_xy.items():
        hr = (6 + 12 * math.sqrt(counts[g] / max(counts.values()))) * SS
        draw.ellipse((x - hr, y - hr, x + hr, y + hr), outline=(*DARK, 255), width=3 * SS, fill=(246, 242, 241, 255))

    img.resize((W, H), Image.LANCZOS).save(OUT)
    print(f"{len(dots)} reports, {len(hubs)} groups, {sum(len(d[2]) for d in dots)} links -> {OUT}")


if __name__ == "__main__":
    main()
