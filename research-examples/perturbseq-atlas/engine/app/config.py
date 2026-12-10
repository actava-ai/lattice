"""Shared paths and environment-derived settings."""

from __future__ import annotations

import os
from pathlib import Path

PROJECT_ROOT = Path(__file__).resolve().parent.parent
ATLAS_ROOT = PROJECT_ROOT.parent
REFERENCE_REPO = Path(os.environ.get("D1K_REFERENCE_REPO", ATLAS_ROOT / "distributed_agent"))
SHIPPED_SHI_RELEASE = REFERENCE_REPO / "src/distributed_agents/corpus/releases/shi"
PACKS_ROOT = PROJECT_ROOT / "domain_packs"
WORKSPACE_ROOT = Path(os.environ.get("D1K_WORKSPACE", PROJECT_ROOT / "workspace"))
