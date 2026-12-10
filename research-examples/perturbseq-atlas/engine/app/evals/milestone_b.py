"""Milestone B scoring for the generality packs (orchestrator-side; ground truth never enters containers).

- ``replication``: the agents analysed one replicate (Low1); genes their findings cite are checked in the
  withheld replicate (Low2). Baseline: every Low1-significant gene of the same units.
- ``mechanism``: blinded-compound reports state an inferred mechanism; a no-tools judge compares it with the
  annotated mechanism (targets, fine MoA class). Baseline: the same reports judged against a permuted key.
"""

from __future__ import annotations

import json
import random
import re
import statistics
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import duckdb


def _rates(rows: list[tuple]) -> dict:
    """rows: (padj1, lfc1, padj2, lfc2) per (unit, gene)."""
    sig = [r for r in rows if r[0] is not None and r[0] < 0.05 and r[2] is not None]
    same = [r for r in sig if (r[1] > 0) == (r[3] > 0)]
    rep = [r for r in same if r[2] < 0.05]
    n = len(sig)
    return {"pairs": len(rows), "sig_in_analysed": n, "same_sign": round(len(same) / n, 3) if n else None,
            "replicated_fdr05": round(len(rep) / n, 3) if n else None}


def replication(findings: list[dict], analysed: Path, withheld: Path, controls: tuple[str, ...] = ("NTC_",)) -> dict:
    claimed = sorted({(f["unit_id"], g) for f in findings if not f["unit_id"].startswith(controls)
                      for g in f.get("genes") or [] if isinstance(g, str) and re.fullmatch(r"[A-Za-z0-9._-]+", g)})
    units = sorted({u for u, _ in claimed})
    con = duckdb.connect()
    con.execute("CREATE TEMP TABLE c(unit VARCHAR, gene VARCHAR)")
    con.executemany("INSERT INTO c VALUES (?, ?)", claimed)
    con.execute("CREATE TEMP TABLE u(unit VARCHAR)")
    con.executemany("INSERT INTO u VALUES (?)", [(x,) for x in units])
    join = (f"FROM read_parquet('{analysed}') a JOIN read_parquet('{withheld}') b USING (gene_target, names)")
    ours = con.execute(f"SELECT a.pvals_adj, a.logfoldchanges, b.pvals_adj, b.logfoldchanges {join} "
                       f"JOIN c ON a.gene_target = c.unit AND a.names = c.gene").fetchall()
    base = con.execute(f"SELECT a.pvals_adj, a.logfoldchanges, b.pvals_adj, b.logfoldchanges {join} "
                       f"JOIN u ON a.gene_target = u.unit WHERE a.pvals_adj < 0.05 "
                       f"AND a.names <> regexp_extract(a.gene_target, '^(.*?)_(P[0-9P]*|ENST[0-9]+)', 1)").fetchall()
    ours_u = con.execute(f"SELECT a.gene_target, a.names, a.pvals_adj, a.logfoldchanges, b.pvals_adj, "
                         f"b.logfoldchanges {join} JOIN c ON a.gene_target = c.unit AND a.names = c.gene").fetchall()
    base_u = con.execute(f"SELECT a.gene_target, a.names, a.pvals_adj, a.logfoldchanges, b.pvals_adj, "
                         f"b.logfoldchanges {join} JOIN u ON a.gene_target = u.unit WHERE a.pvals_adj < 0.05 "
                         f"AND a.names <> regexp_extract(a.gene_target, '^(.*?)_(P[0-9P]*|ENST[0-9]+)', 1)").fetchall()
    return {"units": len(units), "claimed_genes": _rates(ours), "baseline_all_sig_genes": _rates(base),
            **_matched(ours_u, base_u)}


def _strength_bin(padj: float) -> int:
    """Half-decade bins of analysed-replicate significance (-log10 padj), capped at 1e-12."""
    import math

    return min(24, int(-2 * math.log10(max(padj, 1e-300))))


