"""Figures for discovery1000.tex (Nature-style: 180 mm double column, 7 pt Arial, open axes).

Run from research-examples/perturbseq-atlas:  uv run --project engine --with matplotlib python paper/figures/make_figures.py
Inputs are the study's own result files under engine/workspace (not in this repository); outputs are PDFs here.
"""

from __future__ import annotations

import csv
import json
from collections import Counter
from pathlib import Path

import matplotlib as mpl
import matplotlib.pyplot as plt
import numpy as np
from matplotlib.colors import TwoSlopeNorm
from matplotlib.patches import FancyArrowPatch, FancyBboxPatch

ROOT = Path(__file__).resolve().parents[2]
W = ROOT / "engine/workspace"
R = W / "results"
DATA = W / "figures/data"
OUT = Path(__file__).resolve().parent

# Validated categorical order (dataviz validator, light surface): blue, orange, violet, green, gold.
BLUE, ORANGE, VIOLET, GREEN, GOLD = "#2F5D9E", "#D1603D", "#7A5CB8", "#1A9A6C", "#B07D10"
GRAY, LIGHT, INK, MUTED = "#8C8C8C", "#D9D9D9", "#1A1A1A", "#5A5A5A"
MM = 1 / 25.4

mpl.rcParams.update({
    "font.family": "sans-serif", "font.sans-serif": ["Arial", "Helvetica", "DejaVu Sans"],
    "font.size": 7, "axes.titlesize": 7, "axes.labelsize": 7, "xtick.labelsize": 6, "ytick.labelsize": 6,
    "legend.fontsize": 6, "axes.linewidth": 0.5, "xtick.major.width": 0.5, "ytick.major.width": 0.5,
    "xtick.major.size": 2.5, "ytick.major.size": 2.5, "lines.linewidth": 1.0, "axes.spines.top": False,
    "axes.spines.right": False, "pdf.fonttype": 42, "ps.fonttype": 42, "axes.edgecolor": INK,
    "axes.labelcolor": INK, "xtick.color": INK, "ytick.color": INK, "text.color": INK, "legend.frameon": False,
    "savefig.dpi": 600, "axes.titleweight": "normal", "axes.titlepad": 4,
})


def j(p):
    return json.loads(Path(p).read_text())


def letter(ax, s, x=-0.18, y=1.08):
    ax.text(x, y, s, transform=ax.transAxes, fontsize=8, fontweight="bold", va="bottom", ha="left")


def save(fig, name):
    fig.savefig(OUT / f"{name}.pdf", bbox_inches="tight", pad_inches=0.02)
    fig.savefig(OUT / f"{name}.png", bbox_inches="tight", pad_inches=0.02, dpi=200)
    plt.close(fig)


def ledger(name):
    p = W / f"releases/s3-main-full/ledgers/{name}.jsonl"
    return [json.loads(x) for x in p.read_text().splitlines() if x.strip()]


def bars_h(ax, labels, values, color, fmt="{:.0f}", xmax=None):
    y = np.arange(len(labels))[::-1]
    ax.barh(y, values, color=color, height=0.62, edgecolor="none")
    ax.set_yticks(y, labels)
    ax.tick_params(axis="y", length=0)
    ax.spines["left"].set_visible(False)
    xm = xmax or max(values) * 1.25
    ax.set_xlim(0, xm)
    for yy, v in zip(y, values, strict=True):
        ax.text(v + xm * 0.015, yy, fmt.format(v), va="center", fontsize=6, color=MUTED)


