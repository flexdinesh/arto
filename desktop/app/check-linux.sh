#!/usr/bin/env bash
set -euo pipefail

package_dir=$(realpath "${1:?pass the directory containing the Arto Dev shell, CLI and native test driver}")
test_dir=$(mktemp -d /tmp/arto-webview.XXXXXX)
service_pid=
stop_service() {
  if [[ -n $service_pid ]]; then
    kill -INT "$service_pid" 2>/dev/null || true
    wait "$service_pid" 2>/dev/null || true
    service_pid=
  fi
}
cleanup() {
  stop_service
  rm -rf "$test_dir"
}
trap cleanup EXIT

export XDG_CONFIG_HOME=$test_dir/config XDG_DATA_HOME=$test_dir/data
export XDG_RUNTIME_DIR=$test_dir/run XDG_CACHE_HOME=$test_dir/cache
mkdir -p -m 700 "$XDG_RUNTIME_DIR" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME/applications"
export ARTO_DESKTOP_SHELL=$package_dir/arto-dev-desktop
export ARTO_DESKTOP_OPENED_URL_FILE=$test_dir/browser-url ARTO_DESKTOP_COLD_LINK_FILE=$test_dir/link
cat >"$test_dir/browser" <<'BROWSER'
#!/bin/sh
printf '%s\n' "$1" > "$ARTO_DESKTOP_OPENED_URL_FILE"
BROWSER
chmod 700 "$test_dir/browser"
cat >"$XDG_DATA_HOME/applications/arto-test-browser.desktop" <<MIME
[Desktop Entry]
Type=Application
Name=Arto native check URL receiver
Exec=$test_dir/browser %u
MimeType=x-scheme-handler/https;
MIME
cat >"$XDG_CONFIG_HOME/mimeapps.list" <<'MIME'
[Default Applications]
x-scheme-handler/https=arto-test-browser.desktop
MIME

cli=$package_dir/bin/arto-dev
driver=$package_dir/native-desktop
"$ARTO_DESKTOP_SHELL" --self-check
start_service() {
  "$cli" service run &
  service_pid=$!
  timeout 10s bash -c 'until "$1" service status --json 2>/dev/null | grep -q "\"state\":\"ready\""; do sleep .1; done' _ "$cli"
}
start_service
ARTO_DESKTOP_NATIVE=flow timeout 120s "$driver"
"$cli" artifact list --json >/dev/null
ARTO_DESKTOP_NATIVE=cold timeout 25s "$driver" "$(cat "$test_dir/link")"
"$cli" artifact get --id "$(cut -d/ -f4 "$test_dir/link")" --json >/dev/null
echo "PASS CLI remains available after Quit and window close"
# The readers scenario starts from the library with an artifact in it.
ARTO_DESKTOP_NATIVE=readers timeout 55s "$driver"
ARTO_DESKTOP_NATIVE=settings timeout 55s "$driver"
stop_service

export XDG_CONFIG_HOME=$test_dir/recovery/config XDG_DATA_HOME=$test_dir/recovery/data
export XDG_RUNTIME_DIR=$test_dir/recovery/run XDG_CACHE_HOME=$test_dir/recovery/cache
mkdir -p -m 700 "$XDG_RUNTIME_DIR"
ARTO_DESKTOP_NATIVE=recover timeout 55s "$driver"
