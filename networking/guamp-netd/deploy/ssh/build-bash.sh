#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
PATCH_DIR="$SCRIPT_DIR/patches"
SOURCE_DIR=${GUAMP_BASH_SOURCE_DIR:-"$SCRIPT_DIR/source/bash-5.3"}
BUILD_DIR=${GUAMP_BUILD_DIR:-"$SCRIPT_DIR/build/bash-5.3p20"}
OUT_DIR=${GUAMP_SSH_BIN_OUT_DIR:-"$SCRIPT_DIR/bin"}
NDK_ROOT=${GUAMP_ANDROID_NDK:?Set GUAMP_ANDROID_NDK to the Android NDK r21e installation}
TOOLCHAIN="$NDK_ROOT/toolchains/llvm/prebuilt/linux-x86_64/bin"
CC="$TOOLCHAIN/aarch64-linux-android30-clang"
JOBS=${GUAMP_BUILD_JOBS:-2}
UPSTREAM=https://ftp.gnu.org/gnu/bash
KEY="$PATCH_DIR/chet-ramey-7c0135fb.asc"
MANIFEST="$PATCH_DIR/bash-5.3p20.sha256"

test -x "$CC"
grep -Eq '^Pkg.Revision = 21\.4\.7075529$' "$NDK_ROOT/source.properties" || {
	echo 'GUAMP_ANDROID_NDK must be Android NDK r21e / 21.4.7075529' >&2
	exit 1
}
test -f "$KEY"
test -f "$MANIFEST"
[[ "$JOBS" =~ ^[1-9][0-9]*$ ]] || { echo 'GUAMP_BUILD_JOBS must be a positive integer' >&2; exit 2; }
[[ ! -e "$BUILD_DIR" ]] || { echo "Build directory already exists; choose a fresh GUAMP_BUILD_DIR: $BUILD_DIR" >&2; exit 1; }
mkdir -p "$SOURCE_DIR/patches" "$OUT_DIR"

fetch() {
	local url=$1 destination=$2
	if [[ ! -f "$destination" ]]; then
		curl --fail --location --retry 3 --output "$destination.tmp" "$url"
		mv "$destination.tmp" "$destination"
	fi
}

fetch "$UPSTREAM/bash-5.3.tar.gz" "$SOURCE_DIR/bash-5.3.tar.gz"
fetch "$UPSTREAM/bash-5.3.tar.gz.sig" "$SOURCE_DIR/bash-5.3.tar.gz.sig"
for i in $(seq 1 20); do
	number=$(printf '%03d' "$i")
	patch_name="bash53-$number"
	fetch "$UPSTREAM/bash-5.3-patches/$patch_name" "$SOURCE_DIR/patches/$patch_name"
	fetch "$UPSTREAM/bash-5.3-patches/$patch_name.sig" "$SOURCE_DIR/patches/$patch_name.sig"
done

(
	cd "$SOURCE_DIR"
	sha256sum --check "$MANIFEST"
)

GNUPGHOME=$(mktemp -d)
chmod 0700 "$GNUPGHOME"
cleanup_gpg() { rm -rf "$GNUPGHOME"; }
trap cleanup_gpg EXIT
gpg --homedir "$GNUPGHOME" --batch --import "$KEY" >/dev/null
fingerprint=$(gpg --homedir "$GNUPGHOME" --batch --with-colons --fingerprint |
	awk -F: '$1 == "fpr" { print $10; exit }')
[[ "$fingerprint" == 7C0135FB088AAF6C66C650B9BB5869F064EA74AB ]] || {
	echo 'Unexpected GNU Bash patch signing key fingerprint' >&2
	exit 1
}
gpg --homedir "$GNUPGHOME" --batch --verify \
	"$SOURCE_DIR/bash-5.3.tar.gz.sig" "$SOURCE_DIR/bash-5.3.tar.gz" >/dev/null 2>&1
for i in $(seq 1 20); do
	number=$(printf '%03d' "$i")
	patch_name="bash53-$number"
	gpg --homedir "$GNUPGHOME" --batch --verify \
		"$SOURCE_DIR/patches/$patch_name.sig" "$SOURCE_DIR/patches/$patch_name" >/dev/null 2>&1
done
cleanup_gpg
trap - EXIT

mkdir -m 0700 -p "$BUILD_DIR"
tar -xzf "$SOURCE_DIR/bash-5.3.tar.gz" -C "$BUILD_DIR"
cd "$BUILD_DIR/bash-5.3"
for i in $(seq 1 20); do
	number=$(printf '%03d' "$i")
	patch --batch --forward -p0 < "$SOURCE_DIR/patches/bash53-$number"
done
grep -Eq '^#define PATCHLEVEL 20$' patchlevel.h
grep -Eq '^@set VERSION 8\.3$' lib/readline/doc/version.texi

build_triplet=$(bash ./support/config.guess)
# NDK r21e's Clang 9 crashes in Readline histexpand.c at -O2 with FORTIFY.
# -O1 retains FORTIFY, stack protection, and linker hardening without that bug.
CC="$CC" \
AR="$TOOLCHAIN/llvm-ar" \
RANLIB="$TOOLCHAIN/llvm-ranlib" \
CFLAGS='-O1 -fstack-protector-strong -D_FORTIFY_SOURCE=2' \
LDFLAGS='-Wl,-z,relro,-z,now' \
	./configure --build="$build_triplet" \
		--host=aarch64-linux-android --disable-nls --without-bash-malloc \
		> "$BUILD_DIR/configure.log" 2>&1
make -j"$JOBS" > "$BUILD_DIR/build.log" 2>&1

install_tmp="$OUT_DIR/.bash.$$"
trap 'rm -f "$install_tmp"' EXIT
install -m 0755 bash "$install_tmp"
readelf -h "$install_tmp" > "$BUILD_DIR/bash-elf-header.txt"
grep -q 'Machine:.*AArch64' "$BUILD_DIR/bash-elf-header.txt"
strings "$install_tmp" > "$BUILD_DIR/bash-strings.txt"
grep -Fq 'Bash version 5.3.20(1) release GNU' "$BUILD_DIR/bash-strings.txt"
"$TOOLCHAIN/llvm-nm" "$install_tmp" > "$BUILD_DIR/bash-symbols.txt"
for symbol in readline rl_bind_key rl_initialize history_search; do
	grep -Eq " [Tt] $symbol$" "$BUILD_DIR/bash-symbols.txt"
done
readelf -d "$install_tmp" > "$BUILD_DIR/bash-dynamic.txt"
if grep -q 'NEEDED.*libreadline' "$BUILD_DIR/bash-dynamic.txt"; then
	echo 'Unexpected external GNU Readline dependency; Readline must be bundled in Bash.' >&2
	exit 1
fi
mv -f "$install_tmp" "$OUT_DIR/bash"
trap - EXIT
file "$OUT_DIR/bash"
readelf -d "$OUT_DIR/bash" | sed -n '/NEEDED/p'
sha256sum "$OUT_DIR/bash"
echo 'Built Bash 5.3 patch level 20 with bundled GNU Readline 8.3 for Android ARM64.'
