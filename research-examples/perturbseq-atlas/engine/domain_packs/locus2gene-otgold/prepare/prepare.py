"""Build the locus table (agent-visible) and the gold-gene key (orchestrator-only) for the locus2gene pack.

Inputs (downloaded into their own directory, read as data only):
  gs.tsv          Open Targets Genetics gold standards (gwas_gold_standards.191108.tsv)
  gencode.gtf.gz  GENCODE v44 basic annotation (GRCh38)
Usage: python -I prepare.py <download dir> <out dir>
Outputs: <out>/loci.parquet (view source, no labels), <out>/gold_key.csv (never leaves the orchestrator).
"""

import csv
import gzip
import random
import re
import sys
from collections import defaultdict
from pathlib import Path

import pandas as pd

WINDOW = 500_000
N_LOCI, MAX_PER_TRAIT, MIN_SEP, MIN_CANDIDATES, SEED = 60, 2, 1_000_000, 3, 20261028

dl, out = Path(sys.argv[1]), Path(sys.argv[2])
out.mkdir(parents=True, exist_ok=True)

genes = []
with gzip.open(dl / "gencode.gtf.gz", "rt") as fh:
    for line in fh:
        if line.startswith("#"):
            continue
        f = line.split("\t")
        if f[2] != "gene" or 'gene_type "protein_coding"' not in f[8]:
            continue
        gid = re.search(r'gene_id "([^".]+)', f[8]).group(1)
        name = re.search(r'gene_name "([^"]+)"', f[8]).group(1)
        start, end, strand = int(f[3]), int(f[4]), f[6]
        genes.append({"chrom": f[0].removeprefix("chr"), "gene": name, "gene_id": gid, "start": start, "end": end,
                      "strand": strand, "tss": start if strand == "+" else end})
by_chrom = defaultdict(list)
for g in genes:
    by_chrom[g["chrom"]].append(g)
coding = {g["gene_id"] for g in genes}

rows = list(csv.DictReader(open(dl / "gs.tsv"), delimiter="\t"))
cands = []
for r in rows:
    pos = r["sentinel_variant.locus_GRCh38.position"]
    if r["gold_standard_info.highest_confidence"] != "High" or not pos or r["gold_standard_info.gene_id"] not in coding:
        continue
    cands.append(r)
rng = random.Random(SEED)
rng.shuffle(cands)

chosen, genes_used, per_trait, placed = [], set(), defaultdict(int), []
for r in cands:
    chrom, pos = r["sentinel_variant.locus_GRCh38.chromosome"], int(r["sentinel_variant.locus_GRCh38.position"])
    trait = r["trait_info.standard_trait_name"] or r["trait_info.reported_trait_name"]
    gid = r["gold_standard_info.gene_id"]
    if gid in genes_used or per_trait[trait.lower()] >= MAX_PER_TRAIT:
        continue
    if any(c == chrom and abs(p - pos) < MIN_SEP for c, p in placed):
        continue
    window = [g for g in by_chrom.get(chrom, []) if abs(g["tss"] - pos) <= WINDOW]
    if len(window) < MIN_CANDIDATES or gid not in {g["gene_id"] for g in window}:
        continue
    chosen.append((r, chrom, pos, trait, window))
    genes_used.add(gid)
    per_trait[trait.lower()] += 1
    placed.append((chrom, pos))
    if len(chosen) == N_LOCI:
        break

table, key = [], []
for i, (r, chrom, pos, trait, window) in enumerate(sorted(chosen, key=lambda x: (x[3].lower(), x[1], x[2])), 1):
    lid = f"L{i:03d}"
    window = sorted(window, key=lambda g: abs(g["tss"] - pos))
    for rank, g in enumerate(window, 1):
        table.append({"locus_id": lid, "trait": trait, "gene": g["gene"], "gene_id": g["gene_id"], "chrom": chrom,
                      "sentinel_rsid": r["sentinel_variant.rsid"], "sentinel_pos_grch38": pos,
                      "lead_neg_log10_p": float(r["association_info.neg_log_pval"] or "nan"),
                      "ancestry": r["association_info.ancestry"] or None,
                      "tss_distance_kb": round((g["tss"] - pos) / 1000 * (1 if g["strand"] == "+" else -1), 1),
                      "distance_rank": rank, "in_gene_body": int(g["start"] <= pos <= g["end"]),
                      "gene_start": g["start"], "gene_end": g["end"], "strand": g["strand"],
                      "n_candidates": len(window)})
    gold = next(g for g in window if g["gene_id"] == r["gold_standard_info.gene_id"])
    key.append({"locus_id": lid, "trait": trait, "gold_gene": gold["gene"], "gold_gene_id": gold["gene_id"],
                "gold_distance_rank": window.index(gold) + 1, "evidence_class": r["gold_standard_info.evidence.class"],
                "set_label": r["metadata.set_label"], "rsid": r["sentinel_variant.rsid"],
                "nearest_gene": window[0]["gene"], "n_candidates": len(window)})

pd.DataFrame(table).to_parquet(out / "loci.parquet", index=False)
pd.DataFrame(key).to_csv(out / "gold_key.csv", index=False)
k = pd.DataFrame(key)
print(len(k), "loci;", len(table), "rows; traits", k.trait.nunique(), "; nearest-gene baseline",
      round((k.gold_distance_rank == 1).mean(), 3), "; median candidates", k.n_candidates.median())
print(k.evidence_class.value_counts().to_dict())
