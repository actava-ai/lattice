"""Domain Pack loading, validation, and prompt rendering.

The engine knows nothing domain-specific: sections, enums, prompts, skills, and leakage
policy all come from a pack directory (see ``domain_packs/<pack>/pack.yaml``).
"""

from __future__ import annotations

import hashlib
import re
import tomllib
from dataclasses import dataclass, field
from pathlib import Path

import yaml

from app.config import PACKS_ROOT, PROJECT_ROOT
from app.leakage.policy import DenyPolicy

DELIVERY_TEMPLATE = PROJECT_ROOT / "templates/unit_delivery.md"
# Column roles of a pack's long-format view; a pack overrides any of them under ``columns:`` in pack.yaml.
DEFAULT_COLUMNS = {"context": "group_name", "feature": "names", "effect": "logfoldchanges", "significance": "pvals_adj"}
_FRONTMATTER = re.compile(r"^---\n(.*?)\n---\n", re.DOTALL)


@dataclass(frozen=True)
class Section:
    heading: str
    ledger: str
    kind: str
    id_field: str | None = None
    id_prefix: str | None = None


@dataclass
class Pack:
    root: Path
    spec: dict
    taxonomy: dict
    leakage: DenyPolicy
    sections: list[Section] = field(default_factory=list)

    @property
    def pack_id(self) -> str:
        return self.spec["pack_id"]

    @property
    def version(self) -> str:
        return self.spec["pack_version"]

    @property
    def unit_field(self) -> str:
        return self.spec["unit_field"]

    @property
    def columns(self) -> dict[str, str]:
        """View column for each role: unit, context (e.g. cell group or trait), feature (e.g. gene), effect and
        significance (the numbers that verification re-checks)."""
        return {"unit": self.unit_field, **DEFAULT_COLUMNS, **self.spec.get("columns", {})}

    def section(self, ledger: str) -> Section:
        return next(s for s in self.sections if s.ledger == ledger)

    def skill_dirs(self) -> list[Path]:
        return [self.root / "skills" / s for s in self.spec.get("skills", [])]

    @property
    def data_namespace(self) -> str:
        """Opaque directory name for this pack's data inside agent containers (pack ids can name the source)."""
        return "ds-" + hashlib.sha256(self.pack_id.encode()).hexdigest()[:10]

    def is_control(self, unit_id: str) -> bool:
        return any(unit_id.startswith(p) for p in self.spec.get("control_unit_prefixes", []))

    def digest(self) -> str:
        """sha256 over every file in the pack (path + content), order-independent of filesystem."""
        h = hashlib.sha256()
        for p in sorted(self.root.rglob("*")):
            if p.is_file() and "__pycache__" not in p.parts:
                h.update(str(p.relative_to(self.root)).encode() + b"\0")
                h.update(p.read_bytes())
        return h.hexdigest()

    def render_unit_prompt(self, unit_id: str, data_path: str) -> str:
        c = self.spec["contracts"]["unit"]
        text = (self.root / c["task"]).read_text()
        ph = c["placeholders"]
        text = text.replace(ph["unit"], unit_id).replace(ph["data_path"], data_path)
        return text + DELIVERY_TEMPLATE.read_text().replace("{data_path}", data_path)


def load_pack(ref: str | Path) -> Pack:
    root = Path(ref)
    if not root.is_absolute() and not root.exists():
        root = PACKS_ROOT / str(ref)
    spec = yaml.safe_load((root / "pack.yaml").read_text())
    taxonomy = yaml.safe_load((root / spec["taxonomy"]).read_text())
    leakage = DenyPolicy.from_yaml(root / spec["leakage"])
    sections = [Section(**s) for s in taxonomy["sections"]]
    return Pack(root=root, spec=spec, taxonomy=taxonomy, leakage=leakage, sections=sections)


def validate_pack(pack: Pack) -> list[str]:
    """Return a list of problems; empty means the pack is usable."""
    errors: list[str] = []
    spec = pack.spec
    for key in ("pack_id", "pack_version", "unit_kind", "unit_field", "views", "contracts", "taxonomy", "leakage"):
        if key not in spec:
            errors.append(f"pack.yaml missing '{key}'")

    unit = spec.get("contracts", {}).get("unit", {})
    task = pack.root / unit.get("task", "")
    if not task.is_file():
        errors.append(f"unit task prompt missing: {task}")
    else:
        text = task.read_text()
        for name, ph in unit.get("placeholders", {}).items():
            if ph not in text:
                errors.append(f"unit prompt lacks placeholder {name}={ph}")

    ledgers = [s.ledger for s in pack.sections]
    if len(set(ledgers)) != len(ledgers):
        errors.append("duplicate ledger names in taxonomy.sections")
    req = pack.taxonomy.get("required_fields", {})
    for s in pack.sections:
        if s.ledger not in req:
            errors.append(f"no required_fields for ledger {s.ledger}")
        if s.kind in ("evidence", "reference", "finding", "null_finding") and not (s.id_field and s.id_prefix):
            errors.append(f"section {s.heading} needs id_field and id_prefix")
        if s.id_field and s.id_field not in req.get(s.ledger, []):
            errors.append(f"id_field {s.id_field} not among required fields of {s.ledger}")
    if not any(s.kind == "evidence" for s in pack.sections):
        errors.append("taxonomy needs an evidence section")

    for key in pack.taxonomy.get("enums", {}):
        ledger = key.split(".")[0]
        if ledger != "*" and ledger not in ledgers:
            errors.append(f"enum {key} refers to unknown ledger {ledger}")

    for d in pack.skill_dirs():
        md = d / "SKILL.md"
        if not md.is_file():
            errors.append(f"skill missing SKILL.md: {d.name}")
            continue
        m = _FRONTMATTER.match(md.read_text())
        meta = yaml.safe_load(m.group(1)) if m else None
        if not meta or meta.get("name") != d.name or not meta.get("description"):
            errors.append(f"skill frontmatter invalid (name must equal dir, description required): {d.name}")

    for name, view in spec.get("views", {}).items():
        if "mount_name" not in view or "source" not in view:
            errors.append(f"view {name} needs source and mount_name")
        for pat_hit in pack.leakage.matches(view.get("mount_name", "")):
            errors.append(f"view {name} mount_name matches a deny pattern ({pat_hit})")

    if not DELIVERY_TEMPLATE.is_file():
        errors.append("engine delivery template missing")

    for toml in sorted((pack.root / "evals" / "tasks").rglob("*.toml")):
        try:
            data = tomllib.loads(toml.read_text())
        except tomllib.TOMLDecodeError as exc:
            errors.append(f"eval task {toml.name}: {exc}")
            continue
        if "task_id" not in data or "prompt" not in data:
            errors.append(f"eval task {toml.name} lacks task_id/prompt")
    return errors
