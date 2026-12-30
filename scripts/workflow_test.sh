#!/usr/bin/env bash
# Exercise orchestration with real Git state and a cheap stand-in for mise.
set -euo pipefail
source_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
# Git exports repository variables to hooks; fixtures must never inherit them.
while read -r variable; do unset "$variable"; done < <(git rev-parse --local-env-vars)
unset ARTO_CHECK_VERBOSE
fixture=$(mktemp -d)
fixture=$(cd "$fixture" && pwd -P)
trap 'rm -rf "$fixture"' EXIT
mkdir -p "$fixture/bin" "$fixture/repo/subdir"
git -C "$fixture/repo" init -q
printf '/dist/\n' >"$fixture/repo/.gitignore"
printf 'module example.com/m\n' >"$fixture/repo/go.mod"
git -C "$fixture/repo" add .gitignore go.mod
git -C "$fixture/repo" -c core.hooksPath=/dev/null -c commit.gpgsign=false -c user.name=Test -c user.email=test@example.invalid commit -qm initial
export PATH="$fixture/bin:$PATH"
cd "$fixture/repo"
# expect_fail WANT CMD...: CMD must fail and print exactly WANT on stderr.
expect_fail() {
  local want=$1 err
  shift
  if err=$("$@" 2>&1 >/dev/null); then
    printf 'expected failure: %s\n' "$*" >&2
    exit 1
  fi
  if [[ $err != "$want" ]]; then
    printf 'stderr of %s\nwant: %s\ngot:  %s\n' "$*" "$want" "$err" >&2
    exit 1
  fi
}

# The launcher passes a generated config with matching URLs and a stable
# namespace, and this worktree's dev database through ARTO_DATABASE_URL
# (never in the file). The docker stub reports every database as existing
# and echoes run arguments.
case "$(uname -m)" in
  x86_64|amd64) native=linux/amd64 ;;
  arm64|aarch64) native=linux/arm64 ;;
esac
export DOCKER_DEFAULT_PLATFORM=linux/unsupported
export EXPECTED_PLATFORM=$native
unset COMPOSE_PROJECT_NAME
cat >"$fixture/bin/go" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$@" "$ARTO_DATABASE_URL"
STUB
cat >"$fixture/bin/docker" <<'STUB'
#!/usr/bin/env bash
if [[ $1 == info ]]; then printf 'linux/%s\n' "$(uname -m)"; exit; fi
if [[ $1 == compose && $DOCKER_DEFAULT_PLATFORM != "$EXPECTED_PLATFORM" ]]; then exit 1; fi
if [[ $* == *' config --images postgres' ]]; then echo db-image; exit; fi
if [[ $* == *' --entrypoint stat '* && $* == *' db-image '* ]]; then echo 123:456; exit; fi
if [[ $1 == run ]]; then printf '%s\n' "$@" "$ARTO_DATABASE_URL"; exit; fi
[[ $* != *' exec '* ]] || echo 1
STUB
chmod +x "$fixture/bin/go" "$fixture/bin/docker"
launch=$(bash "$source_root/scripts/dev.sh" dev --port 18090)
config=$(sed -n 4p <<<"$launch")
[[ $(sed -n 1,3p <<<"$launch") == $'run\n./cmd/arto\n-config' && $config == "$fixture/repo/.scratch/dev/config-18090.toml" ]]
grep -qx 'addr = "127.0.0.1:18090"' "$config"
grep -qx 'base_url = "http://localhost:18090"' "$config"
grep -qxF 'url = "${ARTO_DATABASE_URL}"' "$config"
grep -qxF "path = \"$fixture/repo/.scratch/dev/files\"" "$config"
if grep -q 'postgres://' "$config"; then echo 'dev config holds the database URL' >&2; exit 1; fi
database=$(sed -n 5p <<<"$launch")
[[ $database == 'postgres://arto:arto@127.0.0.1:55432/arto_dev_'* ]]
namespace=$(grep '^cookie_namespace = "dev-[0-9a-f]\{16\}"$' "$config")
[[ $launch == "$(bash "$source_root/scripts/dev.sh" dev --port=18090)" && $namespace == "$(grep '^cookie_namespace' "$config")" ]]
mkdir bin
cp "$fixture/bin/go" bin/arto
for mode in dev start; do
  help=$(bash "$source_root/scripts/dev.sh" "$mode" --help)
  [[ $help == *"--port"* ]]
  bash "$source_root/scripts/dev.sh" "$mode" --port 18090 >/dev/null
