#!/usr/bin/env bash
set -euo pipefail
umask 077

fail() { printf 'install acceptance: %s\n' "$*" >&2; exit 1; }
[[ $# == 2 ]] || fail 'usage: bash scripts/install_test.sh ASSETS_0.0.0 ASSETS_0.0.1'
[[ $(uname -s) == Linux ]] || fail 'run the portable acceptance cases on Linux'
[[ $(id -u) != 0 ]] || fail 'run as a regular user'
script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
assets0=$(cd -- "$1" && pwd -P)
assets1=$(cd -- "$2" && pwd -P)
case $(uname -m) in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) fail 'unsupported Linux architecture' ;;
esac

# Linux can reach the real systemd user manager even with an isolated XDG runtime.
# Refuse a loaded, shadowed or running service before invoking the installer.
if command -v systemctl >/dev/null; then
  state=$(LC_ALL=C XDG_RUNTIME_DIR="/run/user/$(id -u)" systemctl --user show arto.service \
    -p LoadState -p FragmentPath -p DropInPaths -p MainPID 2>/dev/null || true)
  if [[ -n $state ]] && ! {
    grep -Fxq 'LoadState=not-found' <<<"$state" && grep -Fxq 'FragmentPath=' <<<"$state" &&
      grep -Fxq 'DropInPaths=' <<<"$state" && grep -Fxq 'MainPID=0' <<<"$state"
  }; then
    fail 'systemd user manager already knows arto.service; use an isolated test user'
  fi
fi

scratch=$(mktemp -d /tmp/arto-install-test.XXXXXX)
service_pid=
stop_foreground() {
  if [[ -n $service_pid ]]; then
    kill -TERM "$service_pid" 2>/dev/null || true
    wait "$service_pid" || true
    service_pid=
  fi
}
cleanup() {
  local result=$?
  if (( result != 0 )); then
    for log in "$scratch"/{command,foreground}.log; do
      if [[ -s $log ]]; then cat -- "$log" >&2; fi
    done
  fi
  stop_foreground
  rm -rf -- "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

unset DISPLAY WAYLAND_DISPLAY XAUTHORITY WAYLAND_SOCKET MIR_SOCKET
unset ARTO_MODE ARTO_DATABASE_URL DATABASE_URL ARTO_INSTALL_URL ARTO_RELEASE_URL
unset XDG_CURRENT_DESKTOP XDG_SESSION_DESKTOP DESKTOP_SESSION
export DBUS_SESSION_BUS_ADDRESS="unix:path=$scratch/no-session-bus"
export XDG_DATA_DIRS=/usr/local/share:/usr/share XDG_CONFIG_DIRS=/etc/xdg
export LC_ALL=C

profile() {
  export HOME="$scratch/$1 home"
  export XDG_DATA_HOME="$scratch/$1/data" XDG_CONFIG_HOME="$scratch/$1/config"
  export XDG_RUNTIME_DIR="$scratch/$1/run" XDG_CACHE_HOME="$scratch/$1/cache"
  export XDG_STATE_HOME="$scratch/$1/state"
  mkdir -p -- "$HOME" "$XDG_DATA_HOME" "$XDG_CONFIG_HOME" "$XDG_RUNTIME_DIR"
  cli="$HOME/.local/bin/arto"
  install_root="$HOME/.local/lib/arto"
  app="$install_root/app"
  launcher="$XDG_DATA_HOME/applications/io.github.flexdinesh.arto.desktop"
  definition="$XDG_CONFIG_HOME/systemd/user/arto.service"
  data="$XDG_DATA_HOME/arto"
  claude="$HOME/.claude/skills/arto-local/SKILL.md"
  codex="$HOME/.agents/skills/arto-local/SKILL.md"
  manifest="$HOME/.config/arto/local-skills/manifest.json"
}

run() {
  "$@" >"$scratch/command.log" 2>&1 || fail "failed: $*"
}

reject() {
  local expected=$1
  shift
  if "$@" >"$scratch/command.log" 2>&1; then fail "unexpected success: $*"; fi
  grep -Eiq -- "$expected" "$scratch/command.log" || fail "missing diagnostic /$expected/: $*"
}

install() {
  run bash "$script_dir/install.sh" --from "$@"
}

absent() {
  local path
  for path in "$@"; do
    [[ ! -e $path && ! -L $path ]] || fail "unexpected path: $path"
  done
}

version() {
  local expected=$1 source=$2
  [[ -L $cli && -x $cli && $cli -ef $app/bin/arto ]] || fail 'CLI symlink does not resolve to the installed executable'
  # Exercise the CLI through the path the shell and agent clients use.
  PATH="${cli%/*}:$PATH" arto version --json | python3 -c '
import json, pathlib, sys
got = json.load(sys.stdin)
want = json.loads((pathlib.Path(sys.argv[2]) / "arto-release.json").read_text())
assert got["identity"] == "arto", got
assert got["version"] == sys.argv[1] == want["version"], got
assert got["commit"] == want["commit"] and got["protocol"] == want["protocol"], got
' "$expected" "$source"
}

headless() {
  absent "$app/arto-desktop" "$launcher"
  [[ -f $definition ]] || fail 'headless service definition missing'
}

desktop() {
  local expected=$1
  [[ -x $app/arto-desktop && -f $definition && -f $launcher ]] || fail 'desktop shell, launcher or service definition missing'
  "$app/arto-desktop" --self-check | python3 -c '
import json, sys
got = json.load(sys.stdin)
assert got["scheme"] == "arto" and got["appId"] == "io.github.flexdinesh.arto.desktop", got
assert got["desktop"]["version"] == got["cliBuild"]["version"] == sys.argv[1], got
' "$expected"
  python3 - "$launcher" "$app/arto-desktop" <<'PY'
from configparser import ConfigParser
import os, shlex, sys

config = ConfigParser(interpolation=None)
assert config.read(sys.argv[1]), sys.argv[1]
entry = config["Desktop Entry"]
assert shlex.split(entry["Exec"]) == [sys.argv[2], "%u"], entry["Exec"]
assert "x-scheme-handler/arto" in entry["MimeType"].split(";"), entry["MimeType"]
icon = os.path.join(os.path.dirname(sys.argv[2]), "io.github.flexdinesh.arto.png")
assert entry["Icon"] == icon and os.path.isfile(icon), entry["Icon"]
with open(icon, "rb") as f:
    assert f.read(8) == b"\x89PNG\r\n\x1a\n", icon
assert entry["StartupWMClass"] == "arto-desktop", entry["StartupWMClass"]
PY
}

# The installer installs no skill; it prints how to set up agents instead.
agent_setup_printed() {
  local outcome=$1 log="$scratch/command.log" refresh='  npx skills update -g arto'
  absent "$claude" "$codex" "$HOME/.claude/skills/arto" "$HOME/.agents/skills/arto"
  grep -Fxq '  npx skills add flexdinesh/arto --skill arto -g' "$log" || fail 'skill command not printed'
  if [[ $outcome == update ]]; then
    grep -Fxq "$refresh" "$log" || fail 'skill refresh command not printed'
  elif grep -Fxq "$refresh" "$log"; then
    fail 'fresh install printed the skill refresh command'
  fi
  grep -Fxq '    claude mcp add --scope user --transport stdio arto-local -- arto mcp' "$log" || fail 'Claude Code MCP command not printed'
  grep -Fxq '    codex mcp add arto-local -- arto mcp' "$log" || fail 'Codex MCP command not printed'
  grep -Fq 'Add or replace the section below' "$log" || fail 'instruction file guidance not printed'
  "$cli" setup agents >"$scratch/setup.md" 2>"$scratch/setup.log" || fail 'could not print setup instructions'
  sed -n '/^## Arto$/,$p' "$log" | cmp -s "$scratch/setup.md" - || fail 'installer did not print the exact setup block'
}

# An earlier installer recorded these copies. Write them as it did.
legacy_skills() {
  mkdir -p -- "${claude%/*}" "${codex%/*}" "${manifest%/*}"
  printf -- '---\nname: arto-local\n---\n\nEarlier bundled skill.\n' | tee -- "$claude" >"$codex"
  python3 - "$manifest" "$claude" <<'PY'
import hashlib, json, pathlib, sys
digest = hashlib.sha256(pathlib.Path(sys.argv[2]).read_bytes()).hexdigest()
files = {d: {"digest": digest} for d in (".claude/skills/arto-local", ".agents/skills/arto-local")}
pathlib.Path(sys.argv[1]).write_text(json.dumps({"schema": 1, "disabled": False, "files": files}))
PY
}

start_foreground() {
  local i
  "$cli" service run >"$scratch/foreground.log" 2>&1 &
  service_pid=$!
  for ((i=0; i<100; i++)); do
    kill -0 "$service_pid" 2>/dev/null || fail 'foreground service exited before readiness'
    if [[ -S $XDG_RUNTIME_DIR/arto/arto.sock ]] &&
      "$cli" service status --json | grep -Fq '"state":"ready"'; then return; fi
    sleep .1
  done
  fail 'foreground service did not become ready'
}

# Change bytes without changing the archive size or the published hashes.
# Keep every other fixture file byte-for-byte identical.
copy_and_damage() {
  python3 - "$@" <<'PY'
from pathlib import Path
import shutil, sys

source, target = map(Path, sys.argv[1:3])
shutil.copytree(source, target)
with (target / sys.argv[3]).open("r+b") as stream:
    stream.seek(32)
    original = stream.read(1)
    assert len(original) == 1
    stream.seek(32)
    stream.write(bytes([original[0] ^ 1]))
PY
}

profile tamper
bad="$scratch/tampered"
thin="arto-0.0.0-linux-$arch.tar.gz"
copy_and_damage "$assets0" "$bad" "$thin"
reject 'checksum|sha.?256|digest' bash "$script_dir/install.sh" --from "$bad" --headless
absent "$cli" "$app" "$definition" "$claude" "$codex"
rm -rf -- "$bad"
printf 'PASS thin bootstrap rejects altered bytes\n'

desktop_available=false
for ldconfig in /sbin/ldconfig /usr/sbin/ldconfig /usr/bin/ldconfig; do
  if [[ -x $ldconfig ]]; then
    libraries=$("$ldconfig" -p)
    if grep -Fq 'libgtk-3.so.0 ' <<<"$libraries" && grep -Fq 'libwebkit2gtk-4.1.so.0 ' <<<"$libraries"; then
      desktop_available=true
    fi
    break
  fi
done
if [[ ${ARTO_TEST_REQUIRE_DESKTOP:-0} == 1 && $desktop_available != true ]]; then
  fail 'desktop cases require GTK 3 and WebKitGTK 4.1'
fi

for collision in cli launcher definition; do
  if [[ $collision == launcher && $desktop_available != true ]]; then continue; fi
  profile "foreign-$collision"
  case "$collision" in
    cli) foreign=$cli; diagnostic='foreign|unmanaged|already exists|refus' ;;
    launcher) foreign=$launcher; diagnostic='desktop|launcher|foreign|unmanaged' ;;
    definition) foreign=$definition; diagnostic='definition|service|foreign|unmanaged' ;;
  esac
  mkdir -p -- "${foreign%/*}"
  printf 'unrelated %s file\n' "$collision" >"$scratch/foreign"
  cp -- "$scratch/foreign" "$foreign"
  if [[ $collision == launcher ]]; then
    reject "$diagnostic" bash "$script_dir/install.sh" --from "$assets0"
  else
    reject "$diagnostic" bash "$script_dir/install.sh" --from "$assets0" --headless
  fi
  cmp -s -- "$scratch/foreign" "$foreign" || fail "installer changed foreign $collision"
  absent "$app" "$claude" "$codex"
  if [[ $collision != cli ]]; then absent "$cli"; fi
  printf 'PASS collision leaves foreign %s untouched\n' "$collision"
