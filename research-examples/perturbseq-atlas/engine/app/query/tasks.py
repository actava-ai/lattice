"""Scored/query tasks declared by a Domain Pack (``evals/evals.yaml``): rendering, input staging, checks."""

from __future__ import annotations

import csv
import importlib.util
import io
import re
from dataclasses import dataclass, field
from pathlib import Path

import yaml

from app.packs import Pack

TEMPLATE_VAR = re.compile(r"\{\{\s*([A-Za-z_][A-Za-z0-9_]*)\s*\}\}")


@dataclass
class QuerySpec:
    name: str
    prompt_template: str
    deliverables: list[str]
    inputs: dict[str, dict]
    check: str
    truth: str | None = None
    per_target: dict | None = None
    raw: dict = field(default_factory=dict)


def load_evals(pack: Pack) -> dict:
    return yaml.safe_load((pack.root / "evals/evals.yaml").read_text())


def load_query_spec(pack: Pack, name: str) -> QuerySpec:
    t = load_evals(pack)["tasks"][name]
    return QuerySpec(name=name, prompt_template=(pack.root / "evals" / t["prompt"]).read_text(),
                     deliverables=t["deliverables"], inputs=t["inputs"], check=t["check"], truth=t.get("truth"),
                     per_target=t.get("per_target"), raw=t)


