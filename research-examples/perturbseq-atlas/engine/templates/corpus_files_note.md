---

## Frozen corpus (engine contract)

A frozen, read-only file set has been mounted for this assignment. It is a plain file set, not a
queryable database: open the files directly with ordinary tools. There is no corpus skill, and
nothing to install.

- `corpus/manifest.json` lists everything mounted, and the section below enumerates the same paths.
- The files are frozen inputs. You may not write to them, and nothing you write into `corpus/` is
  persisted.
- Provenance matters: where a row carries a `_provenance` field, `schema_valid` means it passed the
  pack's extractor and `recovered` means it is readable but was NOT schema-validated. Do not treat a
  recovered row as a validated one.
- If a file your brief names is absent or unreadable, say so explicitly and report the blocker
  rather than proceeding as though you had read it. Do not substitute your own recollection for a
  file you could not open.
