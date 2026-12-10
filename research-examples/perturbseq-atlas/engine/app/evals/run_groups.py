"""Driver for the A-D comparison over one 100-unit set (all steps cached under ``work``)."""

from __future__ import annotations

import json
import random
import statistics
from pathlib import Path

from app.evals.groups import (
    claim_candidates,
    finding_candidates,
    finding_fails,
    pool_candidates,
    render_claim,
    render_finding,
    render_group_a,
    top_k,
    verification_failures,
)
from app.evals.so_what import grade_items
from app.evals.survey_judge import DIMS, judge_items
from app.evals.survey_judge import render_finding as render_story


def _bootstrap_ci(xs: list[float], n: int = 2000, seed: int = 0) -> tuple[float, float]:
    rng = random.Random(seed)
    means = sorted(statistics.fmean(rng.choices(xs, k=len(xs))) for _ in range(n))
    return round(means[int(0.025 * n)], 3), round(means[int(0.975 * n)], 3)


def evaluate_groups(main_release: Path, claims_release: Path, group_a: list[dict], adjudication_items: list[dict],
                    numeric: dict, citations: dict, criterion: str, rubric: str, work: Path,
                    grade_model: str = "haiku", judge_model: str = "opus", costs: dict | None = None,
                    extra: dict[str, list[dict]] | None = None, ask=None, pool_k: int = 100) -> dict:
    """``extra``: further groups built on D (E: follow-up waves; D+: the equal-cost single-pass control), each a
    list of pools ``{"release", "prefix", "numeric", "citations"}``. A pool's findings are namespaced
    ``<prefix>/<unit>:<finding>``; those passing its own numeric and citation checks join D's eligible set."""
    work.mkdir(parents=True, exist_ok=True)
    findings, evidence, _ = finding_candidates(main_release)
    claims, contrib = claim_candidates(claims_release)
    for cid, xs in contrib.items():  # the grader sees contributing finding summaries
        claims[cid] = {**claims[cid], "contributions": [{**x, "summary": findings.get(x["finding_doc_id"], {})
                                                         .get("summary", "")} for x in xs]}
    extra_ok: dict[str, set[str]] = {}
    extra_findings: dict[str, dict] = {}
    for g, pools in (extra or {}).items():
        extra_ok[g] = set()
        for pool in pools:
            fs, ev, ok = pool_candidates(Path(pool["release"]), pool["prefix"], pool.get("numeric"),
                                         pool.get("citations"))
            extra_findings.update(fs)
            evidence.update(ev)
            extra_ok[g] |= ok
    grade_kw = {"ask": ask} if ask is not None else {}
    grades = grade_items({**findings, **claims, **extra_findings}, criterion, model=grade_model,
                         cache=work / "so_what.cache.jsonl", **grade_kw)

    adj = {it["source_item"]: it for it in adjudication_items if it.get("source_item")}
    bad = verification_failures(numeric, adj, citations)
    failing_findings = {d for d, f in findings.items() if finding_fails(f, bad)}
    failing_claims = {cid for cid, xs in contrib.items()
                      if any(x["role"] == "ANCHORS" and x["finding_doc_id"] in failing_findings for x in xs)}

    sel = {"A": [r["item_id"] for r in sorted(group_a, key=lambda r: r["rank"])][:30],
           "B": top_k(grades, set(findings)),
           "C": top_k(grades, set(findings) | set(claims)),
           "D": top_k(grades, (set(findings) - failing_findings) | (set(claims) - failing_claims))}
    eligible_d = (set(findings) - failing_findings) | (set(claims) - failing_claims)
    pools = {"D": top_k(grades, eligible_d, k=pool_k)}  # ranked discoveries for the export (beyond the top-30)
    for g, ok in extra_ok.items():
        sel[g] = top_k(grades, eligible_d | ok)
        pools[g] = top_k(grades, eligible_d | ok, k=pool_k)
    findings = {**findings, **extra_findings}
    a_by_id = {r["item_id"]: r for r in group_a}
    stories: dict[str, str] = {}
    for g, ids in sel.items():
        for i in ids:
            key = f"A:{i}" if g == "A" else i
            if key in stories:
                continue
            if g == "A":
                row = render_group_a(a_by_id[i])
            elif i in claims:
                row = render_claim(claims[i], contrib[i], findings, evidence)
            else:
                row = render_finding(findings[i], evidence)
            stories[key] = render_story(row)
    (work / "stories.json").write_text(json.dumps(stories, indent=1))
    # judged stories are cached by text, so adding groups later (E, D+) judges only the new stories
    cache_path = work / f"judge_{judge_model}.cache.json"
    cache = json.loads(cache_path.read_text()) if cache_path.exists() else {}
    todo = {k: v for k, v in stories.items() if v not in cache}
    if todo:
        new = judge_items(todo, rubric, model=judge_model, **grade_kw)
        cache.update({todo[k]: v for k, v in new.items()})
        cache_path.write_text(json.dumps(cache))
    scores = {k: cache[v] for k, v in stories.items() if v in cache}
    out = {"selection": sel, "pools": pools, "n_candidates": {"findings": len(findings), "claims": len(claims)},
           "verification": {"failing_findings": len(failing_findings), "failing_claims": len(failing_claims)},
           "groups": {}, "costs": costs or {}}
    for g, ids in sel.items():
        keys = [f"A:{i}" if g == "A" else i for i in ids]
        comp = [statistics.fmean(scores[k][d] for d in DIMS) for k in keys if k in scores]
        out["groups"][g] = {"n": len(comp), "composite": round(statistics.fmean(comp), 3) if comp else None,
                            "ci95": _bootstrap_ci(comp) if comp else None,
                            **{d: (round(statistics.fmean(scores[k][d] for k in keys if k in scores), 3)
                                   if comp else None) for d in DIMS},
                            "n_claims": sum(1 for i in ids if i in claims),
                            **({"n_extra": sum(1 for i in ids if i in extra_findings)} if g in extra_ok else {})}
    out["overlap"] = {f"{a}-{b}": len(set(sel[a]) & set(sel[b]))
                      for a, b in (("B", "C"), ("C", "D"), ("B", "D"), *(("D", g) for g in extra_ok))}
    (work / "groups.json").write_text(json.dumps({**out, "scores": scores}, indent=1))
    return out
