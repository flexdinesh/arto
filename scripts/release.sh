#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
die() { printf 'release: %s\n' "$*" >&2; exit 1; }

num='(0|[1-9][0-9]{0,7})'

# next_version prints the next stable release (docs/release.md#versions):
# MAJOR.MINOR from VERSION, the patch from the vMAJOR.MINOR.* tags (svu).
next_version() {
  local mm top v rel="^v$num\.$num\.$num\$"
  [[ -f VERSION ]] || die 'VERSION file is missing'
  mm=$(tr -d '[:space:]' <VERSION)
  [[ "$mm" =~ ^$num\.$num$ ]] || die "VERSION must be MAJOR.MINOR (like 0.1), not '$mm'"
  v=$(git tag --points-at HEAD --list 'v*' | grep -E "$rel" | head -n1 || true)
  [[ -z "$v" ]] || die "HEAD is already released as $v"
  top=$(git tag --list 'v*' | grep -E "$rel" | sed 's/^v//' | sort -t. -k1,1n -k2,2n -k3,3n | tail -n1 || true)
  if [[ -n "$top" ]]; then
    local tmaj=${top%%.*} tmin mmaj=${mm%.*} mmin=${mm#*.}
    tmin=${top#*.} tmin=${tmin%.*}
    if ((tmaj > mmaj || (tmaj == mmaj && tmin > mmin))); then
      die "VERSION $mm is below the latest release v$top"
    fi
  fi
  if git tag --list "v$mm.*" | grep -Eq "^v${mm//./\\.}\.$num\$"; then
    command -v svu >/dev/null || die 'svu not found (mise.toml pins it)'
    v=$(svu patch --tag.pattern "v$mm.*")
    v=${v#v}
  else
    v=$mm.0
  fi
  [[ "$v" =~ ^$num\.$num\.$num$ ]] || die "computed version '$v' is not X.Y.Z"
  printf '%s\n' "$v"
}

mode=${1:-}
if [[ -n "$mode" ]]; then shift; fi
if [[ "$mode" == verify ]]; then
  exec go run ./tools/release verify "$@"
fi
if [[ "$mode" == next ]]; then
  [[ $# == 0 ]] || die 'use mise run release:next'
  next_version
  exit 0
fi

commit=$(git rev-parse HEAD)
date=$(git show -s --format=%cI "$commit")
source_dir=$root
case "$mode" in
  dist)
    [[ $# == 0 ]] || die 'use mise run dist'
    channel=dev
    version=0.0.0-dev.g${commit:0:12}
    status=$(git status --porcelain)
    if [[ -n "$status" ]]; then commit+=-dirty; fi
    case "${ARTO_DIST_TARGETS:-host}" in
      all) targets=all ;;
      host)
        case "$(go env GOHOSTOS)/$(go env GOHOSTARCH)" in
          darwin/amd64|darwin/arm64) targets=darwin ;;
          linux/amd64) targets=linux-amd64 ;;
          linux/arm64) targets=linux-arm64 ;;
          *) die 'unsupported dist host' ;;
        esac ;;
      *) die 'ARTO_DIST_TARGETS must be host or all' ;;
    esac
    out=${ARTO_DIST_OUT:-.scratch/dist/$version}
    ;;
  release)
    # No argument releases the next version; an explicit X.Y.Z builds
    # fixtures (docs/install.md#installer-verification).
    [[ $# == 0 || ($# == 1 && "$1" =~ ^$num\.$num\.$num$) ]] || die 'use mise run release [-- X.Y.Z]'
    status=$(git status --porcelain --untracked-files=no)
    [[ -z "$status" ]] || die 'release requires a clean tracked HEAD'
    if [[ $# == 1 ]]; then version=$1; else version=$(next_version); fi
    channel=stable
    targets=all
    out=${ARTO_RELEASE_OUT:-.scratch/release/v$version}
    if tagged=$(git rev-parse -q --verify "refs/tags/v${version}^{commit}") && [[ "$tagged" != "$commit" ]]; then
      die "v$version already points to $tagged"
    fi
    source_dir=$(mktemp -d "${TMPDIR:-/tmp}/arto-release-source.XXXXXX")
    trap 'rm -rf -- "$source_dir"' EXIT
    git archive "$commit" | tar -xf - -C "$source_dir"
    ;;
  *) die 'use dist, release [X.Y.Z], next, or verify [-all] [-smoke] DIR' ;;
esac

[[ "$out" = /* ]] || out="$root/$out"
[[ ! -e "$out" && ! -L "$out" ]] || die "destination must be new: $out"
cd "$source_dir"
tailwindcss --input internal/ui/css/app.css --output internal/ui/static/css/app.css --minify
bash scripts/frontend.sh
go run ./tools/release build -out "$out" -channel "$channel" -version "$version" \
  -commit "$commit" -date "$date" -targets "$targets" -smoke
