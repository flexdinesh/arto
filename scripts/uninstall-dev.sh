#!/bin/sh
set -eu

case "$#:${1:-}" in
    1:-h|1:--help)
        printf '%s\n' 'Usage: uninstall-dev.sh' 'Remove the per-user Arto Dev installation and keep its data.'
        exit 0
        ;;
    0:) ;;
    *) printf '%s\n' 'Usage: uninstall-dev.sh' >&2; exit 2 ;;
esac

cli=${HOME:?HOME must name your user directory}/.local/bin/arto-dev
if [ ! -x "$cli" ]; then
    printf 'arto-dev: installed CLI unavailable at %s\n' "$cli" >&2
    exit 1
fi
build=$("$cli" version --json)
case "$build" in
    *'"identity":"arto-dev"'*) exec "$cli" uninstall ;;
    *) printf 'arto-dev: refusing to uninstall through %s (expected Arto Dev)\n' "$cli" >&2; exit 1 ;;
esac
