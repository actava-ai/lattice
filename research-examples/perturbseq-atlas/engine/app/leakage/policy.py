"""Source-withholding policy: deny-pattern matching (ported from the reference bioeval harness).

Matching is case-folded substring, plus an alphanumeric-only "compact" match for
patterns with at least 8 compact characters (catches reformatted DOIs/titles).
Matches are reported as short pattern hashes so audit logs never echo the identifiers.
"""

from __future__ import annotations

import hashlib
import re
from dataclasses import dataclass
from pathlib import Path

import yaml

_NON_ALNUM = re.compile(r"[^a-z0-9]+")
MIN_PATTERN_LEN = 6
MIN_COMPACT_LEN = 8


def _compact(text: str) -> str:
    return _NON_ALNUM.sub("", text.casefold())


def pattern_tag(pattern: str) -> str:
    return hashlib.sha256(pattern.encode()).hexdigest()[:12]


@dataclass(frozen=True)
class DenyPolicy:
    patterns: tuple[str, ...]
    source_published: str | None = None

    def __post_init__(self) -> None:
        if not self.patterns:
            raise ValueError("deny policy needs at least one pattern")
        short = [p for p in self.patterns if len(p) < MIN_PATTERN_LEN]
        if short:
            raise ValueError(f"deny patterns shorter than {MIN_PATTERN_LEN} chars: {len(short)}")

    @classmethod
    def from_yaml(cls, path: Path) -> DenyPolicy:
        data = yaml.safe_load(path.read_text())
        return cls(tuple(data["deny_patterns"]), str(data.get("source_published") or "") or None)

    @property
    def digest(self) -> str:
        return hashlib.sha256("\n".join(self.patterns).encode()).hexdigest()

    def matches(self, text: str) -> list[str]:
        folded = text.casefold()
        compact = _compact(text)
        hits = set()
        for p in self.patterns:
            pc = _compact(p)
            if p.casefold() in folded or (len(pc) >= MIN_COMPACT_LEN and pc in compact):
                hits.add(pattern_tag(p))
        return sorted(hits)

    def scan_files(self, paths) -> dict[str, list[str]]:
        """Return {path: [pattern tags]} for every readable text file that matches."""
        found = {}
        for p in paths:
            p = Path(p)
            if not p.is_file():
                continue
            try:
                text = p.read_text(encoding="utf-8", errors="replace")
            except OSError:
                continue
            hits = self.matches(text)
            if hits:
                found[str(p)] = hits
        return found
