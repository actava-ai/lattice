"""Pack-side preparation: GEO GSE337988 wide DE matrices -> the long-format view source this pack declares.

Input (per replicate R in Low1, Low2): ``GSE337988_sublib2_de_matrices_{lfc,se,zscore}_matrix_R.csv.gz``, rows =
measured genes, columns = perturbation labels (TSS-level, e.g. ``ABCC6_P2``; ``NTC_*`` are non-targeting guides).
Output: ``perturbmatch_<R>.parquet`` with names, gene_target, group_name, logfoldchanges, lfc_se, scores (z),
pvals (two-sided normal), pvals_adj (Benjamini-Hochberg within each perturbation), and ``unit_labels.csv``
mapping filesystem-safe unit ids to the original column labels.

Usage: python -I prepare.py <input_dir> <output_dir>
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

import numpy as np
import pandas as pd
from scipy.stats import norm

CELL_LINE = "DLD-1"


def safe_label(label: str) -> str:
    return re.sub(r"[^A-Za-z0-9._-]+", "_", label).strip("_")


def bh(p: np.ndarray) -> np.ndarray:
    n = len(p)
    order = np.argsort(p)
    ranked = p[order] * n / np.arange(1, n + 1)
    adj = np.minimum.accumulate(ranked[::-1])[::-1]
    out = np.empty(n)
    out[order] = np.minimum(adj, 1.0)
    return out


def read(path: Path) -> pd.DataFrame:
    return pd.read_csv(path, index_col=0).astype("float32")


def prepare(inp: Path, out: Path, replicate: str) -> pd.DataFrame:
    f = lambda k: inp / f"GSE337988_sublib2_de_matrices_{k}_matrix_{replicate}.csv.gz"  # noqa: E731
    lfc, se, z = read(f("lfc")), read(f("se")), read(f("zscore"))
    if not (lfc.index.equals(z.index) and lfc.columns.equals(z.columns) and se.columns.equals(z.columns)):
        raise SystemExit(f"{replicate}: lfc/se/zscore matrices are not aligned")
    labels = {c: safe_label(c) for c in z.columns}
    if len(set(labels.values())) != len(labels):
        raise SystemExit("unit label sanitization is not injective")
    long = pd.DataFrame({
        "names": np.tile(z.index.to_numpy(), z.shape[1]),
        "gene_target": np.repeat([labels[c] for c in z.columns], z.shape[0]),
        "logfoldchanges": lfc.to_numpy().T.ravel(), "lfc_se": se.to_numpy().T.ravel(),
        "scores": z.to_numpy().T.ravel()})
    long = long.dropna(subset=["scores"])
    long["group_name"] = CELL_LINE
    long["pvals"] = (2 * norm.sf(np.abs(long.scores.to_numpy(dtype="float64")))).astype("float64")
    long["pvals_adj"] = long.groupby("gene_target", sort=False).pvals.transform(lambda p: bh(p.to_numpy()))
    cols = ["names", "gene_target", "group_name", "logfoldchanges", "lfc_se", "scores", "pvals", "pvals_adj"]
    long[cols].to_parquet(out / f"perturbmatch_{replicate}.parquet", index=False)
    pd.DataFrame({"unit_id": list(labels.values()), "label": list(labels)}).to_csv(out / "unit_labels.csv",
                                                                                 index=False)
    return long


if __name__ == "__main__":
    src, dst = Path(sys.argv[1]), Path(sys.argv[2])
    dst.mkdir(parents=True, exist_ok=True)
    for rep in ("Low1", "Low2"):
        d = prepare(src, dst, rep)
        print(rep, len(d), "rows", d.gene_target.nunique(), "units", d.names.nunique(), "genes",
              int((d.pvals_adj < 0.05).sum()), "rows at FDR<0.05")
