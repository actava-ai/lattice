"""Release manifests, verification, integrity joins, and atomic immutable publication.

Manifest schema follows the reference repo's ``distributed_agents-corpus-release-v1``:
``artifacts{name: {path, kind, format, sha256, bytes, records, ...}}`` plus an
``integrity`` block with ``target_membership`` and scoped ``joins``.
"""

from __future__ import annotations

import csv
import hashlib
import json
import os
import shutil
import sqlite3
import tempfile
from collections.abc import Iterable, Iterator
from dataclasses import dataclass, field
from pathlib import Path

SCHEMA_VERSION = "discovery1000-release-v1"
MANIFEST = "release.json"

csv.field_size_limit(1 << 30)


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def count_records(path: Path, fmt: str) -> int | None:
    if fmt == "jsonl":
        with open(path, "rb") as fh:
            return sum(1 for line in fh if line.strip())
    if fmt in ("csv", "tsv"):
        with open(path, newline="", encoding="utf-8") as fh:
            return sum(1 for _ in csv.reader(fh, delimiter="\t" if fmt == "tsv" else ",")) - 1
    if fmt == "parquet":
        import pyarrow.parquet as pq

        return pq.ParquetFile(path).metadata.num_rows
    if fmt == "json":
        data = json.loads(path.read_text())
        return len(data) if isinstance(data, list) else None
    return None


def describe_artifact(root: Path, rel_path: str, kind: str, fmt: str, **extra) -> dict:
    p = root / rel_path
    entry = {
        "path": rel_path,
        "kind": kind,
        "format": fmt,
        "sha256": sha256_file(p),
        "bytes": p.stat().st_size,
    }
    records = count_records(p, fmt)
    if records is not None:
        entry["records"] = records
    entry.update(extra)
    return entry


def iter_rows(path: Path, fmt: str) -> Iterator[dict]:
    if fmt == "jsonl":
        with open(path, encoding="utf-8") as fh:
            for line in fh:
                if line.strip():
                    yield json.loads(line)
    elif fmt in ("csv", "tsv"):
        with open(path, newline="", encoding="utf-8") as fh:
            yield from csv.DictReader(fh, delimiter="\t" if fmt == "tsv" else ",")
    elif fmt == "parquet":
        import pyarrow.parquet as pq

        yield from pq.read_table(path).to_pylist()
    else:
        raise ValueError(f"cannot iterate rows of format {fmt}")


def _values(v) -> list[str]:
    if v is None or v == "":
        return []
    if isinstance(v, list):
        return [str(x) for x in v if x not in (None, "")]
    return [s for s in str(v).split("|") if s]


@dataclass
class VerificationReport:
    ok: bool = True
    errors: list[str] = field(default_factory=list)
    checked: dict[str, str] = field(default_factory=dict)

    def fail(self, msg: str) -> None:
        self.ok = False
        self.errors.append(msg)


def check_integrity(
    root: Path, manifest: dict, report: VerificationReport | None = None
) -> VerificationReport:
    report = report or VerificationReport()
    arts = manifest["artifacts"]
    integ = manifest.get("integrity", {})

    for rule in integ.get("target_membership", []):
        rep = arts[rule["reports_artifact"]]
        units = {str(r[rule["report_field"]]) for r in iter_rows(root / rep["path"], rep["format"])}
        for name in rule["artifacts"]:
            a = arts[name]
            stray = {
                str(r[rule["field"]]) for r in iter_rows(root / a["path"], a["format"])
            } - units
            if stray:
                report.fail(f"membership:{name}: {len(stray)} units not in reports, e.g. {sorted(stray)[:3]}")
        report.checked[f"membership:{rule['reports_artifact']}"] = "ok"

    for j in integ.get("joins", []):
        scope = j.get("scope_field")
        targets: set[tuple] = set()
        for name in j["to_artifacts"]:
            a = arts[name]
            for r in iter_rows(root / a["path"], a["format"]):
                targets.add((str(r[scope]) if scope else None, str(r[j["to_field"]])))
        missing = 0
        example = None
        for name in j["from_artifacts"]:
            a = arts[name]
            for r in iter_rows(root / a["path"], a["format"]):
                s = str(r[scope]) if scope else None
                for v in _values(r.get(j["field"])):
                    if (s, v) not in targets:
                        missing += 1
                        example = example or (s, v)
        key = f"join:{'+'.join(j['from_artifacts'])}.{j['field']}->{j['to_field']}"
        report.checked[key] = "ok" if not missing else f"{missing} unresolved"
        if missing:
            report.fail(f"{key}: {missing} unresolved references, e.g. {example}")
    return report


