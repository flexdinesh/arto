#!/usr/bin/env bash
# Exercise an actual previous release on the Linux host's user manager.
set -euo pipefail
umask 077

fail() { printf 'installed migration: %s\n' "$*" >&2; exit 1; }
[[ $# == 2 ]] || fail 'usage: bash scripts/install_migration_test.sh PREVIOUS_RELEASE CURRENT_RELEASE'
[[ $(uname -s) == Linux && $(id -u) != 0 ]] || fail 'use a regular Linux test account'
script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
previous=$(cd -- "$1" && pwd -P)
current=$(cd -- "$2" && pwd -P)
manager_runtime="/run/user/$(id -u)"
[[ -S $manager_runtime/systemd/private && -O $manager_runtime ]] || fail 'systemd user manager is unavailable'
systemd() { XDG_RUNTIME_DIR="$manager_runtime" systemctl --user "$@"; }
unit="$manager_runtime/systemd/user/arto.service"
state=$(systemd show arto.service -p LoadState -p FragmentPath -p DropInPaths -p MainPID || true)
if ! {
  [[ ! -e $unit && ! -L $unit ]] &&
    grep -Fxq 'LoadState=not-found' <<<"$state" &&
    grep -Fxq 'FragmentPath=' <<<"$state" &&
    grep -Fxq 'DropInPaths=' <<<"$state" &&
    grep -Fxq 'MainPID=0' <<<"$state"
}; then
  fail 'use a test user without a stable Arto unit'
fi

scratch=$(mktemp -d /tmp/arto-install-migration.XXXXXX)
export HOME="$scratch/home" XDG_DATA_HOME="$scratch/data" XDG_RUNTIME_DIR="$scratch/run"
export XDG_CACHE_HOME="$scratch/cache" XDG_CONFIG_HOME="$manager_runtime"
unset ARTO_MODE ARTO_DATABASE_URL DATABASE_URL DISPLAY WAYLAND_DISPLAY
mkdir -p -- "$HOME" "$XDG_DATA_HOME" "$XDG_RUNTIME_DIR"
cli="$HOME/.local/bin/arto"
data="$XDG_DATA_HOME/arto"
database="$data/arto.db"
cleanup() {
  if (( $? != 0 )) && [[ -f $data/service.log ]]; then cat "$data/service.log" >&2; fi
  if [[ -x $cli ]]; then "$cli" uninstall >/dev/null || true; fi
  rm -rf -- "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

json_field() { python3 -c 'import json,sys; print(json.load(sys.stdin)[sys.argv[1]])' "$1"; }
schema() { sqlite3 -readonly "$1" 'SELECT max(version) FROM schema_migrations'; }
owner() {
  sqlite3 -readonly "$1" "SELECT owner_id FROM installation WHERE mode = 'local' AND bootstrap_complete = 1"
}
managed_pid() {
  local expected=$1 pid
  pid=$("$cli" service status --json | python3 -c '
import json, sys
status = json.load(sys.stdin)
instance = status["instance"]
assert status["state"] == "ready" and instance["managed"] is True, status
assert instance["version"] == sys.argv[1], status
print(instance["pid"])
' "$expected")
  [[ $(systemd show arto.service --value -p MainPID) == "$pid" ]] || fail 'unexpected systemd PID'
  printf '%s\n' "$pid"
}

bash "$script_dir/install.sh" --from "$previous" --headless
old_version=$("$cli" version --json | json_field version)
claude="$HOME/.claude/skills/arto-local/SKILL.md"
codex="$HOME/.agents/skills/arto-local/SKILL.md"
cmp "$claude" "$codex"
grep -Fq 'arto guide' "$codex"
[[ ! -e $database ]] || fail 'install initialized the database'
"$cli" guide | grep -F 'this machine' >/dev/null
old_pid=$(managed_pid "$old_version")
old_schema=$(schema "$database")
old_owner=$(owner "$database")
[[ -n $old_owner ]] || fail 'first boot did not persist an owner'

id=$(printf 'Pre-upgrade search marker.\n' | "$cli" artifact create --persona personal \
  --title 'Kept draft' --status draft --body-file - --json | json_field id)
[[ "$("$cli" artifact get --id "$id" --json | json_field version)" == 1 ]] || fail 'fixture draft missing'

"$cli" update --from "$current" | tee "$scratch/update.log"
grep -Fq 'npx skills add flexdinesh/arto --skill arto -g' "$scratch/update.log" || fail 'update did not print the skill command'
grep -Fq 'npx skills update -g arto' "$scratch/update.log" || fail 'update did not print the skill refresh command'
[[ ! -e $claude && ! -e $codex && ! -e $HOME/.config/arto/local-skills/manifest.json ]] ||
  fail 'update kept the unedited installer-managed skills'
new_version=$("$cli" version --json | json_field version)
new_pid=$(managed_pid "$new_version")
new_schema=$(schema "$database")
[[ "$old_version" != "$new_version" && "$old_pid" != "$new_pid" && "$new_schema" -gt "$old_schema" ]] ||
  fail 'fixtures must exercise a managed restart and real SQLite migration'
[[ $(owner "$database") == "$old_owner" ]] || fail 'migration changed installation owner'
[[ "$("$cli" artifact get --id "$id" --json | json_field status)" == draft ]] || fail 'migration lost the draft'

shopt -s nullglob
snapshots=("$data/backups/arto-schema$old_schema-"*.db)
[[ ${#snapshots[@]} == 1 ]] || fail 'expected exactly one pre-migration snapshot'
snapshot=${snapshots[0]}
[[ $(schema "$snapshot") == "$old_schema" && $(owner "$snapshot") == "$old_owner" ]] ||
  fail 'snapshot has the wrong schema or owner'
[[ $(sqlite3 -readonly "$snapshot" 'PRAGMA integrity_check; PRAGMA foreign_key_check;') == ok ]] ||
  fail 'snapshot failed integrity or foreign-key checks'

"$cli" artifact update --id "$id" --expected-version 1 --title 'Changed after backup' >/dev/null
"$cli" uninstall
[[ ! -L $cli && -s $snapshot && -s $database ]] || fail 'uninstall lost data or left the CLI'
recovery=$(mktemp -d "$data/arto-recovery.XXXXXX")
candidate=$(mktemp "$data/arto-restore.XXXXXX")
cp -- "$snapshot" "$candidate"
for path in "$database" "$database-wal" "$database-shm" "$database-journal"; do
  if [[ -e $path ]]; then mv -- "$path" "$recovery/"; fi
done
mv -- "$candidate" "$database"
bash "$script_dir/install.sh" --from "$previous" --headless
[[ "$("$cli" version --json | json_field version)" == "$old_version" ]] || fail 'old release was not reinstalled'
draft=$("$cli" artifact get --id "$id" --json)
[[ $(json_field version <<<"$draft") == 1 && $(json_field title <<<"$draft") == 'Kept draft' ]] ||
  fail 'older release could not read the restored draft'
[[ $(owner "$database") == "$old_owner" && $(schema "$database") == "$old_schema" ]] ||
  fail 'restore changed the original installation'
[[ $(schema "$recovery/arto.db") == "$new_schema" ]] || fail 'recovery did not retain the replaced database'
"$cli" uninstall
[[ ! -L $cli && ! -e $unit && -s $database && -s $snapshot ]] || fail 'unexpected state after uninstall'
printf 'PASS installed headless upgrade %s (SQLite %s) → %s (SQLite %s), managed restart, snapshot restore and uninstall\n' \
  "$old_version" "$old_schema" "$new_version" "$new_schema"
