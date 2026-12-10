"""Build an immutable wave release from the accepted attempt of each unit task.

Inputs are attempt directories (``<runs_root>/<campaign>/<task_id>/<attempt_id>/``) that passed the
integrity check and validation. Output (via ``publish_release``) is::

    releases/<release_id>/
      release.json
      reports/reports.jsonl            {unit_id, task_id, attempt_id, report}
      ledgers/<ledger>.jsonl           {unit_id, ...row}   (one file per pack section)
      indexes/findings_fts.sqlite3     BM25 over findings + null findings
      attempts/attempts.jsonl          provenance per unit (model, cost, turns, hashes)
"""

from __future__ import annotations

import json
import shutil
import tempfile
from dataclasses import dataclass
from pathlib import Path

from app.corpus.extract import extract_sections
from app.corpus.fts import IndexSpec, build_index
from app.fs.publisher import publish_release
from app.fs.runs import verify_attempt
from app.fs.validation import validate_report_text
from app.packs import Pack


@dataclass
class Winner:
    unit_id: str
    task_id: str
    attempt_id: str
    path: Path


class ReleaseBuildError(RuntimeError):
    pass


def select_winners(runs_root: Path, campaign: str, tasks: dict[str, str]) -> tuple[list[Winner], dict]:
    """Pick the earliest accepted, integrity-clean attempt per task. ``tasks`` maps task_id -> unit_id.

    Returns winners plus an audit of every attempt seen (duplicates/late attempts stay on disk for audit).
    """
    winners, audit = [], {}
    for task_id, unit_id in sorted(tasks.items()):
        tdir = runs_root / campaign / task_id
        seen = []
        chosen = None
        for adir in sorted(tdir.glob("attempt_*")) if tdir.exists() else []:
            problems = verify_attempt(adir)
            status = json.loads((adir / "DONE.json").read_text())["status"] if (adir / "DONE.json").exists() else None
            seen.append({"attempt_id": adir.name, "status": status, "integrity": problems})
            if chosen is None and status == "accepted" and not problems:
                chosen = Winner(unit_id, task_id, adir.name, adir)
        n_accepted = sum(1 for s in seen if s["status"] == "accepted")
        audit[task_id] = {"unit_id": unit_id, "attempts": seen, "winner": chosen.attempt_id if chosen else None,
                          "duplicate_accepted": max(0, n_accepted - 1)}
        if chosen:
            winners.append(chosen)
    return winners, audit


def _integrity(pack: Pack) -> dict:
    ledgers = {s.kind: s.ledger for s in pack.sections}
    joins = []
    for s in pack.sections:
        if s.kind in ("finding", "null_finding", "derived_view"):
            joins.append({"from_artifacts": [s.ledger], "field": "evidence_ids", "to_artifacts": [ledgers["evidence"]],
                          "to_field": "evidence_id", "scope_field": "unit_id"})
            joins.append({"from_artifacts": [s.ledger], "field": "ref_ids", "to_artifacts": [ledgers["reference"]],
                          "to_field": "ref_id", "scope_field": "unit_id"})
    finding_ledgers = [s.ledger for s in pack.sections if s.kind in ("finding", "null_finding")]
    for s in pack.sections:
        if s.kind == "derived_view":
            joins.append({"from_artifacts": [s.ledger], "field": "finding_ids", "to_artifacts": finding_ledgers,
                          "to_field": "finding_id", "scope_field": "unit_id"})
    return {
        "target_membership": [{"artifacts": [s.ledger for s in pack.sections], "field": "unit_id",
                               "reports_artifact": "reports", "report_field": "unit_id"}],
        "joins": joins,
    }


def build_wave_release(
    pack: Pack, winners: list[Winner], audit: dict, releases_root: Path, release_id: str, meta: dict | None = None
) -> Path:
    if not winners:
        raise ReleaseBuildError("no accepted attempts to publish")
    staging = Path(tempfile.mkdtemp(prefix="release-staging-"))
    try:
        (staging / "reports").mkdir()
        (staging / "ledgers").mkdir()
        (staging / "indexes").mkdir()
        (staging / "attempts").mkdir()
        rows: dict[str, list[dict]] = {s.ledger: [] for s in pack.sections}
        with open(staging / "reports/reports.jsonl", "w") as rep_fh, \
                open(staging / "attempts/attempts.jsonl", "w") as att_fh:
            for w in sorted(winners, key=lambda w: w.unit_id):
                report = (w.path / "report.md").read_text()
                # Re-validate at publication time: acceptance must not depend on the worker's own verdict.
                res = validate_report_text(w.unit_id, report, pack)
                if not res.ok:
                    raise ReleaseBuildError(f"{w.unit_id}/{w.attempt_id} fails validation at publish: "
                                            f"{[str(e) for e in res.errors[:5]]}")
                rep_fh.write(json.dumps({"unit_id": w.unit_id, "task_id": w.task_id, "attempt_id": w.attempt_id,
                                         "report": report}) + "\n")
                ex = json.loads((w.path / "execution.json").read_text())
                done = json.loads((w.path / "DONE.json").read_text())
                att_fh.write(json.dumps({
                    "unit_id": w.unit_id, "task_id": w.task_id, "attempt_id": w.attempt_id,
                    "cost_usd": ex.get("cost_usd"), "wall_s": ex.get("wall_s"),
                    "turns": [{k: t.get(k) for k in ("kind", "model", "cli_version", "num_turns", "cost_usd",
                                                     "literature_calls", "session_id")} for t in ex["turns"]],
                    "pack_sha256": ex.get("pack_sha256"), "data_view": ex.get("data_view"),
                    "report_sha256": done["artifacts"].get("report.md"),
                    "attempts_seen": audit.get(w.task_id, {}).get("attempts", []),
                }) + "\n")
                extracted = extract_sections(w.unit_id, report, [s.heading for s in pack.sections])
                for s in pack.sections:
                    for r in extracted.sections[s.heading]:
                        rows[s.ledger].append({"unit_id": w.unit_id, **r})
        for ledger, rs in rows.items():
            with open(staging / f"ledgers/{ledger}.jsonl", "w") as fh:
                fh.writelines(json.dumps(r) + "\n" for r in rs)
        finding_rows = [r for s in pack.sections if s.kind in ("finding", "null_finding") for r in rows[s.ledger]]
        build_index(finding_rows, IndexSpec("unit_id", "finding_id", ("summary", "why_it_matters"),
                                            ("finding_type", "confidence", "evidence_ids", "ref_ids")),
                    staging / "indexes/findings_fts.sqlite3", {"release_id": release_id})
        (staging / "audit.json").write_text(json.dumps(audit, indent=2) + "\n")

        artifacts = {
            "reports": {"path": "reports/reports.jsonl", "kind": "unit_reports", "format": "jsonl"},
            "attempts": {"path": "attempts/attempts.jsonl", "kind": "provenance", "format": "jsonl"},
            "audit": {"path": "audit.json", "kind": "attempt_audit", "format": "json"},
            "findings_fts": {"path": "indexes/findings_fts.sqlite3", "kind": "fts5_index", "format": "sqlite"},
            **{s.ledger: {"path": f"ledgers/{s.ledger}.jsonl", "kind": f"ledger:{s.kind}", "format": "jsonl"}
               for s in pack.sections},
        }
        return publish_release(staging, releases_root, release_id, artifacts, _integrity(pack),
                               pack_id=pack.pack_id, pack_version=pack.version, pack_sha256=pack.digest(),
                               units=len(winners), **(meta or {}))
    finally:
        shutil.rmtree(staging, ignore_errors=True)