# ---------------------------------------------------------------------------------------------------- Figure 1
def fig1():
    fig = plt.figure(figsize=(180 * MM, 96 * MM))
    gs = fig.add_gridspec(2, 3, height_ratios=[0.55, 1], hspace=0.38, wspace=0.95)

    ax = fig.add_subplot(gs[0, :])
    ax.set_axis_off()
    ax.set_xlim(0, 100)
    ax.set_ylim(2, 26)
    steps = [("Perturb-seq screen", "2,046 perturbations\n× brain cell groups"),
             ("One agent per\nperturbation", "isolated sandbox;\negress via filter proxy"),
             ("Grounded report", "findings, evidence,\nreferences, nulls"),
             ("Verification", "statistics re-checked;\ncitations resolved"),
             ("Synthesis", "neighbourhoods →\ncross-unit claims"),
             ("Reasoning atlas", "ranked discoveries,\ncontradictions")]
    xs = np.linspace(1, 84.5, len(steps))
    for i, (head, sub) in enumerate(steps):
        box = FancyBboxPatch((xs[i], 9), 14.5, 15, boxstyle="round,pad=0.3,rounding_size=1.2",
                             fc="#EEF2F8" if i not in (1,) else "#E3EAF5", ec=BLUE, lw=0.6)
        ax.add_patch(box)
        ax.text(xs[i] + 7.25, 19.6, head, ha="center", va="center", fontsize=6.5, fontweight="bold", color=INK)
        ax.text(xs[i] + 7.25, 12.6, sub, ha="center", va="center", fontsize=5.6, color=MUTED, linespacing=1.15)
        if i < len(steps) - 1:
            ax.add_patch(FancyArrowPatch((xs[i] + 15.0, 16.5), (xs[i + 1] - 0.4, 16.5), arrowstyle="-|>",
                                         mutation_scale=6, lw=0.6, color=INK))
    for k in range(4):  # the many parallel agents
        ax.add_patch(FancyBboxPatch((xs[1] + 1.2 + k * 0.5, 9.6 - k * 0.55), 14.5, 15,
                                    boxstyle="round,pad=0.3,rounding_size=1.2", fc="none", ec=BLUE, lw=0.25,
                                    alpha=0.5, zorder=-1))
    ax.text(xs[1] + 7.25, 4.2, "agents never communicate", ha="center", fontsize=5.6, style="italic", color=MUTED)
    ax.text(xs[4] + 7.25, 4.2, "literature adjudication", ha="center", fontsize=5.6, style="italic", color=MUTED)
    letter(ax, "a", x=-0.01, y=0.92)

    findings = ledger("findings")
    per_unit = Counter(r["unit_id"] for r in findings)
    units = sorted({r["unit_id"] for r in ledger("evidence")} | set(per_unit))
    counts = np.array([per_unit.get(u, 0) for u in units])
    ax = fig.add_subplot(gs[1, 0])
    ax.hist(counts, bins=np.arange(0, counts.max() + 2) - 0.5, color=BLUE, edgecolor="white", lw=0.3)
    ax.set_xlabel("Findings per perturbation")
    ax.set_ylabel("Perturbations")
    ax.axvline(np.median(counts), color=INK, lw=0.6, ls=(0, (2, 2)))
    ax.text(np.median(counts) + 0.4, ax.get_ylim()[1] * 0.92, f"median {np.median(counts):.0f}", fontsize=6)
    ax.set_title(f"{len(findings):,} findings, {len(units):,} reports", loc="left")
    letter(ax, "b")

    types = Counter(r["finding_type"] for r in findings).most_common()
    lab = {"cross_perturbation_contrast": "Cross-perturbation contrast", "cell_type_selectivity": "Cell-type selectivity",
           "convergent_module": "Convergent module", "negative_result": "Negative result",
           "disease_mechanism_refinement": "Disease mechanism", "buffered_response": "Buffered response",
           "pathway_uncoupling": "Pathway uncoupling", "homeostatic_compensation": "Homeostatic compensation",
           "therapeutic_direction_warning": "Therapeutic warning", "biomarker_candidate": "Biomarker candidate",
           "literature_direction_mismatch": "Literature mismatch", "other": "Other"}
    top = types[:8]
    ax = fig.add_subplot(gs[1, 1])
    bars_h(ax, [lab.get(k, k) for k, _ in top], [v / len(findings) * 100 for _, v in top], BLUE, "{:.0f}%")
    ax.set_xlabel("Share of findings (%)")
    ax.set_title("Finding types", loc="left")
    letter(ax, "c", x=-0.95)

    ax = fig.add_subplot(gs[1, 2])
    checks = [("Numeric claims\nmatch data", 96.8), ("Citations\nresolve", 99.3), ("Citations support\nclaim", 96.9),
              ("Transcripts free\nof source paper", 100.0)]
    bars_h(ax, [c for c, _ in checks], [v for _, v in checks], GREEN, "{:.1f}%", xmax=118)
    ax.set_xlabel("Rate (%)")
    ax.set_xticks([0, 50, 100])
    ax.set_title("Independent verification", loc="left")
    letter(ax, "d", x=-0.95)
    save(fig, "fig1_atlas")


