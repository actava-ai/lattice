"""So-what grade (rung 0-3 + interest 0-1) per finding or claim, with the paper's rung criterion verbatim.

One no-tools model call per item, as in the reference (``grade_findings.py``). Like the reference grader it does
not see ``finding_type`` or literature status. Used for *ranking* candidates; evaluation uses a different judge
(``survey_judge``) so the ranker is not tuned to the evaluator.
"""

from __future__ import annotations

import json
import re
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from app.leakage.probes import claude_text


def render_item(item: dict) -> str:
    """Finding or claim -> text the grader sees (summary, consequence, genes, cell types; no type/literature)."""
    if "statement" in item:  # a claim
        parts = [f"Claim: {item['statement']}", f"Basis: {item.get('higher_order_basis', '')}",
                 f"Scope: {item.get('scope', '')}"]
        parts += [f"- {c['finding_doc_id']} ({c['role']}): {c.get('summary', '')}"
                  for c in item.get("contributions", [])]
        return "\n".join(parts)
    return "\n".join([f"Perturbation: {item['unit_id']}", f"Finding: {item.get('summary', '')}",
                      f"Consequence: {item.get('why_it_matters', '')}",
                      f"Readout genes: {', '.join(item.get('genes') or [])}",
                      f"Cell types: {', '.join(item.get('cell_types') or [])}"])


def parse_grade(text: str) -> dict:
    m = re.search(r"\{.*\}", text, re.S)
    if not m:
        raise ValueError(f"no JSON: {text[:200]}")
    d = json.loads(m.group(0))
    if d.get("rung") not in (0, 1, 2, 3) or not isinstance(d.get("interest"), int | float) or \
            not 0 <= d["interest"] <= 1:
        raise ValueError(f"bad grade: {d}")
    return d


def grade_items(items: dict[str, dict], criterion: str, model: str = "haiku",
                ask: Callable[[str, str], str] = claude_text, workers: int = 8, cache: Path | None = None,
                tries: int = 3) -> dict[str, dict]:
    done = {}
    if cache is not None and cache.exists():
        done = {r["id"]: r["grade"] for r in (json.loads(x) for x in cache.read_text().splitlines())}

    def one(key: str) -> tuple[str, dict | None]:
        if key in done:
            return key, done[key]
        prompt = f"{criterion}\n\n<finding>\n{render_item(items[key])}\n</finding>"
        for _ in range(tries):
            try:
                g = parse_grade(ask(prompt, model))
                break
            except (ValueError, KeyError):
                continue
        else:
            return key, None
        if cache is not None:
            with open(cache, "a") as fh:
                fh.write(json.dumps({"id": key, "grade": g}) + "\n")
        return key, g

    with ThreadPoolExecutor(workers) as ex:
        return {k: g for k, g in ex.map(one, sorted(items)) if g is not None}
