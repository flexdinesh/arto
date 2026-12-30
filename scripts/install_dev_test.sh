#!/usr/bin/env bash
# Exercise real remote resolution and Worktrunk with a fixture distribution.
set -euo pipefail
umask 077

scripts=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
scratch=$(mktemp -d)
scratch=$(cd "$scratch" && pwd -P)
trap 'rm -rf -- "$scratch"' EXIT
fixture=$scratch/checkout
remote=$scratch/origin.git
export HOME=$scratch/home TMPDIR=$scratch/tmp
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
export GIT_AUTHOR_NAME=Fixture GIT_AUTHOR_EMAIL=fixture@example.invalid
export GIT_COMMITTER_NAME=$GIT_AUTHOR_NAME GIT_COMMITTER_EMAIL=$GIT_AUTHOR_EMAIL
for variable in $(git rev-parse --local-env-vars); do unset "$variable"; done
mkdir -p "$HOME" "$TMPDIR" "$scratch/bin"
git init -q -b main "$fixture"
git init -q --bare -b main "$remote"
cd "$fixture"
git remote add origin ../origin.git
printf 'old\n' > source.txt
git add source.txt
git commit -qm unsupported
old=$(git rev-parse HEAD)
mkdir -p scripts cmd/arto
cp "$scripts/install-dev.sh" scripts/
printf '[tasks.dist]\n' > mise.toml
printf 'ARTO_DIST_OUT\n' > scripts/release.sh
touch cmd/arto/install.go
git add mise.toml scripts/release.sh cmd/arto/install.go
git commit -qm supported
first=$(git rev-parse HEAD)
printf 'new\n' > source.txt
git commit -qam latest
latest=$(git rev-parse HEAD)
git push -q origin main
printf 'PR\n' > source.txt
git commit -qam 'PR commit'
pr=$(git rev-parse HEAD)
git push -q origin HEAD:refs/pull/1/head
printf 'local\n' > source.txt
git commit -qam 'local commit'
local_only=$(git rev-parse HEAD)
printf 'staged\n' > source.txt
git add source.txt
printf 'unstaged\n' > source.txt
touch untracked.txt

export TEST_CALLS=$scratch/calls
export PATH=$scratch/bin:$PATH
cat > "$scratch/bin/mise" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
[[ $PWD == "$TMPDIR"/arto-dev-build.*/src && $MISE_TRUSTED_CONFIG_PATHS == "$PWD" ]]
[[ -z $(git status --porcelain) ]]
if [[ ${TEST_GITHUB:-} == 1 ]]; then
    [[ $(git config --local --get credential.https://github.com.helper) == '!gh auth git-credential' ]]
elif git config --local --get credential.https://github.com.helper; then
    exit 1
fi
if [[ $* == install ]]; then exit 0; fi
[[ $* == 'run dist' && $ARTO_DIST_TARGETS == host ]]
sha=$(git rev-parse HEAD)
printf '%s\n' "$sha" >> "$TEST_CALLS"
[[ ${TEST_FAIL_BUILD:-} != 1 ]] || exit 1
version=0.0.0-dev.g${sha:0:12}
case $(uname -s) in Linux) os=linux ;; Darwin) os=darwin ;; esac
case $(uname -m) in x86_64) arch=amd64 ;; aarch64|arm64) arch=arm64 ;; esac
name=arto-dev-$version-$os-$arch
mkdir "$ARTO_DIST_OUT"
cd "$ARTO_DIST_OUT"
mkdir "$name"
cat > "$name/arto-dev" <<CLI
#!/bin/sh
case "\$*" in
    'version --json') printf '%s\\n' '{"identity":"arto-dev","version":"$version","commit":"$sha","protocol":1}' ;;
    'install --from '*) printf '%s\\n' "\$*" >> "\$TEST_CALLS"; mkdir -p "\$HOME/.local/bin"; cp "\$0" "\$HOME/.local/bin/arto-dev" ;;
    uninstall) rm "\$HOME/.local/bin/arto-dev" ;;
    *) exit 2 ;;
esac
CLI
chmod 700 "$name/arto-dev"
tar -czf "$ARTO_DIST_OUT/$name.tar.gz" "$name"
rm -r -- "$name"
STUB
chmod +x "$scratch/bin/mise"

snapshot() { git status --porcelain; git diff; git diff --cached; git show-ref; }
before=$(snapshot)
install() { sh scripts/install-dev.sh "$@"; }
installed() { "$HOME/.local/bin/arto-dev" version --json; }
reject() {
    local status=$1 expected=$2 output
    shift 2
    if output=$("$@" 2>&1); then
        printf 'unexpected success: %s\n' "$*" >&2
        exit 1
    else
        [[ $? == "$status" && $output == *"$expected"* ]] || { printf '%s\n' "$output" >&2; exit 1; }
    fi
    [[ $(installed) == "$prior" ]]
}

output=$(install --headless --no-skills)
[[ $output == *"Requested commit: $latest"* && $output == *"Installed commit: $latest"* ]]
grep -q -- '--headless --no-skills$' "$TEST_CALLS"
prior=$(installed)
install "$latest"
[[ $(installed) == "$prior" ]]
install "$(printf '%s' "$first" | tr 'abcdef' 'ABCDEF')"
[[ $(installed) == *"$first"* ]]
ARTO_DEV_REPO="$remote" sh -s -- "$pr" < "$scripts/install-dev.sh"
prior=$(installed)
[[ $prior == *"$pr"* ]]

# URL rewrite keeps this fixture offline while exercising the GitHub path.
cat > "$scratch/bin/gh" <<'STUB'
#!/bin/sh
[ "$*" = 'auth status --hostname github.com' ]
STUB
chmod +x "$scratch/bin/gh"
git config --file "$scratch/github-config" "url.$remote.insteadOf" https://github.com/flexdinesh/arto.git
GIT_CONFIG_GLOBAL="$scratch/github-config" TEST_GITHUB=1 sh -s -- "$pr" < "$scripts/install-dev.sh"
[[ $(installed) == "$prior" ]]

before_failures=$(wc -l < "$TEST_CALLS")
reject 2 '40-character' install main
reject 10 'did not serve commit' install "$local_only"
reject 7 'predates' install "$old"
mv "$remote" "$scratch/offline"
reject 10 'git fetch origin failed' install
mv "$scratch/offline" "$remote"
[[ $(wc -l < "$TEST_CALLS") == "$before_failures" ]]
TEST_FAIL_BUILD=1 reject 1 'build failed' install "$latest"
[[ $(snapshot) == "$before" && -z $(find "$TMPDIR" -mindepth 1 -print -quit) ]]

cat > "$HOME/.local/bin/arto" <<'STABLE'
#!/bin/sh
[ "$*" = 'version --json' ] && printf '%s\n' '{"identity":"arto"}' || exit 99
STABLE
chmod +x "$HOME/.local/bin/arto"
sh "$scripts/uninstall-dev.sh"
[[ ! -e $HOME/.local/bin/arto-dev && -x $HOME/.local/bin/arto ]]
ln -s arto "$HOME/.local/bin/arto-dev"
if sh "$scripts/uninstall-dev.sh"; then exit 1; fi
[[ -L $HOME/.local/bin/arto-dev && -x $HOME/.local/bin/arto ]]
printf 'Arto Dev commit workflow passed\n'