def merge_releases(pack: Pack, sources: list[Path], releases_root: Path, release_id: str) -> Path:
    """Publish one release from disjoint wave releases (e.g. tranches of the same wave). Reports, provenance and
    ledgers are concatenated, the audit is merged and the findings index is rebuilt; every source is verified
    first and must have been produced from the same pack digest."""
    from app.fs.publisher import verify_release

    metas = []
    for src in sources:
        rep = verify_release(src)
        if not rep.ok:
            raise ReleaseBuildError(f"{src.name} fails verification: {rep.errors[:3]}")
        metas.append(json.loads((src / "release.json").read_text()))
    # Tranches may straddle a pack revision that only touched evaluation files, so require the same pack id and
    # version and record every digest (unit prompts/skills are additionally pinned per attempt in provenance).
    versions = {(m.get("pack_id"), m.get("pack_version")) for m in metas}
    if len(versions) != 1:
        raise ReleaseBuildError(f"sources come from different packs: {sorted(map(str, versions))}")
    staging = Path(tempfile.mkdtemp(prefix="release-merge-"))
    try:
        seen: dict[str, str] = {}
        for sub in ("reports", "ledgers", "indexes", "attempts"):
            (staging / sub).mkdir()
        audit: dict = {}
        for src, m in zip(sources, metas, strict=True):
            for line in (src / "reports/reports.jsonl").read_text().splitlines():
                u = json.loads(line)["unit_id"]
                if u in seen:
                    raise ReleaseBuildError(f"unit {u} is in both {seen[u]} and {m['release_id']}")
                seen[u] = m["release_id"]
            for rel in ["reports/reports.jsonl", "attempts/attempts.jsonl",
                        *[f"ledgers/{s.ledger}.jsonl" for s in pack.sections]]:
                with open(staging / rel, "a") as out, open(src / rel) as fh:
                    shutil.copyfileobj(fh, out)
            for k, v in json.loads((src / "audit.json").read_text()).items():
                audit[f"{m['release_id']}/{k}"] = v
        finding_rows = [json.loads(x) for s in pack.sections if s.kind in ("finding", "null_finding")
                        for x in (staging / f"ledgers/{s.ledger}.jsonl").read_text().splitlines() if x.strip()]
        build_index(finding_rows, IndexSpec("unit_id", "finding_id", ("summary", "why_it_matters"),
                                            ("finding_type", "confidence", "evidence_ids", "ref_ids")),
                    staging / "indexes/findings_fts.sqlite3", {"release_id": release_id})
        (staging / "audit.json").write_text(json.dumps(audit, indent=2) + "\n")
        artifacts = {
            "reports": {"path": "reports/reports.jsonl", "kind": "unit_reports", "format": "jsonl"},
            "attempts": {"path": "attempts/attempts.jsonl", "kind": "provenance", "format": "jsonl"},
            "audit": {"path": "audit.json", "kind": "attempt_audit", "format": "json"},
            "findings_fts": {"path": "indexes/findings_fts.sqlite3", "kind": "fts5_index", "format": "sqlite"},
            **{s.ledger: {"path": f"ledgers/{s.ledger}.jsonl", "kind": f"ledger:{s.kind}", "format": "jsonl"}
               for s in pack.sections},
        }
        return publish_release(staging, releases_root, release_id, artifacts, _integrity(pack),
                               pack_id=pack.pack_id, pack_version=pack.version,
                               pack_sha256=sorted({str(m.get("pack_sha256")) for m in metas}),
                               units=len(seen), merged_from=[m["release_id"] for m in metas],
                               campaign_id=",".join(sorted({str(m.get("campaign_id")) for m in metas})))
    finally:
        shutil.rmtree(staging, ignore_errors=True)
