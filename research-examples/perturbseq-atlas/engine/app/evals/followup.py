"""Phase 4 adaptive follow-up waves (Group E) and their equal-cost single-pass control (Group D+).

One iteration: pick seeds (high so-what, verification-passing results with an open question) -> planner agents
propose one bounded follow-up unit per seed -> select by priority with one brief per unit and an exploratory
share -> run the follow-up wave -> gate it on the same deterministic checks as the main wave. A wave that fails
its gate is rolled back (its findings never join the pool). The loop stops on budget, wave count, low yield or
repeated gate failures. Everything here is pure policy; the driver supplies the launches.
"""

from __future__ import annotations

import random
from dataclasses import dataclass

SCORE_FIELDS = ("information_gain", "evidence_gap", "novelty", "impact")


@dataclass(frozen=True)
class LoopPolicy:
    budget_usd: float  # planner + follow-up waves, all iterations
    wave_units: int = 40
    max_waves: int = 3
    explore_frac: float = 0.2
    min_yield_per_usd: float = 0.5  # new pool-grade items per USD below which the loop stops
    numeric_min: float = 0.90
    citation_resolved_min: float = 0.95
    max_gate_failures: int = 2


def open_question(item: dict, lit_flag: str | None) -> str | None:
    """Why a result is worth a follow-up, or None. Claims: not yet high confidence. Findings: no literature
    agreement (the dataset is the only support), rated novel but not adjudicated, or carried by one cell type."""
    if "claim_id" in item:
        conf = item.get("confidence")
        return None if conf == "high" else f"claim at {conf or 'unstated'} confidence"
    if lit_flag in ("no_literature", "inferred", "No Literature", "Inferred"):
        return f"literature flag {lit_flag}: support rests on this dataset alone"
    if lit_flag is None and item.get("lit_novelty") == "novel":
        return "the unit agent rates it novel; not adjudicated against the literature"
    if len(set(item.get("cell_types") or [])) == 1:
        return "carried by a single cell type"
    return None


def seed_items(candidates: dict[str, dict], grades: dict[str, dict], eligible: set[str], lit_flags: dict[str, str],
               n: int, exclude: set[str] = frozenset(), min_interest: float = 0.0) -> list[dict]:
    """Top-``n`` eligible results by so-what interest that have an open question (deterministic order)."""
    keys = sorted((k for k in eligible if k in grades and k in candidates and k not in exclude
                   and grades[k]["interest"] >= min_interest),
                  key=lambda k: (-grades[k]["interest"], -grades[k].get("rung", 0), k))
    out = []
    for k in keys:
        q = open_question(candidates[k], lit_flags.get(k))
        if q:
            out.append({"item_id": k, "open_question": q, "so_what": grades[k]})
        if len(out) == n:
            break
    return out


def priority(p: dict) -> float:
    return sum(p[f] for f in SCORE_FIELDS) + 0.5 * p["cost"]


def select_followups(proposals: list[dict], k: int, explore_frac: float, seed: int, universe: set[str],
                     exclude_units: set[str] = frozenset()) -> list[dict]:
    """At most one brief per unit (its highest-priority proposal); ``1 - explore_frac`` of the wave by priority,
    the rest drawn uniformly (seeded) from the remaining proposals so low-scored directions still get tried."""
    best: dict[str, dict] = {}
    for p in proposals:
        if p.get("action") != "follow_up" or p.get("unit_id") not in universe or p["unit_id"] in exclude_units:
            continue
        cur = best.get(p["unit_id"])
        if cur is None or (priority(p), p["item_id"]) > (priority(cur), cur["item_id"]):
            best[p["unit_id"]] = p
    ranked = sorted(best.values(), key=lambda p: (-priority(p), p["item_id"]))
    n_exploit = min(len(ranked), k - round(k * explore_frac))
    chosen = [{**p, "selected_by": "priority"} for p in ranked[:n_exploit]]
    rest = ranked[n_exploit:]
    rng = random.Random(seed)
    chosen += [{**p, "selected_by": "explore"} for p in rng.sample(rest, min(len(rest), k - n_exploit))]
    return chosen


def gate(numeric: dict, citations: dict, leaks: int, policy: LoopPolicy) -> list[str]:
    """Reasons to roll a wave back (empty list: accept)."""
    reasons = []
    if numeric.get("match_rate") is not None and numeric["match_rate"] < policy.numeric_min:
        reasons.append(f"numeric match {numeric['match_rate']:.3f} < {policy.numeric_min}")
    if citations.get("resolved_rate") is not None and citations["resolved_rate"] < policy.citation_resolved_min:
        reasons.append(f"citations resolved {citations['resolved_rate']:.3f} < {policy.citation_resolved_min}")
    if leaks:
        reasons.append(f"{leaks} leaked transcripts")
    return reasons


def wave_yield(new_grades: dict[str, dict], passing: set[str], threshold: float, cost_usd: float) -> float:
    """Verification-passing new items at or above the pool's bar (e.g. D's 100th-ranked interest), per USD."""
    hits = sum(1 for k, g in new_grades.items() if k in passing and g["interest"] >= threshold)
    return hits / cost_usd if cost_usd > 0 else 0.0


def stop_reason(history: list[dict], spent_usd: float, next_wave_usd: float, policy: LoopPolicy) -> str | None:
    """``history``: one record per finished iteration ``{"accepted": bool, "yield_per_usd": float | None}``."""
    if len(history) >= policy.max_waves:
        return "max_waves"
    if spent_usd + next_wave_usd > policy.budget_usd:
        return "budget"
    fails = 0
    for h in reversed(history):
        if h["accepted"]:
            break
        fails += 1
    if fails >= policy.max_gate_failures:
        return "gate_failures"
    last = next((h for h in reversed(history) if h["accepted"]), None)
    if last is not None and last["yield_per_usd"] is not None and last["yield_per_usd"] < policy.min_yield_per_usd:
        return "low_yield"
    return None
