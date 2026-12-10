"""Multi-lane prefilter ranking with per-lane empirical-null calibration (reference paper, Supplement:
"Relational discovery and prioritization").

Each lane produces a raw score per document; a lane-specific Efron empirical null (central matching on the
z-transformed raw scores) turns it into a local FDR, the lane score is ``-log10(lfdr)`` and the document score
is the maximum over lanes (the winning lane is the "facet"). As in the paper this ranks context for synthesis
agents; it is not a measure of biological truth.

Lanes are generic; their vocabularies come from the caller (a Domain Pack):
- ``idf_overlap``: IDF-weighted overlap of a document's genes with genes of other documents (rare shared genes);
- ``term_features``: weighted hits of feature terms (e.g. contextually distinctive programs);
- ``bm25``: BM25 relevance of the document text to a query.
"""

from __future__ import annotations

import math
import re
from collections import Counter

import numpy as np
from scipy.stats import norm

TOKEN = re.compile(r"[a-z0-9][a-z0-9\-]*")


def idf_overlap(genes: list[list[str]]) -> np.ndarray:
    """Sum of log(N/df) over a document's genes that also occur in at least one other document."""
    n = len(genes)
    df = Counter(g for gs in genes for g in set(gs))
    return np.array([sum(math.log(n / df[g]) for g in set(gs) if df[g] >= 2) for gs in genes], dtype=float)


def term_features(texts: list[str], features: dict[str, float]) -> np.ndarray:
    """Weighted count of distinct feature patterns (regexes, case-insensitive) present in each text."""
    pats = [(re.compile(p, re.I), w) for p, w in features.items()]
    return np.array([sum(w for p, w in pats if p.search(t)) for t in texts], dtype=float)


def bm25(texts: list[str], query: list[str], k1: float = 1.2, b: float = 0.75) -> np.ndarray:
    """Okapi BM25 of each text against the query terms (prefix match on lowercase tokens, e.g. "converg")."""
    docs = [TOKEN.findall(t.lower()) for t in texts]
    n = len(docs)
    avg = sum(map(len, docs)) / n if n else 0.0
    out = np.zeros(n)
    for q in query:
        tf = [sum(1 for w in d if w.startswith(q)) for d in docs]
        df = sum(1 for x in tf if x)
        if not df:
            continue
        idf = math.log(1 + (n - df + 0.5) / (df + 0.5))
        for i, (x, d) in enumerate(zip(tf, docs, strict=True)):
            if x:
                out[i] += idf * x * (k1 + 1) / (x + k1 * (1 - b + b * len(d) / avg))
    return out


def efron_lfdr(raw: np.ndarray, bins: int = 60, center: float = 0.5, df: int = 7) -> np.ndarray:
    """Upper-tail local FDR from an empirical null fitted to the centre of the score distribution.

    Raw scores are standardized by median and MAD (std when the MAD is 0). The mixture density f is a Poisson
    regression (polynomial of degree ``df``) on the z histogram; the null f0 = pi0 * N(delta, sigma^2) is fitted
    by central matching on the middle ``center`` of z (median/MAD when ties leave too few central bins), and
    lfdr = min(1, f0 / f). Scores at or below the null centre get lfdr = 1.
    """
    raw = np.asarray(raw, dtype=float)
    n = len(raw)
    if n < 20 or np.ptp(raw) == 0:
        return np.ones(n)
    # robust standardization keeps the shape of the score distribution (a rank transform would force z to be
    # exactly normal and hide the upper tail); ties at the floor stay tied
    med = float(np.median(raw))
    scale = float(np.median(np.abs(raw - med))) * 1.4826 or float(raw.std()) or 1.0
    z = (raw - med) / scale
    counts, edges = np.histogram(z, bins=bins)
    mids = (edges[:-1] + edges[1:]) / 2
    width = edges[1] - edges[0]
    x = (mids - mids.mean()) / mids.std()
    design = np.vander(x, df + 1, increasing=True)
    beta = np.zeros(df + 1)
    beta[0] = math.log(max(counts.mean(), 1e-9))
    for _ in range(100):  # IRLS for Poisson log-linear fit
        mu = np.exp(np.clip(design @ beta, -50, 50))
        w = mu
        zw = design @ beta + (counts - mu) / np.maximum(mu, 1e-12)
        a = design.T @ (w[:, None] * design) + 1e-8 * np.eye(df + 1)
        nb = np.linalg.solve(a, design.T @ (w * zw))
        if np.max(np.abs(nb - beta)) < 1e-8:
            beta = nb
            break
        beta = nb
    logf = design @ beta - math.log(n * width)
    lo, hi = np.quantile(z, [0.5 - center / 2, 0.5 + center / 2])
    m = (mids >= lo) & (mids <= hi) & (counts > 0)
    c2 = 0.0
    if m.sum() >= 3:  # central matching: log f ~ quadratic in z near the centre -> pi0 * N(delta, sigma^2)
        c2, c1, c0 = np.polyfit(mids[m], logf[m], 2)
    if c2 < 0:
        sigma = math.sqrt(-1 / (2 * c2))
        delta = c1 * sigma ** 2
        log_pi0 = c0 + delta ** 2 / (2 * sigma ** 2) + math.log(sigma * math.sqrt(2 * math.pi))
        pi0 = min(1.0, math.exp(log_pi0))
    else:  # heavy ties (e.g. most documents score 0): robust null from the median and MAD of z
        delta = float(np.median(z))
        mad = float(np.median(np.abs(z - delta))) * 1.4826
        sigma = mad if mad > 1e-6 else 1.0
        pi0 = min(1.0, 2 * float(np.mean(z <= delta)))
    f0 = pi0 * norm.pdf(z, delta, sigma)
    f = np.exp(np.interp(z, mids, logf))
    lfdr = np.minimum(1.0, f0 / np.maximum(f, 1e-300))
    lfdr[z <= delta] = 1.0
    return lfdr


def lane_scores(raw_by_lane: dict[str, np.ndarray]) -> tuple[np.ndarray, list[str], dict[str, np.ndarray]]:
    """-log10(lfdr) per lane, the document score (max over lanes) and the winning lane per document."""
    # lfdr is floored at 1/n, so scores lie in [0, log10(n)] (the reference scores top out near log10(3,397))
    per = {k: -np.log10(np.clip(efron_lfdr(v), 1 / len(v), 1.0)) for k, v in raw_by_lane.items()}
    names = list(per)
    mat = np.vstack([per[k] for k in names])
    best = mat.argmax(axis=0)
    return mat.max(axis=0), [names[i] for i in best], per
