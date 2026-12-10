"""Citation resolution: does each reference identify a real record whose first author and year match the citation?

Identifiers (PMID, PMCID, DOI) are extracted from the reference's URL and citation text, converted to PMIDs via
NCBI's ID converter where needed, and resolved with E-utilities ``esummary``. Runs on the orchestrator; no user
identifiers are sent (anonymous E-utilities usage, rate-limited).
"""

from __future__ import annotations

import json
import re
import time
import unicodedata
import urllib.error
import urllib.parse
import urllib.request
from collections import Counter
from collections.abc import Callable
from pathlib import Path

EUTILS = "https://eutils.ncbi.nlm.nih.gov/entrez/eutils/esummary.fcgi"
IDCONV = "https://pmc.ncbi.nlm.nih.gov/tools/idconv/api/v1/articles/"  # one id type per request
_PMID = re.compile(r"pubmed\.ncbi\.nlm\.nih\.gov/(\d+)|PMID:?\s*(\d+)", re.I)
_PMC = re.compile(r"\b(PMC\d+)\b")
_DOI = re.compile(r"\b(10\.\d{4,9}/[^\s\"'<>]+[^\s\"'<>.,;)])")
_YEAR = re.compile(r"\b(19[5-9]\d|20[0-4]\d)\b")

Fetch = Callable[[str], dict]


def http_json(url: str) -> dict:
    req = urllib.request.Request(url, headers={"User-Agent": "discovery1000-citation-check"})
    with urllib.request.urlopen(req, timeout=30) as r:
        return json.loads(r.read().decode())


def extract_ids(ref: dict) -> dict:
    text = f"{ref.get('url') or ''} {ref.get('citation') or ''}"
    pm = next((a or b for a, b in _PMID.findall(text)), None)
    pmc = next(iter(_PMC.findall(text)), None)
    doi = next(iter(_DOI.findall(text)), None)
    return {"pmid": pm, "pmcid": pmc, "doi": doi}


def _fold(s: str) -> str:
    return unicodedata.normalize("NFKD", s).encode("ascii", "ignore").decode().casefold()


def cited_first_author(citation: str) -> str | None:
    m = re.match(r"\s*([A-Za-zÀ-ÿ'\-]+(?:\s+(?:van|von|de|del|der|da|di|le|la)\s+[A-Za-zÀ-ÿ'\-]+)?)", citation or "")
    return _fold(m.group(1)) if m else None


def _words(s: str) -> set[str]:
    return {w for w in re.findall(r"[a-z0-9]+", _fold(s)) if len(w) > 2}


def _containment(title: str, citation: str) -> float:
    """Fraction of the record title's words that appear in the citation (title-first citations have no author)."""
    t = _words(title)
    return len(t & _words(citation)) / len(t) if t else 0.0


def _batched(xs: list[str], n: int):
    for i in range(0, len(xs), n):
        yield xs[i:i + n]


def resolve_references(rows: list[dict], fetch: Fetch = http_json, pause_s: float = 0.4) -> dict:
    ids = {(r["unit_id"], r["ref_id"]): extract_ids(r) for r in rows}
    # PMCID / DOI -> PMID via the ID converter
    conv: dict[str, str] = {}

    def convert(chunk: list[str], idtype: str) -> None:
        q = {"ids": ",".join(chunk), "idtype": idtype, "format": "json", "tool": "discovery1000"}
        try:
            d = fetch(f"{IDCONV}?{urllib.parse.urlencode(q)}")
        except (urllib.error.HTTPError, ValueError):
            if len(chunk) > 1:  # one malformed id rejects the whole batch: retry individually
                for x in chunk:
                    convert([x], idtype)
            return
        for rec in d.get("records", []):
            if rec.get("pmid"):
                for k in ("pmcid", "doi", "requested-id"):
                    if rec.get(k):
                        conv[str(rec[k]).casefold()] = str(rec["pmid"])
        time.sleep(pause_s)

    for field, idtype in (("pmcid", "pmcid"), ("doi", "doi")):
        need = sorted({i[field] for i in ids.values() if not i["pmid"] and i[field]})
        for chunk in _batched(need, 100):
            convert(chunk, idtype)
    for i in ids.values():
        if not i["pmid"]:
            i["pmid"] = conv.get((i["pmcid"] or "").casefold()) or conv.get((i["doi"] or "").casefold())
    pmids = sorted({i["pmid"] for i in ids.values() if i["pmid"]})
    meta: dict[str, dict] = {}
    for chunk in _batched(pmids, 200):
        d = fetch(f"{EUTILS}?{urllib.parse.urlencode({'db': 'pubmed', 'retmode': 'json', 'id': ','.join(chunk)})}")
        res = d.get("result", {})
        for p in res.get("uids", []):
            meta[p] = res[p]
        time.sleep(pause_s)
    out = []
    for r in rows:
        i = ids[(r["unit_id"], r["ref_id"])]
        m = meta.get(i["pmid"] or "")
        row = {"unit_id": r["unit_id"], "ref_id": r["ref_id"], **i}
        if not any(i.values()):
            row["status"] = "no_identifier"
        elif not m or m.get("error"):
            row["status"] = "unresolved"
        else:
            years = {int(y) for y in _YEAR.findall(r.get("citation") or "")}
            pub_year = int(_YEAR.findall(m.get("pubdate") or m.get("epubdate") or "")[0]) \
                if _YEAR.findall(m.get("pubdate") or m.get("epubdate") or "") else None
            first = _fold((m.get("authors") or [{}])[0].get("name", "").split(" ")[0])
            cited = cited_first_author(r.get("citation") or "")
            author_ok = bool(cited and first and (cited == first or cited in first or first in cited))
            title_ok = _containment(m.get("title") or "", r.get("citation") or "") >= 0.6
            year_ok = (not years) or pub_year is None or any(abs(y - pub_year) <= 1 for y in years)
            row.update(title=m.get("title"), pub_year=pub_year, first_author=first,
                       status="consistent" if (author_ok or title_ok) and year_ok else "mismatch",
                       author_ok=author_ok, title_ok=title_ok, year_ok=year_ok)
        out.append(row)
    c = Counter(x["status"] for x in out)
    with_id = len(out) - c["no_identifier"]
    return {"references": len(out), **{k: c[k] for k in ("consistent", "mismatch", "unresolved", "no_identifier")},
            "resolved_rate": (c["consistent"] + c["mismatch"]) / with_id if with_id else None,
            "consistent_rate": c["consistent"] / len(out) if out else None, "rows": out}


def verify_release_citations(release: Path, fetch: Fetch = http_json) -> dict:
    rows = [json.loads(x) for x in (release / "ledgers/references.jsonl").read_text().splitlines() if x.strip()]
    return {"release": release.name, **resolve_references(rows, fetch)}
