---
name: rcsb-pdb-skill
description: Query the RCSB PDB REST and search APIs for structure metadata, polymer entities, ligands and primary citations. Use when a PDB ID must be resolved or verified, or when searching the PDB for structures of a given complex, allele or peptide.
---

## Operating rules
- Use `scripts/rest_request.py` for all RCSB calls.
- Two different services, two different base URLs:
  - metadata: `base_url=https://data.rcsb.org`
  - search: `base_url=https://search.rcsb.org`
- Always confirm a PDB ID resolves before citing it. A 404 means the ID does not exist — report
  that, never substitute a similar-looking ID.
- The primary citation is under `rcsb_primary_citation` on the entry; prefer its DOI over a
  remembered one.
- Re-run requests rather than relying on older tool output in a long conversation.

## Execution behavior
- Return concise markdown summaries by default; return script JSON verbatim only when asked.
- Useful metadata paths:
  - `rest/v1/core/entry/<ID>` — title, resolution, experimental method, primary citation
  - `rest/v1/core/polymer_entity/<ID>/<ENTITY>` — one chain's sequence and source organism
  - `rest/v1/core/entry/<ID>` then `rcsb_entry_container_identifiers.polymer_entity_ids` to
    enumerate chains before fetching each
- For search, POST a query to `rcsbsearch/v2/query` with `json_body`.

## Input
- Read one JSON object from stdin.
- Required fields: `base_url`, `path`
- Optional: `method`, `params`, `headers`, `json_body`, `record_path`, `response_format`,
  `max_items`, `max_depth`, `timeout_sec`, `save_raw`, `raw_output_path`

## Output
- Success returns `ok`, `source`, `path`, `status_code`, and either compact `records` or a
  `summary`.
- Failure returns `ok=false` with `error.code` and `error.message`. A 404 surfaces as a
  `network_error` carrying the status; treat it as "this ID does not exist".

## Execution

Resolve one entry, with its primary citation:

```bash
echo '{"base_url":"https://data.rcsb.org","path":"rest/v1/core/entry/7OW6","max_depth":3,"max_items":12}' | python scripts/rest_request.py
```

One chain's sequence:

```bash
echo '{"base_url":"https://data.rcsb.org","path":"rest/v1/core/polymer_entity/7OW6/1"}' | python scripts/rest_request.py
```

Full-text search, returning scored identifiers:

```bash
echo '{"base_url":"https://search.rcsb.org","path":"rcsbsearch/v2/query","method":"POST","json_body":{"query":{"type":"terminal","service":"full_text","parameters":{"value":"HLA-A*11:01 KRAS"}},"return_type":"entry","request_options":{"paginate":{"start":0,"rows":25}}},"record_path":"result_set","max_items":25}' | python scripts/rest_request.py
```

## References
- No additional runtime references are required; keep the import package limited to this file and
  `scripts/rest_request.py`.
