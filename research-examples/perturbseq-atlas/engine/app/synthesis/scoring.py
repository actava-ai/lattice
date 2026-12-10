"""Deterministic facet scorer and combined priority (plan §Phase 2 step 6).

A pack's ``scoring.yaml`` maps finding fields onto facets in [0, 1] (novelty from ``lit_novelty`` and
``lit_direction``, impact from ``finding_type``, confidence, evidence breadth, convergence across units through
the entity graph) and subtracts a caveat penalty. ``priority`` blends the facet score with the LLM so-what
interest where a grade exists. No model calls.
"""

from __future__ import annotations

import csv
import re
from collections import defaultdict
from pathlib import Path

import yaml

from app.synthesis.entities import POSITIVE


def load_scoring(pack_root: Path) -> dict:
    return yaml.safe_load((pack_root / "scoring.yaml").read_text())


def entity_convergence(graph: Path) -> dict[str, int]:
    """{doc_id: distinct OTHER units that implicate any of the finding's conceptual entities positively}."""
    units_by_entity: dict[str, set[str]] = defaultdict(set)
    entities_by_doc: dict[str, set[str]] = defaultdict(set)
    for e in csv.DictReader(open(graph / "relationships.csv")):
        if e["type"] != "IMPLICATES" or e["end"].startswith("gene:") or e["effect_status"] not in POSITIVE:
            continue
        doc = e["start"].removeprefix("finding:")
        units_by_entity[e["end"]].add(doc.split(":")[0])
        entities_by_doc[doc].add(e["end"])
    return {doc: len(set().union(*(units_by_entity[x] for x in ents)) - {doc.split(":")[0]})
            for doc, ents in entities_by_doc.items()}


def facets(row: dict, cfg: dict, convergence: int = 0) -> dict[str, float]:
    f = cfg["facets"]
    nov = f["novelty"]["map"].get(str(row.get("lit_novelty")), f["novelty"]["map"].get("null", 0.0))
    nov = min(1.0, nov + f["novelty"]["direction_bonus"].get(str(row.get("lit_direction")), 0.0))
    eb = f["evidence_breadth"]
    breadth = 0.5 * min(1.0, len(row.get("evidence_ids") or []) / eb["evidence_saturation"]) + \
        0.5 * min(1.0, len(row.get("cell_types") or []) / eb["context_saturation"])
    return {"novelty": nov,
            "impact": f["impact"]["map"].get(str(row.get("finding_type")), f["impact"]["map"].get("other", 0.4)),
            "confidence": f["confidence"]["map"].get(str(row.get("confidence")), 0.2),
            "evidence_breadth": breadth,
            "convergence": min(1.0, convergence / f["convergence"]["saturation"])}


def caveat_penalty(row: dict, cfg: dict) -> float:
    c = cfg["caveat_penalty"]
    text = " ".join(str(row.get(k) or "") for k in ("main_caveats", "summary")).lower()
    hits = sum(1 for p in c["patterns"] if re.search(p, text))
    return min(c["max"], hits * c["per_hit"])


def score_findings(rows: list[dict], cfg: dict, convergence: dict[str, int] | None = None,
                   interest: dict[str, float] | None = None) -> dict[str, dict]:
    out = {}
    w, pw = cfg["weights"], cfg["priority"]["facet_weight"]
    for r in rows:
        doc = f"{r['unit_id']}:{r['finding_id']}"
        fs = facets(r, cfg, (convergence or {}).get(doc, 0))
        pen = caveat_penalty(r, cfg)
        score = max(0.0, sum(w[k] * v for k, v in fs.items()) - pen)
        grade = (interest or {}).get(doc)
        out[doc] = {"facets": fs, "caveat_penalty": pen, "facet_score": round(score, 4),
                    "priority": round(score if grade is None else pw * score + (1 - pw) * grade, 4)}
    return out
