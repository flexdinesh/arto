#!/usr/bin/env bash
# The public website and docs (https://getarto.app).
set -euo pipefail
cd "$(dirname "$0")/../site"
pnpm install --frozen-lockfile --ignore-scripts
if [[ ${1:-build} == dev ]]; then
  exec pnpm run dev
fi
pnpm run build
pnpm run typecheck
pnpm run check:output
if [[ ${1:-build} == preview ]]; then
  exec pnpm run preview
fi
