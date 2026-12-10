"""Validate our entity graph against the reference paper's shipped BioKG (nodes.merged.csv, relationships.merged.csv).

Both graphs are reduced to positive support (distinct perturbations implicating a conceptual node with a positive
effect_status), keyed by our normalization so surface forms align. Meta-phenotypes about the assay itself
("buffered transcriptional response", "target transcript depletion", ...) are excluded from the recall metric.
"""

from __future__ import annotations

import csv
from collections import defaultdict
from pathlib import Path

from scipy.stats import spearmanr

from app.synthesis.entities import POSITIVE, canonical, norm_key, positive_support

META = ("buffered", "depletion", "cell type restricted", "sparse", "transcriptional", "null", "self ", "engagement",
        "knockdown", "detect")


def _key(kind: str, name: str) -> str:
    c = canonical({"name": name, "kind": kind.lower(), "effect_status": "affected", "span": ""}, set())
    return c[1] if c else norm_key(name)


def paper_support(biokg: Path) -> dict[str, set[str]]:
    csv.field_size_limit(10**9)
    concept, finding_unit = {}, {}
    for r in csv.DictReader(open(biokg / "nodes.merged.csv")):
        if r["kind"] in ("Pathway", "Complex", "Module", "Phenotype"):
            concept[r["id"]] = _key(r["kind"], r["name"])
        elif r["kind"] == "Finding":
            finding_unit[r["id"]] = r["target_gene"]
    sup: dict[str, set[str]] = defaultdict(set)
    for e in csv.DictReader(open(biokg / "relationships.merged.csv")):
        if e["type"] == "IMPLICATES" and e["effect_status"] in POSITIVE and e["end_id"] in concept \
                and e["start_id"] in finding_unit:
            sup[concept[e["end_id"]]].add(finding_unit[e["start_id"]])
    return sup


def compare(ours_graph: Path, biokg: Path, top: int = 20, min_support: int = 3) -> dict:
    paper = paper_support(biokg)
    ours: dict[str, int] = defaultdict(int)
    names = {}
    for nid, v in positive_support(ours_graph).items():
        k = nid.split(":", 1)[1]
        ours[k] = max(ours[k], v["support"])
        names[k] = v["name"]
    bio = [k for k in sorted(paper, key=lambda k: -len(paper[k])) if not any(m in k for m in META)][:top]
    recovered = [k for k in bio if ours.get(k, 0) >= min_support]
    shared = [k for k in set(paper) & set(ours) if len(paper[k]) >= min_support or ours[k] >= min_support]
    return {"paper_concepts_with_support": len(paper), "our_concepts_with_support": len(ours),
            f"paper_top{top}_biological": [(k, len(paper[k]), ours.get(k, 0)) for k in bio],
            f"recovered_at_support_ge{min_support}": len(recovered),
            "shared_concepts": len(shared),
            "spearman_support_shared": round(float(spearmanr([len(paper[k]) for k in shared],
                                                             [ours[k] for k in shared]).statistic), 3),
            "our_top20": [(names[k], ours[k]) for k in sorted(ours, key=lambda k: -ours[k])[:20]]}
