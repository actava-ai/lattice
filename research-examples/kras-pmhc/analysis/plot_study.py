"""Draw the KRAS study figures from the accompanying measurement tables."""
import csv
from pathlib import Path

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
import numpy as np
from matplotlib.patches import Rectangle
from campaign_figure import campaign

DATA = Path(__file__).resolve().parent
PAPER = DATA.parent / "paper"
INK, TEAL, MUTED, PALE = "#172e36", "#00746e", "#516a73", "#d5dfe0"
MID = "#83b9b3"
plt.rcParams.update({
    "font.family": "DejaVu Sans", "font.size": 9, "text.color": INK,
    "axes.labelcolor": INK, "xtick.color": MUTED, "ytick.color": MUTED,
    "axes.spines.top": False, "axes.spines.right": False, "axes.edgecolor": PALE,
    "pdf.fonttype": 42, "axes.axisbelow": True,
})


def rows(filename):
    with (DATA / filename).open() as f:
        return list(csv.DictReader(f))


def save(fig, name, web=False):
    fig.savefig(PAPER / f"{name}.pdf")
    if web:
        fig.savefig(PAPER / f"{name}.png", dpi=210)
    plt.close(fig)


def fold_screen():
    scores = rows("fold-scores.csv")
    rmsd, confidence, rank, backbone = (
        np.array([float(r[k]) for r in scores])
        for k in ("fold_rmsd", "binder_plddt", "sequence_rank", "backbone"))
    recovered = rmsd <= 2
    passed = recovered & (confidence >= 85)
    fig, (a,b) = plt.subplots(1, 2, figsize=(7.4, 2.85))
    fig.subplots_adjust(left=.095, right=.96, bottom=.22, top=.83, wspace=.4)
    a.set_title("A   Individual sequences", loc="left", weight="bold", fontsize=11)
    b.set_title("B   Yield per backbone", loc="left", weight="bold", fontsize=11)
    for mask, color in [(~passed, MUTED), (passed, TEAL)]:
        a.scatter(rmsd[mask], confidence[mask], color=color, s=5, alpha=.38, linewidth=0)
    a.axvline(2, color=INK, lw=.8, ls="--")
    a.axhline(85, color=INK, lw=.8, ls="--")
    a.set(xscale="log", xlabel="Binder-aligned RMSD (Å, log scale)", ylabel="Binder pLDDT",
          xticks=[.5,1,2,5,10,30], xticklabels=["0.5","1","2","5","10","30"])
    k = np.arange(1,9)
    for mask, color, marker in [(recovered, MUTED, "o"), (passed, TEAL, "s")]:
        counts = [len(np.unique(backbone[mask & (rank<=i)])) for i in k]
        b.plot(k, counts, marker=marker, ms=4, lw=1.5, color=color)
        b.text(8.2,counts[-1],str(counts[-1]),va="center",color=color,weight="bold")
    b.set(xlim=(.7,9.2), ylim=(0,130), xticks=k, xlabel="Sequences tested per backbone",
          ylabel="Backbones (out of 200)")
    b.grid(axis="y", color=PALE, lw=.5)
    b.text(1,107,"Fold recovered",color=MUTED,fontsize=8)
    b.text(4.1,28,"Both criteria met",color=TEAL,fontsize=8)
    save(fig, "fold-screen")


def controls():
    records = rows("control-scores.csv")
    fig, (a,b) = plt.subplots(1,2, figsize=(7.4,2.8), gridspec_kw={"width_ratios":[.92,1.22]})
    fig.subplots_adjust(left=.13, right=.975, bottom=.23, top=.82, wspace=.5)
    a.set_title("A   Sequence shuffle", loc="left", weight="bold", fontsize=11)
    b.set_title("B   Docking calibration", loc="left", weight="bold", fontsize=11)
    for y in range(3):
        pair = {r["group"]:float(r["fold_rmsd"]) for r in records if r["sample"]==f"Design {y+1}"}
        x1,x2 = pair["Design"],pair["Shuffled"]
        a.plot([x1,x2],[y,y], color=PALE, lw=2)
        a.scatter(x1,y,color=TEAL,s=37,zorder=3)
        a.scatter(x2,y,facecolor="white",edgecolor=MUTED,s=37,zorder=3)
    a.set(yticks=[0,1,2], yticklabels=["Design 1","Design 2","Design 3"],
          ylim=(2.5,-.6),xlim=(-.5,16),xlabel="Binder-aligned RMSD (Å)")
    a.text(.1,-.37,"Original",color=TEAL,fontsize=8)
    a.text(9,-.37,"Shuffled",color=MUTED,fontsize=8)
    b.add_patch(Rectangle((0,0),5,15,facecolor="#d5ebe5",edgecolor=TEAL,linewidth=.8))
    for group,marker,color in [("Known pose","o",INK),("Shuffled","x",MUTED),("Design","^",TEAL)]:
        group_rows=[r for r in records if r["group"]==group]
        b.scatter([float(r["pose_rmsd"]) for r in group_rows],
                  [float(r["interface_pae"]) for r in group_rows],s=31,marker=marker,
                  color=color,label=group,linewidths=.9)
    b.annotate("Acceptance region",xy=(3,9),xytext=(16,8),
               arrowprops={"arrowstyle":"-","color":MUTED},fontsize=8)
    b.set(xlim=(-2,91),ylim=(0,33),xlabel="Target-aligned RMSD (Å)",ylabel="Interface PAE (Å)")
    b.legend(frameon=False,fontsize=7.4,ncol=3,loc="center",bbox_to_anchor=(.51,.57),
             handletextpad=.2,columnspacing=.4)
    save(fig, "controls")


if __name__ == "__main__":
    campaign()
    fold_screen()
    controls()
