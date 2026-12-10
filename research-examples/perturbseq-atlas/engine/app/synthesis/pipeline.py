"""Orchestrator-side steps of claim synthesis over a frozen unit-wave release.

    prepare_proposals   release ledgers -> neighborhoods -> claim_proposal tasks (written to disk)
    prepare_consolidation  proposal answers -> proposals -> components -> claim_consolidation tasks
    finalize_release    consolidation answers -> claims layer -> immutable claims release

Task specs can be large (neighborhoods carry finding text and evidence), so they live on disk under the work
directory and Temporal carries only ``task_ref`` stubs.
"""

from __future__ import annotations

import json
from pathlib import Path

from app.fs.publisher import describe_artifact, publish_release
from app.packs import Pack
from app.query.tasks import build_item_tasks, load_query_spec, write_task_stubs
from app.synthesis.claims import (
    component_items,
    finalize,
    neighborhood_items,
    proposal_components,
    proposals_from_answers,
    write_jsonl,
)
from app.synthesis.neighborhoods import DEFAULT_CONFIG, NeighborhoodConfig, build_neighborhoods


def _ledger(release: Path, name: str) -> list[dict]:
    p = release / f"ledgers/{name}.jsonl"
    return [json.loads(x) for x in p.read_text().splitlines() if x.strip()] if p.exists() else []


def _write_tasks(tasks: list[dict], work: Path) -> list[dict]:
    return write_task_stubs(tasks, work / "tasks")


def _batches(items: list[dict], size: int, prefix: str) -> list[dict]:
    return [{"batch_id": f"{prefix}{i // size + 1:04d}", "view": None, "units": [], "items": items[i:i + size]}
            for i in range(0, len(items), size)]


def prepare_proposals(release: Path, pack: Pack, work: Path, campaign: str, batch_size: int = 8,
                      cfg: NeighborhoodConfig = DEFAULT_CONFIG) -> list[dict]:
    findings = _ledger(release, "findings")
    nbhds = build_neighborhoods(findings, cfg)
    work.mkdir(parents=True, exist_ok=True)
    write_jsonl(work / "neighborhoods.jsonl", nbhds)
    items = neighborhood_items(nbhds, findings, _ledger(release, "evidence"))
    spec = load_query_spec(pack, "claim_proposal")
    return _write_tasks(build_item_tasks(pack, spec, _batches(items, batch_size, "nb"), campaign=campaign), work)


def prepare_consolidation(release: Path, pack: Pack, work: Path, campaign: str, answers: dict[str, str | None],
                          batch_size: int = 6) -> list[dict]:
    records = [json.loads(x) for text in answers.values() if text for x in text.splitlines() if x.strip()]
    proposals = proposals_from_answers(records)
    write_jsonl(work / "proposals.jsonl", proposals)
    comps = proposal_components(proposals)
    (work / "components.json").write_text(json.dumps([[p["proposal_id"] for p in c] for c in comps]))
    items = component_items(comps, _ledger(release, "findings"))
    spec = load_query_spec(pack, "claim_consolidation")
    return _write_tasks(build_item_tasks(pack, spec, _batches(items, batch_size, "cc"), campaign=campaign), work)


def finalize_release(release: Path, work: Path, answers: dict[str, str | None], releases_root: Path,
                     release_id: str, meta: dict | None = None) -> dict:
    findings = _ledger(release, "findings")
    nbhds = [json.loads(x) for x in (work / "neighborhoods.jsonl").read_text().splitlines()]
    proposals = [json.loads(x) for x in (work / "proposals.jsonl").read_text().splitlines() if x.strip()] \
        if (work / "proposals.jsonl").exists() else []
    by_id = {p["proposal_id"]: p for p in proposals}
    comps = [[by_id[i] for i in c] for c in json.loads((work / "components.json").read_text())] \
        if (work / "components.json").exists() else []
    records = [json.loads(x) for text in answers.values() if text for x in text.splitlines() if x.strip()]
    out = finalize(findings, nbhds, proposals, comps, records)
    staging = work / "staging"
    files = {"neighborhoods": nbhds, "proposals": proposals, "proposal_dispositions": out["proposal_dispositions"],
             "claims": out["claims"], "contributions": out["contributions"],
             "finding_dispositions": out["finding_dispositions"], "dropped_claims": out["dropped_claims"]}
    for name, rows in files.items():
        write_jsonl(staging / f"claims/{name}.jsonl", rows)
    (staging / "claims/build.json").write_text(json.dumps({"source_release": release.name, "counts": out["counts"]},
                                                          indent=1))
    artifacts = {name: describe_artifact(staging, f"claims/{name}.jsonl", "claims", "jsonl") for name in files}
    artifacts["build"] = describe_artifact(staging, "claims/build.json", "build", "json")
    path = publish_release(staging, releases_root, release_id, artifacts, None,
                           source_release=release.name, **(meta or {}))
    return {"release_id": release_id, "path": str(path), "counts": out["counts"]}
