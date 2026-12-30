#!/usr/bin/env bash
# Compatibility entrypoint for mise run check:pr; never publishes a branch or PR.
set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
exec python3 "$root/scripts/validation/run.py" check "$@"
