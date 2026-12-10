"""R1 recovery of the source study's findings (paper Fig. 1C).

For each of the 71 (headline, gene) pairs the paper curated, an LLM grader compares the manuscript claim text
the paper used for that pair (its supplementary Table 1, kept orchestrator-side in
``workspace/ground_truth/shi2026/r1_pair_claims.jsonl``) with the agent's findings for that gene and assigns
M (matched) / R (refined) / P (partial) / D (not covered), using the paper's criteria verbatim. The paper
reports, over the 55 directly testable pairs, 48 matched or refined and 52 at least partial.

The grader is calibrated by grading the paper's own July reports and comparing with the paper's hand-curated
verdicts (``calibration``) before it is applied to our releases.
"""

from __future__ import annotations

import json
import re
from collections import Counter
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import pandas as pd

from app.config import REFERENCE_REPO, WORKSPACE_ROOT
from app.evals.r4 import _appendix
from app.leakage.probes import claude_text

VERDICTS = ("M", "R", "P", "D")
SOURCE_CLAIMS = WORKSPACE_ROOT / "ground_truth/shi2026/r1_pair_claims.jsonl"
VERDICTS_CSV = REFERENCE_REPO / "data/inputs/biology/alignment_verdicts.csv"
JULY = REFERENCE_REPO / "data/runs/reports/july/reports.jsonl"
PAPER = {"direct_n": 55, "direct_matched_or_refined": 48, "direct_at_least_partial": 52,
         "counts": {"M": 35, "R": 13, "P": 9, "D": 14}}


def pairs() -> pd.DataFrame:
    """The paper's 71 (headline, gene) pairs with its verdicts and input scope."""
    return pd.read_csv(VERDICTS_CSV, dtype=str)


def source_claims(path: Path = SOURCE_CLAIMS) -> dict[str, str]:
    """"headline:gene" -> the manuscript claim text the paper graded that pair against."""
    return {r["key"]: r["claim"] for r in map(json.loads, path.read_text().splitlines())}


def render_findings(findings: list[dict]) -> str:
    lines = []
    for f in findings:
        parts = [f"{f.get('finding_id')} [{f.get('finding_type', '')}] {f.get('summary', '')}"]
        why = f.get("why_it_matters") or f.get("consequence")
        if why:
            parts.append(f"  Why it matters: {why}")
        extra = []
        if f.get("cell_types"):
            extra.append("cell types: " + ", ".join(f["cell_types"]))
        if f.get("comparators"):
            extra.append("comparators: " + ", ".join(f["comparators"]))
        if f.get("genes"):
            extra.append("genes: " + ", ".join(f["genes"][:30]))
        if extra:
            parts.append("  (" + "; ".join(extra) + ")")
        lines.append("\n".join(parts))
    return "\n".join(lines) if lines else "(no findings)"


def july_findings(genes: set[str]) -> dict[str, list[dict]]:
    """The paper's July reports' findings (the reports its verdicts were curated on)."""
    out = {}
    for line in JULY.read_text().splitlines():
        r = json.loads(line)
        if r["gene_target"] in genes:
            out[r["gene_target"]] = _appendix(r["report"], "Biological Findings JSONL")
    return out


def release_findings(release: Path, genes: set[str]) -> dict[str, list[dict]]:
    out: dict[str, list[dict]] = {g: [] for g in genes}
    for line in (release / "ledgers/findings.jsonl").read_text().splitlines():
        f = json.loads(line)
        if f["unit_id"] in out:
            out[f["unit_id"]].append(f)
    return out


def parse_verdict(text: str) -> dict:
    m = re.search(r"\{.*\}", text, re.S)
    if not m:
        raise ValueError(f"no JSON: {text[:200]}")
    d = json.loads(m.group(0))
    if d.get("verdict") not in VERDICTS:
        raise ValueError(f"bad verdict: {d}")
    return d