# ---------------------------------------------------------------------------------------------------- Figure 2
def matrix(rows, units, contexts, genes):
    idx = {(r["unit"], r["context"], r["feature"]): r for r in rows}
    cols = [(u, c) for u in units for c in contexts]
    m = np.full((len(genes), len(cols)), np.nan)
    sig = np.zeros_like(m, dtype=bool)
    for gi, g in enumerate(genes):
        for ci, (u, c) in enumerate(cols):
            r = idx.get((u, c, g))
            if r is not None:
                m[gi, ci] = r["effect"]
                sig[gi, ci] = (r["significance"] or 1) < 0.1
    return m, sig, cols


def heat(ax, m, sig, genes, xlabels, vmax=1.5, cmap="RdBu_r"):
    norm = TwoSlopeNorm(vmin=-vmax, vcenter=0, vmax=vmax)
    im = ax.imshow(np.clip(m, -vmax, vmax), aspect="auto", cmap=cmap, norm=norm, interpolation="nearest")
    ys, xs = np.where(sig)
    ax.scatter(xs, ys, s=2.2, c=INK, marker="o", linewidths=0)
    ax.set_yticks(range(len(genes)), genes, fontstyle="italic", fontsize=5.5)
    ax.set_xticks(range(len(xlabels)), xlabels, rotation=90, fontsize=5.5)
    ax.tick_params(length=0)
    for s in ax.spines.values():
        s.set_visible(False)
    ax.set_xticks(np.arange(-0.5, m.shape[1]), minor=True)
    ax.set_yticks(np.arange(-0.5, m.shape[0]), minor=True)
    ax.grid(which="minor", color="white", lw=0.4)
    ax.tick_params(which="minor", length=0)
    return im


