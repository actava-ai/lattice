"""R7 relational findings and their priority distribution (paper Fig. 4D-F, S11B).

The paper scored 3,397 normalized relational findings (cross-perturbation contrast, pathway uncoupling,
convergent module, homeostatic compensation) with a facet scorer (``conv`` / ``bm_div`` / ``ectopy``) whose
formulas were not released: median 0.05, mean 0.46, 869 at zero, high scores present in every DEG-footprint
stratum. ``paper_r7`` reproduces those numbers from the shipped tables.

Our priority score is the so-what ``interest`` (the paper's own deployed ranking criterion, verbatim) and is
validated against the paper's scores on a stratified sample of the paper's findings (``validation``) before
being used on our corpus. Shape statistics are then compared, not the absolute scale.
"""

from __future__ import annotations

import hashlib
import math

import numpy as np
import pandas as pd
from scipy.stats import mannwhitneyu, spearmanr

from app.config import REFERENCE_REPO

RELATIONAL_TYPES = ("cross_perturbation_contrast", "pathway_uncoupling", "convergent_module",
                    "homeostatic_compensation")
FOOTPRINT_EDGES = [-0.5, 0.5, 10, 50, 200, 1000, math.inf]
FOOTPRINT_LABELS = ["0", "1-10", "11-50", "51-200", "201-1000", ">1000"]
NOVELTY = REFERENCE_REPO / "data/runs/novelty/findings.csv"
MEASUREMENTS = REFERENCE_REPO / "data/inputs/novelty/finding_measurements.csv"


def paper_findings() -> pd.DataFrame:
    f = pd.read_csv(NOVELTY)
    m = pd.read_csv(MEASUREMENTS)
    return f.merge(m, on=["gene", "finding_id"], validate="one_to_one")


def shape(scores: pd.Series, footprint: pd.Series | None = None, floor: float = 0.01) -> dict:
    """Distribution statistics on a 0-max scale plus a scale-free view (each score / max)."""
    s = scores.astype(float)
    top = s.max() or 1.0
    out = {"n": int(len(s)), "median": round(float(s.median()), 4), "mean": round(float(s.mean()), 4),
           "max": round(float(top), 4), "at_floor": int((s < floor).sum()),
           "at_rel_floor": int((s < floor * top).sum()),
           "skew": round(float(s.skew()), 3), "median_over_max": round(float(s.median() / top), 4),
           "mean_over_max": round(float(s.mean() / top), 4),
           "top_decile_share_of_total": round(float(s[s >= s.quantile(0.9)].sum() / s.sum()), 3) if s.sum() else None}
    if footprint is not None:
        strata = {}
        fp = footprint.astype(float)
        for lo, hi, lab in zip(FOOTPRINT_EDGES[:-1], FOOTPRINT_EDGES[1:], FOOTPRINT_LABELS, strict=True):
            g = s[(fp > lo) & (fp <= hi)]
            strata[lab] = {"n": int(len(g)), "mean": round(float(g.mean()), 4) if len(g) else None,
                           "median": round(float(g.median()), 4) if len(g) else None,
                           "n_top_decile": int((g >= s.quantile(0.9)).sum())}
        out["by_footprint"] = strata
    return out


def paper_r7() -> dict:
    d = paper_findings()
    return {**shape(d.evidence, d["total_degs_padj_0.05"]), "facets": d.winning_facet.value_counts().to_dict(),
            "finding_types": d.finding_type.value_counts().to_dict()}


