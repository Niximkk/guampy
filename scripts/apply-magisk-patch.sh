#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
: "${GUAMP_MAGISK_SRC:?Set GUAMP_MAGISK_SRC to the pinned Magisk v30.6 source tree}"
expected=ccb264f33aa245aba26a9b2508a54c40041eb46e
actual=$(git -C "$GUAMP_MAGISK_SRC" rev-parse HEAD)
[[ $actual == "$expected" ]] || { echo "Magisk revision mismatch: $actual" >&2; exit 1; }
for patch in \
  "$ROOT/deploy/magisk/patches/0001-guamp-magisk-boot-compat.patch" \
  "$ROOT/deploy/magisk/patches/0002-magisk-build-python-compat.patch"; do
  if git -C "$GUAMP_MAGISK_SRC" apply --reverse --check "$patch" >/dev/null 2>&1; then
    echo "Already applied: $(basename -- "$patch")"
  else
    git -C "$GUAMP_MAGISK_SRC" apply --check "$patch"
    git -C "$GUAMP_MAGISK_SRC" apply "$patch"
    echo "Applied: $(basename -- "$patch")"
  fi
done
echo "Magisk patch set verified against $actual"