def load_scorers(pack: Pack):
    spec = importlib.util.spec_from_file_location(f"{pack.pack_id}_scorers", pack.root / "evals/scorers.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def render_prompt(template: str, bindings: dict[str, str]) -> str:
    missing = sorted(set(TEMPLATE_VAR.findall(template)) - set(bindings))
    if missing:
        raise KeyError(f"unbound template variables: {missing}")
    return TEMPLATE_VAR.sub(lambda m: bindings[m.group(1)], template)


def csv_rows(text: str) -> list[dict]:
    return list(csv.DictReader(io.StringIO(text)))


def build_query_tasks(pack: Pack, spec: QuerySpec, derived_files: dict[str, str], *, campaign: str,
                      targets: list[str] | None = None) -> list[dict]:
    """Expand a query spec into executable task dicts (one per target when ``per_target``).

    Each task carries: ``inline_inputs`` {relative path: content} written into the agent's ``inputs/``,
    ``view_bindings`` {var: view name} resolved to mounted paths inside the container, and ``check`` metadata.
    """
    inline: dict[str, str] = {}
    bindings: dict[str, str] = {}
    views: dict[str, str] = {}
    for var, src in spec.inputs.items():
        if "view" in src:
            views[var] = src["view"]
        elif "derived" in src:
            inline[f"inputs/{src['derived']}.csv"] = derived_files[src["derived"]]
            bindings[var] = f"inputs/{src['derived']}.csv"
        elif "pack_file" in src:
            path = pack.root / "evals" / src["pack_file"]
            inline[f"inputs/{path.name}"] = path.read_text()
            bindings[var] = f"inputs/{path.name}"
        else:
            raise ValueError(f"input {var}: unknown source {src}")

    def task(task_id: str, inline_inputs: dict[str, str], check: dict) -> dict:
        return {"kind": "query", "task_id": task_id, "campaign_id": campaign, "unit_id": task_id,
                "pack": pack.pack_id, "query": spec.name, "prompt_template": spec.prompt_template,
                "bindings": dict(bindings), "view_bindings": views, "inline_inputs": inline_inputs,
                "deliverables": spec.deliverables, "check": check}

    if spec.per_target:
        var, col = spec.per_target["input"], spec.per_target["column"]
        rel = bindings[var]
        rows = csv_rows(inline[rel])
        wanted = [r[col] for r in rows if targets is None or r[col] in targets]
        out = []
        for t in wanted:
            per = dict(inline)
            per[rel] = f"{col}\n{t}\n"
            out.append(task(f"{spec.name}__{t}", per, {"kind": spec.check, "targets": [t]}))
        return out
    return [task(spec.name, inline, {"kind": spec.check, **spec.raw.get("check_args", {})})]


def build_item_tasks(pack: Pack, spec: QuerySpec, batches: list[dict], *, campaign: str) -> list[dict]:
    """Expand an item-review spec (e.g. literature adjudication) into one task per batch.

    ``batches``: ``[{"batch_id", "view", "units", "items": [record, ...]}]``. Each task receives its items as
    JSON Lines and, when the spec asks for it, a slice of ``view`` restricted to ``units`` and written under
    the spec's neutral filename (materialized inside the container; the view name is not shown to the agent).
    """
    import json

    id_field = spec.raw.get("id_field", "item_id")
    out = []
    for b in batches:
        ids = [str(it[id_field]) for it in b["items"]]
        if len(set(ids)) != len(ids):
            raise ValueError(f"batch {b['batch_id']}: duplicate {id_field}")
        inline, bindings, subset, views = {}, {}, None, {}
        for var, src in spec.inputs.items():
            if "view" in src:  # the whole view, mounted read-only
                views[var] = src["view"]
            elif "items" in src:
                inline[src["items"]] = "".join(json.dumps(it, sort_keys=True) + "\n" for it in b["items"])
                bindings[var] = src["items"]
            elif "view_subset" in src:
                subset = {"view": b["view"], "units": sorted(set(b["units"])), "dest": src["view_subset"]}
                bindings[var] = src["view_subset"]
            elif "pack_file" in src:
                path = pack.root / "evals" / src["pack_file"]
                inline[f"inputs/{path.name}"] = path.read_text()
                bindings[var] = f"inputs/{path.name}"
            else:
                raise ValueError(f"input {var}: unsupported source for item tasks: {src}")
        out.append({"kind": "query", "task_id": f"{spec.name}__{b['batch_id']}", "campaign_id": campaign,
                    "unit_id": b["batch_id"], "pack": pack.pack_id, "query": spec.name,
                    "prompt_template": spec.prompt_template, "bindings": bindings, "view_bindings": views,
                    "view_subset": subset, "inline_inputs": inline, "deliverables": spec.deliverables,
                    "check": {"kind": spec.check, "ids": ids, "id_field": id_field,
                              "schema": spec.raw.get("schema"), "post_check": spec.raw.get("post_check"),
                              "items_file": next((src["items"] for src in spec.inputs.values() if "items" in src),
                                                 None), **spec.raw.get("check_args", {})}})
    return out


def build_set_task(pack: Pack, spec: QuerySpec, units: list[str], view: str, *, campaign: str, task_id: str,
                   expected_ids: list[str]) -> dict:
    """One agent over a set of units (e.g. the Group A monolithic baseline): a view slice of ``units`` plus the
    unit list as items; the answer must contain exactly ``expected_ids``."""
    import json

    items_rel = next(src["items"] for src in spec.inputs.values() if "items" in src)
    dest = next(src["view_subset"] for src in spec.inputs.values() if "view_subset" in src)
    bindings = {var: (src.get("items") or src.get("view_subset")) for var, src in spec.inputs.items()}
    bindings["n_units"] = str(len(units))
    return {"kind": "query", "task_id": task_id, "campaign_id": campaign, "unit_id": task_id, "pack": pack.pack_id,
            "query": spec.name, "prompt_template": spec.prompt_template, "bindings": bindings, "view_bindings": {},
            "view_subset": {"view": view, "units": sorted(units), "dest": dest},
            "inline_inputs": {items_rel: "".join(json.dumps({"unit": u}) + "\n" for u in sorted(units))},
            "deliverables": spec.deliverables,
            "check": {"kind": spec.check, "ids": expected_ids, "id_field": spec.raw.get("id_field", "item_id"),
                      "schema": spec.raw.get("schema"), "post_check": spec.raw.get("post_check"),
                      "items_file": items_rel}}


def build_target_set_tasks(pack: Pack, spec: QuerySpec, runs: list[dict], *, campaign: str) -> list[dict]:
    """One agent per target set (e.g. the R4 single-agent workload sweep). Each run: ``task_id``, ``targets``,
    ``pairs`` (the eligible (unit, context) pairs the deliverable must cover). The target set is written as the
    spec's ``targets`` input (``{path, key}``: a JSON object ``{key: [targets]}``); views are mounted whole."""
    import json

    out = []
    for r in runs:
        inline, bindings, views = {}, {}, {}
        for var, src in spec.inputs.items():
            if "view" in src:
                views[var] = src["view"]
            elif "targets" in src:
                inline[src["targets"]["path"]] = json.dumps({src["targets"]["key"]: r["targets"]}, indent=1)
                bindings[var] = src["targets"]["path"]
            else:
                raise ValueError(f"input {var}: unsupported source for target-set tasks: {src}")
        out.append({"kind": "query", "task_id": f"{spec.name}__{r['task_id']}", "campaign_id": campaign,
                    "unit_id": r["task_id"], "pack": pack.pack_id, "query": spec.name,
                    "prompt_template": spec.prompt_template, "bindings": bindings, "view_bindings": views,
                    "inline_inputs": inline, "deliverables": spec.deliverables,
                    "check": {"kind": spec.check, "rows_file": spec.raw["rows_file"], "pairs": r["pairs"],
                              "allow_missing": bool(spec.raw.get("allow_missing", False))}})
    return out


def write_task_stubs(tasks: list[dict], directory: Path) -> list[dict]:
    """Write full task specs to ``directory`` and return ``task_ref`` stubs (Temporal carries only the stubs)."""
    import json

    directory.mkdir(parents=True, exist_ok=True)
    stubs = []
    for t in tasks:
        ref = directory / f"{t['task_id']}.json"
        ref.write_text(json.dumps(t))
        stubs.append({"task_ref": str(ref), "task_id": t["task_id"], "unit_id": t["unit_id"],
                      "campaign_id": t["campaign_id"], "kind": t["kind"]})
    return stubs


def check_jsonl_records(text: str, ids: list[str], id_field: str, schema: dict | None) -> list[str]:
    import json

    problems, seen = [], []
    validator = None
    if schema is not None:
        import jsonschema

        validator = jsonschema.Draft202012Validator(schema)
    for n, line in enumerate(text.splitlines(), 1):
        if not line.strip():
            continue
        try:
            rec = json.loads(line)
        except json.JSONDecodeError as exc:
            problems.append(f"line {n}: invalid JSON ({exc.msg}); each record must be one JSON object per line")
            continue
        if not isinstance(rec, dict):
            problems.append(f"line {n}: expected a JSON object")
            continue
        seen.append(str(rec.get(id_field)))
        if validator is not None:
            for err in validator.iter_errors(rec):
                where = "/".join(str(x) for x in err.absolute_path) or "(record)"
                problems.append(f"{rec.get(id_field)}: {where}: {err.message[:200]}")
    if seen != ids:
        missing = [i for i in ids if i not in seen]
        extra = [i for i in seen if i not in ids]
        dup = sorted({i for i in seen if seen.count(i) > 1})
        problems.append(f"records must be exactly one per {id_field} in input order; missing={missing[:10]} "
                        f"extra={extra[:10]} duplicated={dup[:10]}")
    return problems


@dataclass
class DeliverableValidation:
    problems: list[str]

    @property
    def ok(self) -> bool:
        return not self.problems

    def summary(self) -> dict:
        return {"ok": self.ok, "errors": self.problems, "error_codes": {"deliverable": len(self.problems)}}

    def repair_instructions(self, limit: int = 40) -> str:
        return "\n".join(f"- {p}" for p in self.problems[:limit])


def check_ranked_report(text: str, n: int, fields: list[str]) -> list[str]:
    """A Markdown report of exactly ``n`` blocks starting ``Rank: 1`` .. ``Rank: n``, each carrying every field
    label (``Label:`` at the start of a line, optionally bolded)."""
    blocks = re.split(r"(?m)^\W*Rank\W*:\W*", text)[1:]
    ranks = [int(m.group(1)) for b in blocks if (m := re.match(r"(\d+)", b))]
    problems = [] if ranks == list(range(1, n + 1)) else [f"expected ranks 1..{n} in order, found {ranks[:40]}"]
    for r, b in zip(ranks, blocks, strict=False):
        missing = [f for f in fields if not re.search(rf"(?mi)^\W*{re.escape(f)}\W*:", b)]
        if missing:
            problems.append(f"rank {r}: missing fields {missing}")
    return problems[:20]


def check_deliverables(
    run_dir: Path, task: dict, pack: Pack, extra_context: dict | None = None
) -> DeliverableValidation:
    problems = [f"missing deliverable: {f}" for f in task["deliverables"] if not (run_dir / f).is_file()]
    if problems:
        return DeliverableValidation(problems)
    chk = task["check"]
    if chk["kind"] == "jsonl_records":
        import json

        schema = json.loads((pack.root / "evals" / chk["schema"]).read_text()) if chk.get("schema") else None
        answer_file = next(f for f in task["deliverables"] if f.endswith(".jsonl"))
        text = (run_dir / answer_file).read_text()
        problems += check_jsonl_records(text, chk["ids"], chk["id_field"], schema)
        if not problems and chk.get("post_check"):
            from app.synthesis.claims import RECORD_CHECKS

            records = [json.loads(x) for x in text.splitlines() if x.strip()]
            items = [json.loads(x) for x in (run_dir / chk["items_file"]).read_text().splitlines() if x.strip()]
            su = pack.root / "evals/screen_units.txt"
            screen = set(su.read_text().split()) if su.exists() else None
            problems += RECORD_CHECKS[chk["post_check"]](records, items, screen)
        return _with_deny_scan(problems, run_dir, task, pack)
    if chk["kind"] == "ranked_report":
        problems += check_ranked_report((run_dir / chk["file"]).read_text(), chk["n"], chk["fields"])
        return _with_deny_scan(problems, run_dir, task, pack)
    s = load_scorers(pack)
    if chk["kind"] == "target_pairs":
        import json

        rows, bad = [], []
        for n, line in enumerate((run_dir / chk["rows_file"]).read_text().splitlines(), 1):
            if not line.strip():
                continue
            try:
                rows.append(json.loads(line))
            except json.JSONDecodeError as exc:
                bad.append(f"{chk['rows_file']} line {n}: invalid JSON ({exc.msg})")
        problems += bad + s.check_target_pairs(rows, chk["pairs"], allow_missing=chk.get("allow_missing", False))
        return _with_deny_scan(problems, run_dir, task, pack)
    answer = (run_dir / "answer.txt").read_text()
    if chk["kind"] == "deg_count":
        problems += s.check_deg_count_answer(answer, chk["targets"])
    elif chk["kind"] == "depletion":
        visible = set(re.findall(r"^\d+\t(\S+)$", task["prompt_template"], re.M))
        problems += s.check_depletion_answer(answer, visible, (extra_context or {}).get("universe"))
    else:
        raise ValueError(f"unknown check {chk['kind']}")
    return _with_deny_scan(problems, run_dir, task, pack)


def _with_deny_scan(problems: list[str], run_dir: Path, task: dict, pack: Pack) -> DeliverableValidation:
    text = "\n".join((run_dir / f).read_text(errors="replace") for f in task["deliverables"])
    hits = pack.leakage.matches(text)
    if hits:
        problems.append(f"deliverables cite a withheld source ({len(hits)} pattern(s)); remove those references")
    return DeliverableValidation(problems)
