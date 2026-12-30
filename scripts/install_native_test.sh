#!/usr/bin/env bash
# Run in a graphical test session, or on Linux under dbus-run-session and Xvfb.
set -euo pipefail
umask 077

fail() { printf 'native installer acceptance: %s\n' "$*" >&2; exit 1; }
[[ $# == 2 ]] || fail 'usage: bash scripts/install_native_test.sh ASSETS_0.0.0 ASSETS_0.0.1'
uid=$(id -u)
[[ $uid != 0 ]] || fail 'run as a regular user'
script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
assets0=$(cd -- "$1" && pwd -P)
assets1=$(cd -- "$2" && pwd -P)
host_home=$HOME
os=$(uname -s)
case "$os" in
  Linux)
    command -v gio >/dev/null || fail 'install GLib gio for native launcher and scheme checks'
    [[ -n ${DISPLAY:-}${WAYLAND_DISPLAY:-} ]] || fail 'run with a display or under Xvfb'
    # Changing Arto's runtime must not change the compositor socket it uses.
    if [[ -n ${WAYLAND_DISPLAY:-} && $WAYLAND_DISPLAY != /* ]]; then
      export WAYLAND_DISPLAY="${XDG_RUNTIME_DIR:-/run/user/$uid}/$WAYLAND_DISPLAY"
    fi
    manager_runtime="/run/user/$uid"
    [[ -S $manager_runtime/systemd/private && -O $manager_runtime ]] || fail 'systemd user manager is unavailable'
    systemd() { XDG_RUNTIME_DIR="$manager_runtime" systemctl --user "$@"; }
    state=$(systemd show arto.service -p LoadState -p FragmentPath -p DropInPaths -p MainPID || true)
    if ! {
      grep -Fxq 'LoadState=not-found' <<<"$state" && grep -Fxq 'FragmentPath=' <<<"$state" &&
        grep -Fxq 'DropInPaths=' <<<"$state" && grep -Fxq 'MainPID=0' <<<"$state"
    }; then
      fail 'systemd user manager already knows arto.service; use an isolated test user'
    fi
    # The runtime unit directory is already in the manager's unit search path.
    # The installer writes directly there, with a temporary HOME, data and socket.
    definition="$manager_runtime/systemd/user/arto.service"
    [[ ! -e $definition && ! -L $definition ]] || fail "existing unit at $definition"
    scratch=$(mktemp -d /tmp/arto-install-native.XXXXXX)
    ;;
  Darwin)
    [[ ${ARTO_NATIVE_DISPOSABLE_MACOS_USER:-0} == 1 ]] ||
      fail 'set ARTO_NATIVE_DISPOSABLE_MACOS_USER=1 in a disposable macOS GUI test account'
    service_job="user/$uid/io.github.flexdinesh.arto"
    /bin/launchctl print "gui/$uid" >/dev/null || fail 'macOS GUI login session is unavailable'
    /bin/launchctl print "user/$uid" >/dev/null || fail 'macOS user launchd domain is unavailable'
    if /bin/launchctl print "$service_job" >/dev/null 2>&1; then fail "existing launchd job $service_job"; fi
    [[ ! -e $host_home/Applications/Arto.app && ! -e /Applications/Arto.app ]] || fail 'existing Arto.app'
    runtime="/private/tmp/arto-runtime-$uid/arto"
    [[ ! -e $runtime && ! -L $runtime ]] || fail "existing Arto runtime at $runtime"
    lsregister=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
    scratch=$(mktemp -d /private/tmp/arto-install-native.XXXXXX)
    ;;
  *) fail "unsupported system: $os" ;;
esac

export HOME="$scratch/home" XDG_DATA_HOME="$scratch/data" XDG_RUNTIME_DIR="$scratch/run"
export XDG_CACHE_HOME="$scratch/cache" XDG_STATE_HOME="$scratch/state"
export XDG_DATA_DIRS=/usr/local/share:/usr/share XDG_CONFIG_DIRS=/etc/xdg LC_ALL=C
unset ARTO_MODE ARTO_DATABASE_URL DATABASE_URL MYGO_GENERATE
mkdir -p "$HOME" "$XDG_DATA_HOME" "$XDG_RUNTIME_DIR" "$XDG_CACHE_HOME"
cli="$HOME/.local/bin/arto"
if [[ $os == Linux ]]; then
  export XDG_CONFIG_HOME="$manager_runtime"
  app="$HOME/.local/lib/arto/app"
  desktop="$app/arto-desktop"
  launcher="$XDG_DATA_HOME/applications/io.github.flexdinesh.arto.desktop"
  data="$XDG_DATA_HOME/arto"
else
  export XDG_CONFIG_HOME="$scratch/config"
  app="$HOME/Applications/Arto.app"
  desktop="$app/Contents/MacOS/arto-desktop"
  data="$HOME/Library/Application Support/arto"
  definition="$data/io.github.flexdinesh.arto.plist"
fi

desktop_pid() {
  if [[ $os == Linux ]]; then
    local exe pid
    for exe in /proc/[0-9]*/exe; do
      if [[ $exe -ef $desktop ]]; then
        pid=${exe#/proc/}
        printf '%s\n' "${pid%/exe}"
        return
      fi
    done
  else
    local pid executable
    while read -r pid executable; do
      if [[ $executable == "$desktop" ]]; then printf '%s\n' "$pid"; return; fi
    done < <(/bin/ps -ww -u "$uid" -o pid=,comm=)
  fi
  return 1
}

stop_desktop() {
  local i pid
  if pid=$(desktop_pid); then
    kill -TERM "$pid" || return 1
    for ((i=0; i<100; i++)); do
      desktop_pid >/dev/null || return 0
      sleep .1
    done
    return 1
  fi
}

cleanup() {
  if (( $? != 0 )); then
    if [[ -f $data/service.log ]]; then cat "$data/service.log" >&2; fi
    if [[ -f $scratch/desktop.log ]]; then cat "$scratch/desktop.log" >&2; fi
  fi
  stop_desktop || true
  if [[ -x $cli ]]; then "$cli" uninstall >/dev/null || true; fi
  if [[ $os == Linux ]]; then
    if [[ -f $definition && ! -L $definition ]] && grep -Fq -- "$app/bin/arto" "$definition"; then
      if [[ $(systemd show arto.service --value -p FragmentPath) == "$definition" ]]; then
        systemd stop arto.service || true
      fi
      rm -- "$definition"
      systemd daemon-reload || true
    fi
  else
    if /bin/launchctl print "$service_job" 2>/dev/null | grep -Fq -- "$definition"; then
      /bin/launchctl bootout "$service_job" || true
    fi
    if [[ -d $app ]]; then "$lsregister" -u "$app" || true; fi
    if [[ -d $runtime && -O $runtime && ! -L $runtime ]]; then rm -rf -- "$runtime"; fi
  fi
  rm -rf -- "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

wait_for_desktop() {
  local i pid
  for ((i=0; i<200; i++)); do
    if pid=$(desktop_pid); then printf '%s\n' "$pid"; return; fi
    sleep .1
  done
  fail 'installed desktop executable did not launch'
}

managed_pid() {
  local expected=$1 i status
  for ((i=0; i<200; i++)); do
    if status=$("$cli" service status --json 2>/dev/null) && grep -Fq '"state":"ready"' <<<"$status"; then
      python3 -c '
import json, sys
status = json.load(sys.stdin)
instance = status["instance"]
assert instance["version"] == sys.argv[1] and instance["managed"] is True, status
print(instance["pid"])
' "$expected" <<<"$status"
      return
    fi
    sleep .1
  done
  fail 'desktop did not start the managed service'
}

strict_signatures() {
  /usr/bin/codesign --verify --strict --all-architectures --verbose=2 "$app"
  # The Go linker signs the Apple Silicon CLI slice. The installer preserves
  # it byte-for-byte and signs both architectures of the outer bundle.
  /usr/bin/codesign --verify --strict --architecture arm64 --verbose=2 "$app/Contents/Resources/bin/arto"
  [[ -f $app/Contents/_CodeSignature/CodeResources ]] || fail 'installed bundle has no outer signature'
}

bash "$script_dir/install.sh" --from "$assets0"
[[ -x $cli && -x $desktop && -f $definition ]] || fail 'missing CLI, desktop or service definition'
if [[ $os == Linux ]]; then
  [[ $(systemd show arto.service --value -p FragmentPath) == "$definition" ]] || fail 'systemd did not load the installed unit'
  gio launch "$launcher" >"$scratch/desktop.log" 2>&1
else
  strict_signatures
  /usr/bin/open --env "HOME=$HOME" --env "XDG_RUNTIME_DIR=$XDG_RUNTIME_DIR" \
    --stderr "$scratch/desktop.log" -a "$app"
fi
wait_for_desktop >/dev/null
first_pid=$(managed_pid 0.0.0)
if [[ $os == Linux ]]; then
  [[ $(systemd show arto.service --value -p MainPID) == "$first_pid" ]] || fail 'unexpected systemd PID'
else
  launch_state=$(/bin/launchctl print "$service_job")
  grep -Fq -- "$definition" <<<"$launch_state" || fail 'launchd did not load the installed definition'
  grep -Eq "^[[:space:]]+pid = $first_pid$" <<<"$launch_state" || fail 'unexpected launchd PID'
fi

printf 'Native installer smoke.\n' >"$scratch/article.md"
uri=$("$cli" artifact create --title 'Native installer smoke' --persona personal --status draft \
  --body-file "$scratch/article.md" --json | python3 -c 'import json, sys; print(json.load(sys.stdin)["admin_url"])')
[[ $uri == arto://artifact/* ]] || fail 'test artifact did not produce a local link'
stop_desktop || fail 'desktop did not quit'

if [[ $os == Linux ]]; then
  association=$(gio mime x-scheme-handler/arto)
  head -n 1 <<<"$association" | grep -Fq 'io.github.flexdinesh.arto.desktop' || fail 'native scheme handler missing'
  gio open "$uri" >>"$scratch/desktop.log" 2>&1
  pid=$(wait_for_desktop)
  grep -zFxq -- "$uri" "/proc/$pid/cmdline" || fail 'Linux scheme handler did not pass the link to the installed shell'
else
  # Invoke the registered scheme without choosing the bundle by name.
  /usr/bin/open --env "HOME=$HOME" --env "XDG_RUNTIME_DIR=$XDG_RUNTIME_DIR" \
    --stderr "$scratch/desktop.log" "$uri"
  wait_for_desktop >/dev/null
fi
[[ $(managed_pid 0.0.0) == "$first_pid" ]] || fail 'opening a link did not reuse the running service'
stop_desktop || fail 'desktop did not quit after opening the link'

"$cli" update --from "$assets1"
second_pid=$(managed_pid 0.0.1)
[[ $first_pid != "$second_pid" ]] || fail 'update did not restart the managed service'
if [[ $os == Darwin ]]; then strict_signatures; fi
"$cli" uninstall
[[ ! -e $cli && ! -L $cli && ! -e $app && ! -e $definition && -s $data/arto.db ]] || fail 'unexpected state after uninstall'
if [[ $os == Linux ]]; then
  [[ ! -e $launcher ]] || fail 'launcher remains after uninstall'
  state=$(systemd show arto.service --value -p LoadState || true)
  [[ $state == not-found ]] || fail 'unit remains after uninstall'
else
  if /bin/launchctl print "$service_job" >/dev/null 2>&1; then fail 'launchd job remains after uninstall'; fi
fi
printf 'PASS %s native launcher, scheme, managed service, update and uninstall\n' "$os"