def fig2():
    fig = plt.figure(figsize=(180 * MM, 140 * MM))
    gs = fig.add_gridspec(2, 2, hspace=0.42, wspace=0.42, height_ratios=[1, 1])

    # a: SREBP2 module, bidirectional
    rows = j(DATA / "srebp.json")
    ctx = ["155 MB Glut", "151 TH Prkcd Grin2c Glut", "066 CNU-HYa HY GABA", "110 CNU-HYa HY MM Glut",
           "191 MB P MY GABA"]
    short = {c: c.split()[0] for c in ctx}
    units = ["Srebf2", "Tsc1"]
    sig_any = {r["feature"] for r in rows if r["unit"] in units and (r["significance"] or 1) < 0.1}
    genes = [g for g in ["Hmgcs1", "Hmgcr", "Mvd", "Idi1", "Fdps", "Fdft1", "Sqle", "Lss", "Cyp51", "Msmo1",
                         "Nsdhl", "Hsd17b7", "Sc5d", "Dhcr7", "Dhcr24", "Ldlr", "Insig1", "Stard4", "Acat2"]
             if g in sig_any]
    m, sig, cols = matrix(rows, units, ctx, genes)
    ax = fig.add_subplot(gs[0, 0])
    im = heat(ax, m, sig, genes, [short[c] for _, c in cols])
    ax.axvline(len(ctx) - 0.5, color=INK, lw=0.8)
    for k, u in enumerate(units):
        ax.text(k * len(ctx) + (len(ctx) - 1) / 2, -1.2, f"{u} knockdown", ha="center", fontsize=6.5,
                fontstyle="italic")
    ax.set_title("Cholesterol-synthesis (SREBP2) module", loc="left", pad=16)
    cb = fig.colorbar(im, ax=ax, fraction=0.04, pad=0.02, ticks=[-1.5, 0, 1.5])
    cb.set_label("log$_2$FC", fontsize=6)
    cb.outline.set_linewidth(0.4)
    cb.ax.tick_params(labelsize=5.5, width=0.4, length=2)
    letter(ax, "a", x=-0.2, y=1.13)

    # b: RB1/E2F4 repressor arm in group 151
    rows = j(DATA / "e2f.json")
    g151 = "151 TH Prkcd Grin2c Glut"
    units = ["Rb1", "E2f4", "Tfdp1", "E2f1", "E2f5"]
    g1s = ["Mcm2", "Mcm3", "Mcm6", "Cdt1", "Pcna", "Ccne2", "Prim1", "Lig1", "Dnmt1", "Tipin"]
    g2m = ["Cenph", "Dsn1", "Ncapd2", "Polq", "Blm", "Rad18", "Tacc3", "Aaas", "Zgrf1"]
    genes = g1s + g2m
    m, sig, cols = matrix(rows, units, [g151], genes)
    ax = fig.add_subplot(gs[0, 1])
    im = heat(ax, m, sig, genes, units, vmax=2.0)
    ax.set_xticks(range(len(units)), units, rotation=0, fontstyle="italic")
    ax.axhline(len(g1s) - 0.5, color=INK, lw=0.8)
    ax.text(-1.55, (len(g1s) - 1) / 2, "G1/S licensing", fontsize=6, va="center", ha="center", rotation=90)
    ax.text(-1.55, len(g1s) + (len(g2m) - 1) / 2, "G2/M and repair", fontsize=6, va="center", ha="center",
            rotation=90)
    ax.set_title("Knockdown in TH Prkcd Grin2c Glut (group 151)", loc="left")
    cb = fig.colorbar(im, ax=ax, fraction=0.04, pad=0.03, ticks=[-2, 0, 2])
    cb.set_label("log$_2$FC", fontsize=6)
    cb.outline.set_linewidth(0.4)
    cb.ax.tick_params(labelsize=5.5, width=0.4, length=2)
    letter(ax, "b", x=-0.36, y=1.05)

    # c: Grin2a vs Grin2b in L2/3 IT neurons
    rows = j(DATA / "grin.json")
    a = {r["feature"]: r for r in rows if r["unit"] == "Grin2a"}
    b = {r["feature"]: r for r in rows if r["unit"] == "Grin2b"}
    genes = [g for g, r in a.items() if (r["significance"] or 1) < 0.1 and g in b and g not in ("Grin2a", "Grin2b")]
    x = np.array([a[g]["effect"] for g in genes])
    y = np.array([b[g]["effect"] for g in genes])
    ax = fig.add_subplot(gs[1, 0])
    ax.axhline(0, color=LIGHT, lw=0.5, zorder=0)
    ax.axvline(0, color=LIGHT, lw=0.5, zorder=0)
    same = np.sign(x) == np.sign(y)
    ax.scatter(x[~same], y[~same], s=10, color=ORANGE, edgecolor="white", lw=0.3, label="opposite direction")
    ax.scatter(x[same], y[same], s=10, color=GRAY, edgecolor="white", lw=0.3, label="same direction")
    for g in ("Nptx2", "Bdnf", "Penk", "Ptgs2", "Cckbr", "Inhba"):
        if g in genes:
            i = genes.index(g)
            ax.annotate(g, (x[i], y[i]), xytext=(3, 2), textcoords="offset points", fontsize=5.8,
                        fontstyle="italic")
    ax.set_xlabel("$Grin2a$ knockdown log$_2$FC")
    ax.set_ylabel("$Grin2b$ knockdown log$_2$FC")
    ax.set_title(f"Grin2a-responsive genes in L2/3 IT neurons (n = {len(genes)})", loc="left")
    ax.legend(loc="lower left", handletextpad=0.2, borderaxespad=0.2,
              title=f"{int(same.sum())} of {len(genes)} move the same way", title_fontsize=6)
    letter(ax, "c", x=-0.2, y=1.05)

    # d: cohesin/CTCF and the protocadherin clusters
    rows = j(DATA / "cohesin.json")
    units = ["Nipbl", "Stag2", "Smc1a", "Ctcf", "Smc3", "Pds5a"]
    pc = sorted({r["feature"] for r in rows if r["feature"].startswith(("Pcdhb", "Pcdhg", "Pcdha"))
                 and r["unit"] in units[:4] and (r["significance"] or 1) < 0.1},
                key=lambda g: (g[:5], int("".join(ch for ch in g[5:] if ch.isdigit()) or 0), g))
    m, sig, cols = matrix(rows, units, [g151], pc)
    ax = fig.add_subplot(gs[1, 1])
    im = heat(ax, m.T, sig.T, units, pc, vmax=1.5)
    ax.set_yticks(range(len(units)), units, fontstyle="italic", fontsize=6)
    ax.set_xticklabels(pc, fontsize=5, fontstyle="italic")
    ax.axhline(3.5, color=INK, lw=0.8)
    ax.set_title("Protocadherin clusters in group 151", loc="left")
    cb = fig.colorbar(im, ax=ax, fraction=0.04, pad=0.02, ticks=[-1.5, 0, 1.5], orientation="vertical")
    cb.set_label("log$_2$FC", fontsize=6)
    cb.outline.set_linewidth(0.4)
    cb.ax.tick_params(labelsize=5.5, width=0.4, length=2)
    letter(ax, "d", x=-0.13, y=1.05)
    save(fig, "fig2_discoveries")


