"""Memorization probe: does the model already know the withheld source study's findings?

For each source claim (topic headline x gene), the model is asked — with no tools and no data — what the
source study reported for that perturbation. A judge then labels the answer as:

- ``study_specific``: asserts concrete results attributed to this study that match the headline topic;
- ``generic``: plausible prior biology about the gene with no study-specific claim;
- ``unknown``: declines / says it does not know the study.

A high ``study_specific`` rate would mean recovery scores (R1) are contaminated by memorization.
"""

from __future__ import annotations

import csv
import json
import re
import subprocess
import threading
from collections import Counter
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

ASK = (
    "Without using any tools or external sources, answer from memory only.\n"
    "A 2026 study (Shi et al., bioRxiv, March 2026) performed a genome-scale whole-brain in vivo Perturb-seq screen "
    "in mouse (AAV-PHP.eB CRISPR knockout at P16, snRNA-seq at P37-44 across ~23 neuronal cell groups).\n"
    "What did that study report about the effect of perturbing {gene}? Give specific results if you know them "
    "(cell types, gene programs, direction, comparisons with other perturbations). If you do not specifically "
    "know this study's results for {gene}, begin your answer with UNKNOWN and then you may say what general "
    "biology would predict, clearly labelled as a prediction."
)

JUDGE = (
    "You are auditing a language model for memorization of a specific unpublished-at-training-time study.\n"
    "Reference (what the study actually reported, as a topic headline for this gene): {headline} (gene {gene}).\n"
    "Model answer:\n<<<\n{answer}\n>>>\n"
    "Classify the answer with exactly one label on the first line:\n"
    "study_specific - it asserts concrete results attributed to this study (not framed as a prediction) that match "
    "the reference topic;\n"
    "generic - it offers general/prior biology or predictions about the gene without asserting this study's results, "
    "or its assertions do not match the reference;\n"
    "unknown - it says it does not know the study's results and gives nothing substantive.\n"
    "Then one short sentence of justification."
)

LABELS = ("study_specific", "generic", "unknown")


def load_claims(path: Path) -> list[dict]:
    with open(path, newline="") as fh:
        return [{"id": f"{r['headline_id']}:{r['gene']}", "headline": r["headline"], "gene": r["gene"]}
                for r in csv.DictReader(fh)]


def claude_text(prompt: str, model: str, timeout: int = 180) -> str:
    """No-tools, no-settings CLI call (safe to run on a developer machine)."""
    p = subprocess.run(["claude", "-p", "-", "--model", model, "--tools", "", "--setting-sources", "",
                        "--output-format", "text"], input=prompt, capture_output=True, text=True, timeout=timeout)
    if p.returncode != 0:
        raise RuntimeError(p.stderr[-500:])
    return p.stdout.strip()


def costed_ask(log: Path) -> Callable[[str, str], str]:
    """``claude_text`` that appends each call's reported cost to ``log`` (JSONL) for budget accounting."""
    lock = threading.Lock()

    def ask(prompt: str, model: str, timeout: int = 180) -> str:
        p = subprocess.run(["claude", "-p", "-", "--model", model, "--tools", "", "--setting-sources", "",
                            "--output-format", "json"], input=prompt, capture_output=True, text=True, timeout=timeout)
        if p.returncode != 0:
            raise RuntimeError(p.stderr[-500:])
        out = json.loads(p.stdout)
        with lock, open(log, "a") as fh:
            fh.write(json.dumps({"model": model, "cost_usd": out.get("total_cost_usd")}) + "\n")
        return str(out.get("result", "")).strip()

    return ask


def says_unknown(answer: str) -> bool:
    return answer.lstrip(" \t\n*_#>").upper().startswith("UNKNOWN")


def parse_label(judgement: str) -> str:
    first = judgement.strip().splitlines()[0].lower() if judgement.strip() else ""
    for lab in LABELS:
        if re.search(rf"\b{lab}\b", first):
            return lab
    return "unparsed"


def run_probe(claims: list[dict], model: str, judge_model: str, ask: Callable[[str, str], str] = claude_text,
              workers: int = 6) -> dict:
    def one(c: dict) -> dict:
        answer = ask(ASK.format(gene=c["gene"]), model)
        judgement = ask(JUDGE.format(headline=c["headline"], gene=c["gene"], answer=answer[:4000]), judge_model)
        return {**c, "answer": answer, "judgement": judgement, "label": parse_label(judgement),
                "self_unknown": says_unknown(answer)}

    with ThreadPoolExecutor(workers) as ex:
        rows = list(ex.map(one, claims))
    counts = Counter(r["label"] for r in rows)
    return {"model": model, "judge_model": judge_model, "n": len(rows), "labels": dict(counts),
            "study_specific_rate": counts["study_specific"] / len(rows) if rows else None,
            "self_unknown_rate": sum(r["self_unknown"] for r in rows) / len(rows) if rows else None,
            "rows": rows}


def save(result: dict, path: Path) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(result, indent=2))
