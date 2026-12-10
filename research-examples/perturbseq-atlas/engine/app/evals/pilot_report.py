"""Summarize a published unit-wave release: cost/turn/literature stats and concordance with the paper's reports."""

from __future__ import annotations

import json
import statistics
from pathlib import Path

from app.config import REFERENCE_REPO
from app.corpus.extract import iter_reports_jsonl
from app.evals.unit_concordance import compare_unit
from app.fs.publisher import verify_release
from app.packs import Pack


def _median(xs):
    xs = [x for x in xs if x is not None]
    return statistics.median(xs) if xs else None


def wave_report(release: Path, pack: Pack, paper_reports: Path | None = None) -> dict:
    ver = verify_release(release)
    reports = {json.loads(line)["unit_id"]: json.loads(line)["report"]
               for line in (release / "reports/reports.jsonl").read_text().splitlines()}
    attempts = [json.loads(line) for line in (release / "attempts/attempts.jsonl").read_text().splitlines()]
    paper_reports = paper_reports or REFERENCE_REPO / "data/runs/reports/july/reports.jsonl"
    paper = {u: t for u, t in iter_reports_jsonl(paper_reports, text_key="report") if u in reports} \
        if paper_reports.exists() else {}
    per_unit = []
    for a in attempts:
        u = a["unit_id"]
        turns = a["turns"]
        row = {"unit": u, "attempt": a["attempt_id"], "cost_usd": a["cost_usd"], "wall_s": a["wall_s"],
               "turns": sum(t.get("num_turns") or 0 for t in turns),
               "literature_calls": sum(t.get("literature_calls") or 0 for t in turns),
               "repair_turn": any(t.get("kind") == "repair" for t in turns),
               "attempts_seen": len(a.get("attempts_seen", []))}
        if u in paper:
            c = compare_unit(u, reports[u], paper[u], pack)
            row.update(ours=c["ours"], paper=c["paper"], comparator_recall=c["comparator_recall"],
                       gene_recall=c["gene_recall"], context_jaccard=c["context_jaccard"],
                       shared_comparators=c["shared_comparators"], paper_only_comparators=c["paper_only_comparators"])
        per_unit.append(row)
    agg = {k: _median([r.get(k) for r in per_unit]) for k in
           ("cost_usd", "wall_s", "turns", "literature_calls", "comparator_recall", "gene_recall", "context_jaccard")}
    agg["n_findings_ours"] = _median([r["ours"]["n_findings"] for r in per_unit if "ours" in r])
    agg["n_findings_paper"] = _median([r["paper"]["n_findings"] for r in per_unit if "paper" in r])
    agg["n_references_ours"] = _median([r["ours"]["n_references"] for r in per_unit if "ours" in r])
    agg["n_references_paper"] = _median([r["paper"]["n_references"] for r in per_unit if "paper" in r])
    return {"release": release.name, "verified": ver.ok, "verify_errors": ver.errors, "units": len(per_unit),
            "total_cost_usd": round(sum(r["cost_usd"] or 0 for r in per_unit), 4),
            "repair_turns": sum(r["repair_turn"] for r in per_unit), "medians": agg, "per_unit": per_unit}