def validation_sample(n: int = 300, seed: int = 0, bins: int = 10) -> pd.DataFrame:
    """Paper findings stratified by score decile (ties at zero form their own stratum), ``n`` in total."""
    d = paper_findings()
    d["stratum"] = pd.qcut(d.evidence.rank(method="first"), bins, labels=False)
    key = lambda r: hashlib.sha256(f"{seed}:{r.gene}:{r.finding_id}".encode()).hexdigest()  # noqa: E731
    d["k"] = [key(r) for r in d.itertuples()]
    return (d.sort_values("k").groupby("stratum", group_keys=False).head(n // bins)
            .drop(columns="k").reset_index(drop=True))


def paper_item(row) -> dict:
    """A paper relational finding in the so-what grader's input form (the text names its readout genes)."""
    return {"unit_id": row.gene, "summary": row.full_finding_text, "why_it_matters": "", "genes": [],
            "cell_types": [c.strip() for c in str(row.cell_types).split("|") if c.strip()]}


def validation(sample: pd.DataFrame, grades: dict[str, dict]) -> dict:
    """Agreement of our priority (so-what interest) with the paper's score on the same findings."""
    d = sample.assign(doc=sample.gene + ":" + sample.finding_id)
    d["interest"] = d.doc.map(lambda k: (grades.get(k) or {}).get("interest"))
    d["rung"] = d.doc.map(lambda k: (grades.get(k) or {}).get("rung"))
    d = d.dropna(subset=["interest"])
    rho, p = spearmanr(d.interest, d.evidence)
    hi = d.evidence >= d.evidence.quantile(0.8)
    auc = mannwhitneyu(d.interest[hi], d.interest[~hi]).statistic / (hi.sum() * (~hi).sum())
    by_facet = {f: round(float(spearmanr(g.interest, g.evidence)[0]), 3) for f, g in d.groupby("winning_facet")
                if len(g) >= 10}
    gold = d[d.in_gold == 1]
    return {"n": int(len(d)), "spearman": round(float(rho), 3), "p": float(p),
            "auroc_paper_top20pct": round(float(auc), 3), "spearman_by_facet": by_facet,
            "interest_by_paper_decile": d.groupby("stratum").interest.mean().round(3).to_dict(),
            "rung_by_facet": d.groupby("winning_facet").rung.mean().round(2).to_dict(),
            "spearman_gold_sig": round(float(spearmanr(gold.interest, gold.gold_sig)[0]), 3) if len(gold) > 10
            else None,
            "paper_score_rung_corr": round(float(np.corrcoef(d.rung, d.evidence)[0, 1]), 3)}


# Prefilter vocabularies for the three lanes of the paper's scorer (conv / bm_div / ectopy). Fitted on the paper's
# 3,397 findings: shape matches (median 0.08 vs 0.05, max 3.53 vs 3.53, 863 vs 869 at zero); ranks do not.
ECTOPY_TERMS = {r"cell[- ]cycle": 1, r"prolifer": 1, r"mitot|mitosis": 1, r"kinetochore|spindle|centromer|centrosom": 1,
                r"DNA replication|replicat": 1, r"\bE2F": 1, r"immune|immunit": 1, r"interferon|\bIFN": 1,
                r"complement": 1, r"MHC|antigen": 1, r"inflamm|cytokine|chemokine": 1, r"meio|germline": 1,
                r"ectopic|out-of-lineage": 1}
DIVERGENCE_QUERY = ["converg", "diverg", "oppos", "antagon", "anti-correl", "inverse", "mirror", "opposite"]


def prefilter(texts: list[str], genes: list[list[str]]) -> pd.DataFrame:
    """The paper's relational prefilter: per-lane Efron lfdr, score = max over lanes, facet = winning lane."""
    from app.synthesis import lanes

    raw = {"conv": lanes.idf_overlap(genes), "ectopy": lanes.term_features(texts, ECTOPY_TERMS),
           "bm_div": lanes.bm25(texts, DIVERGENCE_QUERY)}
    score, facet, _ = lanes.lane_scores(raw)
    return pd.DataFrame({"score": score, "facet": facet})


def release_r7(findings: list[dict], footprint: dict[str, float]) -> dict:
    """R7 shape on a release's relational findings. ``footprint``: unit -> DEG count (padj < 0.05)."""
    rel = [f for f in findings if f["finding_type"] in RELATIONAL_TYPES]
    texts = [f"{f.get('summary', '')} {f.get('why_it_matters', '')}" for f in rel]
    p = prefilter(texts, [list(f.get("genes") or []) for f in rel])
    fp = pd.Series([footprint.get(f["unit_id"], np.nan) for f in rel])
    return {**shape(p.score, fp), "facets": p.facet.value_counts().to_dict(),
            "finding_types": pd.Series([f["finding_type"] for f in rel]).value_counts().to_dict(),
            "units": len({f["unit_id"] for f in rel}), "footprint_missing": int(fp.isna().sum())}
