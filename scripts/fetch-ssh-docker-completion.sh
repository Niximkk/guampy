#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
: "${GUAMP_COMPLETION_DIR:?Set GUAMP_COMPLETION_DIR to a new local output directory}"
[[ ! -e "$GUAMP_COMPLETION_DIR" ]] || {
	echo "Output path already exists; choose a new GUAMP_COMPLETION_DIR" >&2
	exit 1
}
mkdir -m 0700 -p "$GUAMP_COMPLETION_DIR"
temporary="$GUAMP_COMPLETION_DIR/.docker.tmp"
url=https://raw.githubusercontent.com/docker/cli/9f9e4058019a37304dc6572ffcbb409d529b59d8/contrib/completion/bash/docker
curl --fail --location --retry 3 --output "$temporary" "$url"
printf '%s  %s\n' \
	9bd4e4d1e5692aeb3fbf7558cdc8c1dc23bc3e1116130471e2ecafbe0e20577b \
	"$temporary" | sha256sum --check -
mv "$temporary" "$GUAMP_COMPLETION_DIR/docker"
chmod 0600 "$GUAMP_COMPLETION_DIR/docker"
printf 'Verified Docker CLI Bash completion at %s/docker\n' "$GUAMP_COMPLETION_DIR"
printf 'Compose completion is provided through the Compose CLI plugin discovered by Docker completion.\n'
