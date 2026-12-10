"""Immutable data views built from Domain Pack recipes.

A view is a directory ``<views_root>/<name>/`` holding the mounted file (``mount_name``)
plus ``view.json`` (recipe, sha256, row/unit counts, unit list hash). Recipes:

- ``source``: ``hf://...``, ``reference://<path>``, ``file://<abs path>``, or ``view://<name>``
- ``exclude_units``: ``{file, column}`` — drop every row whose unit is listed
- ``relabel_units``: ``{file, from, to}`` — rename units (a permutation or new names)
- ``drop_columns``: ``[col, ...]`` — remove columns (e.g. cell counts that would leak a withheld endpoint)

Filtering and relabelling stream through DuckDB, so 10+ GB parquet files never load into memory.
"""

from __future__ import annotations

import csv
import hashlib
import hmac
import json
import os
import shutil
import tempfile
from collections.abc import Callable
from pathlib import Path

import duckdb

from app.config import REFERENCE_REPO
from app.fs.publisher import sha256_file
from app.packs import Pack

VIEW_MANIFEST = "view.json"


class ViewError(RuntimeError):
    pass


def _read_column(path: Path, column: str) -> list[str]:
    with open(path, newline="") as fh:
        return [row[column] for row in csv.DictReader(fh)]


def _read_mapping(path: Path, src: str, dst: str) -> dict[str, str]:
    with open(path, newline="") as fh:
        mapping = {row[src]: row[dst] for row in csv.DictReader(fh)}
    if len(set(mapping.values())) != len(mapping):
        raise ViewError(f"relabel mapping {path} is not injective")
    return mapping


def _resolve_pack_file(pack: Pack, ref: str) -> Path:
    if ref.startswith("reference://"):
        return REFERENCE_REPO / ref.removeprefix("reference://")
    return pack.root / ref


def view_token(name: str, key: str | None = None) -> str:
    """Opaque directory name for a view. Agents see data paths in their prompts; a path that spells
    ``shuffled_within`` would tell an agent in the shuffle control that its labels are permuted. View files are
    readable by path, so in containers the token is keyed (``D1K_VIEW_KEY``, never in the agent's environment):
    an agent bound to a train view cannot derive the path of the full view that holds the held-out units."""
    key = os.environ.get("D1K_VIEW_KEY") if key is None else key
    if key:
        return "v-" + hmac.new(key.encode(), f"view:{name}".encode(), hashlib.sha256).hexdigest()[:16]
    return "v-" + hashlib.sha256(f"view:{name}".encode()).hexdigest()[:10]


def view_dir(views_root: Path, name: str) -> Path:
    return views_root / view_token(name)


def load_view_manifest(views_root: Path, name: str) -> dict:
    return json.loads((view_dir(views_root, name) / VIEW_MANIFEST).read_text())


def resolve_source(
    pack: Pack, views_root: Path, source: str, hf_download: Callable[[str], Path] | None = None
) -> Path:
    if source.startswith("view://"):
        base = source.removeprefix("view://")
        spec = pack.spec["views"][base]
        p = view_dir(views_root, base) / spec["mount_name"]
        if not p.exists():
            raise ViewError(f"base view {base!r} not built")
        return p
    if source.startswith("reference://"):
        return REFERENCE_REPO / source.removeprefix("reference://")
    if source.startswith("file://"):
        return Path(source.removeprefix("file://"))
    if source.startswith("hf://"):
        if hf_download is None:
            raise ViewError("hf:// source requires an hf_download callable")
        return hf_download(source.removeprefix("hf://"))
    raise ViewError(f"unsupported source {source!r}")


