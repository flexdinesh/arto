#!/bin/sh
set -eu

usage() {
    cat <<'USAGE'
Install Arto Dev from a commit alongside stable Arto.

Usage: install-dev.sh [--headless] [SHA]

  SHA            Full 40-character commit available from origin (default: origin/main)
  --headless     Install the CLI and local service on a fresh install
  --no-skills    Deprecated; no effect (the installer installs no skills)

Requires Git, Worktrunk (wt) and mise. Run as your regular OS user.
From a checkout, uses its origin. When piped to sh, uses the Arto GitHub
repository (override with ARTO_DEV_REPO). GitHub HTTPS fetches can use an
existing gh login. Rerun to update.
USAGE
}

say() { printf 'arto-dev: %s\n' "$1"; }
die() { printf 'arto-dev: %s\n' "$1" >&2; exit "${2:-1}"; }

requested='' headless='' no_skills=''
while [ "$#" -gt 0 ]; do
    case "$1" in
        -h|--help) usage; exit 0 ;;
        --headless) headless=yes ;;
        --no-skills) no_skills=yes ;;
        -*|'') die "unknown argument: $1" 2 ;;
        *)
            [ -z "$requested" ] || die 'specify only one commit' 2
            case "$1" in *[!0-9a-fA-F]*) die 'expected a full 40-character commit SHA' 2 ;; esac
            [ "${#1}" -eq 40 ] || die 'expected a full 40-character commit SHA' 2
            requested=$(printf '%s' "$1" | tr 'ABCDEF' 'abcdef')
            ;;
    esac
    shift
done

[ "$(id -u)" != 0 ] || die 'run as your regular OS user' 7
for tool in git wt mise; do
    command -v "$tool" >/dev/null 2>&1 || die "$tool is required" 7
done
case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) die 'Arto Dev supports Linux and macOS' 7 ;;
esac
case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) die 'Arto Dev supports x86-64 and ARM64' 7 ;;
esac

# A Git hook's exported index or Git directory must never follow us.
for variable in $(git rev-parse --local-env-vars); do unset "$variable"; done
url=${ARTO_DEV_REPO:-https://github.com/flexdinesh/arto.git}
case "$0" in
    install-dev.sh|*/install-dev.sh)
        if [ -f "$0" ] &&
            checkout=$(git -C "$(dirname "$0")" rev-parse --show-toplevel 2>/dev/null); then
            url=$(git -C "$checkout" remote get-url origin) || die 'checkout has no origin remote' 10
            case "$url" in /*|*:*) ;; *) url=$checkout/$url ;; esac
        fi
        ;;
esac

umask 077
scratch=$(mktemp -d "${TMPDIR:-/tmp}/arto-dev-build.XXXXXX")
scratch=$(cd "$scratch" && pwd -P)
repo=$scratch/repo
src=$scratch/src
dist=$scratch/dist
worktree() { wt --config /dev/null -C "$repo" "$@"; }
cleanup() {
    if [ -d "$src" ] &&
        ! worktree remove arto-dev-build --force --force-delete --foreground --no-hooks; then
        printf 'arto-dev: could not remove build worktree at %s\n' "$src" >&2
        return
    fi
    rm -rf -- "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

git -c core.hooksPath=/dev/null init --quiet --template= --initial-branch=main "$repo"
git -C "$repo" config core.hooksPath /dev/null
git -C "$repo" remote add origin "$url"
case "$url" in
    https://github.com/*)
        if command -v gh >/dev/null 2>&1 && gh auth status --hostname github.com >/dev/null 2>&1; then
            # Scope the credential helper to GitHub in this scratch repo.
            git -C "$repo" config --add credential.https://github.com.helper ''
            git -C "$repo" config --add credential.https://github.com.helper '!gh auth git-credential'
        fi
        ;;
esac
git -C "$repo" fetch --quiet --tags origin || die 'git fetch origin failed' 10
base=origin/main
if [ -n "$requested" ]; then
    # The scratch repository contains only objects fetched from origin.
    if ! git -C "$repo" cat-file -e "$requested" 2>/dev/null; then
        git -C "$repo" fetch --quiet origin "$requested" ||
            die "origin did not serve commit $requested" 10
    fi
    [ "$(git -C "$repo" cat-file -t "$requested")" = commit ] ||
        die "$requested is not a commit" 10
    base=$requested
fi
commit=$(git -C "$repo" rev-parse --verify --quiet "$base^{commit}") ||
    die 'origin has no main branch' 10
say "Requested commit: $commit"

if ! git -C "$repo" grep -q '^\[tasks\.dist\]$' "$commit" -- mise.toml ||
    ! git -C "$repo" grep -qF 'ARTO_DIST_OUT' "$commit" -- scripts/release.sh ||
    ! git -C "$repo" cat-file -e "$commit:cmd/arto/install.go"; then
    die "commit $commit predates the Arto Dev build and installer interface" 7
fi
worktree switch --create arto-dev-build --base "$base" --path "$src" --no-cd --no-hooks ||
    die "could not create build worktree for $commit"
[ "$(git -C "$src" rev-parse HEAD)" = "$commit" ] || die 'worktree commit mismatch'

# dist verifies the archive inventory, hashes and host binaries before it
# publishes the output. The distribution's own CLI verifies the install again.
(
    cd "$src" &&
    export MISE_TRUSTED_CONFIG_PATHS="$src" &&
    mise install &&
    ARTO_DIST_TARGETS=host ARTO_DIST_OUT="$dist" mise run dist
) || die 'build failed'

version=0.0.0-dev.g$(printf '%.12s' "$commit")
prefix=arto-dev-$version-$os-$arch
bootstrap=$scratch/arto-dev
(ulimit -f 262144; tar -xOzf "$dist/$prefix.tar.gz" -- "$prefix/arto-dev") > "$bootstrap" ||
    die 'could not extract the verified Arto Dev CLI'
chmod 700 "$bootstrap"

verify_build() {
    build=$("$1" version --json) || return 1
    case "$build" in *'"identity":"arto-dev"'*) ;; *) return 1 ;; esac
    case "$build" in *"\"version\":\"$version\""*) ;; *) return 1 ;; esac
    case "$build" in *"\"commit\":\"$commit\""*) return 0 ;; *) return 1 ;; esac
}
verify_build "$bootstrap" || die "built CLI does not match Arto Dev $version ($commit)"

set -- install --from "$dist"
[ -z "$headless" ] || set -- "$@" --headless
[ -z "$no_skills" ] || set -- "$@" --no-skills
"$bootstrap" "$@"
verify_build "$HOME/.local/bin/arto-dev" || die "installed CLI does not match requested commit $commit"
say "Installed commit: $commit ($version)"
