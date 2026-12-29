#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT/networking/guamp-netd"
: "${GUAMP_NETD_GO:=go}"
version=$("$GUAMP_NETD_GO" version)
case "$version" in
  'go version go1.26.4 '*) ;;
  *) echo "guamp-netd requires the observed Go 1.26.4 toolchain; got: $version" >&2; exit 1 ;;
esac
mkdir -p "$ROOT/build"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 "$GUAMP_NETD_GO" build -trimpath -ldflags='-s -w' -o "$ROOT/build/guamp-netd" .
sha256sum "$ROOT/build/guamp-netd"
