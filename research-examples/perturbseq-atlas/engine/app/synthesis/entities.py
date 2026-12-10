"""Entity extraction wave, rule-based dedup and graph projection (plan §Phase 2 steps 1-2).

Extraction is a bounded model wave: batches of findings go to a no-tools model call that names the conceptual
entities each finding implicates (pathway, complex, module, phenotype, other) with an ``effect_status``. Gene
entities come deterministically from the findings' ``genes`` fields. Dedup is rule-based only, following the
reference graph's documented fixes (``DEDUP_NOTES.md``): a within-kind normalization key, a ``buffer*`` rule, a
small acronym map, targeted cross-kind clusters, and pruning of cell-type labels that leak in as entities. No
semantic dedup happens here. The projection writes typed nodes and edges:

    Unit -REPORTS-> Finding -SUPPORTED_BY-> Evidence, Finding -CITES-> Reference,
    Finding -OBSERVED_IN-> Context, Finding -IMPLICATES{effect_status}-> Entity, Finding -HAS_COMPARATOR-> Unit
"""

from __future__ import annotations

import csv
import json
import re
from collections import Counter, defaultdict
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

KINDS = ("pathway", "complex", "module", "phenotype", "other")
EFFECT_STATUSES = ("affected", "implicated", "buffered", "mixed", "absent_or_not_detected", "uncertain", "compared")
POSITIVE = {"affected", "implicated", "buffered", "mixed"}

PROMPT = """You extract biological entities from findings of a single-cell perturbation screen.

For EACH finding below, list the conceptual entities it implicates: pathways, protein complexes, gene
modules/programs, phenotypes/cell states, and other named biological concepts. Do NOT list individual genes
(they are recorded separately) or cell types/cell groups. Use the shortest standard name (e.g. "mTORC1",
"unfolded protein response", "cholesterol biosynthesis", "protocadherin cluster").

For each entity give its effect_status in THIS finding:
- affected: the finding reports the entity changed in the data
- implicated: the finding proposes the entity mechanistically, without a direct measured change
- buffered: the finding reports the entity held steady / compensated despite the perturbation
- mixed: changed in different directions across contexts
- absent_or_not_detected: the finding reports the entity did NOT respond / was not detected
- uncertain: mentioned as a possibility only
- compared: mentioned only as a comparison point

Return one JSON object per line, one line per finding, nothing else:
{line_format}
Use "entities": [] when a finding names no conceptual entity.

Findings:
{items}
"""


def _ledger(release: Path, name: str) -> list[dict]:
    p = release / f"ledgers/{name}.jsonl"
    return [json.loads(x) for x in p.read_text().splitlines() if x.strip()] if p.exists() else []


LINE_FORMAT = ('{"doc_id": "<doc_id>", "entities": [{"name": "...", "kind": "pathway|complex|module|phenotype|other", '
               '"effect_status": "...", "span": "<=12 words quoted from the finding"}]}')


def extraction_items(release: Path) -> list[dict]:
    items = []
    for ledger in ("findings", "null_findings"):
        for r in _ledger(release, ledger):
            items.append({"doc_id": f"{r['unit_id']}:{r['finding_id']}", "unit": r["unit_id"],
                          "finding_type": r.get("finding_type"), "summary": r.get("summary") or "",
                          "why_it_matters": (r.get("why_it_matters") or "")[:400], "direction": r.get("direction")})
    return items


def render_batch(batch: list[dict]) -> str:
    lines = [json.dumps({k: it[k] for k in ("doc_id", "finding_type", "summary", "why_it_matters", "direction")})
             for it in batch]
    return PROMPT.format(items="\n".join(lines), line_format=LINE_FORMAT)


def parse_answer(text: str, doc_ids: set[str]) -> dict[str, list[dict]]:
    out: dict[str, list[dict]] = {}
    for line in text.splitlines():
        line = line.strip().strip("`")
        if not line.startswith("{"):
            continue
        try:
            row = json.loads(line)
        except json.JSONDecodeError:
            continue
        did = row.get("doc_id")
        if did not in doc_ids:
            continue
        ents = []
        for e in row.get("entities") or []:
            if not isinstance(e, dict) or not str(e.get("name") or "").strip():
                continue
            kind = str(e.get("kind") or "other").lower()
            status = str(e.get("effect_status") or "uncertain").lower()
            ents.append({"name": str(e["name"]).strip()[:120], "kind": kind if kind in KINDS else "other",
                         "effect_status": status if status in EFFECT_STATUSES else "uncertain",
                         "span": str(e.get("span") or "")[:160]})
        out[did] = ents
    return out


