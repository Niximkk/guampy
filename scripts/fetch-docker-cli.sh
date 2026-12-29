#!/usr/bin/env bash
set -euo pipefail
: "${GUAMP_DOCKER_CLI_OUT:?Set GUAMP_DOCKER_CLI_OUT to a new output file}"
[[ ! -e $GUAMP_DOCKER_CLI_OUT ]] || { echo "refusing to overwrite $GUAMP_DOCKER_CLI_OUT" >&2; exit 1; }
archive_hash=e6b53725a73763ab3f988c73f8772eaed429754c1a579db5ff11f21990fd1817
binary_hash=3e2d3307e386e59268ab1b17c195f5f224b7c616f06c553d22c0d10f90e5e618
url=https://download.docker.com/linux/static/stable/aarch64/docker-27.5.1.tgz
work=$(mktemp -d "${TMPDIR:-/tmp}/guamp-docker-cli.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
curl --fail --location --retry 3 --silent --show-error "$url" -o "$work/docker.tgz"
printf '%s  %s\n' "$archive_hash" "$work/docker.tgz" | sha256sum --check --status || {
  echo "Docker CLI release archive checksum mismatch" >&2; exit 1;
}
tar -xOf "$work/docker.tgz" docker/docker > "$work/docker"
printf '%s  %s\n' "$binary_hash" "$work/docker" | sha256sum --check --status || {
  echo "Docker CLI binary checksum mismatch" >&2; exit 1;
}
mkdir -p "$(dirname -- "$GUAMP_DOCKER_CLI_OUT")"
install -m 0755 "$work/docker" "$GUAMP_DOCKER_CLI_OUT"
sha256sum "$GUAMP_DOCKER_CLI_OUT"
echo "Docker CLI 27.5.1 matches the binary extracted from the device."
