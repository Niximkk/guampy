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
GUAMP_NETD_OUT=${GUAMP_NETD_OUT:-"$ROOT/build/guamp-netd"}
if [ -e "$GUAMP_NETD_OUT" ]; then
  echo "refusing to overwrite existing output: $GUAMP_NETD_OUT" >&2
  exit 1
fi
mkdir -p "$(dirname -- "$GUAMP_NETD_OUT")"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 "$GUAMP_NETD_GO" build -trimpath -ldflags='-s -w' -o "$GUAMP_NETD_OUT" .
sha256sum "$GUAMP_NETD_OUT"
