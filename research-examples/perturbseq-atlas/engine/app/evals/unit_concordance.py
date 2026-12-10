"""Per-unit concordance between our unit reports and the reference paper's reports for the same unit.

This is a fidelity signal for the pilot (same prompt, different model/runtime), not a correctness score:
it measures whether agents reach the same comparators, genes, and kinds of findings.
"""

from __future__ import annotations

from collections import Counter

from app.corpus.extract import extract_sections
from app.packs import Pack


def _ledger_view(unit: str, report: str, pack: Pack) -> dict:
    ex = extract_sections(unit, report, [s.heading for s in pack.sections])
    rows = {s.ledger: ex.sections[s.heading] for s in pack.sections}
    findings = rows["findings"] + rows.get("null_findings", [])

    def collect(field: str) -> set[str]:
        out = set()
        for f in findings:
            for v in f.get(field) or []:
                out.add(str(v).strip())
        return out

    return {
        "n_findings": len(rows["findings"]),
        "n_null_findings": len(rows.get("null_findings", [])),
        "n_evidence": len(rows["evidence"]),
        "n_references": len(rows["references"]),
        "comparators": collect("comparators") - {unit},
        "genes": collect("genes"),
        "contexts": collect("cell_types"),
        "finding_types": Counter(f.get("finding_type") for f in rows["findings"]),
        "lit_direction": Counter(f.get("lit_direction") for f in findings),
    }


def jaccard(a: set, b: set) -> float | None:
    return len(a & b) / len(a | b) if a | b else None


def overlap_of_reference(ours: set, ref: set) -> float | None:
    """Fraction of the reference set that we also named (recall-like)."""
    return len(ours & ref) / len(ref) if ref else None


def compare_unit(unit: str, ours: str, reference: str, pack: Pack) -> dict:
    o, r = _ledger_view(unit, ours, pack), _ledger_view(unit, reference, pack)
    return {
        "unit": unit,
        "ours": {k: o[k] for k in ("n_findings", "n_null_findings", "n_evidence", "n_references")},
        "paper": {k: r[k] for k in ("n_findings", "n_null_findings", "n_evidence", "n_references")},
        "comparator_recall": overlap_of_reference(o["comparators"], r["comparators"]),
        "comparator_jaccard": jaccard(o["comparators"], r["comparators"]),
        "gene_recall": overlap_of_reference(o["genes"], r["genes"]),
        "context_jaccard": jaccard(o["contexts"], r["contexts"]),
        "shared_comparators": sorted(o["comparators"] & r["comparators"])[:15],
        "paper_only_comparators": sorted(r["comparators"] - o["comparators"])[:15],
        "finding_types": {"ours": dict(o["finding_types"]), "paper": dict(r["finding_types"])},
        "lit_direction": {"ours": dict(o["lit_direction"]), "paper": dict(r["lit_direction"])},
    }
