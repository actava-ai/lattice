"""R4 single agent vs distributed agents at increasing workload (paper Fig. 2E-F).

Single arm: one agent receives N assigned targets (the paper's own ``targets.json`` for N in {1, 3, 10, 30,
100, 205, 500, 893} x seeds {17, 29, 43}) and must flag every eligible (target, cell type) pair. Distributed
arm: the same targets' pairs read off the per-unit findings of a main-wave release (adjudicated flags where
the literature grader reviewed the finding, the unit agent's own ``lit_direction`` otherwise), with each
placement's flags weighted 1/k, as in the paper. ``single_summary`` / ``distributed_summary`` reproduce the
paper's ``replot_single_vs_multi_layered.csv`` from its shipped runs.
"""

from __future__ import annotations

import json
import re
from collections import Counter, defaultdict
from pathlib import Path

import pandas as pd

from app.config import REFERENCE_REPO

FLAGS = ("agree", "disagree", "inferred", "no_literature")
SCALING_RUNS = REFERENCE_REPO / "data/runs/scaling"
UNIVERSE = REFERENCE_REPO / "data/inputs/scaling/downstream_fdr_0_1.parquet"
PAPER_TABLE = REFERENCE_REPO / "data/tables/scaling/replot_single_vs_multi_layered.csv"
_ALIASES = {"agree": "agree", "disagree": "disagree", "inferred": "inferred", "ambiguous": "inferred",
            "noliterature": "no_literature", "nolit": "no_literature", "none": "no_literature"}


def normalize_flag(value: object) -> str:
    key = re.sub(r"[^a-z]+", "", str(value).lower())
    if key not in _ALIASES:
        raise ValueError(f"unrecognised literature flag: {value!r}")
    return _ALIASES[key]


def universe() -> dict[str, set[str]]:
    """Eligible pairs: target x cell type with >=1 downstream (non-target) gene at FDR < 0.10."""
    d = pd.read_parquet(UNIVERSE, columns=["gene_target", "cell_type"])
    return {t: set(g.cell_type) for t, g in d.groupby("gene_target")}


def paper_runs() -> list[dict]:
    return [{"seed": int(p.parent.name[5:]), "scale": int(p.name[1:]), "dir": p,
             "targets": json.loads((p / "targets.json").read_text())["gene_targets"]}
            for p in sorted(SCALING_RUNS.glob("seed-*/n*"))]


def single_summary(rows: list[dict], n_references: int, seed: int, scale: int, n_pairs: int | None = None) -> dict:
    """``n_pairs``: eligible pairs assigned; when the agent flagged fewer, ``coverage`` < 1 and the unflagged pairs
    count as ungrounded (``calls`` = flagged pairs, ``workload_pairs`` = assigned pairs)."""
    flags = Counter(normalize_flag(r["flag"]) for r in rows)
    grounded = flags["agree"] + flags["disagree"] + flags["inferred"]
    n_pairs = len(rows) if n_pairs is None else n_pairs
    return {"arm": "single", "seed": seed, "scale": scale, "workload_pairs": n_pairs, "calls": len(rows),
            "coverage": len(rows) / n_pairs if n_pairs else None,
            "reviewed_pairs": 0, "references": n_references, "grounded": grounded, **{f: flags[f] for f in FLAGS},
            "grounded_share": grounded / n_pairs if n_pairs else None}


def distributed_summary(placements: dict[tuple[str, str], list[str]], reviewed: set[tuple[str, str]],
                        references: dict[str, int], univ: dict[str, set[str]], targets: list[str], seed: int,
                        scale: int) -> dict:
    assigned = set(targets)
    pairs = [(p, fl) for p, fl in placements.items() if p[0] in assigned]
    w = dict.fromkeys(FLAGS, 0.0)
    for _, fl in pairs:
        for f in fl:
            w[f] += 1 / len(fl)
    grounded = sum(w[f] for f in ("agree", "disagree", "inferred"))
    return {"arm": "multi", "seed": seed, "scale": scale,
            "workload_pairs": sum(len(univ.get(t, ())) for t in assigned), "calls": len(pairs),
            "reviewed_pairs": sum(p in reviewed for p, _ in pairs),
            "references": sum(references.get(t, 0) for t in targets), "grounded": grounded, **w,
            "grounded_share": grounded / len(pairs) if pairs else None}


def placements_from_findings(findings: list[dict], adjudicated: dict[str, str], univ: dict[str, set[str]]
                             ) -> tuple[dict, set]:
    """Our distributed arm. ``findings``: findings-ledger rows; ``adjudicated``: "unit:finding" -> grader flag.
    A pair is "reviewed" when any of its flags came from the grader (paper: the reviewed 1,519-finding union)."""
    reviewed_flags, own = defaultdict(list), defaultdict(list)
    for f in findings:
        key = f"{f['unit_id']}:{f['finding_id']}"
        for cell in f.get("cell_types") or []:
            if cell not in univ.get(f["unit_id"], ()):
                continue
            if key in adjudicated:
                reviewed_flags[(f["unit_id"], cell)].append(adjudicated[key])
            elif isinstance(f.get("lit_direction"), str):
                own[(f["unit_id"], cell)].append(normalize_flag(f["lit_direction"]))
    return {**reviewed_flags, **{k: v for k, v in own.items() if k not in reviewed_flags}}, set(reviewed_flags)


def paper_table() -> pd.DataFrame:
    return pd.read_csv(PAPER_TABLE)


