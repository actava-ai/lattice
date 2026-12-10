"""Pack scorers: deterministic re-check of numeric claims in evidence rows (human gene symbols).

Same contract as the reference pack's ``extract_numeric_claims`` / ``check_numeric_claim``; only the gene
pattern (upper-case human symbols such as ``DUSP6``, ``HLA-B``) and the context handling differ.
"""

from __future__ import annotations

import math
import re

_CLAIM = re.compile(
    r"\b(?P<gene>[A-Z][A-Z0-9]*(?:-[A-Z0-9]+)?)\s+(?P<kw>(?:log2?FC|lfc)\s*[=:]?\s*)?"
    r"(?P<lfc>[+\-−]\d+\.\d+)"
    r"(?:\s*[,(]?\s*(?:FDR|padj|q)\s*[=:]?\s*(?P<fdr>\d+(?:\.\d+)?(?:e-?\d+)?))?")
_NOT_GENES = {"FDR", "LFC", "LOGFC", "LOG2FC", "DE", "DEG", "DEGS", "NTC", "UM", "Z", "SE", "P", "Q"}


def extract_numeric_claims(row: dict, screen_units: set[str] | frozenset = frozenset()) -> list[dict]:
    """(gene, logFC[, FDR]) claims from one evidence row that names exactly one context.

    Only clauses written as ``GENE ±x.xx FDR y`` or ``GENE logFC ±x.xx`` are taken; clauses about another
    perturbation's data (a screen unit named right before the value) are skipped.
    """
    ct = row.get("cell_type")
    if isinstance(ct, list):
        ct = ct[0] if len(ct) == 1 else None
    if not isinstance(ct, str) or not ct or ";" in ct:
        return []
    out = []
    for clause in re.split(r"[;\n]", row.get("statistics") or ""):
        if re.search(r"\b(perturbation|knockdown of|compound C\d{3})\b", clause, re.I):
            continue
        for m in _CLAIM.finditer(clause):
            gene = m.group("gene")
            if not (m.group("kw") or m.group("fdr")) or gene in _NOT_GENES:
                continue
            if gene in screen_units and gene != row["unit_id"]:
                continue
            prev = re.findall(r"[A-Za-z][A-Za-z0-9_.-]*", clause[:m.start()])
            if prev and prev[-1] in screen_units and prev[-1] != row["unit_id"]:
                continue
            out.append({"unit_id": row["unit_id"], "evidence_id": row["evidence_id"], "cell_type": ct,
                        "gene": gene, "lfc": float(m.group("lfc").replace("−", "-")),
                        "lfc_decimals": len(m.group("lfc").split(".")[1]),
                        "fdr": float(m.group("fdr")) if m.group("fdr") else None})
    return out


def check_numeric_claim(claim: dict, actual: dict | None) -> str:
    """``actual``: {"lfc", "padj"} for (unit, context, gene) or None. Returns match|mismatch|not_found."""
    if actual is None:
        return "not_found"
    tol = 0.6 * 10 ** -claim["lfc_decimals"] + 1e-9
    ok = abs(actual["lfc"] - claim["lfc"]) <= tol
    if ok and claim["fdr"] is not None and actual["padj"] is not None:
        rep, act = max(claim["fdr"], 1e-300), max(actual["padj"], 1e-300)
        ok = abs(math.log10(rep) - math.log10(act)) <= 1.0 or (rep >= 0.05 and act >= 0.05)
    return "match" if ok else "mismatch"