# ---------------------------------------------------------------------------------------------------- Figure 3
def dots(ax, groups, color_for, ref=None):
    for i, (name, reps) in enumerate(groups):
        reps = np.array(reps)
        jitter = np.linspace(-0.12, 0.12, len(reps))
        ax.scatter(i + jitter, reps, s=12, color=color_for(name), edgecolor="white", lw=0.3, zorder=3)
        ax.plot([i - 0.22, i + 0.22], [np.median(reps)] * 2, color=INK, lw=0.9, zorder=4)
    ax.set_xticks(range(len(groups)), [g for g, _ in groups])
    if ref:
        for val, lab in ref:
            ax.axhline(val, color=GRAY, lw=0.6, ls=(0, (3, 2)), zorder=1)
            ax.text(len(groups) - 0.5, val, lab, fontsize=5.6, color=MUTED, va="bottom", ha="right")


def fig3():
    ev = j(W / "exports/s3/evaluation.json")
    fig = plt.figure(figsize=(180 * MM, 118 * MM))
    gs = fig.add_gridspec(2, 3, hspace=0.8, wspace=0.62)

    # a: identity shuffle
    r3 = ev["R3_shuffle_control_primary"]
    arms = [("unshuffled", "True\nlabels"), ("within", "Shuffled\nwithin"), ("out", "Shuffled\nout")]
    cats = [("agree", "Agree", BLUE), ("inferred", "Inferred", "#9DB4D8"), ("disagree", "Disagree", ORANGE),
            ("no_literature", "No literature", LIGHT)]
    ax = fig.add_subplot(gs[0, 0])
    bottom = np.zeros(3)
    for key, lab, col in cats:
        vals = np.array([r3[a][key] for a, _ in arms])
        ax.bar(range(3), vals, bottom=bottom, color=col, width=0.62, edgecolor="white", lw=0.5, label=lab)
        bottom += vals
    for i, (a, _) in enumerate(arms):
        ax.text(i, 101, f"{r3[a]['agree']:.1f}%", ha="center", fontsize=6, color=BLUE, fontweight="bold")
    ax.set_xticks(range(3), [b for _, b in arms])
    ax.set_ylabel("Primary findings (%)")
    ax.set_ylim(0, 108)
    ax.legend(loc="upper center", bbox_to_anchor=(0.5, -0.3), ncol=2, handlelength=0.8, columnspacing=0.8)
    ax.set_title("Identity shuffle", loc="left")
    letter(ax, "a")

    # b: scaling of literature grounding
    t = j(R / "s3_r4.json")["table"]
    ns = sorted(int(k) for k in t["multi"])
    ax = fig.add_subplot(gs[0, 1])
    for arm, col, lab in (("multi", BLUE, "Distributed"), ("single", ORANGE, "Single agent")):
        ax.plot(ns, [t[arm][str(n)]["grounded"] for n in ns], "-o", color=col, ms=3, lw=1, label=lab)
        ax.plot(ns, [t[arm][str(n)]["paper"]["grounded"] for n in ns], "--", color=col, lw=0.6, alpha=0.55)
    ax.set_xscale("log")
    ax.set_yscale("log")
    ax.set_xlabel("Workload (pairs)")
    ax.set_ylabel("Grounded literature calls", labelpad=1)
    ax.legend(loc="upper left")
    ax.text(0.98, 0.04, "dashed: prior system", transform=ax.transAxes, ha="right", fontsize=5.6, color=MUTED)
    ax.set_title("Grounding scales with agents", loc="left")
    letter(ax, "b")

    # c: recovery of the source paper's findings (same grader)
    s = j(R / "s3_r1_cal_sonnet_v3.json")["summary"]
    ax = fig.add_subplot(gs[0, 2])
    vals = {"At least\npartial": (53, s["direct_at_least_partial"]), "Matched or\nrefined": (16, s["direct_matched_or_refined"])}
    x = np.arange(len(vals))
    ax.bar(x - 0.17, [v[0] for v in vals.values()], 0.32, color=BLUE, label="This study")
    ax.bar(x + 0.17, [v[1] for v in vals.values()], 0.32, color=LIGHT, label="Prior system")
    for i, (a, b) in enumerate(vals.values()):
        ax.text(i - 0.17, a + 1, str(a), ha="center", fontsize=6)
        ax.text(i + 0.17, b + 1, str(b), ha="center", fontsize=6, color=MUTED)
    ax.set_xticks(x, list(vals))
    ax.set_ylabel("Source findings (of 55)")
    ax.set_ylim(0, 62)
    ax.legend(loc="upper right")
    ax.set_title("Recovery, fixed grader", loc="left")
    letter(ax, "c")

    # d: held-out DEG counts
    r5 = ev["R5_holdout_deg_count"]
    ax = fig.add_subplot(gs[1, 0])
    groups = [("Single\nagent", [v["balanced_accuracy"] for v in r5["single"]["reps"].values()]),
              ("Distributed", [v["balanced_accuracy"] for v in r5["dist"]["reps"].values()])]
    dots(ax, groups, lambda n: ORANGE if "Single" in n else BLUE)
    ax.scatter([0.3, 1.3], [0.740, 0.705], marker="D", s=10, facecolor="white", edgecolor=GRAY, lw=0.7,
               zorder=3, label="prior system")
    ax.legend(loc="lower left", handletextpad=0.2)
    ax.set_ylim(0.6, 0.76)
    ax.set_ylabel("Balanced accuracy")
    ax.set_title("Held-out perturbations", loc="left")
    letter(ax, "d")

    # e: depletion ranking
    r6 = ev["R6_depletion_recall_at_50"]
    ax = fig.add_subplot(gs[1, 1])
    groups = [("Single\nagent", [0.14, 0.16, 0.28]), ("Atlas,\nredacted", r6["paper_protocol_redacted"]["recall_at_50"]),
              ("Atlas,\nunredacted", r6["paper_protocol_unredacted"]["recall_at_50"])]
    dots(ax, groups, lambda n: ORANGE if "Single" in n else (BLUE if "redacted" in n and "un" not in n else VIOLET),
)
    ax.scatter([0.3, 1.3, 2.3], [0.18, 0.36, 0.36], marker="D", s=10, facecolor="white", edgecolor=GRAY, lw=0.7,
               zorder=3, label="prior system")
    ax.legend(loc="upper left", handletextpad=0.2)
    ax.set_ylim(0, 0.42)
    ax.set_ylabel("Recall@50")
    ax.set_title("Depletion ranking", loc="left")
    letter(ax, "e")

    # f: literature agreement, fixed grader
    ax = fig.add_subplot(gs[1, 2])
    r2 = ev["R2_literature_agreement"]["r2"]
    lo, hi = r2["ci95"]["agree"]
    ax.errorbar([0], [r2["agree"]], yerr=[[r2["agree"] - lo], [hi - r2["agree"]]], fmt="o", color=BLUE, ms=4,
                capsize=2, lw=0.8)
    ax.scatter([1], [13.2], color=GRAY, s=16, zorder=3)
    ax.scatter([2], [29.3], color=LIGHT, s=16, zorder=3, edgecolor=GRAY, lw=0.4)
    ax.set_xticks([0, 1, 2], ["This\nstudy", "Prior,\nour grader", "Prior,\nits grader"])
    ax.set_xlim(-0.6, 2.6)
    ax.set_ylim(0, 35)
    ax.set_ylabel("Findings that agree (%)")
    ax.set_title("Literature agreement", loc="left")
    letter(ax, "f")
    save(fig, "fig3_controls")


