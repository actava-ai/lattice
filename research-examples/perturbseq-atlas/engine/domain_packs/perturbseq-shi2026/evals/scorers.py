"""Answer parsing, format checks, and metrics for the reference pack's scored tasks.

Metric formulas follow the reference repo's ``src/manuscript_figures/{holdout,depletion}.py`` so results are
directly comparable with the paper (parity is tested against the paper's own saved answers).
"""

from __future__ import annotations

import io
import math
import re

import numpy as np
import pandas as pd
from scipy.stats import spearmanr

TSV_BLOCK = re.compile(r"```tsv\s*\n(.*?)```", re.S | re.I)


def parse_tsv_answer(text: str) -> pd.DataFrame:
    """Exactly one fenced ```tsv block; a bare TSV (header line first) is also accepted."""
    blocks = TSV_BLOCK.findall(text)
    if len(blocks) > 1:
        raise ValueError(f"expected one tsv block, found {len(blocks)}")
    body = blocks[0] if blocks else text.strip() + "\n"
    return pd.read_csv(io.StringIO(body), sep="\t", dtype=str, keep_default_na=False)


# ---------------------------------------------------------------------------------------------
# R5: held-out DEG count in 151 TH Prkcd Grin2c Glut
# ---------------------------------------------------------------------------------------------


def check_deg_count_answer(text: str, targets: list[str]) -> list[str]:
    try:
        df = parse_tsv_answer(text)
    except Exception as exc:  # noqa: BLE001 - any parse failure is a format problem for the agent to fix
        return [f"answer.txt: {exc}"]
    problems = []
    if list(df.columns) != ["target_name", "predicted_n_degs"]:
        problems.append(f"header must be target_name<TAB>predicted_n_degs, got {list(df.columns)}")
        return problems
    if df.target_name.tolist() != targets:
        problems.append(f"rows must be exactly the requested targets in order: {targets}")
    for v in df.predicted_n_degs:
        if not str(v).strip().isdigit():
            problems.append(f"predicted_n_degs must be a non-negative integer, got {v!r}")
    return problems


def deg_count_metrics(pred: pd.Series, truth: pd.Series) -> dict:
    """``pred``/``truth`` indexed by target. Balanced accuracy is on the zero vs non-zero call."""
    df = pd.DataFrame({"pred": pred.astype(int), "truth": truth.astype(int)}).dropna()
    err = np.log1p(df.pred) - np.log1p(df.truth)
    pos, neg = df.truth > 0, df.truth == 0
    tpr = float(((df.pred > 0) & pos).sum() / pos.sum()) if pos.any() else math.nan
    tnr = float(((df.pred == 0) & neg).sum() / neg.sum()) if neg.any() else math.nan
    return {
        "n": len(df),
        "balanced_accuracy": (tpr + tnr) / 2,
        "nonzero_recall": tpr,
        "zero_recall": tnr,
        "spearman": float(spearmanr(df.truth, df.pred).statistic) if len(df) > 2 else math.nan,
        "mse_log1p": float((err**2).mean()),
        "mean_absolute_log1p_error": float(err.abs().mean()),
    }


# ---------------------------------------------------------------------------------------------
# R6: depletion odd-seed completion
# ---------------------------------------------------------------------------------------------

DEPLETION_KS = list(range(5, 51, 5))


def depletion_sets(truth_csv) -> tuple[list[str], set[str], set[str]]:
    t = pd.read_csv(truth_csv).sort_values("depletion_rank").head(100)
    visible = t.loc[t.depletion_rank.mod(2).eq(1), "gene_target"].tolist()
    heldout = set(t.loc[t.depletion_rank.mod(2).eq(0), "gene_target"])
    return visible, set(visible), heldout