def extract(items: list[dict], ask: Callable[[str, str], str], model: str = "haiku", batch_size: int = 40,
            workers: int = 8, cache: Path | None = None) -> dict[str, list[dict]]:
    """Run the wave with a resumable JSONL cache of per-batch answers; returns {doc_id: entities}."""
    batches = [items[i:i + batch_size] for i in range(0, len(items), batch_size)]
    done: dict[str, list[dict]] = {}
    if cache is not None and cache.exists():
        for x in cache.read_text().splitlines():
            done.update(json.loads(x)["parsed"])

    def one(batch: list[dict]) -> dict[str, list[dict]]:
        ids = {it["doc_id"] for it in batch}
        parsed = parse_answer(ask(render_batch(batch), model), ids)
        missing = [it for it in batch if it["doc_id"] not in parsed]
        if missing:  # one retry for findings the model skipped
            parsed.update(parse_answer(ask(render_batch(missing), model), {it["doc_id"] for it in missing}))
        if cache is not None:
            with open(cache, "a") as fh:
                fh.write(json.dumps({"parsed": parsed}) + "\n")
        return parsed

    todo = [b for b in batches if any(it["doc_id"] not in done for it in b)]
    with ThreadPoolExecutor(workers) as ex:
        for parsed in ex.map(one, todo):
            done.update(parsed)
    return done


# -- rule-based dedup (DEDUP_NOTES failure modes 1-4) ---------------------------------------------------------
_GREEK = {"α": "alpha", "β": "beta", "γ": "gamma", "δ": "delta", "κ": "kappa", "ε": "epsilon"}
_DECORATORS = r"(pathway|pathways|signal(?:l)?ing|signal|response|responses|program|programme|programs|complex|" \
              r"complexes|module|modules|axis|cascade|network|process|activity|machinery|system)"
# Keys are post-normalization (decorators such as "response"/"system" already stripped).
ACRONYMS = {"oxidative phosphorylation": "oxphos", "unfolded protein": "upr", "integrated stress": "isr",
            "ubiquitin proteasome": "ups"}
# Targeted cross-kind clusters (canonical name, kind, pattern over the normalized key).
CLUSTERS = [
    ("mTORC1", "complex", r"^(mtorc1|mtor 1|mechanistic target of rapamycin 1|mtorc1 mtor)$"),
    ("JAK/STAT signaling pathway", "pathway", r"^(jak/?stat|janus kinase/?signal transducer.*)$"),
    ("proteasome", "complex", r"^(proteasome|26s proteasome|20s proteasome|proteasomal|proteasome subunit|ups)$"),
    ("NF-kB", "pathway", r"^(nf ?kappa ?b|nf ?kb|canonical nf ?kb|nuclear factor kappa ?b)$"),
    ("mSWI/SNF (BAF) complex", "complex", r"^(baf|mswi/?snf|swi/?snf|mswi/?snf baf|baf chromatin remodeling)$"),
    ("spliceosome", "complex", r"^(spliceosome|spliceosomal|major spliceosome)$"),
    ("nucleocytoplasmic transport", "pathway", r"^(nucleocytoplasmic transport|nuclear transport|nuclear pore "
                                               r"transport|nuclear import export)$"),
    ("ER proteostasis", "pathway", r"^(er proteostasis|endoplasmic reticulum proteostasis)$"),
]


def norm_key(name: str) -> str:
    s = re.sub(r"\s*\([A-Za-z0-9-]{2,8}\)\s*$", "", name).casefold()  # "unfolded protein response (UPR)"
    for g, w in _GREEK.items():
        s = s.replace(g, w)
    s = re.sub(r"\s+", " ", re.sub(r"[^a-z0-9/ ]+", " ", s)).strip()
    stripped = re.sub(r"\s+", " ", re.sub(rf"\b{_DECORATORS}\b", " ", s)).strip()
    s = stripped if len(stripped) > 2 else s  # "complex I" keeps its decorator
    s = ACRONYMS.get(s, s)
    # plurals only: not -ss, -is, -us, -os (biosynthesis, stimulus, OXPHOS)
    words = [w[:-1] if len(w) > 4 and w.endswith("s") and not w.endswith(("ss", "is", "us", "os")) else w
             for w in s.split()]
    return " ".join(words) or name.casefold().strip()


def canonical(entity: dict, contexts: set[str]) -> tuple[str, str, str] | None:
    """(kind, key, display name) for an extracted entity, or None when it must be pruned."""
    kind, key = entity["kind"], norm_key(entity["name"])
    if "buffer" in key:  # failure mode 1 + the dominant ~300-form phenotype
        return "phenotype", "buffered transcriptional", "buffered transcriptional response"
    ctx_tokens = {_ctx_key(c) for c in contexts}
    if _ctx_key(entity["name"]) in ctx_tokens:  # failure mode 2: cell-type labels leaking in as entities
        return None
    if kind in ("pathway", "complex", "module"):
        for name, ckind, pat in CLUSTERS:  # failure mode 4
            if re.match(pat, key):
                return ckind, norm_key(name), name
    return kind, key, entity["name"]


def _ctx_key(label: str) -> frozenset[str]:
    toks = re.sub(r"[^a-z0-9 ]+", " ", label.casefold()).split()
    return frozenset(t for t in toks if not t.isdigit() and t not in {"cell", "cells", "type", "group"})


