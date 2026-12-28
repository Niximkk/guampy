#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT/networking/guamp-netd"
: "${GO:=go}"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 "$GO" build -trimpath -buildvcs=false -ldflags='-s -w' -o "$ROOT/build/guamp-netd" .
