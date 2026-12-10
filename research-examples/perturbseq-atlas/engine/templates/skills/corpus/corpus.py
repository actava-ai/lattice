#!/usr/bin/env python3
"""Read-only access to the frozen report corpus (port of the reference paper's corpus tools).

Every command prints one JSON object. Results are capped at 50 rows and 32 KB; ``total`` is always the exact
count before paging, so use ``--offset`` to page. Ordering is deterministic, never a biological rank.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import sys
from collections import defaultdict
from pathlib import Path

ROOT = Path(os.environ.get("CORPUS_DIR", Path.cwd() / "corpus"))
MAX_ROWS, MAX_BYTES = 50, 32_000
LEDGERS = ("findings", "null_findings", "pathways", "cell_types")
FINDING_CARD = ("doc_id", "target_gene", "finding_id", "finding_type", "summary", "direction", "confidence",
                "main_caveats", "comparators", "evidence_ids", "ref_ids")
CLAIM_CARD = ("claim_id", "statement", "scope", "higher_order_basis", "confidence", "target_genes",
              "contribution_count")
TOKEN = re.compile(r"[a-z0-9][a-z0-9\-]*")


def _rows(name: str) -> list[dict]:
    p = ROOT / name
    return [json.loads(x) for x in p.read_text().splitlines() if x.strip()] if p.exists() else []


def _key(g: str) -> str:
    return g.strip().casefold()


def _card(row: dict, keys: tuple[str, ...]) -> dict:
    return {k: row.get(k) for k in keys if k in row}


class Corpus:
    def __init__(self) -> None:
        self.findings = _rows("findings.jsonl")
        self.by_doc = {f["doc_id"].casefold(): f for f in self.findings}
        self.symbol, self.by_target = {}, defaultdict(list)
        for f in self.findings:
            self.symbol.setdefault(_key(f["target_gene"]), f["target_gene"])
            self.by_target[_key(f["target_gene"])].append(f)
        self.claims = {c["claim_id"]: c for c in _rows("claims.jsonl")}
        self.contrib_by_claim, self.contrib_by_doc = defaultdict(list), defaultdict(list)
        self.claims_by_target = defaultdict(set)
        for c in _rows("contributions.jsonl"):
            self.contrib_by_claim[c["claim_id"]].append(c)
            self.contrib_by_doc[c["finding_doc_id"].casefold()].append(c)
            self.claims_by_target[_key(c["target_gene"])].add(c["claim_id"])
        self.disposition = {d["finding_doc_id"].casefold(): d for d in _rows("finding_dispositions.jsonl")}
        # explicit one-sided references: a Finding of target A names target B as a comparator
        self.outbound = defaultdict(lambda: defaultdict(list))
        for f in self.findings:
            src = _key(f["target_gene"])
            for c in dict.fromkeys(_key(x) for x in f.get("comparators") or []):
                if c and c != src and c in self.symbol:
                    self.outbound[src][c].append(f["doc_id"])

    def target(self, name: str) -> str:
        return _key(name)

    def finding_card(self, f: dict) -> dict:
        return _card(f, FINDING_CARD)

    def claim_card(self, cid: str) -> dict:
        return _card(self.claims[cid], CLAIM_CARD)


def page(rows: list, limit: int, offset: int) -> dict:
    limit = max(1, min(limit, MAX_ROWS))
    return {"total": len(rows), "offset": offset, "limit": limit, "rows": rows[offset:offset + limit]}


def emit(obj: dict) -> None:
    text = json.dumps(obj, ensure_ascii=False)
    while len(text.encode()) > MAX_BYTES:
        lists = [(k, v) for k, v in obj.items() if isinstance(v, dict) and isinstance(v.get("rows"), list)
                 and v["rows"]]
        if isinstance(obj.get("rows"), list) and obj["rows"]:
            lists.insert(0, (None, obj))
        if not lists:
            break
        _, holder = max(lists, key=lambda kv: len(json.dumps(kv[1]["rows"])))
        holder["rows"] = holder["rows"][:-1]
        holder["truncated"] = True
        text = json.dumps(obj, ensure_ascii=False)
    print(text)


def cmd_calibrate(c: Corpus, a) -> dict:
    cal = json.loads((ROOT / "calibration.json").read_text())
    if not a.topic:
        return {"topics": sorted(cal)}
    if a.topic not in cal:
        raise SystemExit(f"unknown topic {a.topic!r}; topics: {sorted(cal)}")
    return {"topic": a.topic, "value": cal[a.topic]}


def cmd_query_ledger(c: Corpus, a) -> dict:
    rows = c.findings if a.ledger == "findings" else _rows(f"{a.ledger}.jsonl")
    genes = {_key(g) for g in a.genes or []}
    ids = {i.casefold() for i in a.ids or []}
    types = set(a.finding_types or [])
    out = []
    for r in rows:
        if genes and _key(r["target_gene"]) not in genes and not genes & {_key(g) for g in r.get("genes") or []}:
            continue
        if ids and r.get("doc_id", "").casefold() not in ids and str(r.get("finding_id", "")).casefold() not in ids:
            continue
        if types and r.get("finding_type") not in types:
            continue
        out.append({k: r.get(k) for k in a.fields} if a.fields else r)
    return {"ledger": a.ledger, **page(out, a.limit, a.offset)}


def cmd_target_context(c: Corpus, a) -> dict:
    t = c.target(a.target)
    if t not in c.symbol:
        return {"target": a.target, "found": False, "note": "no Findings for this target in the corpus"}
    claims = sorted(c.claims_by_target[t])
    findings = [{**c.finding_card(f), "claim_disposition": (c.disposition.get(f["doc_id"].casefold()) or {})
                 .get("disposition")} for f in sorted(c.by_target[t], key=lambda f: f["doc_id"])]
    inbound = [{"from_target": f["target_gene"], "finding_doc_id": f["doc_id"], "finding_type": f["finding_type"]}
               for src in sorted(c.outbound) for f in (c.by_doc[d.casefold()] for d in c.outbound[src].get(t, []))]
    outbound = [{"to_target": c.symbol[dst], "finding_doc_ids": docs} for dst, docs in sorted(c.outbound[t].items())]
    return {"target": c.symbol[t], "found": True,
            "claims": page([c.claim_card(x) for x in claims], a.claim_limit, a.claim_offset),
            "findings": page(findings, a.finding_limit, a.finding_offset),
            "references_out": page(outbound, a.reference_limit, a.reference_offset),
            "references_in": page(inbound, a.reference_limit, a.reference_offset)}


def cmd_search_claims(c: Corpus, a) -> dict:
    terms = TOKEN.findall(a.query.lower())
    need = {_key(t) for t in a.targets or []}
    hits = []
    for cid, cl in c.claims.items():
        if a.confidence and cl.get("confidence") != a.confidence:
            continue
        if need and not need <= {_key(g) for g in cl.get("target_genes") or []}:
            continue
        text = " ".join(str(cl.get(k) or "") for k in ("statement", "scope", "higher_order_basis")).lower()
        text += " " + " ".join(cl.get("target_genes") or []).lower()
        score = sum(text.count(t) for t in terms)
        if score:
            hits.append((-score, cid))
    return {"query": a.query, "note": "lexical relevance, not biological rank",
            **page([c.claim_card(cid) for _, cid in sorted(hits)], a.limit, a.offset)}


def cmd_get_claim(c: Corpus, a) -> dict:
    if a.claim_id not in c.claims:
        return {"claim_id": a.claim_id, "found": False}
    contribs = []
    for x in sorted(c.contrib_by_claim[a.claim_id], key=lambda x: x["contribution_id"]):
        row = {k: x.get(k) for k in ("contribution_id", "finding_doc_id", "target_gene", "role", "rationale")}
        if not a.no_findings:
            row["finding"] = c.finding_card(c.by_doc[x["finding_doc_id"].casefold()])
        contribs.append(row)
    return {"claim": c.claim_card(a.claim_id), "contributions": page(contribs, MAX_ROWS, 0)}


def cmd_get_finding(c: Corpus, a) -> dict:
    f = c.by_doc.get(a.finding_doc_id.casefold())
    if f is None:
        return {"finding_doc_id": a.finding_doc_id, "found": False}
    contribs = [{k: x.get(k) for k in ("claim_id", "role", "rationale")}
                for x in c.contrib_by_doc[f["doc_id"].casefold()]]
    return {"finding": {**f}, "claim_contributions": contribs,
            "disposition": (c.disposition.get(f["doc_id"].casefold()) or {}).get("disposition")}


def cmd_compare_targets(c: Corpus, a) -> dict:
    left, right = c.target(a.left_target), c.target(a.right_target)
    shared = sorted(c.claims_by_target[left] & c.claims_by_target[right])
    return {"left": a.left_target, "right": a.right_target,
            "shared_claims": page([c.claim_card(x) for x in shared], a.limit, a.offset),
            "left_names_right": c.outbound[left].get(right, []), "right_names_left": c.outbound[right].get(left, []),
            "note": "reciprocity is not required; path counts are not biological rank"}


def _links(c: Corpus, t: str, basis: str) -> dict[str, set[str]]:
    out = defaultdict(set)
    if basis in ("both", "shared_claim"):
        for cid in c.claims_by_target[t]:
            for x in c.contrib_by_claim[cid]:
                if _key(x["target_gene"]) != t:
                    out[_key(x["target_gene"])].add("shared_claim")
    if basis in ("both", "explicit_finding_reference"):
        for dst in c.outbound[t]:
            out[dst].add("named_by_target")
        for src, dsts in c.outbound.items():
            if t in dsts:
                out[src].add("names_target")
    return out


def cmd_related_targets(c: Corpus, a) -> dict:
    t = c.target(a.target)
    rows = [{"target": c.symbol.get(k, k), "basis": sorted(v)} for k, v in sorted(_links(c, t, a.basis).items())]
    return {"target": a.target, "note": "deterministic order is not biological rank", **page(rows, a.limit, a.offset)}


def cmd_resolve_evidence(c: Corpus, a) -> dict:
    g = _key(a.gene)
    ev = [r for r in _rows("evidence.jsonl") if _key(r["target_gene"]) == g
          and (not a.evidence_ids or r["evidence_id"] in a.evidence_ids)]
    refs = [r for r in _rows("references.jsonl") if _key(r["target_gene"]) == g
            and (not a.ref_ids or r["ref_id"] in a.ref_ids)]
    return {"gene": a.gene, "evidence": page(ev, a.limit, 0), "references": page(refs, a.limit, 0)}


def cmd_nominate(c: Corpus, a) -> dict:
    """Candidate pool from seed targets: targets linked to seeds by shared Claims or explicit Finding references,
    with the number of distinct seeds linking each. Link multiplicity is navigation, not a candidate score."""
    seeds = [c.target(s) for s in a.seeds.split(",") if s.strip()]
    eligible = None
    if a.eligible_file:
        eligible = {_key(x) for x in Path(a.eligible_file).read_text().split()}
    pool = defaultdict(lambda: {"seeds": set(), "basis": set()})
    for s in seeds:
        for k, basis in _links(c, s, "both").items():
            if k in seeds or (eligible is not None and k not in eligible):
                continue
            pool[k]["seeds"].add(c.symbol.get(s, s))
            pool[k]["basis"] |= basis
    rows = [{"target": c.symbol.get(k, k), "n_seeds": len(v["seeds"]), "seeds": sorted(v["seeds"]),
             "basis": sorted(v["basis"])} for k, v in pool.items()]
    rows.sort(key=lambda r: (-r["n_seeds"], r["target"]))
    return {"seeds_found": [c.symbol[s] for s in seeds if s in c.symbol],
            "seeds_missing": [s for s in seeds if s not in c.symbol],
            "note": "seed multiplicity is navigation only; inspect each candidate's Findings and the data before "
                    "ranking", **page(rows, a.limit, a.offset)}


def main(argv: list[str] | None = None) -> None:
    p = argparse.ArgumentParser(prog="corpus", description=__doc__)
    sub = p.add_subparsers(dest="cmd", required=True)
    s = sub.add_parser("calibrate", help="inventory counts of the corpus (no topic: list topics)")
    s.add_argument("topic", nargs="?")
    s = sub.add_parser("query-ledger", help="filter a ledger by target/genes, ids, finding types")
    s.add_argument("--ledger", choices=LEDGERS, default="findings")
    s.add_argument("--genes", nargs="*")
    s.add_argument("--ids", nargs="*", help="doc ids (Unit:F001) or finding ids")
    s.add_argument("--finding-types", nargs="*")
    s.add_argument("--fields", nargs="*")
    s.add_argument("--limit", type=int, default=20)
    s.add_argument("--offset", type=int, default=0)
    s = sub.add_parser("target-context", help="a target's Claims, Findings and explicit references")
    s.add_argument("target")
    for k in ("claim", "finding", "reference"):
        s.add_argument(f"--{k}-limit", type=int, default=10)
        s.add_argument(f"--{k}-offset", type=int, default=0)
    s = sub.add_parser("search-claims", help="lexical search over Claim statements, scopes and targets")
    s.add_argument("query")
    s.add_argument("--targets", nargs="*")
    s.add_argument("--confidence", choices=("high", "moderate", "low"))
    s.add_argument("--limit", type=int, default=10)
    s.add_argument("--offset", type=int, default=0)
    s = sub.add_parser("get-claim", help="one Claim with every Finding contribution")
    s.add_argument("claim_id")
    s.add_argument("--no-findings", action="store_true")
    s = sub.add_parser("get-finding", help="one Finding (e.g. Cplx1:F003) and its Claim disposition")
    s.add_argument("finding_doc_id")
    s = sub.add_parser("compare-targets", help="shared Claims and explicit references between two targets")
    s.add_argument("left_target")
    s.add_argument("right_target")
    s.add_argument("--limit", type=int, default=20)
    s.add_argument("--offset", type=int, default=0)
    s = sub.add_parser("related-targets", help="targets linked by shared Claims or explicit references")
    s.add_argument("target")
    s.add_argument("--basis", choices=("both", "shared_claim", "explicit_finding_reference"), default="both")
    s.add_argument("--limit", type=int, default=20)
    s.add_argument("--offset", type=int, default=0)
    s = sub.add_parser("resolve-evidence", help="a target's evidence rows and references by id")
    s.add_argument("--gene", required=True)
    s.add_argument("--evidence-ids", nargs="*")
    s.add_argument("--ref-ids", nargs="*")
    s.add_argument("--limit", type=int, default=20)
    s = sub.add_parser("nominate", help="candidate pool linked to seed targets (navigation, not a score)")
    s.add_argument("--seeds", required=True, help="comma-separated seed targets")
    s.add_argument("--eligible-file", help="whitespace-separated targets allowed as candidates")
    s.add_argument("--limit", type=int, default=50)
    s.add_argument("--offset", type=int, default=0)
    a = p.parse_args(argv)
    if not (ROOT / "manifest.json").exists():
        sys.exit(f"no corpus at {ROOT}")
    emit(globals()["cmd_" + a.cmd.replace("-", "_")](Corpus(), a))


if __name__ == "__main__":
    main()
