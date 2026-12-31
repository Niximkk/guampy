#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
NDK_ROOT=${GUAMP_ANDROID_NDK:?Set GUAMP_ANDROID_NDK to the Android NDK r21e installation}
TOOLCHAIN="$NDK_ROOT/toolchains/llvm/prebuilt/linux-x86_64/bin"
CC="$TOOLCHAIN/aarch64-linux-android30-clang"
OUT_DIR=${GUAMP_SSH_BIN_OUT_DIR:-"$SCRIPT_DIR/bin"}
BUILD_DIR=${GUAMP_BUILD_DIR:-"$SCRIPT_DIR/build/shell-launcher"}

test -x "$CC"
grep -Eq '^Pkg.Revision = 21\.4\.7075529$' "$NDK_ROOT/source.properties" || {
	echo 'GUAMP_ANDROID_NDK must be Android NDK r21e / 21.4.7075529' >&2
	exit 1
}
mkdir -m 0700 -p "$BUILD_DIR" "$OUT_DIR"
tmp="$OUT_DIR/.guampy-shell.$$"
trap 'rm -f "$tmp"' EXIT

"$CC" -std=c11 -O2 -Wall -Wextra -Werror -fstack-protector-strong \
	-D_FORTIFY_SOURCE=2 -fPIE -pie -Wl,-z,relro,-z,now \
	"$SCRIPT_DIR/guampy-shell.c" -o "$tmp"

readelf -h "$tmp" > "$BUILD_DIR/elf-header.txt"
grep -q 'Machine:.*AArch64' "$BUILD_DIR/elf-header.txt"
readelf -d "$tmp" > "$BUILD_DIR/dynamic.txt"
grep -q 'NEEDED.*libc.so' "$BUILD_DIR/dynamic.txt"
mv -f "$tmp" "$OUT_DIR/guampy-shell"
trap - EXIT
file "$OUT_DIR/guampy-shell"
readelf -d "$OUT_DIR/guampy-shell" | sed -n '/NEEDED/p'
sha256sum "$OUT_DIR/guampy-shell"
