"""SQLite FTS5 BM25 index over ledger text, with reciprocal-rank fusion across queries.

Generic over Domain Packs: the pack names the unit field, id field, indexed text
fields, and stored metadata fields. Retrieval order is a reading order, never a
biological score.
"""

from __future__ import annotations

import json
import re
import sqlite3
from collections import defaultdict
from collections.abc import Iterable, Sequence
from contextlib import closing
from dataclasses import dataclass
from pathlib import Path

TOKENIZER = "unicode61 remove_diacritics 2"
RRF_K = 60
MAX_QUERIES = 8
MAX_RESULTS = 50
QUERY_TOKEN = re.compile(r"[A-Za-z0-9]+")
QUERY_STOPWORDS = frozenset(
    "a about an and are as at be been being between by can could did do does for from had has have how "
    "in is it its of on or please show shows that the these this those to was were what which who why "
    "with would".split()
)
_IDENT = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")


@dataclass(frozen=True)
class IndexSpec:
    unit_field: str
    id_field: str
    text_fields: tuple[str, ...]
    meta_fields: tuple[str, ...] = ()

    def __post_init__(self) -> None:
        for f in (self.unit_field, self.id_field, *self.text_fields, *self.meta_fields):
            if not _IDENT.match(f):
                raise ValueError(f"invalid field name: {f}")


def _cell(v) -> str:
    if v is None:
        return ""
    if isinstance(v, list):
        return "|".join(str(x) for x in v if x is not None)
    return str(v)


def build_index(rows: Iterable[dict], spec: IndexSpec, index_path: Path, metadata: dict | None = None) -> int:
    """Build the index at ``index_path`` (written to a temp file, then renamed). Returns doc count."""
    docs = []
    seen = set()
    for r in rows:
        doc_id = f"{r[spec.unit_field]}:{r[spec.id_field]}"
        if doc_id in seen:
            raise ValueError(f"duplicate unit-scoped id: {doc_id}")
        seen.add(doc_id)
        docs.append((doc_id, r))
    docs.sort(key=lambda d: (d[0].casefold(), d[0]))

    tmp = index_path.with_name(index_path.name + ".tmp")
    tmp.unlink(missing_ok=True)
    index_path.parent.mkdir(parents=True, exist_ok=True)
    cols = (spec.unit_field, spec.id_field, *spec.text_fields, *spec.meta_fields)
    with closing(sqlite3.connect(tmp)) as con:
        con.executescript(
            "PRAGMA journal_mode = OFF; PRAGMA synchronous = OFF;"
            "CREATE TABLE metadata (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID;"
            f"CREATE TABLE docs (id INTEGER PRIMARY KEY, doc_id TEXT NOT NULL UNIQUE, "
            f"{', '.join(f'{c} TEXT NOT NULL' for c in cols)});"
            f"CREATE VIRTUAL TABLE docs_fts USING fts5({', '.join(spec.text_fields)}, "
            f"content='docs', content_rowid='id', tokenize='{TOKENIZER}');"
        )
        con.executemany(
            f"INSERT INTO docs (id, doc_id, {', '.join(cols)}) VALUES (?, ?, {', '.join('?' for _ in cols)})",
            [(i, doc_id, *(_cell(r.get(c)) for c in cols)) for i, (doc_id, r) in enumerate(docs, 1)],
        )
        con.execute("INSERT INTO docs_fts(docs_fts) VALUES ('rebuild')")
        meta = {
            "spec": json.dumps(spec.__dict__),
            "tokenizer": TOKENIZER,
            "ranking": "sqlite_fts5_bm25_then_rrf",
            "records": str(len(docs)),
            **{k: str(v) for k, v in (metadata or {}).items()},
        }
        con.executemany("INSERT INTO metadata VALUES (?, ?)", meta.items())
        con.commit()
    tmp.replace(index_path)
    return len(docs)


def query_tokens(value: str) -> list[str]:
    raw = list(dict.fromkeys(QUERY_TOKEN.findall(value.casefold())))
    tokens = [t for t in raw if t not in QUERY_STOPWORDS]
    return tokens or raw


def search(
    index_path: Path,
    queries: Sequence[str],
    top_k: int = 10,
    level: str = "finding",
    filters: dict[str, str] | None = None,
) -> list[dict]:
    if not 1 <= len(queries) <= MAX_QUERIES:
        raise ValueError(f"1..{MAX_QUERIES} queries required")
    top_k = min(top_k, MAX_RESULTS)
    with closing(sqlite3.connect(f"file:{index_path}?mode=ro", uri=True)) as con:
        con.row_factory = sqlite3.Row
        meta = dict(con.execute("SELECT key, value FROM metadata").fetchall())
        stored = json.loads(meta["spec"])
        spec = IndexSpec(**{k: tuple(v) if isinstance(v, list) else v for k, v in stored.items()})
        predicate, params = "", []
        for k, v in (filters or {}).items():
            if k not in spec.meta_fields and k != spec.unit_field:
                raise ValueError(f"filter field not stored: {k}")
            predicate += f" AND d.{k} = ?"
            params.append(v)
        weights = ", ".join("1.0" for _ in spec.text_fields)
        rrf: defaultdict[int, float] = defaultdict(float)
        ident: dict[int, tuple[str, str]] = {}
        for q in queries:
            tokens = query_tokens(q)
            if not tokens:
                raise ValueError(f"query has no searchable tokens: {q!r}")
            match = " OR ".join(f'"{t}"' for t in tokens)
            hits = con.execute(
                f"SELECT d.id, d.doc_id, d.{spec.unit_field} AS unit, bm25(docs_fts, {weights}) AS s "
                f"FROM docs_fts JOIN docs AS d ON d.id = docs_fts.rowid "
                f"WHERE docs_fts MATCH ?{predicate} ORDER BY s ASC, d.doc_id ASC",
                [match, *params],
            ).fetchall()
            for rank, h in enumerate(hits, 1):
                rrf[h["id"]] += 1.0 / (RRF_K + rank)
                ident[h["id"]] = (h["doc_id"], h["unit"])
        ordered = sorted(rrf, key=lambda i: (-rrf[i], ident[i][0].casefold(), ident[i][0]))
        if level == "unit":
            best: dict[str, int] = {}
            for i in ordered:
                best.setdefault(ident[i][1].casefold(), i)
            ordered = sorted(best.values(), key=lambda i: (-rrf[i], ident[i][1].casefold()))
        elif level != "finding":
            raise ValueError("level must be 'finding' or 'unit'")
        out = []
        for rank, i in enumerate(ordered[:top_k], 1):
            row = dict(con.execute("SELECT * FROM docs WHERE id = ?", (i,)).fetchone())
            row.pop("id")
            out.append({"rank": rank, "rrf_score": round(rrf[i], 8), **row})
        return out
