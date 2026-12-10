"""Orchestrator-side derived inputs for query tasks (small files computed from views)."""

from __future__ import annotations

from collections.abc import Callable

from app.packs import Pack
from app.query.tasks import load_evals


def derive_input(pack: Pack, name: str, deg_counts: Callable[[str, str, float], dict]) -> str:
    """Return CSV text for derived input ``name``; ``deg_counts(view, context, fdr)`` -> {unit: {"n_all": int}}."""
    spec = load_evals(pack)["derived"][name]
    if spec["kind"] != "deg_counts":
        raise ValueError(f"unknown derived kind {spec['kind']}")
    counts = deg_counts(spec["view"], spec["context"], spec["fdr"])
    rows = sorted((u, c["n_all"]) for u, c in counts.items() if not pack.is_control(u))
    head = ",".join(spec["columns"])
    return head + "\n" + "".join(f"{u},{n}\n" for u, n in rows)
