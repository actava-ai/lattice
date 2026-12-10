"""Draw the development-set ranking estimates selected in the November 1 audit."""
import json
from pathlib import Path

import matplotlib.pyplot as plt

CASE = Path(__file__).resolve().parents[1]
NAMES = {
    "f_boltz2_ipsae": "ipSAE",
    "c_ipsae_minus_iptm": "ipSAE minus ipTM",
    "c_plddt_minus_flexibility": "pLDDT minus flexibility",
    "f_boltz2_complex_plddt": "Complex pLDDT",
}


def main():
    ledger = json.loads((CASE / "analysis/wave_ledger.json").read_text())
    fig, ax = plt.subplots(figsize=(6.5, 2.9), layout="constrained")
    for row, key in enumerate(ledger["selected"]):
        estimate = ledger["validation"][key]
        auc = estimate["auc"]
        low, high = estimate["ci95"]
        color = "#85275f" if key == "f_boltz2_ipsae" else "#57545a"
        ax.errorbar(auc, row, xerr=[[auc - low], [high - auc]], fmt="o",
                    color=color, capsize=4, linewidth=2)
        ax.text(0.748, row, f"{auc:.3f}", va="center", fontsize=10, color=color)
    ax.axvline(0.5, color="#99949a", linestyle="--", linewidth=1)
    ax.set_yticks(range(len(ledger["selected"])), [NAMES[k] for k in ledger["selected"]])
    ax.invert_yaxis()
    ax.set_xlim(0.48, 0.79)
    ax.set_xticks([0.50, 0.55, 0.60, 0.65, 0.70, 0.75])
    ax.set_xlabel("Within-target AUC (95% interval)")
    ax.tick_params(axis="y", length=0, pad=9)
    ax.spines[["top", "right", "left"]].set_visible(False)
    ax.margins(y=0.25)
    for ext in ("pdf", "png"):
        fig.savefig(CASE / "paper" / f"ranking.{ext}", dpi=180)
    plt.close(fig)


if __name__ == "__main__":
    main()
