#!/usr/bin/env bash
set -euo pipefail
umask 077

if [[ $(id -u) == 0 ]]; then
  printf 'installer validation requires a regular user\n' >&2
  exit 1
fi

if (( $# == 0 )); then
  fixtures=$(mktemp -d "${TMPDIR:-/tmp}/arto-installer-fixtures.XXXXXX")
  trap 'rm -rf -- "$fixtures"' EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  go test -v -count=1 -run '^TestBuildInstallerFixtures$' ./tools/release -args -installer-fixtures "$fixtures"
elif [[ $# == 1 && -n $1 ]]; then
  fixtures=$1
else
  printf 'usage: bash scripts/validation/installer.sh [FIXTURE_ROOT]\n' >&2
  exit 2
fi

ARTO_TEST_REQUIRE_DESKTOP=1 bash scripts/install_test.sh "$fixtures/0.0.0" "$fixtures/0.0.1"