done
other=$(bash "$source_root/scripts/dev.sh" dev --port 18091)
[[ $(grep '^cookie_namespace' "$(sed -n 4p <<<"$other")") != "$namespace" ]]
mkdir "$fixture/other"
git -C "$fixture/other" init -q
other=$(cd "$fixture/other"; bash "$source_root/scripts/dev.sh" dev --port 18090)
[[ $(grep '^cookie_namespace' "$(sed -n 4p <<<"$other")") != "$namespace" && $(sed -n 5p <<<"$other") != "$database" ]]
docker_run=$(ARTO_DEV_PG_PORT=15432 bash "$source_root/scripts/dev.sh" docker --port 18090)
docker_config="$fixture/repo/.scratch/dev/docker-config-18090.toml"
[[ $docker_run == *"$docker_config:/etc/arto/config.toml:ro"* ]]
grep -qx 'addr = "0.0.0.0:18090"' "$docker_config"
grep -qx 'base_url = "http://localhost:18090"' "$docker_config"
grep -qx 'addr = "127.0.0.1:18090"' "$config"
[[ $docker_run == *$'--platform\n'"$native"$'\n'* ]]
[[ $docker_run == *$'--user\n123:456\n--cap-drop\nALL\n'* ]]
[[ $docker_run == *$'--network\narto-dev_default\n'* && $docker_run == *$'--publish\n127.0.0.1:18090:18090\n'* ]]
[[ $docker_run == *"$fixture/repo/.scratch/dev/files:$fixture/repo/.scratch/dev/files"* && -d "$fixture/repo/.scratch/dev/files" ]]
[[ ${docker_run##*$'\n'} == "${database/127.0.0.1:55432/postgres:5432}" && $docker_run == *$'-e\nARTO_DATABASE_URL\narto:dev\n-config\n/etc/arto/config.toml\n'* ]]
expect_fail 'Unknown mode: console' bash "$source_root/scripts/dev.sh" console
for port in 0 65536 abc ''; do
  expect_fail 'Port must be an integer from 1 to 65535' bash "$source_root/scripts/dev.sh" dev --port "$port"
done

# release.sh next: MAJOR.MINOR from VERSION, the patch from svu once a
# vMAJOR.MINOR.* tag exists. A stub svu records its arguments.
release_repo="$fixture/release"
mkdir -p "$release_repo/scripts"
cp "$source_root/scripts/release.sh" "$release_repo/scripts/"
git -C "$release_repo" init -q
release_commit() {
  git -C "$release_repo" add -A
  git -C "$release_repo" -c core.hooksPath=/dev/null -c commit.gpgsign=false -c user.name=Test -c user.email=test@example.invalid commit -qm "$1"
}
release_tag() { git -C "$release_repo" -c tag.gpgSign=false -c tag.forceSignAnnotated=false tag --no-sign "$@"; }
cat >"$fixture/bin/svu" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >"$SVU_ARGS"
printf 'v0.4.8\n'
STUB
chmod +x "$fixture/bin/svu"
export SVU_ARGS="$fixture/svu-args"
next() { bash "$release_repo/scripts/release.sh" next; }
release_commit initial
expect_fail 'release: VERSION file is missing' next
printf '0.4.1.2\n' >"$release_repo/VERSION"
release_commit 'bad version'
expect_fail "release: VERSION must be MAJOR.MINOR (like 0.1), not '0.4.1.2'" next
printf '0.4\n' >"$release_repo/VERSION"
release_commit 'version 0.4'
release_tag v0.3.9 HEAD~2
[[ $(next) == 0.4.0 && ! -e $SVU_ARGS ]]
release_tag v0.4.7
expect_fail 'release: HEAD is already released as v0.4.7' next
printf 'change\n' >"$release_repo/file"
release_commit change
[[ $(next) == 0.4.8 && $(<"$SVU_ARGS") == 'patch --tag.pattern v0.4.*' ]]
release_tag v0.5.0 HEAD~1
expect_fail 'release: VERSION 0.4 is below the latest release v0.5.0' next
expect_fail 'release: use mise run release:next' bash "$release_repo/scripts/release.sh" next 1.2.3
# The release build must use the archived frontend and embed both bundles.
mkdir -p "$release_repo/frontend"
cp "$source_root/scripts/frontend.sh" "$release_repo/scripts/"
echo locked >"$release_repo/frontend/pnpm-lock.yaml"
release_commit frontend
touch "$release_repo/frontend/untracked"
cat >"$fixture/bin/tailwindcss" <<'STUB'
#!/usr/bin/env bash
mkdir -p internal/ui/static/css
echo style >internal/ui/static/css/app.css
STUB
cat >"$fixture/bin/pnpm" <<'STUB'
#!/usr/bin/env bash
set -eu
case "$*" in
  "install --frozen-lockfile --ignore-scripts")
    [[ ! -e untracked && $(<pnpm-lock.yaml) == locked ]]
    touch installed ;;
  "run build")
    [[ -e installed ]]
    mkdir -p ../internal/ui/static/spa
    echo '{}' >../internal/ui/static/spa/manifest.json ;;
  *) exit 1 ;;
esac
STUB
cat >"$fixture/bin/go" <<'STUB'
#!/usr/bin/env bash
[[ "$*" == "run ./tools/release build "* && -s internal/ui/static/css/app.css && -s internal/ui/static/spa/manifest.json ]]
STUB
chmod +x "$fixture/bin/tailwindcss" "$fixture/bin/pnpm"
bash "$release_repo/scripts/release.sh" release 0.6.0
[[ ! -e "$release_repo/frontend/installed" ]]
# A successful generator must still fail validation if its output changed.
mkdir -p frontend/src/api
echo stale >frontend/src/api/generated.ts
cat >"$fixture/bin/pnpm" <<'STUB'
#!/usr/bin/env bash
[[ "$*" == 'run generate' ]] || exit 1
echo current >src/api/generated.ts
STUB
expect_fail 'OpenAPI types are stale. Run mise run frontend:generate and commit the result.' \
  bash "$source_root/scripts/validation/execute.sh" frontend
printf 'Workflow checks passed\n'
