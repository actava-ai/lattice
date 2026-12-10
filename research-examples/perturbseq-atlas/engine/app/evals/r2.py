"""R2 literature-flag distribution (paper Fig. 2A-B) over adjudicated findings from a main-wave release.

The paper reports two layers, both reproduced from its shipped tables by ``paper_r2``:
- ``union``: 1,519 "high-confidence" primary findings (a curated union of the full-corpus primary layer and an
  older review), 27.6 / 41.9 / 6.6 / 23.8 % agree / inferred / disagree / no literature;
- ``conservative``: the unshuffled arm's load-bearing layer of the full-corpus regrade (n=488).

Our selection mirrors the conservative layer (adjudicator says ``load_bearing``), restricted to findings the
unit agent itself rated high or moderate confidence, which is how the union's 1,519 rows are populated.
"""

from __future__ import annotations

import math
from collections import Counter

import pandas as pd

from app.config import REFERENCE_REPO

FLAGS = ("agree", "inferred", "disagree", "no_literature")
_LABEL = {"Agree": "agree", "Inferred": "inferred", "Disagree": "disagree", "No Literature": "no_literature"}
LIT = REFERENCE_REPO / "data/inputs/literature"
CONFIDENT = ("high", "moderate")


def _wilson(k: int, n: int, z: float = 1.96) -> tuple[float, float]:
    if not n:
        return (math.nan, math.nan)
    p = k / n
    d = 1 + z * z / n
    c = (p + z * z / (2 * n)) / d
    h = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n)) / d
    return round(100 * (c - h), 1), round(100 * (c + h), 1)


def distribution(flags: list[str]) -> dict:
    c = Counter(flags)
    n = len(flags)
    return {"n": n, **{f: round(100 * c[f] / n, 1) if n else None for f in FLAGS},
            "ci95": {f: _wilson(c[f], n) for f in FLAGS}}


def paper_r2() -> dict:
    union = pd.read_csv(LIT / "meaningful_primary_findings_union.csv")
    final = pd.read_csv(LIT / "final_classified_findings.csv")
    cons = final[final.valid_for_primary.astype(str).str.lower().eq("true") & final.arm.eq("Unshuffled")]
    return {"union": distribution([_LABEL[f] for f in union.flag]), "conservative": distribution(cons.flag.tolist())}


def r2_table(items: list[dict], findings: dict[str, dict], release: str | None = None) -> dict:
    """``items``: adjudication score items (``source_item`` "unit:finding", ``flag``, ``admissibility``,
    ``release``); ``findings``: "unit:finding" -> findings-ledger row of the main release."""
    rows = []
    for it in items:
        if release and it.get("release") != release:
            continue
        f = findings.get(it["source_item"])
        if f is None:
            continue
        rows.append({**it, "confidence": f.get("confidence"), "finding_type": f.get("finding_type")})
    primary = [r for r in rows if r["admissibility"] == "load_bearing"]
    selected = [r for r in primary if r["confidence"] in CONFIDENT]
    by_type = {}
    for t in sorted({r["finding_type"] for r in selected}):
        by_type[t] = distribution([r["flag"] for r in selected if r["finding_type"] == t])
    return {"all": distribution([r["flag"] for r in rows]),
            "primary": distribution([r["flag"] for r in primary]),
            "r2": distribution([r["flag"] for r in selected]),
            "r2_by_finding_type": by_type,
            "units": len({r["source_item"].rsplit(":", 1)[0] for r in selected}),
            "paper": paper_r2()}