# ---------------------------------------------------------------------------------------------------- Figure 4
def fig4():
    fig = plt.figure(figsize=(180 * MM, 52 * MM))
    gs = fig.add_gridspec(1, 3, wspace=0.62)

    rep = j(R / "mb_a_full_eval.json")["replication"]
    ax = fig.add_subplot(gs[0, 0])
    vals = [("Cited", rep["claimed_genes"]["replicated_fdr05"] * 100, BLUE),
            ("All\nsignificant", rep["baseline_all_sig_genes"]["replicated_fdr05"] * 100, LIGHT),
            ("Strength-\nmatched", rep["strength_matched"]["matched_baseline"] * 100, GRAY)]
    for i, (lab, v, c) in enumerate(vals):
        ax.bar(i, v, 0.6, color=c)
        ax.text(i, v + 1, f"{v:.1f}%", ha="center", fontsize=6)
    ax.set_xticks(range(3), [v[0] for v in vals])
    ax.set_ylabel("Replicate at FDR < 0.05 (%)")
    ax.set_ylim(0, 62)
    ax.set_title("New CRISPRi screen, withheld replicate", loc="left")
    letter(ax, "a")

    jb = j(R / "mb_b_judge.json")["summary"]
    ax = fig.add_subplot(gs[0, 1])
    cats = [("target", "Target", BLUE), ("class", "Class", "#5E86C2"), ("related", "Related pathway", "#9DB4D8"),
            ("wrong", "Wrong", LIGHT), ("none", "No call", "#EFEFEF")]
    for i, key in enumerate(("true", "permuted")):
        left = 0
        for c, lab, col in cats:
            v = jb[key][c]
            ax.barh(1 - i, v, left=left, color=col, height=0.7, edgecolor="white", lw=0.5,
                    label=lab if i == 0 else None)
            left += v
    ax.set_yticks([1, 0], ["True key", "Permuted key"])
    ax.tick_params(axis="y", length=0)
    ax.spines["left"].set_visible(False)
    ax.set_xlabel("Blinded compounds (of 60)")
    ax.set_xlim(0, 60)
    ax.set_ylim(-0.6, 2.05)
    ax.legend(loc="upper center", bbox_to_anchor=(0.5, 1.02), ncol=5, handlelength=0.7, columnspacing=0.5,
              handletextpad=0.3, fontsize=5.3)
    ax.set_title("Mechanism of blinded drugs", loc="left")
    letter(ax, "b", x=-0.3)

    gw = j(R / "mb_c_locus2gene.json")["score"]
    ax = fig.add_subplot(gs[0, 2])
    vals = [("Agents", gw["agent_top1"] * 100, BLUE), ("Nearest\ngene", gw["nearest_gene_top1"] * 100, GRAY),
            ("Random", gw["random_top1"] * 100, LIGHT)]
    for i, (lab, v, c) in enumerate(vals):
        ax.bar(i, v, 0.6, color=c)
        ax.text(i, v + 1.5, f"{v:.0f}%", ha="center", fontsize=6)
    ax.set_xticks(range(3), [v[0] for v in vals])
    ax.set_ylabel("Causal gene ranked first (%)")
    ax.set_ylim(0, 100)
    mc = gw["mcnemar_vs_nearest"]
    ax.plot([0, 0, 1, 1], [90, 93, 93, 72], color=INK, lw=0.5)
    ax.text(0.5, 94.5, f"P = {mc['p']:.3f}", ha="center", fontsize=6)
    ax.set_title("60 GWAS loci", loc="left")
    letter(ax, "c")
    save(fig, "fig4_generality")