def grade(findings_by_gene: dict[str, list[dict]], prompt: str, claims: dict[str, str], model: str = "sonnet",
          ask: Callable[[str, str], str] = claude_text, cache: Path | None = None, workers: int = 6,
          tries: int = 3) -> dict[str, dict]:
    """Verdict per "headline:gene" key. Genes with no findings (unit missing) are graded D without a call."""
    done = {}
    if cache is not None and cache.exists():
        done = {r["key"]: r["grade"] for r in map(json.loads, cache.read_text().splitlines())}
    todo = [(r.headline_id, r.gene) for r in pairs().itertuples() if f"{r.headline_id}:{r.gene}" not in done]

    def one(hg: tuple[str, str]) -> tuple[str, dict]:
        h, g = hg
        fs = findings_by_gene.get(g)
        if not fs:
            return f"{h}:{g}", {"verdict": "D", "finding_ids": [], "why": "no findings for this unit",
                                "missing_unit": fs is None}
        p = prompt.replace("{claim}", claims[f"{h}:{g}"]).replace("{gene}", g).replace(
            "{findings}", render_findings(fs))
        last = None
        for _ in range(tries):
            try:
                return f"{h}:{g}", parse_verdict(ask(p, model))
            except (ValueError, RuntimeError) as exc:
                last = exc
        return f"{h}:{g}", {"verdict": None, "error": str(last)[:200]}

    with ThreadPoolExecutor(workers) as ex:
        for key, g in ex.map(one, todo):
            done[key] = g
            if cache is not None and g.get("verdict"):
                with cache.open("a") as fh:
                    fh.write(json.dumps({"key": key, "grade": g}) + "\n")
    return done


def summarize(grades: dict[str, dict]) -> dict:
    p = pairs()
    p["key"] = p.headline_id + ":" + p.gene
    p["ours"] = p.key.map(lambda k: (grades.get(k) or {}).get("verdict"))
    d = p[p.input_scope == "direct"]
    c = Counter(p.ours.dropna())
    by_headline = {h: "".join(g.ours.fillna("?")) for h, g in p.groupby("headline_id", sort=False)}
    return {"counts": {v: c[v] for v in VERDICTS}, "n": int(p.ours.notna().sum()),
            "direct_n": int(len(d)), "direct_matched_or_refined": int(d.ours.isin(["M", "R"]).sum()),
            "direct_at_least_partial": int(d.ours.isin(["M", "R", "P"]).sum()),
            "external_at_least_partial": int(p[p.input_scope == "external"].ours.isin(["M", "R", "P"]).sum()),
            "by_headline": by_headline, "paper": PAPER}


def _kappa(a: list[str], b: list[str]) -> float:
    n = len(a)
    po = sum(x == y for x, y in zip(a, b, strict=True)) / n
    ca, cb = Counter(a), Counter(b)
    pe = sum(ca[k] * cb[k] for k in set(ca) | set(cb)) / (n * n)
    return (po - pe) / (1 - pe) if pe < 1 else 1.0


def calibration(grades: dict[str, dict]) -> dict:
    """Agreement with the paper's hand-curated verdicts (grades of the paper's own July reports)."""
    p = pairs()
    p["ours"] = (p.headline_id + ":" + p.gene).map(lambda k: (grades.get(k) or {}).get("verdict"))
    p = p.dropna(subset=["ours"])
    coarse = {"M": "MR", "R": "MR", "P": "P", "D": "D"}
    return {"n": int(len(p)), "exact": round(float((p.ours == p.verdict).mean()), 3),
            "coarse_MR_P_D": round(float((p.ours.map(coarse) == p.verdict.map(coarse)).mean()), 3),
            "kappa": round(_kappa(p.verdict.tolist(), p.ours.tolist()), 3),
            "confusion": pd.crosstab(p.verdict, p.ours).to_dict(),
            "direct": round(float((p[p.input_scope == "direct"].ours.map(coarse)
                                   == p[p.input_scope == "direct"].verdict.map(coarse)).mean()), 3),
            "summary": summarize(grades)}
