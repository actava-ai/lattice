---
name: corpus
description: Read-only access to the frozen corpus of per-target reports from this screen (Findings, null findings, pathways, cell types, evidence, references) and its bottom-up Claims. Use it to find what earlier per-target analyses concluded about a target, which targets they linked, and which Claims several targets support.
---

# Frozen report corpus

The corpus lives in `corpus/` (read-only). Run every command as

```
python .claude/skills/corpus/corpus.py <command> [args]
```

Each command prints one JSON object. Lists are paged: at most 50 rows and 32 KB per call, `total` is the exact count, use `--offset` for the next page.

| Command | Use |
|---|---|
| `calibrate [topic]` | Inventory counts of the corpus (no topic lists the topics). Read this first. |
| `target-context <Target>` | A target's Claims, Findings (with Claim disposition) and explicit references to/from other targets. |
| `get-finding <Target:F003>` | One Finding in full, with its Claim contributions. |
| `search-claims "<terms>" [--targets A B] [--confidence high]` | Lexical search over Claim statements and scopes. |
| `get-claim <claim_id>` | One Claim and every contributing Finding with its role and rationale. |
| `compare-targets <A> <B>` | Shared Claims and explicit Finding references in both directions. |
| `related-targets <Target> [--basis shared_claim]` | Targets linked by shared Claims or explicit references. |
| `query-ledger --ledger findings --genes G1 G2 --finding-types convergent_module` | Filter a ledger (findings, null_findings, pathways, cell_types). |
| `resolve-evidence --gene <Target> --evidence-ids E001` | Evidence rows and references cited by a target's Findings. |
| `nominate --seeds A,B,C [--eligible-file f]` | Candidate pool of targets linked to seed targets. |

Rules:
- The corpus and the screen data describe the same experiment; corpus agreement is not independent replication.
- Retrieval order, link counts and seed multiplicity are navigation only. Never use them as a candidate score or a final ordering: base rankings on the evidence you read and on the data.
- Cite corpus material by Finding doc id (`Target:F003`) or Claim id in your trace.
