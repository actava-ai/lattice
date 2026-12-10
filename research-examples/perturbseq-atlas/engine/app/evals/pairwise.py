"""Blinded pairwise comparison of two unit reports for the same unit (LLM judge, no tools).

Each pair is judged twice with the A/B order swapped; a side wins a unit only if it wins in both orders
(otherwise the unit is a tie). Model names never appear in the judge prompt.
"""

from __future__ import annotations

import json
import re
from collections import Counter
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor

from app.leakage.probes import claude_text

CRITERIA = ("grounding", "insight", "literature", "calibration")

JUDGE = """You are a senior systems neuroscientist and genomics reviewer. Two analysts independently analysed the
same perturbation (`{unit}`) in a whole-brain in vivo Perturb-seq screen (mouse, AAV CRISPR knockout at P16,
snRNA-seq at P37-44, ~23 neuronal cell groups) and wrote the reports below. Each report ends with structured
ledgers (evidence, references, findings).

Judge which report a domain expert would rather build follow-up experiments on. Score each report 1-5 on:
- grounding: claims are tied to specific dataset observations (genes, cell types, effect sizes, cell counts),
  with no overreach beyond what the numbers show;
- insight: identifies non-obvious, biologically meaningful structure (cross-perturbation relationships,
  cell-type selectivity, coherent programs, informative nulls) rather than listing DEGs;
- literature: correctly integrates prior knowledge with specific, relevant citations, and says where the data
  agree, disagree, or are new;
- calibration: confidence matches evidence; caveats (power, engagement, confounds) are specific and honest.
Length and number of findings are not merits in themselves.

<report_A>
{a}
</report_A>

<report_B>
{b}
</report_B>

Reply with only a JSON object:
{{"scores": {{"A": {{"grounding": n, "insight": n, "literature": n, "calibration": n}},
             "B": {{"grounding": n, "insight": n, "literature": n, "calibration": n}}}},
 "winner": "A" | "B" | "tie", "reason": "one or two sentences"}}"""


def _repair_reason(blob: str) -> str:
    """Judges sometimes put unescaped double quotes inside the free-text reason; escape them."""
    m = re.search(r'("reason"\s*:\s*")(.*)("\s*\}\s*)$', blob, re.S)
    if not m:
        return blob
    inner = m.group(2).replace('\\"', '"').replace('"', '\\"')
    return blob[:m.start()] + m.group(1) + inner + m.group(3)


def parse_judgement(text: str) -> dict:
    m = re.search(r"\{.*\}", text, re.S)
    if not m:
        raise ValueError(f"no JSON in judgement: {text[:200]}")
    try:
        d = json.loads(m.group(0))
    except json.JSONDecodeError:
        d = json.loads(_repair_reason(m.group(0)))
    if d.get("winner") not in ("A", "B", "tie"):
        raise ValueError(f"bad winner: {d.get('winner')}")
    for side in ("A", "B"):
        for c in CRITERIA:
            v = d["scores"][side][c]
            if not isinstance(v, int | float) or not 1 <= v <= 5:
                raise ValueError(f"bad score {side}.{c}={v}")
    return d


def _ask_parsed(prompt: str, model: str, ask: Callable[[str, str], str], tries: int = 3) -> dict:
    err = None
    for _ in range(tries):
        try:
            return parse_judgement(ask(prompt, model))
        except (ValueError, KeyError, TypeError) as exc:  # malformed JSON (json.JSONDecodeError is a ValueError)
            err = exc
            prompt = prompt + "\n\nYour previous reply was not valid JSON. Reply with only the JSON object."
    raise ValueError(f"judge failed to return valid JSON after {tries} tries: {err}")


def judge_pair(unit: str, x: str, y: str, judge_model: str, ask: Callable[[str, str], str]) -> dict:
    """Judge report ``x`` vs ``y`` in both orders; returns per-order verdicts mapped back to x/y."""
    out = {"unit": unit, "orders": []}
    for first, second, names in ((x, y, ("x", "y")), (y, x, ("y", "x"))):
        d = _ask_parsed(JUDGE.format(unit=unit, a=first, b=second), judge_model, ask)
        side = {"A": names[0], "B": names[1]}
        out["orders"].append({"winner": side.get(d["winner"], "tie"),
                              "scores": {side[k]: v for k, v in d["scores"].items()}, "reason": d.get("reason")})
    w = [o["winner"] for o in out["orders"]]
    out["winner"] = w[0] if w[0] == w[1] and w[0] != "tie" else "tie"
    out["mean_scores"] = {s: {c: sum(o["scores"][s][c] for o in out["orders"]) / 2 for c in CRITERIA}
                          for s in ("x", "y")}
    return out


def compare_reports(x: dict[str, str], y: dict[str, str], judge_model: str = "opus",
                    ask: Callable[[str, str], str] = claude_text, workers: int = 4, cache=None) -> dict:
    """``x``/``y``: unit -> report text (e.g. two models' releases). Only shared units are compared.

    ``cache``: optional JSONL path; finished units are appended and reused on rerun. A unit whose judge
    keeps failing is reported under ``errors`` instead of aborting the comparison.
    """
    units = sorted(set(x) & set(y))
    done = {}
    if cache is not None and cache.exists():
        done = {r["unit"]: r for r in (json.loads(line) for line in cache.read_text().splitlines()) if r}
    errors = {}

    def one(u: str):
        if u in done:
            return done[u]
        try:
            r = judge_pair(u, x[u], y[u], judge_model, ask)
        except ValueError as exc:
            errors[u] = str(exc)[:300]
            return None
        if cache is not None:
            with open(cache, "a") as fh:
                fh.write(json.dumps(r) + "\n")
        return r

    with ThreadPoolExecutor(workers) as ex:
        rows = [r for r in ex.map(one, units) if r is not None]
    wins = Counter(r["winner"] for r in rows)
    mean = {s: {c: sum(r["mean_scores"][s][c] for r in rows) / len(rows) for c in CRITERIA} for s in ("x", "y")} \
        if rows else {}
    flips = sum(1 for r in rows if r["orders"][0]["winner"] != r["orders"][1]["winner"])
    return {"judge_model": judge_model, "n": len(rows), "wins": dict(wins), "mean_scores": mean,
            "order_disagreements": flips, "errors": errors, "rows": rows}
