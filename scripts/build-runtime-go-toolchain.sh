#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
: "${GUAMP_GO_ARCHIVE:?Set GUAMP_GO_ARCHIVE to the verified Go 1.22.11 linux-amd64 archive}"
: "${GUAMP_GO_WORK:?Set GUAMP_GO_WORK to a new, empty build directory}"
: "${GOROOT_BOOTSTRAP:?Set GOROOT_BOOTSTRAP to an installed Go bootstrap toolchain}"

expected=0fc88d966d33896384fbde56e9a8d80a305dc17a9f48f1832e061724b1719991
actual=$(sha256sum "$GUAMP_GO_ARCHIVE" | awk '{print $1}')
[[ $actual == "$expected" ]] || {
  echo "Go archive checksum mismatch: $actual" >&2
  exit 1
}
[[ ! -e $GUAMP_GO_WORK ]] || {
  echo "refusing to reuse existing toolchain work directory: $GUAMP_GO_WORK" >&2
  exit 1
}
"$GOROOT_BOOTSTRAP/bin/go" version >/dev/null
mkdir -p "$GUAMP_GO_WORK/goroot"
tar -xzf "$GUAMP_GO_ARCHIVE" --strip-components=1 -C "$GUAMP_GO_WORK/goroot"

patch="$ROOT/toolchains/go/patches/0001-guamp-resolver-path.patch"
patch -d "$GUAMP_GO_WORK/goroot" -p1 --dry-run < "$patch"
patch -d "$GUAMP_GO_WORK/goroot" -p1 < "$patch"

(
  cd "$GUAMP_GO_WORK/goroot/src"
  GOROOT_BOOTSTRAP="$GOROOT_BOOTSTRAP" ./make.bash
)

go="$GUAMP_GO_WORK/goroot/bin/go"
[[ $($go version) == 'go version go1.22.11 linux/amd64' ]] || {
  echo "unexpected built Go toolchain version: $($go version)" >&2
  exit 1
}
grep -Fq 'resolvConf.tryUpdate("/data/adb/homeserver/config/resolv.conf")' \
  "$GUAMP_GO_WORK/goroot/src/net/dnsclient_unix.go"
echo "Guampy runtime Go toolchain ready at $go"