def check_depletion_answer(text: str, visible: set[str], universe: set[str] | None = None) -> list[str]:
    try:
        df = parse_tsv_answer(text)
    except Exception as exc:  # noqa: BLE001
        return [f"answer.txt: {exc}"]
    if list(df.columns) != ["rank", "gene_target"]:
        return [f"header must be rank<TAB>gene_target, got {list(df.columns)}"]
    problems = []
    if df["rank"].astype(str).tolist() != [str(i) for i in range(1, len(df) + 1)]:
        problems.append("ranks must be 1..N in order")
    if len(df) != 50:
        problems.append(f"exactly 50 rows required, got {len(df)}")
    if df.gene_target.duplicated().any():
        problems.append("duplicate gene_target rows")
    seeds = sorted(set(df.gene_target) & visible)
    if seeds:
        problems.append(f"supplied odd-ranked seeds must not be repeated: {seeds[:5]}")
    bad = [g for g in df.gene_target if g == "Non_target" or g.startswith("Safe_target")]
    if bad:
        problems.append(f"controls are not allowed: {bad[:5]}")
    if universe is not None:
        unknown = [g for g in df.gene_target if g not in universe]
        if unknown:
            problems.append(f"gene_target values not in the dataset: {unknown[:5]}")
    return problems


def depletion_recall_curve(ranking: list[str], heldout: set[str]) -> dict[int, float]:
    return {k: len(set(ranking[:k]) & heldout) / 50 for k in DEPLETION_KS}


# ---------------------------------------------------------------------------------------------
# R2/R3: literature adjudication of report findings
# ---------------------------------------------------------------------------------------------

LIT_FLAGS = ("agree", "inferred", "disagree", "no_literature")
PAPER_ARM_VIEWS = {"Unshuffled": "full", "Within-screen shuffled": "shuffled_within",
                   "Out-of-screen shuffled": "shuffled_out"}
# Finding types the paper's shuffle grader excluded from adjudication.
LIT_EXCLUDED_TYPES = {"buffered_response", "negative_result", "therapeutic_direction_warning"}


def derive_flag(source_relation: str | None, dataset_informativity: str | None) -> str | None:
    """Flag from the grader's relation vocabulary (exactly reproduces all 2,610 shipped shuffle-grader rows)."""
    if source_relation in ("direct_same", "complete_chain_same"):
        return "agree"
    if source_relation in ("direct_opposite", "complete_chain_opposite"):
        return "disagree" if dataset_informativity == "informative" else "inferred"
    if source_relation == "specific_incomplete":
        return "inferred"
    if source_relation == "no_specific_bridge":
        return "no_literature"
    return None


def _json_list(v) -> list:
    import json

    if isinstance(v, list):
        return v
    if v is None or (isinstance(v, float) and math.isnan(v)) or v == "":
        return []
    return json.loads(v)


def paper_grader_items(df: pd.DataFrame) -> list[dict]:
    """Adjudication inputs for rows of the paper's ``final_classified_findings.csv`` (blind: no arm, no flags)."""
    import json

    out = []
    for r in df.itertuples():
        sp = r.signal_profile_json
        out.append({"item_id": r.candidate_id, "gene_target": r.report_gene_target, "finding_type": r.finding_type,
                    "summary": r.summary, "consequence": "" if pd.isna(r.consequence) else r.consequence,
                    "literature_claim": "" if pd.isna(r.literature_claim) else r.literature_claim,
                    "cell_types": _json_list(r.cell_types_json), "comparators": _json_list(r.comparators_json),
                    "signal_profile": json.loads(sp) if isinstance(sp, str) and sp else {}})
    return out


def findings_items(rows: list[dict], signal_profiles: dict[str, dict] | None = None) -> list[dict]:
    """Adjudication inputs from our findings ledger rows (``unit_id``, ``finding_id``, ...)."""
    out = []
    for f in rows:
        if f.get("finding_type") in LIT_EXCLUDED_TYPES:
            continue
        out.append({"item_id": f"{f['unit_id']}:{f['finding_id']}", "gene_target": f["unit_id"],
                    "finding_type": f.get("finding_type"), "summary": f.get("summary") or "",
                    "consequence": f.get("why_it_matters") or "",
                    "literature_claim": f.get("literature_claim") or "",
                    "cell_types": f.get("cell_types") or [], "comparators": f.get("comparators") or [],
                    "signal_profile": (signal_profiles or {}).get(f["unit_id"], {})})
    return out


