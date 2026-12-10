"""Pack scorers for locus2gene-otgold.

``extract_numeric_claims`` / ``check_numeric_claim`` follow the engine contract (see ``app.verify.numeric``): the
re-checked number is a candidate gene's TSS distance from the sentinel (the view's ``tss_distance_kb``), written as
``GENE ... x.x kb``. Signs are compared loosely: agents may report absolute distances.

``score_locus`` scores a unit's ``Candidate Gene Ranking`` against the orchestrator-side gold key.
"""

from __future__ import annotations

import re

_CLAIM = re.compile(r"\b(?P<gene>[A-Z][A-Z0-9]*(?:-[A-Z0-9]+)?)\b[^;,\n]{0,40}?(?P<kb>[+\-−]?\d+(?:\.\d+)?)\s*kb\b")
_NOT_GENES = {"TSS", "KB", "MB", "GWAS", "LD", "SNP", "EQTL", "QTL", "P", "OR", "HR", "UTR", "CDS"}


def extract_numeric_claims(row: dict, screen_units: set[str] | frozenset = frozenset()) -> list[dict]:
    ct = row.get("cell_type")
    if isinstance(ct, list):
        ct = ct[0] if len(ct) == 1 else None
    if not isinstance(ct, str) or not ct:
        return []
    out = []
    for clause in re.split(r"[;\n]", row.get("statistics") or ""):
        for m in _CLAIM.finditer(clause):
            gene = m.group("gene")
            if gene in _NOT_GENES or re.fullmatch(r"RS\d+|L\d{3}", gene):
                continue
            val = m.group("kb").replace("−", "-")
            out.append({"unit_id": row["unit_id"], "evidence_id": row["evidence_id"], "cell_type": ct,
                        "gene": gene, "lfc": float(val), "lfc_decimals": len(val.split(".")[1]) if "." in val else 0,
                        "fdr": None})
    return out


def check_numeric_claim(claim: dict, actual: dict | None) -> str:
    """``actual``: {"lfc": tss_distance_kb, "padj": distance_rank} or None."""
    if actual is None:
        return "not_found"
    tol = 0.6 * 10 ** -claim["lfc_decimals"] + 0.05
    return "match" if abs(abs(actual["lfc"]) - abs(claim["lfc"])) <= tol else "mismatch"


def score_locus(ranking: list[dict], gold_gene: str) -> dict:
    """Top-1 hit and the gold gene's rank (None when unranked) from Candidate Gene Ranking rows."""
    ordered = [str(r.get("gene") or "").upper() for r in sorted(ranking, key=lambda r: int(r.get("rank") or 999))]
    g = gold_gene.upper()
    return {"top1": bool(ordered) and ordered[0] == g, "gold_rank": ordered.index(g) + 1 if g in ordered else None,
            "top_gene": ordered[0] if ordered else None, "n_ranked": len(ordered)}


def score_release(ranking_rows: list[dict], key_rows: list[dict]) -> dict:
    """Release-level metrics against the gold key, with the nearest-gene and random baselines.

    ``key_rows``: gold_key.csv rows (locus_id, gold_gene, nearest_gene, n_candidates, ...). Loci without a ranking
    count as misses.
    """
    from math import comb

    by_unit: dict[str, list[dict]] = {}
    for r in ranking_rows:
        by_unit.setdefault(r["unit_id"], []).append(r)
    per, a_only, n_only = [], 0, 0
    for k in key_rows:
        s = score_locus(by_unit.get(k["locus_id"], []), k["gold_gene"])
        nearest_ok = k["nearest_gene"].upper() == k["gold_gene"].upper()
        a_only += s["top1"] and not nearest_ok
        n_only += nearest_ok and not s["top1"]
        per.append({"locus_id": k["locus_id"], "trait": k["trait"], "gold": k["gold_gene"], **s,
                    "nearest_correct": nearest_ok, "n_candidates": int(k["n_candidates"])})
    n = len(per)
    discordant = a_only + n_only  # exact two-sided McNemar test on the discordant pairs
    p = min(1.0, 2 * sum(comb(discordant, i) for i in range(min(a_only, n_only) + 1)) / 2 ** discordant) \
        if discordant else 1.0
    far = [x for x in per if not x["nearest_correct"]]
    return {
        "n_loci": n, "ranked": sum(1 for x in per if x["n_ranked"]),
        "agent_top1": sum(x["top1"] for x in per) / n,
        "agent_top3": sum(1 for x in per if x["gold_rank"] and x["gold_rank"] <= 3) / n,
        "agent_mrr": sum(1 / x["gold_rank"] for x in per if x["gold_rank"]) / n,
        "nearest_gene_top1": sum(x["nearest_correct"] for x in per) / n,
        "random_top1": sum(1 / x["n_candidates"] for x in per) / n,
        "mcnemar_vs_nearest": {"agent_only": a_only, "nearest_only": n_only, "p": p},
        "when_nearest_is_wrong": {"n": len(far),
                                  "agent_top1": (sum(x["top1"] for x in far) / len(far)) if far else None},
        "per_locus": per,
    }
