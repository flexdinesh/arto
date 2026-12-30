#!/usr/bin/env bash
# Both local builds and archived release sources use the checkout's pinned tools.
set -euo pipefail
cd frontend
pnpm install --frozen-lockfile --ignore-scripts
if [[ ${1:-} == generate ]]; then
  exec pnpm run generate
fi
pnpm run build
test -s ../internal/ui/static/spa/manifest.json