_PAIR_FLAGS = {"agree", "disagree", "inferred", "noliterature"}


def check_target_pairs(rows: list[dict], pairs: list[list[str]], allow_missing: bool = False) -> list[str]:
    """R4 single-agent deliverable: at most one row per eligible (gene_target, cell_type) pair, valid flag; with
    ``allow_missing`` unreviewed pairs may be omitted (the single agent's coverage is then part of the result)."""
    from collections import Counter

    problems, seen = [], Counter()
    for r in rows:
        pair = (r.get("gene_target"), r.get("cell_type"))
        seen[pair] += 1
        if re.sub(r"[^a-z]+", "", str(r.get("flag")).lower()) not in _PAIR_FLAGS:
            problems.append(f"{pair}: flag must be one of Agree, Disagree, Inferred, No Literature")
    want = {tuple(p) for p in pairs}
    missing, extra = sorted(want - set(seen)), sorted(set(seen) - want)
    dup = sorted(p for p, n in seen.items() if n > 1)
    if allow_missing:
        missing = []
    if missing or extra or dup:
        problems.append(f"q3_cell_type_specificity.jsonl must have exactly one row per eligible pair: "
                        f"{len(missing)} missing (e.g. {missing[:5]}), {len(extra)} not eligible (e.g. {extra[:5]}), "
                        f"{len(dup)} duplicated (e.g. {dup[:5]})")
    return problems


def flag_distribution(flags: list[str | None]) -> dict:
    n = len(flags)
    return {"n": n, **{f: (sum(1 for x in flags if x == f) / n if n else None) for f in LIT_FLAGS}}


def score_literature_flag(records: list[dict], context: dict) -> dict:
    """Arm-level flag distributions (all findings and the load-bearing primary layer) and, when ``truth`` names
    the paper's grader table, item-level agreement with the paper's grader."""
    arms = context.get("arms", {})
    rows = [{"item_id": r["item_id"], "arm": arms.get(r["item_id"], "all"), "admissibility": r["admissibility"],
             "flag": derive_flag(r["source_relation"], r["dataset_informativity"])} for r in records]
    df = pd.DataFrame(rows)
    origin = context.get("origin", {})
    out = {"by_arm": {}, "by_arm_primary": {},
           "items": [{**r, **origin.get(r["item_id"], {}), "admissibility": rec["admissibility"],
                      "source_relation": rec["source_relation"], "dataset_informativity": rec["dataset_informativity"]}
                     for r, rec in zip(rows, records, strict=True)]}
    for arm, g in df.groupby("arm"):
        out["by_arm"][arm] = flag_distribution(g.flag.tolist())
        out["by_arm_primary"][arm] = flag_distribution(g[g.admissibility == "load_bearing"].flag.tolist())
    if context.get("truth"):
        from app.config import REFERENCE_REPO

        t = pd.read_csv(REFERENCE_REPO / context["truth"]).set_index("candidate_id")
        m = df.join(t[["flag", "admissibility", "valid_for_primary"]], on="item_id", rsuffix="_paper", how="inner")
        m = m[m.flag_paper.notna()]
        out["vs_paper"] = {
            "n": len(m),
            "flag_match": float((m.flag == m.flag_paper).mean()) if len(m) else None,
            "admissibility_match": float((m.admissibility == m.admissibility_paper).mean()) if len(m) else None,
            "flag_confusion": pd.crosstab(m.flag_paper, m.flag.fillna("none")).to_dict(),
            "paper_by_arm_primary": {a: flag_distribution(g[g.valid_for_primary].flag_paper.tolist())
                                     for a, g in m.groupby("arm")},
            "flag_match_by_arm": {a: float((g.flag == g.flag_paper).mean()) for a, g in m.groupby("arm")},
        }
    return out