def verify_release(root: Path, check_records: bool = True) -> VerificationReport:
    manifest = json.loads((root / MANIFEST).read_text())
    report = VerificationReport()
    for name, a in manifest["artifacts"].items():
        p = root / a["path"]
        if not p.exists():
            report.fail(f"{name}: missing {a['path']}")
            continue
        if p.is_dir():
            report.checked[name] = "dir (not hashed)"
            continue
        if "sha256" in a and sha256_file(p) != a["sha256"]:
            report.fail(f"{name}: sha256 mismatch")
            continue
        if "bytes" in a and p.stat().st_size != a["bytes"]:
            report.fail(f"{name}: size mismatch")
            continue
        if check_records and "records" in a:
            n = count_records(p, a.get("format", ""))
            if n is not None and n != a["records"]:
                report.fail(f"{name}: records {n} != manifest {a['records']}")
                continue
        report.checked[name] = "ok"
    return check_integrity(root, manifest, report)


def build_manifest(
    root: Path,
    release_id: str,
    artifacts: dict[str, dict],
    integrity: dict | None = None,
    **meta,
) -> dict:
    """``artifacts`` maps name -> {path, kind, format, ...extra}; hashes are computed here."""
    described = {}
    for name, spec in artifacts.items():
        spec = dict(spec)
        path, kind, fmt = spec.pop("path"), spec.pop("kind"), spec.pop("format")
        described[name] = describe_artifact(root, path, kind, fmt, **spec)
    return {
        "schema_version": SCHEMA_VERSION,
        "release_id": release_id,
        **meta,
        "artifacts": described,
        "integrity": integrity or {},
    }


class ReleaseExistsError(FileExistsError):
    pass


def publish_release(
    staging: Path,
    releases_root: Path,
    release_id: str,
    artifacts: dict[str, dict],
    integrity: dict | None = None,
    **meta,
) -> Path:
    """Copy ``staging`` into ``releases_root/release_id`` atomically and immutably.

    The release directory appears only after its manifest verifies. An existing
    release is never overwritten.
    """
    final = releases_root / release_id
    if final.exists():
        raise ReleaseExistsError(final)
    releases_root.mkdir(parents=True, exist_ok=True)
    tmp = Path(tempfile.mkdtemp(prefix=f".{release_id}.", dir=releases_root))
    try:
        for spec in artifacts.values():
            src = staging / spec["path"]
            dst = tmp / spec["path"]
            dst.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(src, dst)
        manifest = build_manifest(tmp, release_id, artifacts, integrity, **meta)
        (tmp / MANIFEST).write_text(json.dumps(manifest, indent=2, sort_keys=False) + "\n")
        report = verify_release(tmp)
        if not report.ok:
            raise ValueError(f"release {release_id} failed verification: {report.errors}")
        os.rename(tmp, final)  # atomic on the same filesystem; fails if final appeared meanwhile
    except BaseException:
        shutil.rmtree(tmp, ignore_errors=True)
        raise
    # Some platforms refuse to rename a read-only directory, so lock it after the rename.
    _make_read_only(final)
    return final


def _make_read_only(root: Path) -> None:
    for p in sorted(root.rglob("*"), reverse=True):
        p.chmod(0o444 if p.is_file() else 0o555)
    root.chmod(0o555)


def sqlite_table_count(path: Path, table: str) -> int:
    with sqlite3.connect(f"file:{path}?mode=ro", uri=True) as con:
        return con.execute(f"SELECT count(*) FROM {table}").fetchone()[0]


def iter_manifest_files(manifest: dict) -> Iterable[str]:
    return (a["path"] for a in manifest["artifacts"].values())
