"""Integrity checks for one task attempt directory (``runs/<campaign>/<task>/<attempt>/``)."""

from __future__ import annotations

import json
from pathlib import Path

from app.fs.publisher import sha256_file

REQUIRED_PROVENANCE = ("task_id", "status", "config", "turns", "cost_usd", "validation", "unit_id", "pack",
                       "pack_version", "pack_sha256", "data_view", "campaign_id", "attempt_id")
REQUIRED_TURN_FIELDS = ("session_id", "model", "cli_version", "num_turns", "cost_usd")


# Agents sometimes leave multi-GB scratch caches (pickled matrices) in analysis/. They are never part of a release;
# hashing them over a network volume made publication of a 100-unit wave exceed an hour. Above this size an
# artifact is checked for presence only. (New attempts no longer persist such files: see runner.run_task.)
LARGE_ARTIFACT_BYTES = 25 * 1024 * 1024


def verify_attempt(d: Path) -> list[str]:
    """Return problems; empty means DONE.json, artifacts, and provenance are consistent."""
    problems: list[str] = []
    done_p = d / "DONE.json"
    if not done_p.is_file():
        return ["DONE.json missing (attempt incomplete)"]
    done = json.loads(done_p.read_text())
    listed = done.get("artifacts", {})
    for rel, digest in listed.items():
        p = d / rel
        if not p.is_file():
            problems.append(f"artifact missing: {rel}")
        elif p.stat().st_size > LARGE_ARTIFACT_BYTES:
            continue
        elif sha256_file(p) != digest:
            problems.append(f"artifact hash mismatch: {rel}")
    present = {str(p.relative_to(d)) for p in d.rglob("*") if p.is_file() and p.name != "DONE.json"}
    for extra in sorted(present - set(listed)):
        problems.append(f"unlisted file: {extra}")
    ex_p = d / "execution.json"
    if not ex_p.is_file():
        return problems + ["execution.json missing"]
    ex = json.loads(ex_p.read_text())
    problems += [f"provenance field missing: {k}" for k in REQUIRED_PROVENANCE if k not in ex]
    for i, t in enumerate(ex.get("turns", [])):
        # A turn killed at its timeout emits no result event: turn count and cost are unknown, not missing
        # provenance (the attempt records cost_unknown and admission charged its reserved budget).
        exempt = {"num_turns", "cost_usd"} if t.get("timed_out") else set()
        problems += [f"turn {i} lacks {k}" for k in REQUIRED_TURN_FIELDS
                     if k not in exempt and t.get(k) in (None, "")]
    if done.get("status") != ex.get("status"):
        problems.append("status differs between DONE.json and execution.json")
    for f in ("prompt.md", "events.jsonl"):
        if not (d / f).is_file():
            problems.append(f"{f} missing")
    return problems
