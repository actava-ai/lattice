"""Claim synthesis: neighborhood -> proposals -> consolidated claims, with engine-enforced invariants.

Agents propose claims per neighborhood and consolidate overlapping proposals per component; everything else
is deterministic here: item building, proposal ids, components, invariant checks (used both inside the agent's
repair loop and at finalization), dispositions for every proposal and every finding, and build counts.

Invariants (same as the reference paper's claim build): every claim cites >= 2 distinct findings from >= 2
units and has >= 1 ANCHORS contribution; every proposal and every finding gets a disposition.
"""

from __future__ import annotations

import hashlib
import json
import re
from collections import Counter, defaultdict

ROLES = ("ANCHORS", "SUPPORTS", "QUALIFIES", "CONTRASTS")
FINDING_FIELDS = ("finding_type", "summary", "why_it_matters", "cell_types", "genes", "comparators", "direction",
                  "confidence", "literature_claim", "lit_direction", "lit_novelty", "main_caveats")


def _h(*parts: str, n: int = 20) -> str:
    return hashlib.sha256("|".join(parts).encode()).hexdigest()[:n]


def doc_unit(doc: str) -> str:
    return doc.rsplit(":", 1)[0]


_TOKEN = re.compile(r"\b[A-Z][A-Za-z0-9]*\b")
# "Tsc1 and Tsc2 knockdowns", "Dctn1/Marchf6 loss", "loss of Setdb1 or Ehmt1": names used as perturbations
_GENE_LIST = r"[A-Z][A-Za-z0-9]*(?:(?:\s*,\s*|\s+and\s+|\s+or\s+|\s*/\s*)[A-Z][A-Za-z0-9]*)*"
_PERT_WORDS = r"(?:knock(?:down|out)s?|KOs?|loss|perturbations?|deletions?|disruptions?|-null|null)"
_PERT_AFTER = re.compile(rf"({_GENE_LIST})(?:-|\s+)(?:{_PERT_WORDS})\b")
_PERT_BEFORE = re.compile(rf"\b(?:loss|knock(?:down|out)|perturbation|deletion)s?\s+of\s+({_GENE_LIST})")


def unsupported_perturbations(claim: dict, findings: dict[str, dict], screen_units: set[str]) -> list[str]:
    """Screen perturbations named in the claim text that are neither contributing units nor comparators named in
    the contributing findings (e.g. a "Tsc1 and Tsc2 converge" claim resting only on Insr and Tsc1 findings)."""
    docs = [c["finding_doc_id"] for c in claim.get("contributions", [])]
    allowed = {doc_unit(d) for d in docs}
    for d in docs:
        f = findings.get(d) or {}
        allowed |= set(f.get("comparators") or []) | set(f.get("genes") or [])
    text = f"{claim.get('statement', '')} {claim.get('higher_order_basis', '')}"
    named = {t for m in (*_PERT_AFTER.finditer(text), *_PERT_BEFORE.finditer(text)) for t in _TOKEN.findall(m.group(1))}
    return sorted(t for t in named if t in screen_units and t not in allowed)


def claim_problems(claim: dict, allowed_docs: set[str], where: str, findings: dict[str, dict] | None = None,
                   screen_units: set[str] | None = None) -> list[str]:
    docs = [c["finding_doc_id"] for c in claim.get("contributions", [])]
    out = []
    if findings is not None and screen_units:
        extra = unsupported_perturbations(claim, findings, screen_units)
        if extra:
            out.append(f"{where}: names perturbation(s) {extra} that no contributing finding is about or compares "
                       f"against; cite such a finding or remove them from the statement")
    unknown = sorted(set(docs) - allowed_docs)
    if unknown:
        out.append(f"{where}: cites findings not in this item: {unknown[:5]}")
    if len(set(docs)) != len(docs):
        out.append(f"{where}: cites the same finding twice")
    if len({doc_unit(d) for d in docs}) < 2:
        out.append(f"{where}: must cite findings from at least two different perturbations")
    if not any(c.get("role") == "ANCHORS" for c in claim.get("contributions", [])):
        out.append(f"{where}: needs at least one ANCHORS contribution")
    return out


# --- item builders -------------------------------------------------------------------------------------------

def finding_record(f: dict, evidence: dict[tuple[str, str], dict] | None = None) -> dict:
    rec = {"finding_doc_id": f"{f['unit_id']}:{f['finding_id']}", **{k: f.get(k) for k in FINDING_FIELDS}}
    if evidence is not None:
        rec["evidence"] = [{"evidence_id": e, "cell_type": evidence[(f["unit_id"], e)].get("cell_type"),
                            "statistics": evidence[(f["unit_id"], e)].get("statistics")}
                           for e in (f.get("evidence_ids") or []) if (f["unit_id"], e) in evidence]
    return rec


def neighborhood_items(neighborhoods: list[dict], findings: list[dict], evidence_rows: list[dict]) -> list[dict]:
    by_doc = {f"{f['unit_id']}:{f['finding_id']}": f for f in findings}
    ev = {(e["unit_id"], e["evidence_id"]): e for e in evidence_rows}
    return [{"item_id": n["neighborhood_id"], "findings": [finding_record(by_doc[d], ev) for d in n["finding_doc_ids"]]}
            for n in neighborhoods]


