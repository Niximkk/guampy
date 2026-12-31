#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
: "${GUAMP_MAGISK_SRC:?Set GUAMP_MAGISK_SRC to pinned Magisk v30.6 source with recursive submodules}"
: "${GUAMP_ANDROID_SDK_ROOT:?Set GUAMP_ANDROID_SDK_ROOT to an Android SDK root containing ndk/magisk}"
PYTHON=${GUAMP_PYTHON:-python3}
expected=ccb264f33aa245aba26a9b2508a54c40041eb46e
actual=$(git -C "$GUAMP_MAGISK_SRC" rev-parse HEAD)
[[ $actual == "$expected" ]] || { echo "Magisk revision mismatch: $actual" >&2; exit 1; }
[[ -f "$GUAMP_ANDROID_SDK_ROOT/ndk/magisk/ONDK_VERSION" ]] || {
  echo "Magisk ONDK package missing; run the pinned source's build.py ndk first" >&2
  exit 1
}
[[ $(<"$GUAMP_ANDROID_SDK_ROOT/ndk/magisk/ONDK_VERSION") == r29.3 ]] || {
  echo "expected Magisk ONDK r29.3" >&2; exit 1;
}
if git -C "$GUAMP_MAGISK_SRC" submodule status --recursive | grep -Eq '^[+-U]'; then
  echo "Magisk submodules are not checked out at the pinned commits" >&2
  exit 1
fi
for patch in \
  "$ROOT/deploy/magisk/patches/0001-guamp-magisk-boot-compat.patch" \
  "$ROOT/deploy/magisk/patches/0002-magisk-build-python-compat.patch"; do
  git -C "$GUAMP_MAGISK_SRC" apply --reverse --check "$patch" || {
    echo "Magisk source does not contain $(basename -- "$patch"); run apply-magisk-patch.sh" >&2
    exit 1
  }
done
[[ -x $GUAMP_MAGISK_SRC/build.py ]] || { echo "Magisk build.py missing" >&2; exit 1; }
[[ ! -e $GUAMP_MAGISK_SRC/native/out ]] || {
  echo "refusing to reuse Magisk native build output; use a fresh source checkout" >&2
  exit 1
}
export ANDROID_HOME="$GUAMP_ANDROID_SDK_ROOT"
export ANDROID_SDK_ROOT="$GUAMP_ANDROID_SDK_ROOT"
cd "$GUAMP_MAGISK_SRC"
"$PYTHON" build.py -r native magisk magiskinit magiskboot magiskpolicy
