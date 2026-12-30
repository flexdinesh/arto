#!/usr/bin/env bash
set -euo pipefail

mode=$1
shift
usage() {
  printf 'Usage: mise run %s -- [--port PORT]\n' "${mode/docker/docker:run}"
}

port=8080
while (($#)); do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    --port)
      if (($# < 2)); then usage >&2; exit 2; fi
      port=$2; shift 2 ;;
    --port=*) port=${1#*=}; shift ;;
    *) printf 'Unknown argument: %s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done
if [[ ! $port =~ ^[0-9]{1,5}$ ]] || ((10#$port < 1 || 10#$port > 65535)); then
  printf 'Port must be an integer from 1 to 65535\n' >&2
  exit 2
fi
port=$((10#$port))
root=$(git rev-parse --show-toplevel)
scripts=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
devdb=$scripts/devdb.sh
cd "$root"
prefix=
if [[ $mode == docker ]]; then
  prefix=docker-
  export COMPOSE_PROJECT_NAME=${COMPOSE_PROJECT_NAME:-arto-dev}
fi
bash "$devdb" ensure
config=$(bash "$devdb" "${prefix}config" "$port")
database_url=$(bash "$devdb" "${prefix}url")
files=$(bash "$devdb" files)
export ARTO_DATABASE_URL=$database_url
case "$mode" in
  dev) exec go run ./cmd/arto -config "$config" ;;
  start) exec ./bin/arto -config "$config" ;;
  docker)
    # VM file sharing can map the host UID to a different Linux UID. Use
    # stat from the dev DB image to see the owner as the container sees it.
    mkdir -p -m 700 "$files"
    platform=$(python3 "$scripts/validation/native.py")
    db_image=$(DOCKER_DEFAULT_PLATFORM=$platform docker compose -f "$root/compose.dev.yml" config --images postgres)
    owner=$(docker run --rm --platform "$platform" --network none --pull never --read-only \
      --cap-drop ALL --entrypoint stat -v "$files:/files:ro" "$db_image" -c '%u:%g' /files)
    exec docker run --rm --platform "$platform" --network "${COMPOSE_PROJECT_NAME}_default" \
      --publish "127.0.0.1:$port:$port" --user "$owner" --cap-drop ALL --security-opt no-new-privileges \
      -v "$config:/etc/arto/config.toml:ro" \
      -v "$files:$files" -e ARTO_DATABASE_URL arto:dev -config /etc/arto/config.toml ;;
  *) printf 'Unknown mode: %s\n' "$mode" >&2; exit 2 ;;
esac