done

profile headless
install "$assets0" --headless
version 0.0.0 "$assets0"
headless
agent_setup_printed fresh
install "$assets0"
version 0.0.0 "$assets0"
headless
agent_setup_printed update
run "$cli" update --from "$assets0"
grep -Fxq 'Arto 0.0.0 is already installed.' "$scratch/command.log" || fail 'same-version update did not confirm the version'
agent_setup_printed update

copy_and_damage "$assets1" "$bad" "arto-0.0.1-linux-$arch.tar.gz"
reject 'checksum|sha.?256|digest' "$cli" update --from "$bad"
version 0.0.0 "$assets0"
headless
rm -rf -- "$bad"
printf 'PASS installed CLI rejects altered selected asset\n'

start_foreground
printf 'Acceptance test content.\n' >"$scratch/body.md"
artifact=$("$cli" artifact create --persona personal --title 'Installer acceptance' \
  --status draft --body-file "$scratch/body.md" --json | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
stop_foreground

database="$data/arto.db"
backup="$data/backups/acceptance.db"
mkdir -p -- "${backup%/*}"
python3 - "$database" "$backup" <<'PY'
from contextlib import closing
from pathlib import Path
import sqlite3, sys

assert Path(sys.argv[1]).is_file(), sys.argv[1]
with closing(sqlite3.connect(sys.argv[1])) as source, closing(sqlite3.connect(sys.argv[2])) as snapshot:
    source.backup(snapshot)
    assert snapshot.execute("PRAGMA integrity_check").fetchone() == ("ok",)
PY
cp -- "$backup" "$scratch/backup.db"

# Same schema between fixtures. A later ledger entry simulates a real forward migration.
schema_version() {
  python3 - "$database" "$1" <<'PY'
from pathlib import Path
import sqlite3, sys

assert Path(sys.argv[1]).is_file(), sys.argv[1]
with sqlite3.connect(sys.argv[1]) as database:
    if sys.argv[2] == "advance":
        database.execute("""INSERT INTO schema_migrations (version, name, applied_at)
            SELECT max(version)+1, 'future_acceptance_migration', 0 FROM schema_migrations""")
    max_version = database.execute("SELECT max(version) FROM schema_migrations").fetchone()[0]
    print(max_version)
    if sys.argv[2] == "restore":
        cursor = database.execute("DELETE FROM schema_migrations WHERE name = 'future_acceptance_migration'")
        assert cursor.rowcount == 1
PY
}

future=$(schema_version advance)
reject 'schema|migration' "$cli" update --from "$assets1"
grep -Fq -- "$future" "$scratch/command.log" || fail 'newer-schema diagnostic omits the schema version'
grep -Eiq 'backup|recover|restore' "$scratch/command.log" || fail 'newer-schema diagnostic omits recovery information'
version 0.0.0 "$assets0"
[[ $(schema_version read) == "$future" ]] || fail 'update changed the newer schema'
cmp -s -- "$backup" "$scratch/backup.db" || fail 'update changed the existing SQLite backup'
schema_version restore >/dev/null
current=$(schema_version read)
previous=$((current - 1))

# Rewind the ledger and reject recording the latest migration. Even if its
# SQL can be replayed, the update must keep the snapshot, roll back the
# migration, and restore the previous executable without changing data.
python3 - "$database" <<'PY'
import sqlite3, sys
with sqlite3.connect(sys.argv[1]) as db:
    assert db.execute("DELETE FROM schema_migrations WHERE version = (SELECT max(version) FROM schema_migrations)").rowcount == 1
    db.execute("""
        CREATE TRIGGER reject_acceptance_migration BEFORE INSERT ON schema_migrations
        BEGIN SELECT RAISE(ABORT, 'acceptance migration failure'); END
    """)
PY
reject 'restored Arto 0.0.0.*0.0.1' "$cli" update --from "$assets1"
grep -Eq "arto-schema${previous}-.*\.db" "$scratch/command.log" || fail 'migration failure omits the retained snapshot'
version 0.0.0 "$assets0"
[[ $(schema_version read) == "$previous" ]] || fail 'failed migration modified the ledger'
python3 - "$database" "$backup" <<'PY'
import sqlite3, sys
with sqlite3.connect(sys.argv[2]) as backup:
    row = backup.execute("SELECT version, name, applied_at FROM schema_migrations ORDER BY version DESC LIMIT 1").fetchone()
assert row is not None
with sqlite3.connect(sys.argv[1]) as db:
    db.execute("DROP TRIGGER reject_acceptance_migration")
    db.execute("INSERT INTO schema_migrations VALUES (?, ?, ?)", row)
PY
printf 'PASS failed migration keeps its snapshot and restores compatible binaries\n'

legacy_skills
run "$cli" update --from "$assets1"
version 0.0.1 "$assets1"
headless
agent_setup_printed update
absent "$manifest" "${claude%/*}" "${codex%/*}"
grep -Fq "Removed $claude" "$scratch/command.log" || fail 'update did not report the removed legacy skill'
start_foreground
"$cli" artifact get --id "$artifact" --json | python3 -c '
import json, sys
got = json.load(sys.stdin)
assert got["id"] == sys.argv[1] and got["title"] == "Installer acceptance", got
assert got["body_markdown"].strip() == "Acceptance test content.", got
' "$artifact"
stop_foreground
run "$cli" update --from "$assets0"
version 0.0.0 "$assets0"
legacy_skills
printf 'Personal skill edit.\n' >>"$claude"
cp -- "$claude" "$scratch/edited-skill"
run "$cli" uninstall
absent "$cli" "$app" "$definition" "$codex" "$manifest"
cmp -s -- "$claude" "$scratch/edited-skill" || fail 'uninstall changed an edited skill'
grep -Fq "$claude: edited" "$scratch/command.log" || fail 'uninstall did not warn about the edited skill'
cmp -s -- "$backup" "$scratch/backup.db" || fail 'uninstall changed the existing SQLite backup'
python3 - "$database" "$artifact" <<'PY'
import sqlite3, sys
from pathlib import Path

with sqlite3.connect(Path(sys.argv[1]).as_uri() + "?mode=ro", uri=True) as database:
    post = database.execute("SELECT title, body_markdown FROM posts WHERE id = ?", (sys.argv[2],)).fetchone()
    assert post and post[0] == "Installer acceptance" and post[1].strip() == "Acceptance test content.", post
PY
printf 'PASS no-display headless install, repeat, schema refusal, update and uninstall preserve content\n'

profile interruption-new
install "$assets1" --headless --no-skills
candidate="$install_root"
profile interruption-old
install "$assets0" --headless
stage=$(mktemp -d "$install_root/.arto-activation-XXXXXX")
# Materialize the durable record and directory layout left by a process
# killed immediately after the atomic exchange.
python3 - "$install_root" "$candidate" "$stage" <<'PY'
import json, pathlib, shutil, sys
root, candidate, stage = map(pathlib.Path, sys.argv[1:])
record = root / "install.json"
old = json.loads(record.read_text())
new = json.loads((candidate / "install.json").read_text())["Current"]
new["Paths"] = old["Current"]["Paths"]
old["Pending"] = {"Next": new, "Stage": stage.name, "Restart": False, "Keep": False}
record.write_text(json.dumps(old))
(root / "app").rename(stage / "app")
shutil.copytree(candidate / "app", root / "app")
PY
version 0.0.1 "$assets1"
run "$cli" update --from "$assets0"
version 0.0.0 "$assets0"
absent "$stage"
run "$cli" uninstall
profile interruption-new
run "$cli" uninstall
printf 'PASS next update recovers an interrupted atomic exchange\n'

profile desktop
if [[ $desktop_available == true ]]; then
  install "$assets0"
  version 0.0.0 "$assets0"
  desktop 0.0.0
  agent_setup_printed fresh
  install "$assets0"
  desktop 0.0.0
  agent_setup_printed update
  selected="arto-desktop-0.0.1-linux-$arch.tar.gz"
  copy_and_damage "$assets1" "$bad" "$selected"
  reject 'checksum|sha.?256|digest' "$cli" update --from "$bad"
  version 0.0.0 "$assets0"
  desktop 0.0.0
  run "$cli" update --from "$assets1"
  version 0.0.1 "$assets1"
  desktop 0.0.1
  agent_setup_printed update
  run "$cli" uninstall
  absent "$cli" "$app" "$launcher" "$definition" "$claude" "$codex"
  printf 'PASS default desktop, repeat, selected-asset verification, mode-preserving update and uninstall\n'
else
  reject 'GTK 3.*WebKitGTK 4\.1' bash "$script_dir/install.sh" --from "$assets0"
  absent "$cli" "$app" "$launcher" "$definition" "$claude" "$codex"
  printf 'PASS missing desktop libraries reported; desktop lifecycle requires GTK 3 and WebKitGTK 4.1\n'
fi

profile deprecated-no-skills
install "$assets0" --headless --no-skills
headless
agent_setup_printed fresh
grep -Fq -- '--no-skills is deprecated' "$scratch/command.log" || fail '--no-skills was not reported as deprecated'
absent "$manifest"
run "$cli" uninstall
absent "$cli" "$app" "$definition"
printf 'PASS deprecated --no-skills still installs and prints agent setup\n'
