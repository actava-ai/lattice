"""LLM judge with the paper's expert-survey rubric (novelty / support / priority, 1-5), calibrated on its survey.

The judge sees only the finding's text (title, idea, significance, prior expectation, support and caveats),
never its source, rank, or bucket. Calibration compares judge scores with the mean of the paper's blinded expert
ratings for the same 60 items; afterwards the same judge scores our own claims (Groups A-D comparisons).
"""

from __future__ import annotations

import json
import re
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from app.leakage.probes import claude_text

DIMS = ("novelty", "support", "priority")
FIELDS = (("finding_title", "Title"), ("core_idea", "Core idea"), ("significance", "Significance"),
          ("prior_expectation", "Prior expectation"), ("support_and_caveats", "Support and caveats"),
          ("research_community", "Research community"))

PROMPT = """You are an expert reviewer for a whole-brain in vivo Perturb-seq atlas (mouse; ~2,046 single-gene
CRISPR loss-of-function perturbations at P16, snRNA-seq at P37-44 across ~23 neuronal cell groups; Wilcoxon DE
with Benjamini-Hochberg correction; average on-target mRNA knockdown ~18%). Rate the finding below using the
rubrics exactly as written. Use your own knowledge of the literature to judge novelty; do not assume the
finding is correct, judge how well its stated evidence supports it.

{rubric}

<finding>
{finding}
</finding>

Reply with only a JSON object: {{"novelty": n, "support": n, "priority": n, "reason": "one sentence"}}"""


def render_finding(row: dict) -> str:
    return "\n\n".join(f"{label}: {row[k]}" for k, label in FIELDS if row.get(k) and str(row[k]) != "nan")


def parse_scores(text: str) -> dict:
    m = re.search(r"\{.*\}", text, re.S)
    if not m:
        raise ValueError(f"no JSON: {text[:200]}")
    d = json.loads(m.group(0))
    for k in DIMS:
        if not isinstance(d.get(k), int | float) or not 1 <= d[k] <= 5:
            raise ValueError(f"bad {k}: {d.get(k)}")
    return d


def judge_items(items: dict[str, str], rubric: str, model: str = "opus",
                ask: Callable[[str, str], str] = claude_text, workers: int = 6, tries: int = 3) -> dict[str, dict]:
    def one(text: str) -> dict:
        prompt = PROMPT.format(rubric=rubric, finding=text)
        err = None
        for _ in range(tries):
            try:
                return parse_scores(ask(prompt, model))
            except (ValueError, KeyError) as exc:
                err = exc
        raise ValueError(f"judge failed: {err}")

    keys = sorted(items)
    with ThreadPoolExecutor(workers) as ex:
        return dict(zip(keys, ex.map(lambda k: one(items[k]), keys), strict=True))


def calibrate(scores: dict[str, dict], survey_dir: Path) -> dict:
    """Spearman of judge vs expert mean per dimension and composite; bucket means for both."""
    import pandas as pd
    from scipy.stats import spearmanr

    rt = pd.read_csv(survey_dir / "finding_ratings.csv")
    meta = pd.read_csv(survey_dir / "findings.csv").set_index("finding_id")
    col = {"novelty": "novelty_score", "support": "reasoning_support_score", "priority": "priority_score"}
    expert = rt.groupby("finding_id")[[col[d] for d in DIMS]].mean().rename(columns={v: k for k, v in col.items()})
    expert["composite"] = expert[list(DIMS)].mean(axis=1)
    judge = pd.DataFrame(scores).T[list(DIMS)].astype(float)
    judge["composite"] = judge[list(DIMS)].mean(axis=1)
    j = judge.join(expert, lsuffix="_judge", rsuffix="_expert", how="inner").join(meta["bucket"])
    out = {"n": len(j), "spearman": {}, "bucket_means": {}}
    for d in (*DIMS, "composite"):
        rho, p = spearmanr(j[f"{d}_judge"], j[f"{d}_expert"])
        out["spearman"][d] = {"rho": round(float(rho), 3), "p": float(p)}
    for b, g in j.groupby("bucket"):
        out["bucket_means"][b] = {"judge": round(float(g.composite_judge.mean()), 3),
                                  "expert": round(float(g.composite_expert.mean()), 3), "n": len(g)}
    return out
