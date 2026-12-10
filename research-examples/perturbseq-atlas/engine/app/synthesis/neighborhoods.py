"""Deterministic discovery neighborhoods over a release's findings (retrieval for claim synthesis).

A neighborhood is a small packet (2..6) of findings from >= 2 units that a synthesis agent reads together.
Neighborhoods are built from *seed pairs* found by typed retrieval lanes:

- ``explicit_reciprocal``: finding A (unit u) names unit v as a comparator and a finding of v names u;
- ``explicit_one_sided``: A names v, and v's most textually similar finding is paired with A;
- ``shared_genes``: two findings of different units name >= ``min_shared_genes`` of the same response genes;
- ``global_semantic_neighbor``: TF-IDF cosine nearest neighbors across units (above ``min_cosine``).

Lanes are a reading order only. Topology and multiplicity are never biological evidence.
"""

from __future__ import annotations

import hashlib
import math
import re
from collections import Counter, defaultdict
from dataclasses import dataclass

_TOKEN = re.compile(r"[A-Za-z][A-Za-z0-9\-]{1,}")
_STOP = frozenset("""a an and are as at be been but by for from has have in into is it its of on or that the
this to was were which with within without not no than across both between more less only also while whereas
these those their there than then such per via over under among than""".split())

LANES = ("explicit_reciprocal", "explicit_one_sided", "shared_genes", "global_semantic_neighbor")


@dataclass(frozen=True)
class NeighborhoodConfig:
    candidate_types: tuple[str, ...] | None = None  # None = every biological finding type
    # Defaults chosen on the reference paper's 8,718-finding ledger: 4,472 neighborhoods covering 99.6% of the
    # paper's claim-contributing findings and 80.7% of its cross-unit claim pairs (its own neighborhoods: 91.1%).
    min_shared_genes: int = 3
    max_gene_df: int = 20  # genes named by more findings than this (immediate-early, housekeeping) link nothing
    one_sided_min_cosine: float = 0.20  # a one-sided mention pairs with v's best-matching finding only above this
    semantic_k: int = 3
    min_cosine: float = 0.25
    max_size: int = 6
    max_neighborhoods_per_finding: int = 4  # bounds work for hub findings


def doc_id(f: dict) -> str:
    return f"{f['unit_id']}:{f['finding_id']}"


def _text(f: dict) -> str:
    parts = [f.get("summary") or "", f.get("why_it_matters") or "", " ".join(f.get("genes") or [])]
    return " ".join(parts)


def _tokens(text: str) -> list[str]:
    return [t.lower() for t in _TOKEN.findall(text) if t.lower() not in _STOP]


def _tfidf(docs: list[list[str]]) -> list[dict[str, float]]:
    df = Counter(t for d in docs for t in set(d))
    n = len(docs)
    out = []
    for d in docs:
        tf = Counter(d)
        v = {t: (1 + math.log(c)) * math.log((1 + n) / (1 + df[t])) for t, c in tf.items()}
        norm = math.sqrt(sum(x * x for x in v.values())) or 1.0
        out.append({t: x / norm for t, x in v.items()})
    return out


def _semantic_pairs(fs: list[dict], k: int, min_cos: float) -> set[tuple[str, str]]:
    vecs = _tfidf([_tokens(_text(f)) for f in fs])
    inverted: dict[str, list[tuple[int, float]]] = defaultdict(list)
    for i, v in enumerate(vecs):
        for t, x in v.items():
            inverted[t].append((i, x))
    pairs = set()
    for i, v in enumerate(vecs):
        scores: dict[int, float] = defaultdict(float)
        for t, x in v.items():
            for j, y in inverted[t]:
                if j != i and fs[j]["unit_id"] != fs[i]["unit_id"]:
                    scores[j] += x * y
        best = sorted(((s, doc_id(fs[j])) for j, s in scores.items() if s >= min_cos), key=lambda p: (-p[0], p[1]))
        for _, d in best[:k]:
            pairs.add(tuple(sorted((doc_id(fs[i]), d))))
    return pairs


DEFAULT_CONFIG = NeighborhoodConfig()


