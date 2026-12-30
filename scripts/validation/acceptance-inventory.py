#!/usr/bin/env python3
"""Require every Go package to belong to exactly one test group."""
import json
from pathlib import Path
groups = json.loads(Path("scripts/validation/groups.json").read_text())
packages = {str(p.parent) for root in ("cmd", "internal", "e2e") for p in Path(root).rglob("*.go")}
for package in sorted(packages):
    owners = [name for name in ("core", "application", "e2e")
              if any(package == p or package.startswith(p + "/") for p in groups[name]["packages"])]
    if len(owners) != 1:
        raise SystemExit(f"{package}: expected one group, got {owners}")
print(f"Partition covers {len(packages)} packages")
