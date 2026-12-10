"""Matched-budget group comparison (plan section 10.2): A monolithic, B per-unit, C + synthesis, D + verification.

Every group contributes its top-30 items. All items go through the same deterministic renderer into the survey's
story fields, so presentation cannot favour a group, and are scored by the survey-calibrated judge. Ranking inside
B/C/D uses the so-what grade (a different model and prompt from the evaluating judge).
"""

from __future__ import annotations

import json
import re
from pathlib import Path

TOP_K = 30


def _first_sentence(text: str, max_words: int = 25) -> str:
    s = re.split(r"(?<=[.!?])\s", (text or "").strip(), maxsplit=1)[0]
    words = s.split()
    return " ".join(words[:max_words]) + ("…" if len(words) > max_words else "")


def _ledger(release: Path, name: str) -> list[dict]:
    p = release / f"ledgers/{name}.jsonl"
    return [json.loads(x) for x in p.read_text().splitlines() if x.strip()] if p.exists() else []


def _evidence_text(f: dict, evidence: dict) -> str:
    rows = [evidence.get((f["unit_id"], e)) for e in f.get("evidence_ids") or []]
    return " | ".join(f"[{r.get('cell_type') or 'multi'}] {r.get('statistics')}" for r in rows if r)[:1500]


def render_finding(f: dict, evidence: dict) -> dict:
    caveats = "; ".join(f.get("main_caveats") or []) if isinstance(f.get("main_caveats"), list) \
        else str(f.get("main_caveats") or "")
    return {"finding_title": _first_sentence(f.get("summary")), "core_idea": f.get("summary") or "",
            "significance": f.get("why_it_matters") or "", "prior_expectation": f.get("literature_claim") or "",
            "support_and_caveats": f"{_evidence_text(f, evidence)} Caveats: {caveats}".strip()}


def render_claim(c: dict, contributions: list[dict], findings: dict, evidence: dict) -> dict:
    parts, lits = [], []
    for x in contributions:
        f = findings.get(x["finding_doc_id"], {})
        parts.append(f"{x['role']} {x['finding_doc_id']}: {f.get('summary', '')} Evidence: "
                     f"{_evidence_text(f, evidence)[:400]}" if f else f"{x['role']} {x['finding_doc_id']}")
        if x["role"] == "ANCHORS" and f.get("literature_claim"):
            lits.append(f["literature_claim"])
    return {"finding_title": _first_sentence(c["statement"]),
            "core_idea": f"{c['statement']} {c['higher_order_basis']}",
            "significance": f"Scope: {c['scope']}", "prior_expectation": " ".join(lits)[:1500],
            "support_and_caveats": " || ".join(parts)[:2500]}


def render_group_a(item: dict) -> dict:
    return {"finding_title": _first_sentence(item["summary"]), "core_idea": item["summary"],
            "significance": item["why_it_matters"], "prior_expectation": item.get("literature_claim") or "",
            "support_and_caveats": f"{item['evidence']} Caveats: {'; '.join(item.get('main_caveats') or [])}"}


def finding_candidates(release: Path, exclude_controls: bool = True) -> tuple[dict[str, dict], dict, dict]:
    """``{doc_id: finding}``, evidence index, and the raw findings index (biological findings only)."""
    findings = {f"{f['unit_id']}:{f['finding_id']}": f for f in _ledger(release, "findings")
                if not (exclude_controls and f["unit_id"].startswith("Safe_target"))}
    evidence = {(e["unit_id"], e["evidence_id"]): e for e in _ledger(release, "evidence")}
    return findings, evidence, findings


def pool_candidates(release: Path, prefix: str, numeric: dict | None, citations: dict | None
                    ) -> tuple[dict[str, dict], dict, set[str]]:
    """Findings of an additional release (e.g. a follow-up wave) under ``<prefix>/<unit>`` ids, its evidence index,
    and the doc ids passing that release's own numeric and citation checks."""
    findings, evidence, _ = finding_candidates(release)
    bad = verification_failures(numeric, None, citations)
    ok = {d for d, f in findings.items() if not finding_fails(f, bad)}
    ns = lambda u: f"{prefix}/{u}"  # noqa: E731
    out = {f"{ns(f['unit_id'])}:{f['finding_id']}": {**f, "unit_id": ns(f["unit_id"])} for f in findings.values()}
    ev = {(ns(u), e): {**r, "unit_id": ns(u)} for (u, e), r in evidence.items()}
    return out, ev, {f"{prefix}/{d}" for d in ok}


def claim_candidates(claims_release: Path) -> tuple[dict[str, dict], dict[str, list[dict]]]:
    claims = {c["claim_id"]: c for c in (json.loads(x) for x in
                                         (claims_release / "claims/claims.jsonl").read_text().splitlines())}
    contrib: dict[str, list[dict]] = {}
    for x in (json.loads(x) for x in (claims_release / "claims/contributions.jsonl").read_text().splitlines()):
        contrib.setdefault(x["claim_id"], []).append(x)
    return claims, contrib


def top_k(grades: dict[str, dict], allowed: set[str], k: int = TOP_K) -> list[str]:
    """Rank by so-what interest, then rung, then id (deterministic)."""
    keys = [x for x in grades if x in allowed]
    return sorted(keys, key=lambda x: (-grades[x]["interest"], -grades[x]["rung"], x))[:k]


def verification_failures(numeric: dict | None, adjudication: dict[str, dict] | None,
                          citations: dict | None) -> dict[str, list[str]]:
    """doc_id -> reasons a finding fails verification (Group D filter).

    numeric: verify_numeric_claims output (mismatch rows); adjudication: {doc_id: answer record};
    citations: verify_release_citations output.
    """
    bad: dict[str, list[str]] = {}
    for unit, ev in (numeric or {}).get("mismatch_keys", []):
        bad.setdefault(f"{unit}:{ev}", []).append("numeric_mismatch")
    for doc, rec in (adjudication or {}).items():
        if rec.get("admissibility") in ("over_eager", "uninterpretable_or_underpowered"):
            bad.setdefault(doc, []).append(f"admissibility:{rec['admissibility']}")
        if rec.get("source_relation") in ("direct_opposite", "complete_chain_opposite") and \
                rec.get("dataset_informativity") == "informative":
            bad.setdefault(doc, []).append("literature_disagree")
    for r in (citations or {}).get("rows", []):
        if r["status"] in ("unresolved", "mismatch"):
            bad.setdefault(f"{r['unit_id']}:{r['ref_id']}", []).append(f"citation_{r['status']}")
    return bad


def finding_fails(f: dict, bad: dict[str, list[str]]) -> list[str]:
    doc = f"{f['unit_id']}:{f['finding_id']}"
    out = list(bad.get(doc, []))
    for e in f.get("evidence_ids") or []:
        out += bad.get(f"{f['unit_id']}:{e}", [])
    for r in f.get("ref_ids") or []:
        out += bad.get(f"{f['unit_id']}:{r}", [])
    return out