# ---------------------------------------------------------------------------------------------------- Figure 5
def fig5():
    g = j(W / "groups/s3/groups.json")
    costs = j(W / "exports/s3/costs.json")["groups"]
    fig = plt.figure(figsize=(180 * MM, 60 * MM))
    gs = fig.add_gridspec(1, 3, wspace=0.95, width_ratios=[1.25, 1, 1.1])
    ax = fig.add_subplot(gs[0, 0])
    order = ["A", "B", "C", "D", "E", "D+"]
    names = {k: k for k in ("A", "B", "C", "D", "E", "D+")}
    for i, k in enumerate(order):
        v = g["groups"][k]
        lo, hi = v["ci95"]
        ax.errorbar([i], [v["composite"]], yerr=[[v["composite"] - lo], [hi - v["composite"]]], fmt="o",
                    color=ORANGE if k == "A" else BLUE, ms=3.5, capsize=1.8, lw=0.7)
        ax.text(i, 2.135, f"${costs[k]['spent_usd']:,.0f}" if costs[k]["spent_usd"] >= 1 else
                f"${costs[k]['spent_usd']:.2f}", ha="center", fontsize=5.5, color=MUTED)
    ax.set_xticks(range(len(order)), [names[k] for k in order])
    ax.set_xlabel("Pipeline")
    ax.set_xlim(-0.6, len(order) - 0.4)
    ax.set_ylabel("Judged composite, top 30")
    ax.set_ylim(2.1, 2.55)
    ax.text(-0.55, 2.165, "cost", fontsize=5.5, color=MUTED, ha="left")
    ax.set_title("Matched budgets", loc="left")
    letter(ax, "a")

    r7 = j(R / "s3_r7.json")
    strata = list(r7["ours"]["by_footprint"])
    ax = fig.add_subplot(gs[0, 1])
    x = np.arange(len(strata))
    ax.bar(x - 0.18, [r7["ours"]["by_footprint"][s]["n_top_decile"] / r7["ours"]["n"] * 1000 for s in strata], 0.34,
           color=BLUE, label="This study")
    ax.bar(x + 0.18, [r7["paper"]["by_footprint"][s]["n_top_decile"] / r7["paper"]["n"] * 1000 for s in strata],
           0.34, color=LIGHT, label="Prior system")
    ax.set_xticks(x, strata, rotation=45, ha="right")
    ax.set_xlabel("Perturbation footprint (DE genes)")
    ax.set_ylabel("Top-decile findings per 1,000")
    ax.legend(loc="upper right")
    ax.set_title("Where top findings come from", loc="left")
    letter(ax, "b")

    cmp_ = j(W / "graph/s3/compare_paper.json")["paper_top20_biological"][:12]
    pretty = {"proteasome": "Proteasome", "oxphos": "OXPHOS", "rna processing": "RNA processing",
              "mswi/snf baf": "BAF (mSWI/SNF)", "spliceosome": "Spliceosome", "mtorc1": "mTORC1",
              "isr": "Integrated stress resp.", "complex i": "Complex I", "cholesterol biosynthesis": "Cholesterol synth.",
              "autophagy": "Autophagy", "wnt": "Wnt", "hedgehog": "Hedgehog", "nf kb": "NF-κB", "jak/stat": "JAK/STAT"}
    ax = fig.add_subplot(gs[0, 2])
    y = np.arange(len(cmp_))[::-1]
    for yy, (k, ps, os_) in zip(y, cmp_, strict=True):
        ax.plot([ps, os_], [yy, yy], color=LIGHT, lw=1.2, zorder=1)
    ax.scatter([c[1] for c in cmp_], y, s=14, color="white", edgecolor=GRAY, lw=0.8, zorder=2, label="Prior system")
    ax.scatter([c[2] for c in cmp_], y, s=14, color=BLUE, zorder=3, label="This study")
    ax.set_yticks(y, [pretty.get(c[0], c[0]) for c in cmp_], fontsize=5.8)
    ax.tick_params(axis="y", length=0)
    ax.spines["left"].set_visible(False)
    ax.set_xscale("log")
    ax.set_xlabel("Perturbations converging")
    ax.set_xticks([3, 10, 30, 100], ["3", "10", "30", "100"])
    ax.minorticks_off()
    ax.legend(loc="upper center", bbox_to_anchor=(0.45, -0.22), ncol=2, handletextpad=0.2, columnspacing=0.8)
    ax.set_title("Convergent concepts, entity graph", loc="left")
    letter(ax, "c", x=-0.78)
    save(fig, "fig5_budget")


if __name__ == "__main__":
    for f in (fig1, fig2, fig3, fig4, fig5):
        f()
        print("wrote", f.__name__)