def build_view(
    pack: Pack,
    name: str,
    views_root: Path,
    hf_download: Callable[[str], Path] | None = None,
    threads: int | None = None,
) -> dict:
    """Build view ``name`` into ``views_root/name`` atomically; refuses to overwrite an existing view."""
    spec = pack.spec["views"][name]
    out_dir = view_dir(views_root, name)
    if (out_dir / VIEW_MANIFEST).exists():
        raise ViewError(f"view {name!r} already exists (views are immutable)")
    src = resolve_source(pack, views_root, spec["source"], hf_download)
    unit = pack.unit_field
    views_root.mkdir(parents=True, exist_ok=True)
    tmp = Path(tempfile.mkdtemp(prefix=f".{name}.", dir=views_root))
    try:
        dst = tmp / spec["mount_name"]
        con = duckdb.connect()
        if threads:
            con.execute(f"SET threads = {int(threads)}")
        con.execute("SET preserve_insertion_order = true")
        cols = [r[0] for r in con.execute("DESCRIBE SELECT * FROM read_parquet(?)", [str(src)]).fetchall()]
        missing = [c for c in pack.spec.get("required_view_columns", []) if c not in cols]
        if missing:
            raise ViewError(f"source lacks required columns: {missing}")

        recipe: dict = {"source": spec["source"]}
        where, join, select_unit = "", "", f't."{unit}"'
        if "exclude_units" in spec:
            ex = spec["exclude_units"]
            excluded = _read_column(_resolve_pack_file(pack, ex["file"]), ex["column"])
            con.execute("CREATE TEMP TABLE excluded(u VARCHAR)")
            con.executemany("INSERT INTO excluded VALUES (?)", [(u,) for u in excluded])
            where = f'WHERE t."{unit}" NOT IN (SELECT u FROM excluded)'
            recipe["exclude_units"] = {**ex, "n": len(excluded), "sha256": _hash_list(excluded)}
        if "relabel_units" in spec:
            rl = spec["relabel_units"]
            mapping = _read_mapping(_resolve_pack_file(pack, rl["file"]), rl["from"], rl["to"])
            con.execute("CREATE TEMP TABLE relabel(src VARCHAR, dst VARCHAR)")
            con.executemany("INSERT INTO relabel VALUES (?, ?)", list(mapping.items()))
            join = f'LEFT JOIN relabel r ON r.src = t."{unit}"'
            select_unit = f'COALESCE(r.dst, t."{unit}")'
            recipe["relabel_units"] = {**rl, "n": len(mapping), "sha256": _hash_list(sorted(mapping.items()))}

        dropped = list(spec.get("drop_columns", []))
        if unit in dropped or any(c not in cols for c in dropped):
            raise ViewError(f"cannot drop {dropped}: unknown column or the unit column")
        if dropped:
            recipe["drop_columns"] = dropped
        if where or "relabel_units" in spec or dropped:
            projection = ", ".join(f'{select_unit} AS "{c}"' if c == unit else f't."{c}"'
                                   for c in cols if c not in dropped)
            con.execute(
                f"COPY (SELECT {projection} FROM read_parquet(?) t {join} {where}) TO '{dst}' "
                "(FORMAT PARQUET, COMPRESSION ZSTD, ROW_GROUP_SIZE 1000000)",
                [str(src)],
            )
        else:
            shutil.copyfile(src, dst)

        cols = [c for c in cols if c not in dropped]
        units = [r[0] for r in con.execute(
            f'SELECT DISTINCT "{unit}" FROM read_parquet(?) ORDER BY 1', [str(dst)]).fetchall()]
        rows = con.execute("SELECT count(*) FROM read_parquet(?)", [str(dst)]).fetchone()[0]
        if "relabel_units" in spec:
            ctx, feat = pack.columns["context"], pack.columns["feature"]
            dupes = con.execute(
                f'SELECT count(*) FROM (SELECT "{unit}", "{ctx}", "{feat}", count(*) n FROM read_parquet(?) '
                f'GROUP BY ALL HAVING n > 1)', [str(dst)]).fetchone()[0] if ctx in cols else 0
            if dupes:
                raise ViewError(f"relabelling produced {dupes} duplicate (unit, context, gene) rows")
        con.close()
        manifest = {
            "view": name,
            "pack_id": pack.pack_id,
            "pack_version": pack.version,
            "mount_name": spec["mount_name"],
            "recipe": recipe,
            "sha256": sha256_file(dst),
            "bytes": dst.stat().st_size,
            "rows": rows,
            "columns": cols,
            "n_units": len(units),
            "units_sha256": _hash_list(units),
        }
        (tmp / "units.txt").write_text("\n".join(units) + "\n")
        (tmp / VIEW_MANIFEST).write_text(json.dumps(manifest, indent=2) + "\n")
        if out_dir.exists():
            shutil.rmtree(out_dir)  # only a partial, manifest-less leftover can reach here
        os.rename(tmp, out_dir)
    except BaseException:
        shutil.rmtree(tmp, ignore_errors=True)
        raise
    lock_view_permissions(out_dir)
    return manifest


def lock_view_permissions(d: Path) -> None:
    """Agents may open the data file by path but not list the directory or read the recipe (it names sources)."""
    for p in d.iterdir():
        p.chmod(0o400 if p.name == VIEW_MANIFEST else 0o444)
    d.chmod(0o711)


def verify_view(views_root: Path, name: str) -> list[str]:
    d = view_dir(views_root, name)
    m = json.loads((d / VIEW_MANIFEST).read_text())
    f = d / m["mount_name"]
    problems = []
    if not f.exists():
        return [f"{name}: data file missing"]
    if f.stat().st_size != m["bytes"]:
        problems.append(f"{name}: size mismatch")
    elif sha256_file(f) != m["sha256"]:
        problems.append(f"{name}: sha256 mismatch")
    return problems


def view_units(views_root: Path, name: str) -> list[str]:
    return (view_dir(views_root, name) / "units.txt").read_text().split()


def _hash_list(items) -> str:
    return hashlib.sha256(json.dumps(list(items), separators=(",", ":")).encode()).hexdigest()
