"""Projection of extracted sections onto the reference paper's legacy ledger CSVs.

Used for golden-file tests: running this on the shipped ``reports.jsonl`` must
reproduce the shipped ``findings.csv`` / ``evidence.csv`` / ``references.csv``.
"""

from __future__ import annotations

import csv
import io
from collections.abc import Iterable

from app.corpus.extract import ExtractedReport

SECTIONS = {
    "evidence": "Evidence",
    "references": "References",
    "findings": "Biological Findings",
}

COLUMNS = {
    "findings": [
        "target_gene", "finding_id", "finding_type", "direction", "confidence", "literature_status",
        "summary", "why_it_matters", "genes", "n_genes", "comparators", "cell_types", "n_cell_types",
        "evidence_ids", "ref_ids", "main_caveats",
    ],
    "evidence": [
        "target_gene", "evidence_id", "evidence_slug", "cell_type", "genes", "n_genes", "has_genes",
        "has_cell_type", "statistics", "description",
    ],
    "references": [
        "target_gene", "ref_id", "ref_slug", "source", "source_type", "citation", "url", "description",
    ],
}


def _as_list(value) -> list[str]:
    if value is None:
        return []
    if isinstance(value, list):
        return [str(v) for v in value if v is not None and str(v) != ""]
    return [str(value)] if str(value) != "" else []


def _scalar(value) -> str:
    if value is None:
        return ""
    if isinstance(value, list):
        return "|".join(_as_list(value))
    return str(value)


def project_row(ledger: str, unit_id: str, row: dict) -> dict:
    if ledger == "findings":
        genes, comps, cells = _as_list(row.get("genes")), _as_list(row.get("comparators")), _as_list(
            row.get("cell_types")
        )
        return {
            "target_gene": unit_id,
            "finding_id": _scalar(row.get("finding_id")),
            "finding_type": _scalar(row.get("finding_type")),
            "direction": _scalar(row.get("direction")),
            "confidence": _scalar(row.get("confidence")),
            "literature_status": _scalar(row.get("literature_status")),
            "summary": _scalar(row.get("summary")),
            "why_it_matters": _scalar(row.get("why_it_matters")),
            "genes": "|".join(genes),
            "n_genes": str(len(genes)),
            "comparators": "|".join(comps),
            "cell_types": "|".join(cells),
            "n_cell_types": str(len(cells)),
            "evidence_ids": "|".join(_as_list(row.get("evidence_ids"))),
            "ref_ids": "|".join(_as_list(row.get("ref_ids"))),
            "main_caveats": _scalar(row.get("main_caveats")),
        }
    if ledger == "evidence":
        genes = _as_list(row.get("genes"))
        cell = _scalar(row.get("cell_type"))
        return {
            "target_gene": unit_id,
            "evidence_id": _scalar(row.get("evidence_id")),
            "evidence_slug": _scalar(row.get("evidence_slug")),
            "cell_type": cell,
            "genes": "|".join(genes),
            "n_genes": str(len(genes)),
            "has_genes": "1" if genes else "0",
            "has_cell_type": "1" if cell else "0",
            "statistics": _scalar(row.get("statistics")),
            "description": _scalar(row.get("description")),
        }
    if ledger == "references":
        return {"target_gene": unit_id, **{c: _scalar(row.get(c)) for c in COLUMNS["references"][1:]}}
    raise ValueError(ledger)


def write_csv(ledger: str, reports: Iterable[ExtractedReport]) -> bytes:
    buf = io.StringIO(newline="")
    writer = csv.DictWriter(buf, fieldnames=COLUMNS[ledger], lineterminator="\r\n")
    writer.writeheader()
    for rep in reports:
        for row in rep.sections.get(SECTIONS[ledger], []):
            writer.writerow(project_row(ledger, rep.unit_id, row))
    return buf.getvalue().encode("utf-8")