def proposals_from_answers(records: list[dict]) -> list[dict]:
    out = []
    for r in records:
        for c in r.get("claims", []):
            out.append({**c, "proposal_id": "proposal:" + _h(r["item_id"], c["local_claim_id"], c["statement"]),
                        "source_neighborhood_id": r["item_id"], "source_local_claim_id": c["local_claim_id"]})
    return out


def proposal_components(proposals: list[dict], max_size: int = 12) -> list[list[dict]]:
    """Union proposals that share a contributing finding; split oversized components deterministically."""
    parent = {p["proposal_id"]: p["proposal_id"] for p in proposals}

    def find(x: str) -> str:
        while parent[x] != x:
            parent[x] = parent[parent[x]]
            x = parent[x]
        return x

    by_doc: dict[str, list[str]] = defaultdict(list)
    for p in proposals:
        for c in p["contributions"]:
            by_doc[c["finding_doc_id"]].append(p["proposal_id"])
    for ids in by_doc.values():
        for other in ids[1:]:
            ra, rb = find(ids[0]), find(other)
            if ra != rb:
                parent[max(ra, rb)] = min(ra, rb)
    groups: dict[str, list[dict]] = defaultdict(list)
    for p in sorted(proposals, key=lambda p: p["proposal_id"]):
        groups[find(p["proposal_id"])].append(p)
    out = []
    for g in sorted(groups.values(), key=lambda g: g[0]["proposal_id"]):
        out += [g[i:i + max_size] for i in range(0, len(g), max_size)]
    return out


def component_id(component: list[dict]) -> str:
    return "proposal-component:" + _h(*sorted(p["proposal_id"] for p in component))


def component_items(components: list[list[dict]], findings: list[dict]) -> list[dict]:
    by_doc = {f"{f['unit_id']}:{f['finding_id']}": f for f in findings}
    items = []
    for comp in components:
        docs = sorted({c["finding_doc_id"] for p in comp for c in p["contributions"]})
        items.append({"item_id": component_id(comp),
                      "proposals": [{k: p[k] for k in ("proposal_id", "statement", "scope", "higher_order_basis",
                                                       "confidence", "contributions")} for p in comp],
                      "findings": [finding_record(by_doc[d]) for d in docs if d in by_doc]})
    return items


# --- in-loop checks (called by the deliverable validator; problems go back to the agent as a repair turn) ---

def _by_id(items: list[dict] | dict) -> dict[str, dict]:
    return items if isinstance(items, dict) else {it["item_id"]: it for it in items}


def check_claim_proposal(records: list[dict], items: list[dict] | dict, screen_units: set[str] | None = None
                         ) -> list[str]:
    items = _by_id(items)
    out = []
    for r in records:
        fs = {f["finding_doc_id"]: f for f in items.get(r.get("item_id"), {}).get("findings", [])}
        for c in r.get("claims", []):
            out += claim_problems(c, set(fs), f"{r.get('item_id')}/{c.get('local_claim_id')}", fs, screen_units)
    return out


def check_claim_consolidation(records: list[dict], items: list[dict] | dict, screen_units: set[str] | None = None
                              ) -> list[str]:
    items = _by_id(items)
    out = []
    for r in records:
        item = items.get(r.get("item_id"), {})
        fs = {f["finding_doc_id"]: f for f in item.get("findings", [])}
        allowed = {f["finding_doc_id"] for f in item.get("findings", [])} | {
            c["finding_doc_id"] for p in item.get("proposals", []) for c in p["contributions"]}
        pids = [p["proposal_id"] for p in item.get("proposals", [])]
        disp = {d["proposal_id"]: d["disposition"] for d in r.get("dispositions", [])}
        if sorted(disp) != sorted(pids):
            out.append(f"{r.get('item_id')}: needs exactly one disposition per proposal; missing "
                       f"{sorted(set(pids) - set(disp))[:5]}, unknown {sorted(set(disp) - set(pids))[:5]}")
        used = Counter()
        for c in r.get("claims", []):
            where = f"{r.get('item_id')}/{c.get('local_claim_id')}"
            out += claim_problems(c, allowed, where, fs, screen_units)
            bad = sorted(set(c.get("source_proposal_ids", [])) - set(pids))
            if bad:
                out.append(f"{where}: source_proposal_ids not in this component: {bad[:5]}")
            used.update(c.get("source_proposal_ids", []))
        for pid, d in disp.items():
            if d == "rejected" and used[pid]:
                out.append(f"{r.get('item_id')}: {pid} is rejected but is a source of a claim")
            if d != "rejected" and not used[pid]:
                out.append(f"{r.get('item_id')}: {pid} is {d} but no claim lists it in source_proposal_ids")
            if d == "split" and used[pid] < 2:
                out.append(f"{r.get('item_id')}: {pid} is split but feeds fewer than two claims")
    return out


