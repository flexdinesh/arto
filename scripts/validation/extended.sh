#!/usr/bin/env bash
# Optional diagnostics. Required correctness tests, including fuzz seeds, stay put.
set -euo pipefail
export GOMAXPROCS=2

preserve_fuzz_failure() {
  local result=$?
  # Go writes crashing inputs under the package, outside the runner's logs.
  if [[ -n "${ARTO_TEST_ARTIFACT_DIR:-}" && -d internal/svgimage/testdata/fuzz ]]; then
    if ! mkdir -p "$ARTO_TEST_ARTIFACT_DIR/svgimage" ||
       ! cp -R internal/svgimage/testdata/fuzz "$ARTO_TEST_ARTIFACT_DIR/svgimage/"; then
      printf '[extended] could not retain SVG fuzz corpus\n' >&2
      if [[ $result -eq 0 ]]; then result=1; fi
    fi
  fi
  exit "$result"
}
trap preserve_fuzz_failure EXIT

run() {
  local label=$1
  shift
  printf '\n[extended] %s\n' "$label"
  printf '[extended] command:'
  printf ' %q' "$@"
  printf '\n'
  "$@"
}

# No race instrumentation for timings. Numbers are informational, never gates.
run 'rendering and textdiff benchmarks (3 samples, 1s each, allocations)' \
  go test -vet=off -p=2 -parallel=2 -run='^$' \
  -bench='^(BenchmarkRender|BenchmarkLines)$' -benchmem -benchtime=1s -count=3 \
  ./internal/markdown ./internal/textdiff

run 'file artifact validation and read benchmarks (3 samples, 1s each, allocations)' \
  go test -vet=off -p=2 -parallel=2 -run='^$' \
  -bench='^(BenchmarkFileValidationSizeBudget|BenchmarkCheckStagedTXT25MiB|BenchmarkTXTFirstPage|BenchmarkFileReaderRoutes)$' \
  -benchmem -benchtime=1s -count=3 ./internal/posts ./internal/web

# Slow rendering checks skipped by required validation (ADR 0032). A fast
# Mermaid smoke and one OG card smoke stay required in core.
run 'rendering checks: icons, ICNS, diagrams, OG cards (race detector)' \
  env ARTO_EXTENDED=1 go test -vet=off -p=2 -parallel=2 -race -count=1 \
  -run='^(TestDesktopIconsDifferByIdentity|TestDesktopIsDeterministic|TestICNSHoldsPNGEntriesAtTheirSizes|TestDesktopIconFollowsIdentity|TestRender(Flowchart|Sequence|SyntaxError|UnknownDiagram|Options|Deterministic|Concurrent|MermaidSeveral|DrawsBandAndHeadline|MarkdownDocument))$' \
  ./internal/appicon ./internal/releaseartifact ./internal/diagram ./internal/markdown ./internal/ogimage

# FuzzParse's fixed seed corpus also runs in ordinary required correctness tests.
run 'SVG FuzzParse (30s, 2 workers)' \
  go test -vet=off -p=2 -parallel=2 -run='^$' \
  -fuzz='^FuzzParse$' -fuzztime=30s -fuzzminimizetime=1s ./internal/svgimage

run 'identity concurrency stress (10 repetitions, race detector)' \
  go test -vet=off -p=2 -parallel=2 -race -count=10 -v \
  -run='^(TestAdminsRemoveEachOtherConcurrently|TestTokenCapHoldsUnderConcurrentCreates)$' \
  ./internal/identity

run 'post concurrency stress (10 repetitions, race detector)' \
  go test -vet=off -p=2 -parallel=2 -race -count=10 -v \
  -run='^(TestConcurrentUpdatesSameVersion|TestHTMLArtifactConcurrentEditsKeepSourceAndExplanationAtomic)$' \
  ./internal/posts

run 'notification delivery stress (10 repetitions, race detector)' \
  go test -vet=off -p=2 -parallel=2 -race -count=10 -v \
  -run='^TestConcurrentWorkersSendEachNotificationOnce$' ./internal/notify

run 'migration and transaction stress (10 repetitions, race detector)' \
  go test -vet=off -p=2 -parallel=2 -race -count=10 -v \
  -run='^(TestConcurrentInstancesMigrateOnce|TestTxRetriesSerializationFailure)$' \
  ./internal/store