def seed_pairs(findings: list[dict], cfg: NeighborhoodConfig = DEFAULT_CONFIG) -> dict[tuple[str, str], set[str]]:
    """Return {(doc_a, doc_b): {lanes}} over candidate findings (doc ids sorted within a pair)."""
    fs = [f for f in findings if cfg.candidate_types is None or f.get("finding_type") in cfg.candidate_types]
    fs = sorted(fs, key=doc_id)
    by_unit: dict[str, list[dict]] = defaultdict(list)
    for f in fs:
        by_unit[f["unit_id"]].append(f)
    units = set(by_unit)
    pairs: dict[tuple[str, str], set[str]] = defaultdict(set)

    def add(a: str, b: str, lane: str) -> None:
        if a != b and a.split(":")[0] != b.split(":")[0]:
            pairs[tuple(sorted((a, b)))].add(lane)

    vecs = {doc_id(f): v for f, v in zip(fs, _tfidf([_tokens(_text(f)) for f in fs]), strict=True)}

    def cos(a: str, b: str) -> float:
        va, vb = vecs[a], vecs[b]
        return sum(x * vb.get(t, 0.0) for t, x in va.items())

    for f in fs:
        u = f["unit_id"]
        for v in sorted({c for c in (f.get("comparators") or []) if c in units and c != u}):
            back = [g for g in by_unit[v] if u in (g.get("comparators") or [])]
            if back:
                for g in back:
                    add(doc_id(f), doc_id(g), "explicit_reciprocal")
            else:
                g = max(by_unit[v], key=lambda g: (cos(doc_id(f), doc_id(g)), doc_id(g)))
                if cos(doc_id(f), doc_id(g)) >= cfg.one_sided_min_cosine:
                    add(doc_id(f), doc_id(g), "explicit_one_sided")

    gene_index: dict[str, list[dict]] = defaultdict(list)
    for f in fs:
        for gname in set(f.get("genes") or []) - {f["unit_id"]}:
            gene_index[gname].append(f)
    shared: Counter = Counter()
    for members in gene_index.values():
        if len(members) > cfg.max_gene_df:
            continue
        for i, a in enumerate(members):
            for b in members[i + 1:]:
                if a["unit_id"] != b["unit_id"]:
                    shared[tuple(sorted((doc_id(a), doc_id(b))))] += 1
    for pair, n in shared.items():
        if n >= cfg.min_shared_genes:
            add(*pair, "shared_genes")

    for pair in _semantic_pairs(fs, cfg.semantic_k, cfg.min_cosine):
        add(*pair, "global_semantic_neighbor")
    return dict(pairs)


def build_neighborhoods(findings: list[dict], cfg: NeighborhoodConfig = DEFAULT_CONFIG) -> list[dict]:
    """Group seed pairs into bounded packets. Deterministic: same findings -> same neighborhoods and ids."""
    pairs = seed_pairs(findings, cfg)
    adj: dict[str, dict[str, set[str]]] = defaultdict(dict)
    for (a, b), lanes in pairs.items():
        adj[a][b] = lanes
        adj[b][a] = lanes
    seen: set[tuple[str, ...]] = set()
    covered: set[tuple[str, str]] = set()  # pairs already read together in some neighborhood
    uses: Counter = Counter()
    out = []
    for (a, b) in sorted(pairs, key=lambda p: (-_lane_rank(pairs[p]), p)):
        if (a, b) in covered:
            continue
        if uses[a] >= cfg.max_neighborhoods_per_finding and uses[b] >= cfg.max_neighborhoods_per_finding:
            continue
        members = [a, b]
        # Grow with the findings most connected to the current members (ties broken by id).
        while len(members) < cfg.max_size:
            cand = Counter()
            for m in members:
                for n in adj[m]:
                    if n not in members:
                        cand[n] += 1
            if not cand:
                break
            nxt = min(cand, key=lambda n: (-cand[n], -_lane_rank(adj[members[0]].get(n, set())), n))
            members.append(nxt)
        key = tuple(sorted(members))
        if key in seen:
            continue
        seen.add(key)
        covered.update((x, y) for i, x in enumerate(key) for y in key[i + 1:])
        for m in key:
            uses[m] += 1
        lanes = sorted({ln for i, x in enumerate(key) for y in key[i + 1:] for ln in adj[x].get(y, set())},
                       key=LANES.index)
        out.append({"neighborhood_id": "neighborhood:" + hashlib.sha256("|".join(key).encode()).hexdigest()[:20],
                    "finding_doc_ids": list(key),
                    "seed_pair_ids": sorted("pair:" + hashlib.sha256(f"{x}|{y}".encode()).hexdigest()[:20]
                                            for i, x in enumerate(key) for y in key[i + 1:] if y in adj[x]),
                    "retrieval_lanes": lanes, "units": sorted({d.split(":")[0] for d in key})})
    return out


def _lane_rank(lanes: set[str]) -> int:
    """Higher = stronger reason to read two findings together (explicit mentions first)."""
    return max((len(LANES) - LANES.index(ln) for ln in lanes), default=0)