def check_atlas_top_findings(records: list[dict], items: list[dict], screen_units: set[str] | None = None
                             ) -> list[str]:
    allowed = {it["unit"] for it in items}
    out = []
    for r in records:
        bad = sorted(set(r.get("units", [])) - allowed)
        if bad:
            out.append(f"{r.get('item_id')}: units not in the assigned set: {bad[:5]}")
    ranks = [r.get("rank") for r in records]
    if ranks != list(range(1, len(records) + 1)):
        out.append("ranks must be 1..30 in file order")
    return out


RECORD_CHECKS = {"claim_proposal": check_claim_proposal, "claim_consolidation": check_claim_consolidation,
                 "atlas_top_findings": check_atlas_top_findings}


# --- finalization ----------------------------------------------------------------------------------------------

def finalize(findings: list[dict], neighborhoods: list[dict], proposals: list[dict], components: list[list[dict]],
             consolidation: list[dict]) -> dict:
    """Deterministic final claim layer. Claims that violate an invariant are dropped and recorded (never silently)."""
    comp_by_id = {component_id(c): c for c in components}
    claims, contributions, proposal_disp, dropped = [], [], [], []
    for r in sorted(consolidation, key=lambda r: r["item_id"]):
        comp = comp_by_id[r["item_id"]]
        allowed = {c["finding_doc_id"] for p in comp for c in p["contributions"]}
        produced: dict[str, list[str]] = defaultdict(list)
        for c in r["claims"]:
            probs = claim_problems(c, allowed, c.get("local_claim_id", "?"))
            if probs:
                dropped.append({"component_id": r["item_id"], "statement": c.get("statement"), "problems": probs})
                continue
            docs = sorted(x["finding_doc_id"] for x in c["contributions"])
            cid = "claim:" + _h(r["item_id"], c["statement"], *docs)
            claims.append({"claim_id": cid, "statement": c["statement"], "scope": c["scope"],
                           "higher_order_basis": c["higher_order_basis"], "confidence": c["confidence"],
                           "source_component_id": r["item_id"], "source_proposal_ids": sorted(c["source_proposal_ids"]),
                           "target_genes": sorted({doc_unit(d) for d in docs}), "contribution_count": len(docs)})
            for x in sorted(c["contributions"], key=lambda x: x["finding_doc_id"]):
                contributions.append({"contribution_id": "contribution:" + _h(cid, x["finding_doc_id"]),
                                      "claim_id": cid, "finding_doc_id": x["finding_doc_id"],
                                      "target_gene": doc_unit(x["finding_doc_id"]), "role": x["role"],
                                      "rationale": x["rationale"]})
            for pid in c["source_proposal_ids"]:
                produced[pid].append(cid)
        disp = {d["proposal_id"]: d for d in r["dispositions"]}
        for p in comp:
            d = disp.get(p["proposal_id"], {"disposition": "rejected", "rationale": "no disposition returned"})
            proposal_disp.append({"proposal_id": p["proposal_id"], "source_component_id": r["item_id"],
                                  "disposition": d["disposition"], "rationale": d["rationale"],
                                  "resulting_claim_ids": sorted(produced.get(p["proposal_id"], []))})
    in_nbhd = {d for n in neighborhoods for d in n["finding_doc_ids"]}
    nb_count = Counter(d for n in neighborhoods for d in n["finding_doc_ids"])
    by_doc: dict[str, list[dict]] = defaultdict(list)
    for x in contributions:
        by_doc[x["finding_doc_id"]].append(x)
    finding_disp = []
    for f in sorted(findings, key=lambda f: (f["unit_id"], f["finding_id"])):
        d = f"{f['unit_id']}:{f['finding_id']}"
        xs = by_doc.get(d, [])
        state = ("contributed" if xs else "considered_no_contribution" if d in in_nbhd
                 else "not_in_candidate_neighborhood")
        finding_disp.append({"finding_doc_id": d, "target_gene": f["unit_id"], "finding_id": f["finding_id"],
                             "disposition": state, "claim_ids": sorted({x["claim_id"] for x in xs}),
                             "contribution_roles": sorted({x["role"] for x in xs}), "neighborhood_count": nb_count[d]})
    counts = {"findings": len(findings), "candidate_findings": len(in_nbhd), "neighborhoods": len(neighborhoods),
              "proposals": len(proposals), "components": len(components), "claims": len(claims),
              "contributions": len(contributions), "dropped_claims": len(dropped),
              "proposal_dispositions": dict(Counter(d["disposition"] for d in proposal_disp)),
              "finding_dispositions": dict(Counter(d["disposition"] for d in finding_disp)),
              "contribution_roles": dict(Counter(x["role"] for x in contributions)),
              "claim_confidence": dict(Counter(c["confidence"] for c in claims))}
    return {"claims": claims, "contributions": contributions, "proposal_dispositions": proposal_disp,
            "finding_dispositions": finding_disp, "dropped_claims": dropped, "counts": counts}


def write_jsonl(path, rows: list[dict]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text("".join(json.dumps(r, sort_keys=True) + "\n" for r in rows))
