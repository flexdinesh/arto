#!/usr/bin/env bash
# The public website and docs. SITE_URL is the public origin, when known.
set -euo pipefail
cd "$(dirname "$0")/../site"
pnpm install --frozen-lockfile --ignore-scripts
if [[ ${1:-build} == dev ]]; then
  exec pnpm run dev
fi
pnpm run build
pnpm run typecheck
