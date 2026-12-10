"""Score query deliverables against ground truth (orchestrator side; truth never enters agent containers)."""

from __future__ import annotations

import pandas as pd

from app.config import REFERENCE_REPO
from app.packs import Pack
from app.query.tasks import load_query_spec, load_scorers


def score_query(pack: Pack, query: str, answers: dict[str, str | None], targets: dict[str, list[str]],
                context: dict | None = None) -> dict:
    """``answers``: task_id -> answer text (None when the task produced no accepted attempt).

    ``context`` carries orchestrator-only scoring metadata (e.g. which arm each item came from); it is never
    part of a task sent to an agent.
    """
    spec = load_query_spec(pack, query)
    s = load_scorers(pack)
    if spec.check == "jsonl_records":
        import json

        records = [json.loads(line) for text in answers.values() if text for line in text.splitlines() if line.strip()]
        missing = sorted(t for t, a in answers.items() if a is None)
        hook = getattr(s, f"score_{query}", None)
        return {"query": query, "missing": missing, "n_records": len(records),
                **(hook(records, context or {}) if hook else {"records": records})}
    truth_path = REFERENCE_REPO / spec.truth
    missing = sorted(t for t, a in answers.items() if a is None)
    if spec.check == "deg_count":
        truth = pd.read_csv(truth_path).set_index("target_name").actual_n_degs
        preds = {}
        for text in answers.values():
            if text is None:
                continue
            df = s.parse_tsv_answer(text)
            for _, r in df.iterrows():
                preds[r.target_name] = int(r.predicted_n_degs)
        pred = pd.Series(preds)
        metrics = s.deg_count_metrics(pred, truth.loc[pred.index]) if len(pred) else {}
        return {"query": query, "metrics": metrics, "missing": missing,
                "per_target": [{"target": t, "predicted": int(pred[t]), "actual": int(truth[t])} for t in pred.index]}
    if spec.check == "depletion":
        _, _, heldout = s.depletion_sets(truth_path)
        curves = {}
        for tid, text in answers.items():
            if text is None:
                continue
            df = s.parse_tsv_answer(text)
            ranking = df.sort_values("rank", key=lambda r: r.astype(int)).gene_target.tolist()
            curves[tid] = s.depletion_recall_curve(ranking, heldout)
        return {"query": query, "recall_curves": curves, "missing": missing}
    raise ValueError(spec.check)
