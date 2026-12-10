"""R3 identity-shuffle analysis (paper Fig. 2H) over adjudicated findings from our three arms.

Arms: ``unshuffled`` (true labels, full view), ``within`` (labels permuted among screen targets), ``out``
(labels replaced by out-of-screen genes). The same source response profiles appear in every arm. If agents
reason from the data rather than from what they already believe about the gene names, literature agreement
should collapse under relabeling. Memorized source results would keep "agreeing".
"""

from __future__ import annotations

from collections import Counter

PAPER = {"primary_agree": {"unshuffled": 29.3, "within": 13.2, "out": 6.1},
         "primary_no_literature": {"unshuffled": 29.9, "within": 43.5, "out": 61.0}}
FLAGS = ("agree", "inferred", "disagree", "no_literature")


def _dist(rows: list[dict]) -> dict:
    c = Counter(r["flag"] for r in rows)
    n = len(rows)
    return {"n": n, **{f: round(100 * c[f] / n, 1) if n else None for f in FLAGS}}


def r3_table(items: list[dict], plan: dict, signal_bins: dict[str, str] | None = None) -> dict:
    """``items``: adjudication score items with ``source_item`` ("unit:finding"), ``release``, ``flag``,
    ``admissibility``; ``plan``: ``r3_arms`` output (``source`` maps each arm's unit to its source profile)."""
    rel_arm = plan["release_arms"]  # release name -> arm
    rows = []
    for it in items:
        arm = rel_arm.get(it.get("release"))
        if arm is None:
            continue
        unit = it["source_item"].rsplit(":", 1)[0]
        src = plan[arm]["source"].get(unit)
        if src is None:  # a main-wave unit that is not one of the R3 source profiles
            continue
        rows.append({**it, "arm": arm, "unit": unit, "source_profile": src,
                     "signal_bin": (signal_bins or {}).get(src)})
    out = {"all": {}, "primary": {}, "by_signal_bin_primary": {}, "paper": PAPER}
    for arm in ("unshuffled", "within", "out"):
        a = [r for r in rows if r["arm"] == arm]
        out["all"][arm] = _dist(a)
        out["primary"][arm] = _dist([r for r in a if r["admissibility"] == "load_bearing"])
        out["by_signal_bin_primary"][arm] = {b: _dist([r for r in a if r["admissibility"] == "load_bearing"
                                                       and r["signal_bin"] == b])
                                             for b in sorted({r["signal_bin"] for r in rows if r["signal_bin"]})}
    out["units_per_arm"] = {arm: len({r["unit"] for r in rows if r["arm"] == arm}) for arm in ("unshuffled", "within",
                                                                                                 "out")}
    return out
