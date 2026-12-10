"""Deterministic re-check of numeric claims in a release's evidence ledger against the data view.

The pack supplies the claim extractor and comparison (``extract_numeric_claims`` / ``check_numeric_claim`` in its
scorers); the engine supplies the loop and a ``lookup`` that returns actual rows (``unit``, ``context``,
``feature``, ``lfc``, ``padj``) for (unit, context, feature) keys. The pack's ``columns`` name the view columns.
"""

from __future__ import annotations

import json
import re
from collections import Counter
from collections.abc import Callable
from pathlib import Path

from app.packs import Pack
from app.query.tasks import load_scorers

Lookup = Callable[[list[list[str]]], list[dict]]


def verify_numeric_claims(release: Path, pack: Pack, lookup: Lookup, screen_units: set[str] | None = None) -> dict:
    """``screen_units``: perturbation names; numbers attributed to them are ambiguous and skipped.

    A claim that fails against its own unit is retried against the other perturbations the same evidence row
    names (e.g. a positive-control comparator described as "Srebf2 knockdown"). A hit there is reported as
    ``match_other_unit``: the number is right but the row does not say which perturbation it belongs to. It is
    counted apart from ``match`` and excluded from ``match_rate``, which stays the strict own-unit rate.
    """
    s = load_scorers(pack)
    screen = frozenset(screen_units or ())
    rows = [json.loads(x) for x in (release / "ledgers/evidence.jsonl").read_text().splitlines()]
    claims, named = [], {}
    for r in rows:
        cs = s.extract_numeric_claims(r, screen)
        claims += cs
        if cs:
            named[(r["unit_id"], r["evidence_id"])] = sorted(_mentioned(r, screen) - {r["unit_id"]})
    actual = _lookup(lookup, [(c["unit_id"], c["cell_type"], c["gene"]) for c in claims])
    for c in claims:
        c["result"] = s.check_numeric_claim(c, actual.get((c["unit_id"], c["cell_type"], c["gene"])))
    retry = [c for c in claims if c["result"] != "match" and named.get((c["unit_id"], c["evidence_id"]))]
    other = _lookup(lookup, [(u, c["cell_type"], c["gene"]) for c in retry
                             for u in named[(c["unit_id"], c["evidence_id"])]])
    for c in retry:
        hits = [u for u in named[(c["unit_id"], c["evidence_id"])]
                if s.check_numeric_claim(c, other.get((u, c["cell_type"], c["gene"]))) == "match"]
        if hits:
            c["result"], c["matched_unit"] = "match_other_unit", hits[0]
    per_unit: dict[str, Counter] = {}
    for c in claims:
        per_unit.setdefault(c["unit_id"], Counter())[c["result"]] += 1
    tot = Counter(c["result"] for c in claims)
    checked = tot["match"] + tot["mismatch"]
    return {"release": release.name, "evidence_rows": len(rows), "claims": len(claims),
            **{k: tot[k] for k in ("match", "mismatch", "not_found", "match_other_unit")},
            "match_rate": tot["match"] / checked if checked else None,
            "per_unit": {u: dict(v) for u, v in sorted(per_unit.items())},
            "mismatches": [c for c in claims if c["result"] == "mismatch"][:50],
            "mismatch_keys": sorted({(c["unit_id"], c["evidence_id"]) for c in claims if c["result"] == "mismatch"})}


def _mentioned(row: dict, screen: frozenset[str]) -> set[str]:
    text = " ".join(str(row.get(k) or "") for k in ("evidence_slug", "description", "statistics"))
    genes = row.get("genes") if isinstance(row.get("genes"), list) else []
    words = set(re.findall(r"[A-Za-z][A-Za-z0-9]*", text.replace("_", " ")) + genes)
    words |= set(re.findall(r"[A-Za-z][A-Za-z0-9_.-]*[A-Za-z0-9]", text))  # unit ids with guide suffixes (ACACA_P1)
    # A bare gene symbol also names that gene's guide-level units (SLC25A20 -> SLC25A20_P1, SLC25A20_P2).
    by_gene: dict[str, set[str]] = {}
    for u in screen:
        if "_" in u:
            by_gene.setdefault(u.split("_", 1)[0], set()).add(u)
    return {w for w in words if w in screen} | {u for w in words for u in by_gene.get(w, ())}


def _lookup(lookup: Lookup, keys: list[tuple[str, str, str]]) -> dict:
    keys = sorted(set(keys))
    if not keys:
        return {}
    return {(r["unit"], r["context"], r["feature"]): r for r in lookup([list(k) for k in keys])}
