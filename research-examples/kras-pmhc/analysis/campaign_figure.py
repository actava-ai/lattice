"""Compose the print overview and its two separately readable web panels."""
import csv
from collections import defaultdict
from pathlib import Path

import matplotlib.pyplot as plt
import numpy as np
from matplotlib.path import Path as PlotPath
from matplotlib.patches import PathPatch

DATA = Path(__file__).resolve().parent
PAPER = DATA.parent / "paper"
PLUM = "#843b59"
GRAY = "#52636f"
REGION_COLORS = ["#814258", "#ad7366", "#6b8193", "#879888"]


def table(name):
    with (DATA / name).open() as f:
        return list(csv.DictReader(f))


def search_routes(ax):
    ax.set(xlim=(0, 1), ylim=(0, 1))
    ax.axis("off")
    regions = table("screen-by-region.csv")
    stages = ["tested", "passed", "panel"]
    x = [.38, .65, .90]
    for stage, xpos, label in zip(stages, x, ["Tested", "Passed", "Selected"]):
        total = sum(int(r[stage]) for r in regions)
        ax.text(xpos, .86, str(total), ha="center", family="DejaVu Serif", fontsize=17)
        ax.text(xpos, .78, label, ha="center", fontsize=8)
    for i, (row, color) in enumerate(zip(regions, REGION_COLORS)):
        counts = [int(row[k]) for k in stages]
        centers = [.64 - .176*i, .58 - .144*i, .53 - .112*i]
        ax.text(.005, centers[0], row["region"], fontsize=8, va="center")
        for j in range(2):
            left, right = x[j:j+2]
            y1, y2 = centers[j:j+2]
            w1, w2 = [n * .00132 for n in counts[j:j+2]]
            mid = (left + right)/2
            points = [(left,y1+w1),(mid,y1+w1),(mid,y2+w2),(right,y2+w2),
                      (right,y2-w2),(mid,y2-w2),(mid,y1-w1),(left,y1-w1),(left,y1+w1)]
            path = PlotPath(points, [1,4,4,4,2,4,4,4,79])
            ax.add_patch(PathPatch(path, facecolor=color, edgecolor="none"))
        ax.text(.93, centers[-1], str(counts[-1]), color=color, weight="bold", va="center", fontsize=9)


def design_space(ax):
    scores = defaultdict(list)
    for r in table("fold-scores.csv"):
        scores[int(r["backbone"])].append((float(r["fold_rmsd"]), float(r["binder_plddt"])))
    groups = [[], [], []]
    for row in table("backbone-shapes.csv"):
        trials = scores[int(row["backbone"])]
        passed = any(r <= 2 and p >= 85 for r, p in trials)
        selected = int(row["in_panel"])
        assert len(trials) == 8 and (not selected or passed)
        group = 2 if selected else int(passed)
        groups[group].append((float(row["radius_of_gyration"]), min(r for r, _ in trials)))
    assert [len(g) for g in groups] == [141, 39, 20]
    ax.set(yscale="log", xlabel="Backbone radius of gyration (Å)", ylabel="Best fold RMSD (Å)",
           yticks=[.5, 1, 2, 5, 10, 20], yticklabels=["0.5", "1", "2", "5", "10", "20"])
    ax.minorticks_off()
    ax.tick_params(labelsize=7.5)
    ax.grid(axis="y", lw=.45, color="#ddd9db")
    ax.axhline(2, ls="--", color=GRAY, lw=.7)
    for points, color, marker, size, label in zip(groups, ["#c8c6c8", GRAY, PLUM], ["o","o","D"],
                                                 [13,17,23], ["Below screen", "Other passes", "Final panel"]):
        xx, yy = zip(*points)
        ax.scatter(xx, yy, c=color, marker=marker, s=size, linewidths=.35, edgecolors="white", label=label, zorder=3)
    ax.legend(ncol=3, loc="lower center", bbox_to_anchor=(.5,1), frameon=False,
              handletextpad=.1, columnspacing=.65, fontsize=7.3)


def campaign():
    for name, draw, rect in [("search-routes",search_routes,[.015,.02,.97,.94]),
                             ("design-space",design_space,[.147,.20,.82,.68])]:
        fig = plt.figure(figsize=(4.65, 2.5))
        draw(fig.add_axes(rect))
        fig.savefig(PAPER / f"{name}.png", dpi=220)
        plt.close(fig)

    fig = plt.figure(figsize=(8.2, 2.55))
    fig.text(.015, .91, "A   Four design directions", weight="bold", size=10.5)
    fig.text(.52, .91, "B   Fold recovery by backbone shape", weight="bold", size=10.5)
    search_routes(fig.add_axes([.01, .08, .47, .76]))
    design_space(fig.add_axes([.585, .19, .398, .55]))
    fig.savefig(PAPER / "search-figure.pdf")
    fig.savefig(PAPER / "search-figure.png",dpi=200)
    plt.close(fig)