def r4_table(single: list[dict], multi: list[dict]) -> dict:
    """Per scale: mean over seeds of grounded calls and references, single vs distributed, plus the paper's."""
    df = pd.DataFrame(single + multi)
    ours = df.groupby(["arm", "scale"])[["calls", "grounded", "references", "grounded_share"]].mean()
    paper = paper_table().groupby(["arm", "scale"])[["calls", "grounded", "references", "grounded_share"]].mean()
    out = {}
    for (arm, scale), row in ours.iterrows():
        p = paper.loc[(arm, scale)] if (arm, scale) in paper.index else None
        out.setdefault(arm, {})[int(scale)] = {
            **{k: round(float(v), 3) for k, v in row.items()},
            "paper": {k: round(float(v), 3) for k, v in p.items()} if p is not None else None}
    return out


def read_single_run(run_dir: Path) -> tuple[list[dict], int]:
    rows = [json.loads(x) for x in (run_dir / "q3_cell_type_specificity.jsonl").read_text().splitlines() if x.strip()]
    refs = [x for x in (run_dir / "q3_references.jsonl").read_text().splitlines() if x.strip()]
    return rows, len(refs)


def _appendix(report: str, title: str, strict: bool = False) -> list[dict]:
    """JSONL rows under a report heading (the paper's parser: lenient for findings, fenced for references)."""
    rows: list[dict] = []
    if strict:
        lines = report.splitlines()
        h = next((i for i, x in enumerate(lines) if re.match(r"^#{1,6}\s+" + re.escape(title) + r"\s*$", x.strip(),
                                                                re.I)), None)
        fence = next((i for i in range(h + 1, len(lines)) if lines[i].strip().lower() == "```jsonl"),
                     None) if h is not None else None
        if fence is None:
            return rows
        for x in lines[fence + 1:]:
            if x.strip() == "```":
                break
            try:
                r = json.loads(x)
            except json.JSONDecodeError:
                continue
            if isinstance(r, dict):
                rows.append(r)
        return rows
    start = report.find(title)
    if start < 0:
        return rows
    for x in report[start:].splitlines():
        x = x.strip()
        if x.startswith("{"):
            try:
                rows.append(json.loads(x))
            except json.JSONDecodeError:
                continue
        elif rows and x.startswith("#"):
            break
    return rows


def paper_distributed_inputs(univ: dict[str, set[str]]) -> tuple[dict, set, dict[str, int]]:
    """The paper's distributed arm: reviewed-union flags, else July report flags; June report reference counts."""
    reviewed: dict[tuple[str, str], list[str]] = defaultdict(list)
    union = pd.read_csv(REFERENCE_REPO / "data/inputs/literature/meaningful_primary_findings_union.csv")
    for row in union.itertuples(index=False):
        for cell in json.loads(row.supported_cell_types_json or "[]"):
            if cell in univ.get(row.gene_target, ()):
                reviewed[(row.gene_target, cell)].append(normalize_flag(row.flag))
    prod: dict[tuple[str, str], list[str]] = defaultdict(list)
    reports = REFERENCE_REPO / "data/runs/reports"
    for line in (reports / "july/reports.jsonl").read_text().splitlines():
        rep = json.loads(line)
        t = rep["gene_target"]
        for f in _appendix(rep["report"], "Biological Findings JSONL"):
            if isinstance(f.get("lit_direction"), str):
                for cell in f.get("cell_types") or []:
                    if cell in univ.get(t, ()):
                        prod[(t, cell)].append(normalize_flag(f["lit_direction"]))
    refs = {}
    for line in (reports / "june/reports.jsonl").read_text().splitlines():
        rep = json.loads(line)
        refs[rep["gene_target"]] = len(_appendix(rep["report"], "References JSONL", strict=True))
    return {**reviewed, **{k: v for k, v in prod.items() if k not in reviewed}}, set(reviewed), refs


def score_single_campaign(campaign: str, winners: dict[str, str | None], read=None) -> list[dict]:
    """Single-arm summaries for a ``scaling start`` campaign. ``winners``: task_id -> accepted attempt (the
    workflow's collect_only result); ``read(campaign, task_id, attempt, rel)`` returns a file's text."""
    if read is None:
        import modal

        fn = modal.Function.from_name("discovery1000", "read_run_file")
        read = fn.remote  # noqa: E731
    univ = universe()
    assigned = {(r["seed"], r["scale"]): sum(len(univ.get(t, ())) for t in r["targets"]) for r in paper_runs()}
    out = []
    for task_id, attempt in sorted(winners.items()):
        m = re.search(r"s(\d{3})-n(\d{4})$", task_id)
        if not m or not attempt:
            continue
        rows = [json.loads(x) for x in read(campaign, task_id, attempt, "q3_cell_type_specificity.jsonl").splitlines()
                if x.strip()]
        refs = [x for x in read(campaign, task_id, attempt, "q3_references.jsonl").splitlines() if x.strip()]
        seed, scale = int(m.group(1)), int(m.group(2))
        out.append(single_summary(rows, len(refs), seed, scale, assigned[(seed, scale)]))
    return out


def release_distributed_inputs(release: Path, adjudication_items: list[dict], univ: dict[str, set[str]]
                               ) -> tuple[dict, set, dict[str, int]]:
    """Our distributed arm from a main-wave release: findings ledger placements (grader flags where the finding
    was adjudicated) and per-unit reference counts from the references ledger."""
    findings = [json.loads(x) for x in (release / "ledgers/findings.jsonl").read_text().splitlines() if x.strip()]
    adjudicated = {it["source_item"]: it["flag"] for it in adjudication_items
                   if it.get("release") == release.name and it.get("flag")}
    placements, reviewed = placements_from_findings(findings, adjudicated, univ)
    refs = Counter(json.loads(x)["unit_id"] for x in (release / "ledgers/references.jsonl").read_text().splitlines()
                   if x.strip())
    return placements, reviewed, dict(refs)
