#!/usr/bin/env bash
set -euo pipefail
: "${GUAMP_DOCKER_COMPOSE_OUT:?Set GUAMP_DOCKER_COMPOSE_OUT to a new output file}"
[[ ! -e $GUAMP_DOCKER_COMPOSE_OUT ]] || { echo "refusing to overwrite $GUAMP_DOCKER_COMPOSE_OUT" >&2; exit 1; }
expected=0c4591cf3b1ed039adcd803dbbeddf757375fc08c11245b0154135f838495a2f
url=https://github.com/docker/compose/releases/download/v2.32.4/docker-compose-linux-aarch64
work=$(mktemp -d "${TMPDIR:-/tmp}/guamp-docker-compose.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
curl --fail --location --retry 3 --silent --show-error "$url" -o "$work/docker-compose"
printf '%s  %s\n' "$expected" "$work/docker-compose" | sha256sum --check --status || {
  echo "Docker Compose release checksum mismatch" >&2; exit 1;
}
mkdir -p "$(dirname -- "$GUAMP_DOCKER_COMPOSE_OUT")"
install -m 0755 "$work/docker-compose" "$GUAMP_DOCKER_COMPOSE_OUT"
sha256sum "$GUAMP_DOCKER_COMPOSE_OUT"
echo "Docker Compose v2.32.4 matches the installed device and preserved backup."
