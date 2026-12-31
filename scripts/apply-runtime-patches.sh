#!/bin/sh
set -eu
if [ "$#" -ne 3 ]; then
    echo "usage: $0 MOBY_DIR CONTAINERD_DIR RUNC_DIR" >&2
    exit 2
fi
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
apply() {
    repo=$1
    patch=$2
    if git -C "$repo" apply --reverse --check "$patch" >/dev/null 2>&1; then
        echo "already applied: $patch"
        return
    fi
    git -C "$repo" apply --check "$patch"
    git -C "$repo" apply "$patch"
}
apply "$1" "$ROOT/runtime/docker/patches/0001-android-runtime-compat.patch"
apply "$2" "$ROOT/runtime/containerd/patches/0001-android-runtime-compat.patch"
apply "$3" "$ROOT/runtime/runc/patches/0001-android-runtime-compat.patch"