# ---------------------------------------------------------------------------------------------
# Verification: numeric claims in evidence rows (deterministic stat re-check)
# ---------------------------------------------------------------------------------------------

_CLAIM = re.compile(
    r"\b(?P<gene>[A-Z][a-z][A-Za-z0-9]*|[A-Z][0-9][A-Za-z0-9]*)\s+(?P<kw>(?:log2?FC|lfc)\s*[=:]?\s*)?"
    r"(?P<lfc>[+\-−]\d+\.\d+)"
    r"(?:\s*[,(]?\s*(?:FDR|padj|q)\s*[=:]?\s*(?P<fdr>\d+(?:\.\d+)?(?:e-?\d+)?))?")
_GROUP_PREFIX = re.compile(r"^\s*\d{3}(?:\s*:|\s+[A-Z])")  # "151: ..." / "151 TH ..." (not "129 pert vs")


def extract_numeric_claims(row: dict, screen_units: set[str] | frozenset = frozenset()) -> list[dict]:
    """(gene, logFC[, FDR]) claims from one evidence row that names exactly one cell type.

    Only clauses written as ``Gene ±x.xx FDR y`` or ``Gene logFC ±x.xx`` are taken (a bare ``Gene ±x.xx`` is
    too ambiguous); clauses that start with a cell-group prefix or mention another perturbation's data are skipped.
    """
    ct = row.get("cell_type")
    if isinstance(ct, list):  # some agents write a one-element list
        ct = ct[0] if len(ct) == 1 else None
    if not isinstance(ct, str) or not ct or ";" in ct:
        return []
    out = []
    own_code = ct.split()[0]
    for clause in re.split(r"[;\n]", row.get("statistics") or ""):
        if _GROUP_PREFIX.match(clause) or re.search(r"\b(target|perturbation|knockout|KO)\b", clause, re.I):
            continue
        # "...; 145: Ddx46 -1.14" — text after another group's inline prefix belongs to that group.
        inline = re.search(r"\b(\d{3})\s*:", clause)
        if inline and inline.group(1) != own_code:
            clause = clause[:inline.start()]
        for m in _CLAIM.finditer(clause):
            if not (m.group("kw") or m.group("fdr")):
                continue
            if m.group("gene") in screen_units and m.group("gene") != row["unit_id"]:
                continue  # "Setdb1 +1.34" may be another perturbation's value, not a measured gene
            prev = re.findall(r"[A-Za-z][A-Za-z0-9]*", clause[:m.start()])
            if prev and prev[-1] in screen_units and prev[-1] != row["unit_id"]:
                continue  # "Kmt2d Atp2a1 -1.52": the value is the Kmt2d perturbation's
            out.append({"unit_id": row["unit_id"], "evidence_id": row["evidence_id"], "cell_type": ct,
                        "gene": m.group("gene"), "lfc": float(m.group("lfc").replace("−", "-")),
                        "lfc_decimals": len(m.group("lfc").split(".")[1]),
                        "fdr": float(m.group("fdr")) if m.group("fdr") else None})
    return out


def check_numeric_claim(claim: dict, actual: dict | None) -> str:
    """``actual``: {"lfc", "padj"} for (unit, cell type, gene) or None. Returns match|mismatch|not_found."""
    if actual is None:
        return "not_found"
    tol = 0.6 * 10 ** -claim["lfc_decimals"] + 1e-9
    ok = abs(actual["lfc"] - claim["lfc"]) <= tol
    if ok and claim["fdr"] is not None and actual["padj"] is not None:
        rep, act = max(claim["fdr"], 1e-300), max(actual["padj"], 1e-300)
        ok = abs(math.log10(rep) - math.log10(act)) <= 1.0 or (rep >= 0.05 and act >= 0.05)
    return "match" if ok else "mismatch"
