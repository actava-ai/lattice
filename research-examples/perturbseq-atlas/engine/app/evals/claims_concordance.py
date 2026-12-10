"""Concordance of our claims with the reference paper's claims on the same unit set.

The paper's claim layer covers 1,773 training units; on a subset we can only ask: for paper claims whose target
genes we also analysed, did we produce a claim linking at least two of the same genes? This is a recall-like
fidelity signal (different model, prompts and corpus size), not a correctness score.
"""

from __future__ import annotations

import json
from itertools import combinations
from pathlib import Path

from app.config import REFERENCE_REPO

PAPER_CLAIMS = REFERENCE_REPO / "src/distributed_agents/corpus/releases/shi_holdout/artifacts/claims/claims.jsonl"


def claim_pairs(claims: list[dict]) -> set[tuple[str, str]]:
    return {p for c in claims for p in combinations(sorted(set(c["target_genes"])), 2)}


def concordance(ours: list[dict], units: set[str], paper_path: Path = PAPER_CLAIMS) -> dict:
    paper = [json.loads(x) for x in paper_path.read_text().splitlines()]
    eligible = [c for c in paper if len(set(c["target_genes"]) & units) >= 2]
    our_pairs = claim_pairs(ours)
    hit = [c for c in eligible
           if any(p in our_pairs for p in combinations(sorted(set(c["target_genes"]) & units), 2))]
    paper_pairs = {p for c in eligible for p in combinations(sorted(set(c["target_genes"]) & units), 2)}
    return {"paper_claims_eligible": len(eligible), "paper_claims_recovered": len(hit),
            "recall": round(len(hit) / len(eligible), 3) if eligible else None,
            "our_claims": len(ours), "our_pairs": len(our_pairs),
            "pair_precision_vs_paper": round(len(our_pairs & paper_pairs) / len(our_pairs), 3) if our_pairs else None,
            "recovered_examples": [c["statement"][:200] for c in hit[:5]]}