# -- graph projection -----------------------------------------------------------------------------------------
def build_graph(release: Path, extractions: dict[str, list[dict]], contexts: set[str], out: Path) -> dict:
    out.mkdir(parents=True, exist_ok=True)
    nodes: dict[str, dict] = {}
    edges: list[dict] = []
    display: dict[str, Counter] = defaultdict(Counter)
    raw_forms: dict[str, set[str]] = defaultdict(set)
    pruned = Counter()

    def node(nid: str, label: str, **props) -> str:
        nodes.setdefault(nid, {"id": nid, "label": label, **props})
        return nid

    findings = [(led, r) for led in ("findings", "null_findings") for r in _ledger(release, led)]
    for led, r in findings:
        unit, fid = r["unit_id"], r["finding_id"]
        doc = f"{unit}:{fid}"
        u = node(f"unit:{unit}", "Unit", name=unit)
        f = node(f"finding:{doc}", "Finding", name=doc, finding_type=r.get("finding_type"), ledger=led)
        edges.append({"start": u, "end": f, "type": "REPORTS"})
        for e in r.get("evidence_ids") or []:
            edges.append({"start": f, "end": node(f"evidence:{unit}:{e}", "Evidence", name=f"{unit}:{e}"),
                          "type": "SUPPORTED_BY"})
        for ref in r.get("ref_ids") or []:
            edges.append({"start": f, "end": node(f"reference:{unit}:{ref}", "Reference", name=f"{unit}:{ref}"),
                          "type": "CITES"})
        for c in r.get("cell_types") or []:
            edges.append({"start": f, "end": node(f"context:{c}", "Context", name=c), "type": "OBSERVED_IN"})
        for g in r.get("genes") or []:
            edges.append({"start": f, "end": node(f"gene:{g}", "Gene", name=g), "type": "IMPLICATES",
                          "effect_status": "measured"})
        for cmp_ in r.get("comparators") or []:
            edges.append({"start": f, "end": node(f"unit:{cmp_}", "Unit", name=cmp_), "type": "HAS_COMPARATOR"})
        seen = set()
        for ent in extractions.get(doc, []):
            c = canonical(ent, contexts)
            if c is None:
                pruned["cell_type_label"] += 1
                continue
            kind, key, name = c
            nid = f"{kind}:{key}"
            raw_forms[nid].add(ent["name"])
            display[nid][name] += 1
            node(nid, kind.capitalize(), name=name)
            if (nid, ent["effect_status"]) in seen:
                continue
            seen.add((nid, ent["effect_status"]))
            edges.append({"start": f, "end": nid, "type": "IMPLICATES", "effect_status": ent["effect_status"],
                          "span": ent["span"]})
    for nid, names in display.items():
        nodes[nid]["name"] = names.most_common(1)[0][0]
        nodes[nid]["surface_forms"] = len(raw_forms[nid])
    with open(out / "nodes.csv", "w", newline="") as fh:
        w = csv.DictWriter(fh, fieldnames=["id", "label", "name", "finding_type", "ledger", "surface_forms"],
                           extrasaction="ignore")
        w.writeheader()
        w.writerows(nodes.values())
    with open(out / "relationships.csv", "w", newline="") as fh:
        w = csv.DictWriter(fh, fieldnames=["start", "end", "type", "effect_status", "span"])
        w.writeheader()
        w.writerows(edges)
    raw = sum(len(v) for v in raw_forms.values())
    stats = {"nodes": dict(Counter(n["label"] for n in nodes.values())),
             "edges": dict(Counter(e["type"] for e in edges)),
             "effect_status": dict(Counter(e.get("effect_status") for e in edges if e["type"] == "IMPLICATES"
                                           and not e["end"].startswith("gene:"))),
             "findings": len(findings), "findings_with_entities": sum(1 for v in extractions.values() if v),
             "conceptual_surface_forms": raw, "conceptual_nodes": len(raw_forms),
             "merged_by_dedup": raw - len(raw_forms), "pruned": dict(pruned)}
    (out / "graph_stats.json").write_text(json.dumps(stats, indent=1))
    return stats


def positive_support(out: Path, kinds=("Pathway", "Complex", "Module", "Phenotype")) -> dict[str, dict]:
    """Distinct units whose findings implicate each conceptual node with a positive effect_status (the paper's
    corrected metric: tested-and-null edges do not count as convergence)."""
    names = {r["id"]: r for r in csv.DictReader(open(out / "nodes.csv")) if r["label"] in kinds}
    sup: dict[str, set] = defaultdict(set)
    for e in csv.DictReader(open(out / "relationships.csv")):
        if e["type"] == "IMPLICATES" and e["end"] in names and e["effect_status"] in POSITIVE:
            sup[e["end"]].add(e["start"].split(":")[1])
    return {nid: {"name": names[nid]["name"], "label": names[nid]["label"], "support": len(u)}
            for nid, u in sup.items()}