def _matched(ours: list[tuple], base: list[tuple]) -> dict:
    """Strength-matched baseline and a unit-level paired test.

    Cited genes are often a unit's strongest, and strong effects replicate more. The matched baseline reweights the
    unit's other significant genes to the cited genes' significance distribution (per half-decade of analysed padj),
    so a remaining gap means agents pick genes that replicate beyond what their strength predicts."""
    from collections import defaultdict

    from scipy.stats import wilcoxon

    def sig(rows):
        return [r for r in rows if r[2] is not None and r[2] < 0.05 and r[4] is not None]

    def rep(r):
        return (r[3] > 0) == (r[5] > 0) and r[4] < 0.05

    cited = {(r[0], r[1]) for r in ours}
    o, b = sig(ours), [r for r in sig(base) if (r[0], r[1]) not in cited]
    rate_b: dict[int, list[int]] = defaultdict(list)
    for r in b:
        rate_b[_strength_bin(r[2])].append(rep(r))
    matched = [statistics.fmean(rate_b[_strength_bin(r[2])]) for r in o if rate_b.get(_strength_bin(r[2]))]
    per_unit: dict[str, list[list[int]]] = defaultdict(lambda: [[], []])
    for r in o:
        per_unit[r[0]][0].append(rep(r))
    for r in b:
        per_unit[r[0]][1].append(rep(r))
    diffs = [statistics.fmean(c) - statistics.fmean(x) for c, x in per_unit.values() if c and x]
    test = wilcoxon(diffs) if len(diffs) >= 10 else None
    return {"strength_matched": {
                "cited_replicated": round(statistics.fmean(rep(r) for r in o), 3) if o else None,
                "matched_baseline": round(statistics.fmean(matched), 3) if matched else None,
                "n_cited_matched": len(matched)},
            "unit_paired": {"units": len(diffs), "mean_diff": round(statistics.fmean(diffs), 3) if diffs else None,
                            "units_cited_higher": sum(d > 0 for d in diffs),
                            "units_cited_lower": sum(d < 0 for d in diffs),
                            "wilcoxon_p": float(test.pvalue) if test else None}}


JUDGE = """You compare a report's inferred mechanism of action for a blinded compound with the compound's annotated
mechanism. Judge only the mechanism the report commits to (its leading hypothesis), not hedged alternatives.

Annotated mechanism: {moa_fine}; annotated molecular targets: {targets}; broad class: {moa_broad}.

<report_mechanism>
{text}
</report_mechanism>

Reply with one JSON object: {{"match": "target" | "class" | "related" | "wrong" | "none", "reason": "<one sentence>"}}
- "target": names the annotated target (or its direct pathway node) as the mechanism.
- "class": names the annotated mechanism class without the specific target.
- "related": names an adjacent pathway or a downstream consequence that the annotated mechanism would cause.
- "wrong": commits to a different mechanism.
- "none": no mechanism is stated."""

LEVELS = ("target", "class", "related", "wrong", "none")


def mechanism_text(report: str, findings: list[dict], limit: int = 6000) -> str:
    """The report's mechanism statements: its Integrated Interpretation section plus finding summaries."""
    m = re.search(r"#+\s*Integrated Interpretation\s*\n(.*?)(?=\n#+\s)", report, re.S | re.I)
    parts = [m.group(1).strip()] if m else []
    parts += [f"- {f.get('summary', '')}" for f in findings]
    return "\n".join(parts)[:limit]


def judge_mechanisms(units: dict[str, str], key: dict[str, dict], ask: Callable[[str, str], str],
                     model: str = "sonnet", seed: int = 0, workers: int = 8, cache: Path | None = None) -> dict:
    """``units``: code -> mechanism text; ``key``: code -> {moa_fine, targets, moa_broad}. Scores each report
    against its own key row and against a permuted (derangement) key row as the chance baseline."""
    codes = sorted(units)
    rng = random.Random(seed)
    perm = codes[:]
    while any(a == b for a, b in zip(codes, perm, strict=True)):
        rng.shuffle(perm)
    done = {}
    if cache is not None and cache.exists():
        done = {(r["code"], r["arm"]): r for r in map(json.loads, cache.read_text().splitlines())}

    def one(job: tuple[str, str, str]) -> dict:
        code, arm, keycode = job
        if (code, arm) in done:
            return done[(code, arm)]
        k = key[keycode]
        prompt = JUDGE.format(text=units[code], **{f: k.get(f) for f in ("moa_fine", "targets", "moa_broad")})
        out = {"match": "none", "reason": "unparsed"}
        for _ in range(3):
            mm = re.search(r"\{.*\}", ask(prompt, model), re.S)
            if mm:
                try:
                    out = json.loads(mm.group(0))
                    if out.get("match") in LEVELS:
                        break
                except json.JSONDecodeError:
                    continue
        row = {"code": code, "arm": arm, "key": keycode, **out}
        if cache is not None:
            with open(cache, "a") as fh:
                fh.write(json.dumps(row) + "\n")
        return row

    jobs = [(c, "true", c) for c in codes] + [(c, "permuted", p) for c, p in zip(codes, perm, strict=True)]
    with ThreadPoolExecutor(workers) as ex:
        rows = list(ex.map(one, jobs))
    summary = {}
    for arm in ("true", "permuted"):
        r = [x for x in rows if x["arm"] == arm]
        summary[arm] = {lv: sum(x["match"] == lv for x in r) for lv in LEVELS}
        summary[arm]["target_or_class"] = round(sum(x["match"] in ("target", "class") for x in r) / len(r), 3)
    return {"n": len(codes), "summary": summary, "rows": rows}
