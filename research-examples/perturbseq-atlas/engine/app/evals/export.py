"""Phase 5 export: the reasoning atlas, ranked discoveries, per-claim evidence chains, contradictions, null findings,
next experiments, evaluation summaries, cost breakdown, blindness disclosure and the run manifest.

Deterministic (no model calls): every exported statement is copied from a release row or an evaluation result and
keeps its id, so a reader can walk claim -> contributions -> findings -> evidence rows -> references.
"""

from __future__ import annotations

import hashlib
import json
from pathlib import Path

from app.evals.atlas import _cell, build_atlas
from app.packs import Pack


def _rows(path: Path) -> list[dict]:
    return [json.loads(x) for x in path.read_text().splitlines() if x.strip()] if path.exists() else []


def _sha(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


class ReleaseIndex:
    def __init__(self, main_release: Path, claims_release: Path):
        led = lambda n: _rows(main_release / f"ledgers/{n}.jsonl")  # noqa: E731
        self.findings = {f"{f['unit_id']}:{f['finding_id']}": f for f in led("findings")}
        self.nulls = led("null_findings")
        self.evidence = {(e["unit_id"], e["evidence_id"]): e for e in led("evidence")}
        self.refs = {(r["unit_id"], r["ref_id"]): r for r in led("references")}
        self.claims = {c["claim_id"]: c for c in _rows(claims_release / "claims/claims.jsonl")}
        self.contrib: dict[str, list[dict]] = {}
        for x in _rows(claims_release / "claims/contributions.jsonl"):
            self.contrib.setdefault(x["claim_id"], []).append(x)

    def finding_chain(self, doc_id: str) -> dict:
        f = self.findings[doc_id]
        u = f["unit_id"]
        return {"finding_doc_id": doc_id, "summary": f.get("summary"), "finding_type": f.get("finding_type"),
                "confidence": f.get("confidence"), "cell_types": f.get("cell_types"),
                "evidence": [{"evidence_id": e, **{k: self.evidence[(u, e)].get(k) for k in
                                                    ("cell_type", "genes", "statistics", "description")}}
                             for e in f.get("evidence_ids") or [] if (u, e) in self.evidence],
                "references": [{"ref_id": r, **{k: self.refs[(u, r)].get(k) for k in ("citation", "url")}}
                               for r in f.get("ref_ids") or [] if (u, r) in self.refs]}

    def claim_chain(self, claim_id: str) -> dict:
        c = self.claims[claim_id]
        return {"claim_id": claim_id, "statement": c["statement"], "scope": c.get("scope"),
                "higher_order_basis": c.get("higher_order_basis"), "confidence": c.get("confidence"),
                "contributions": [{"role": x["role"], "rationale": x.get("rationale"),
                                   **self.finding_chain(x["finding_doc_id"])}
                                  for x in self.contrib.get(claim_id, []) if x["finding_doc_id"] in self.findings]}


def ranked_discoveries(idx: ReleaseIndex, groups: dict, scores: dict, grades: dict, k: int = 100) -> list[dict]:
    """Group D's verification-passing pool, ranked by the so-what grade; survey-judge scores where judged."""
    pool = (groups.get("pools") or {}).get("D") or groups["selection"]["D"]
    out = []
    for rank, key in enumerate(pool[:k], start=1):
        is_claim = key in idx.claims
        item = idx.claims[key] if is_claim else idx.findings.get(key)
        if item is None:
            continue
        out.append({"rank": rank, "id": key, "kind": "claim" if is_claim else "finding",
                    "statement": item["statement"] if is_claim else item.get("summary"),
                    "so_what": grades.get(key), "survey_judge": scores.get(key)})
    return out


def contradictions(idx: ReleaseIndex) -> list[dict]:
    """Claims carrying CONTRASTS contributions (an opposite result or informative exception) and findings whose
    unit agent judged the data to disagree with the published record (``lit_direction == "disagree"``)."""
    out = [{"kind": "claim_contrast", "claim_id": cid, "statement": idx.claims[cid]["statement"],
            "contrasts": [x["finding_doc_id"] for x in xs if x["role"] == "CONTRASTS"]}
           for cid, xs in sorted(idx.contrib.items())
           if cid in idx.claims and any(x["role"] == "CONTRASTS" for x in xs)]
    out += [{"kind": "literature_opposite", "finding_doc_id": d, "summary": f.get("summary"),
             "literature_claim": f.get("literature_claim")}
            for d, f in sorted(idx.findings.items()) if f.get("lit_direction") == "disagree"]
    return out


def atlas_markdown(pack: Pack, main_release: Path, idx: ReleaseIndex, ranked: list[dict], contra: list[dict],
                   next_exps: list[dict], evaluation: dict, disclosure: str) -> str:
    body = build_atlas(main_release, pack)
    top = ["## Ranked discoveries (Group D pool: verification-passing, so-what ranked)", "",
           "| rank | id | kind | statement | so-what | judge N/S/P |", "|---|---|---|---|---|---|"]
    for r in ranked:
        j = r["survey_judge"] or {}
        top.append(f"| {r['rank']} | {r['id']} | {r['kind']} | {_cell(r['statement'])} | "
                   f"{(r['so_what'] or {}).get('interest', '')} | "
                   f"{'/'.join(str(j.get(d, '')) for d in ('novelty', 'support', 'priority')) if j else ''} |")
    claims = ["## Claims", "", f"{len(idx.claims)} cross-perturbation claims; high-confidence claims listed here "
              "(the full set and every evidence chain are in `evidence_chains.jsonl`).", ""]
    for cid, c in sorted(idx.claims.items()):
        if c.get("confidence") == "high":
            anchors = [x["finding_doc_id"] for x in idx.contrib.get(cid, []) if x["role"] == "ANCHORS"]
            claims.append(f"- **{cid}** {_cell(c['statement'])} (anchors: {', '.join(anchors)})")
    con = ["## Contradictions", "", f"{len(contra)} items (claims with CONTRASTS contributions; findings opposite to "
           "the literature). First 50:", ""]
    con += [f"- {x.get('claim_id') or x.get('finding_doc_id')}: {_cell(x.get('statement') or x.get('summary'))}"
            for x in contra[:50]]
    nxt = ["## Next experiments", "", "Planner proposals from the follow-up rounds (Phase 4), highest priority first:",
           ""] + [f"- **{p['unit_id']}** ({p.get('item_id')}): {_cell(p.get('brief'))}" for p in next_exps[:40]]
    ev = ["## Evaluation summary", "", "```json", json.dumps(evaluation, indent=1)[:20000], "```"]
    return "\n".join([body, *top, "", *claims, "", *con, "", *nxt, "", *ev, "", "## Limitations and blindness",
                      "", disclosure, ""])


def export(out: Path, pack: Pack, main_release: Path, claims_release: Path, groups_json: Path, grades: dict,
           evaluation: dict, costs: dict, disclosure: str, next_exps: list[dict], extra_files: dict[str, Path]
           | None = None, k: int = 100) -> dict:
    out.mkdir(parents=True, exist_ok=True)
    idx = ReleaseIndex(main_release, claims_release)
    groups = json.loads(groups_json.read_text())
    ranked = ranked_discoveries(idx, groups, groups.get("scores", {}), grades, k)
    contra = contradictions(idx)
    (out / "ranked_discoveries.json").write_text(json.dumps(ranked, indent=1))
    with open(out / "evidence_chains.jsonl", "w") as fh:
        for cid in sorted(idx.claims):
            fh.write(json.dumps(idx.claim_chain(cid)) + "\n")
    (out / "contradictions.json").write_text(json.dumps(contra, indent=1))
    (out / "null_findings.jsonl").write_text("".join(json.dumps(n) + "\n" for n in idx.nulls))
    (out / "next_experiments.json").write_text(json.dumps(next_exps, indent=1))
    (out / "evaluation.json").write_text(json.dumps(evaluation, indent=1))
    (out / "costs.json").write_text(json.dumps(costs, indent=1))
    (out / "blindness_disclosure.md").write_text(disclosure)
    (out / "reasoning_atlas.md").write_text(atlas_markdown(pack, main_release, idx, ranked, contra, next_exps,
                                                           evaluation, disclosure))
    for name, src in (extra_files or {}).items():
        (out / name).write_bytes(src.read_bytes())
    releases = {r.name: json.loads((r / "release.json").read_text()).get("artifacts", {})
                for r in (main_release, claims_release)}
    manifest = {"main_release": main_release.name, "claims_release": claims_release.name,
                "release_artifacts_sha256": {r: {k: v.get("sha256") for k, v in a.items()}
                                             for r, a in releases.items()},
                "files": {p.name: _sha(p) for p in sorted(out.iterdir()) if p.name != "manifest.json"},
                "counts": {"findings": len(idx.findings), "null_findings": len(idx.nulls), "claims": len(idx.claims),
                           "ranked": len(ranked), "contradictions": len(contra)}}
    (out / "manifest.json").write_text(json.dumps(manifest, indent=1))
    return manifest
