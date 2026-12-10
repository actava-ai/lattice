"""Pack-side preparation (a standalone Modal app, not engine code): Tahoe-100M pseudobulk DE -> this pack's view
source on the data Volume.

Downloads each of the 1,026 public shards of ``tahoebio/Tahoe-100M/metadata/pseudobulk_differential_expression``
(CC0) into scratch, keeps the selected compounds, and replaces each drug name with its opaque code from
``compound_codes.json`` (code -> drug; the operator writes it from the orchestrator-side key, uploads nothing
else). Output: ``/vol/data/sources/tahoe100m/tahoe_subset.parquet`` (merged from per-shard files) with names,
gene_target (compound code), group_name (``<cell line> @ <dose> uM``), cell_line, concentration_uM,
logfoldchanges, lfc_se, scores, pvals, pvals_adj, base_mean, n_pert_matched, n_ctrl_matched. Drug names never
reach the Volume.

Usage: modal run domain_packs/compoundscreen-tahoe2025/prepare/prepare_modal.py --codes <compound_codes.json>
"""

from __future__ import annotations

import json

import modal

app = modal.App("d1k-prepare-tahoe100m")
image = modal.Image.debian_slim(python_version="3.12").pip_install("duckdb==1.1.3", "huggingface_hub==0.26.2")
data = modal.Volume.from_name("discovery1000-data")
REPO, PREFIX = "tahoebio/Tahoe-100M", "metadata/pseudobulk_differential_expression"
OUT = "/vol/data/sources/tahoe100m/shards"
N_SHARDS = 1026


@app.function(image=image, volumes={"/vol/data": data}, secrets=[modal.Secret.from_name("hf-token")], cpu=2,
              memory=8192, timeout=3600, retries=3, max_containers=64)
def shard(i: int, codes: dict[str, str]) -> dict:
    import os
    import tempfile

    import duckdb
    from huggingface_hub import hf_hub_download

    name = f"train-{i:05d}-of-{N_SHARDS:05d}"
    os.makedirs(OUT, exist_ok=True)
    out = f"{OUT}/{name}.parquet"
    if os.path.exists(out):
        return {"shard": i, "skipped": True}
    local = hf_hub_download(REPO, f"{PREFIX}/{name}.parquet", repo_type="dataset", cache_dir=tempfile.mkdtemp())
    con = duckdb.connect()
    con.execute("CREATE TEMP TABLE m(drug VARCHAR, code VARCHAR)")
    con.executemany("INSERT INTO m VALUES (?, ?)", [(d, c) for c, d in codes.items()])
    tmp = out + ".tmp"
    con.execute(f"""COPY (
        SELECT gene_name AS names, m.code AS gene_target, Cell_Name_Vevo AS group_name,
               concentration AS concentration_uM, log2FoldChange AS logfoldchanges, lfcSE AS lfc_se,
               stat AS scores, pvalue AS pvals, padj AS pvals_adj, baseMean AS base_mean,
               n_cells_trt AS n_pert_matched, n_cells_ctrl AS n_ctrl_matched
        FROM read_parquet('{local}') t JOIN m ON t.drug = m.drug
    ) TO '{tmp}' (FORMAT parquet)""")
    n = con.execute(f"SELECT count(*) FROM read_parquet('{tmp}')").fetchone()[0]
    os.replace(tmp, out)
    data.commit()
    return {"shard": i, "rows": n}


@app.function(image=image, volumes={"/vol/data": data}, cpu=16, memory=65536, timeout=4 * 3600,
              ephemeral_disk=600 * 1024)
def merge() -> dict:
    """One file sorted by compound and cell line, so a unit's rows sit in contiguous row groups."""
    import os

    import duckdb

    data.reload()
    final = "/vol/data/sources/tahoe100m/tahoe_subset.parquet"
    con = duckdb.connect()
    con.execute("SET temp_directory='/tmp/duck'; SET preserve_insertion_order=false")
    # one context per (cell line, dose): DE was estimated per condition, so (unit, group, gene) stays unique
    con.execute(f"""COPY (SELECT names, gene_target,
                           group_name || ' @ ' || CAST(round(concentration_uM, 3) AS VARCHAR) || ' uM' AS group_name,
                           group_name AS cell_line, concentration_uM, logfoldchanges, lfc_se, scores, pvals,
                           pvals_adj, base_mean, n_pert_matched, n_ctrl_matched
                    FROM read_parquet('{OUT}/*.parquet')
                    ORDER BY gene_target, group_name, names)
                    TO '{final}.tmp' (FORMAT parquet, ROW_GROUP_SIZE 122880)""")
    os.replace(final + ".tmp", final)
    out = con.execute(f"SELECT count(*), count(DISTINCT gene_target), count(DISTINCT group_name), "
                      f"count(DISTINCT names) FROM read_parquet('{final}')").fetchone()
    data.commit()
    return dict(zip(("rows", "units", "cell_lines", "genes"), out, strict=True))


@app.local_entrypoint()
def main(codes: str, shards: str = "", skip_merge: bool = False):
    mapping = json.loads(open(codes).read())
    ids = [int(x) for x in shards.split(",")] if shards else range(N_SHARDS)
    results = list(shard.map(ids, kwargs={"codes": mapping}, return_exceptions=True))
    bad = [r for r in results if isinstance(r, Exception)]
    rows = sum(r.get("rows", 0) for r in results if isinstance(r, dict))
    print(json.dumps({"shards": len(results), "failed": len(bad), "rows": rows,
                      "errors": [repr(b)[:200] for b in bad[:5]]}))
    if not bad and not skip_merge:
        print(json.dumps(merge.remote()))


@app.function(image=image, volumes={"/vol/data": data}, cpu=8, memory=32768, timeout=3600)
def contexts() -> list[str]:
    """Distinct ``group_name`` values of the merged source (the pack's context vocabulary)."""
    import duckdb

    return [r[0] for r in duckdb.sql("SELECT DISTINCT group_name FROM read_parquet("
                                     "'/vol/data/sources/tahoe100m/tahoe_subset.parquet') ORDER BY 1").fetchall()]


@app.local_entrypoint()
def list_contexts():
    print(json.dumps(contexts.remote()))
