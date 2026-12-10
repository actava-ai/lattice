"""Recompute the published coverage, verification and cost summaries from a workspace."""
import argparse
from collections import Counter
from decimal import Decimal
import hashlib
import json
from pathlib import Path


def audit(workspace):
    export = workspace / "exports/s3"
    manifest = json.loads((export / "manifest.json").read_text())
    for name, expected in manifest["files"].items():
        with (export / name).open("rb") as stream:
            checksum = hashlib.file_digest(stream, "sha256").hexdigest()
        if checksum != expected:
            raise ValueError(f"Atlas checksum mismatch for {name}")

    results = workspace / "results"
    numeric = json.loads((results / "s3_full_numeric.json").read_text())
    refs = json.loads((results / "s3_full_citations.json").read_text())["rows"]
    counts = Counter(row["status"] for row in refs)
    with_id = len(refs) - counts["no_identifier"]
    resolved = counts["consistent"] + counts["mismatch"]
    matched = numeric["match"]
    checked = matched + numeric["mismatch"]
    costs = json.loads((export / "costs.json").read_text(), parse_float=Decimal)
    shuffle = json.loads((results / "s3_r3.json").read_text())["primary"]
    print(f"Atlas files verified: {len(manifest['files'])}")
    print(f"Findings: {manifest['counts']['findings']:,}")
    print(f"Numeric matches on comparable rows: {matched}/{checked} ({matched / checked:.1%})")
    print(f"Reference records resolved: {resolved}/{with_id} with identifiers ({resolved / with_id:.1%})")
    print(f"Metadata consistent: {counts['consistent']}/{len(refs)} reference rows")
    for arm, record in shuffle.items():
        print(f"{arm}: {record['agree']}% agreement across {record['n']} primary findings")
    print(f"Model usage at API prices: ${sum(costs['stages'].values()):,.2f}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("workspace", type=Path)
    audit(parser.parse_args().workspace)
