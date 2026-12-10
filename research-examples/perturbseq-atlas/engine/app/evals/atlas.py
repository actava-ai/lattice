"""Deterministic Markdown atlas for a published release (no model calls).

Every statement in the atlas is copied from a ledger row and carries its ``unit:id`` so it can be traced
back to evidence rows and, from there, to the data view.
"""

from __future__ import annotations

import json
from collections import defaultdict
from pathlib import Path

from app.packs import Pack


def _load(release: Path, ledger: str) -> list[dict]:
    p = release / f"ledgers/{ledger}.jsonl"
    return [json.loads(line) for line in p.read_text().splitlines()] if p.exists() else []


def _cell(v) -> str:
    if isinstance(v, list):
        return ", ".join(str(x) for x in v)
    return "" if v is None else str(v).replace("|", "/").replace("\n", " ")


def build_atlas(release: Path, pack: Pack) -> str:
    manifest = json.loads((release / "release.json").read_text())
    led = {s.ledger: _load(release, s.ledger) for s in pack.sections}
    findings, nulls, refs = led["findings"], led.get("null_findings", []), led["references"]
    units = sorted({r["unit_id"] for r in findings} | {r["unit_id"] for r in nulls})
    by_unit = defaultdict(list)
    for f in findings:
        by_unit[f["unit_id"]].append(f)

    edges = defaultdict(set)  # unit -> comparators that are themselves units in this release
    for f in findings:
        for c in f.get("comparators") or []:
            if c in units and c != f["unit_id"]:
                edges[f["unit_id"]].add(c)
    mutual = sorted({tuple(sorted((a, b))) for a, bs in edges.items() for b in bs if a in edges.get(b, set())})

    out = [f"# Reasoning Atlas — release `{manifest['release_id']}`", "",
           f"Pack `{manifest.get('pack_id')}` {manifest.get('pack_version')} · {len(units)} units · "
           f"{len(findings)} findings · {len(nulls)} null-cause findings · {len(refs)} references", "",
           "Every row cites `unit:finding_id` and its evidence ids; literature-grounded hypotheses are not validated "
           "mechanisms.", "", "## Cross-unit links", ""]
    if mutual:
        out += [f"- **{a} ↔ {b}** (each names the other as a comparator)" for a, b in mutual]
    one_way = sorted((a, b) for a, bs in edges.items() for b in bs if (min(a, b), max(a, b)) not in mutual)
    out += [f"- {a} → {b}" for a, b in one_way]
    if not mutual and not one_way:
        out.append("- none")
    out += ["", "## Units", ""]
    for u in units:
        out += [f"### {u}", "", "| id | type | confidence | literature | summary | evidence |",
                "|---|---|---|---|---|---|"]
        for f in by_unit[u]:
            out.append(f"| {u}:{f.get('finding_id')} | {_cell(f.get('finding_type'))} | {_cell(f.get('confidence'))} | "
                       f"{_cell(f.get('lit_direction'))}/{_cell(f.get('lit_novelty'))} | {_cell(f.get('summary'))} | "
                       f"{_cell(f.get('evidence_ids'))} |")
        un = [n for n in nulls if n["unit_id"] == u]
        if un:
            out += ["", "Null-cause findings:", ""]
            out += [f"- {u}:{n.get('finding_id')} — `{_cell(n.get('null_cause'))}` (trust `{_cell(n.get('trust'))}`): "
                    f"{_cell(n.get('summary'))}" for n in un]
        ur = [r for r in refs if r["unit_id"] == u]
        if ur:
            out += ["", "References: " + "; ".join(f"{r.get('ref_id')} {_cell(r.get('url') or r.get('citation'))}"
                                                     for r in ur)]
        out.append("")
    return "\n".join(out)
