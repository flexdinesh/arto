#!/usr/bin/env bash
set -euo pipefail
case "$1" in
css) bash scripts/ci/css.sh ;;
prepare) python3 scripts/validation/prepare.py "${2:-test}" ;;
binaries)
 go build -buildvcs=false -o /home/validator/arto ./cmd/arto ;;
frontend)
 # This runner gets a private, disposable source tree. Check drift before
 # building, then let Vite generate the route tree before TypeScript runs.
 cd frontend
 expected=$(mktemp)
 trap 'rm -f "$expected"' EXIT
 cp src/api/generated.ts "$expected"
 pnpm run generate
 if ! diff -u "$expected" src/api/generated.ts; then
  echo 'OpenAPI types are stale. Run mise run frontend:generate and commit the result.' >&2
  exit 1
 fi
 pnpm run build
 test -s ../internal/ui/static/spa/manifest.json
 pnpm run typecheck
 pnpm run lint
 pnpm run test
 ;;
workflow)
 bash scripts/workflow_test.sh
 python3 -m unittest discover -s scripts/validation -p 'test_*.py'
 python3 scripts/validation/acceptance-inventory.py
 (cd desktop/app && go test -count=1 -race -p 2 ./...)
 ;;
installer)
 fixtures=/home/validator/prepared/installer
 if [[ -d "$fixtures" ]]; then
  exec bash scripts/validation/installer.sh "$fixtures"
 fi
 exec bash scripts/validation/installer.sh
 ;;
lint)
 go vet ./...
 go tool staticcheck ./... ;;
extended) bash scripts/validation/extended.sh ;;
core|application|e2e|test) exec python3 scripts/validation/prepare.py run ;;
*) echo "unknown internal validation task: $1" >&2; exit 2 ;;
esac
