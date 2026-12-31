#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
: "${GUAMP_LIBSECCOMP_SRC:?Set GUAMP_LIBSECCOMP_SRC to clean libseccomp v2.5.6 source}"
: "${GUAMP_LIBSECCOMP_OUT:?Set GUAMP_LIBSECCOMP_OUT to a new install prefix}"
: "${GUAMP_ZIG_ARCHIVE:?Set GUAMP_ZIG_ARCHIVE to the checksum-verified Zig 0.13.0 Linux x86_64 archive}"
expected=292a4aa70d70908b75a29568727576680fbdf5f5
actual=$(git -C "$GUAMP_LIBSECCOMP_SRC" rev-parse HEAD)
[[ $actual == "$expected" ]] || { echo "libseccomp revision mismatch: $actual" >&2; exit 3; }
zig_sha=d45312e61ebcc48032b77bc4cf7fd6915c11fa16e4aad116b66c9468211230ea
actual_zig_sha=$(sha256sum "$GUAMP_ZIG_ARCHIVE" | awk '{print $1}')
[[ $actual_zig_sha == "$zig_sha" ]] || { echo "Zig archive checksum mismatch: $actual_zig_sha" >&2; exit 3; }
[[ ! -e $GUAMP_LIBSECCOMP_OUT ]] || { echo "refusing to overwrite output prefix: $GUAMP_LIBSECCOMP_OUT" >&2; exit 2; }
git -C "$GUAMP_LIBSECCOMP_SRC" diff --quiet || { echo "libseccomp source has tracked modifications" >&2; exit 3; }
work=$(mktemp -d "${TMPDIR:-/tmp}/guamp-libseccomp.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/build" "$work/source" "$work/zig"
tar -xJf "$GUAMP_ZIG_ARCHIVE" --strip-components=1 -C "$work/zig"
GUAMP_ZIG="$work/zig/zig"
zig_version=$("$GUAMP_ZIG" version)
[[ $zig_version == 0.13.0 ]] || { echo "expected Zig 0.13.0, got $zig_version" >&2; exit 3; }
git -C "$GUAMP_LIBSECCOMP_SRC" archive HEAD | tar -x -C "$work/source"
(
  cd "$work/source"
  ./autogen.sh
)
cat > "$work/zig-cc" <<EOF
#!/bin/sh
exec "$GUAMP_ZIG" cc -target aarch64-linux-musl "\$@"
EOF
chmod 0755 "$work/zig-cc"
(
  cd "$work/build"
  CC="$work/zig-cc" \
    CFLAGS="-O2 -fPIC -ffile-prefix-map=$work=. -fdebug-prefix-map=$work=. -fdebug-compilation-dir=." \
    "$work/source/configure" --host=aarch64-linux-musl \
      --prefix="$GUAMP_LIBSECCOMP_OUT" --enable-static --disable-shared
  make -j"${JOBS:-$(nproc)}"
  make install
)
[[ -f $GUAMP_LIBSECCOMP_OUT/lib/libseccomp.a ]] || { echo "static libseccomp archive missing" >&2; exit 4; }
file "$GUAMP_LIBSECCOMP_OUT/lib/libseccomp.a"
member=$(ar t "$GUAMP_LIBSECCOMP_OUT/lib/libseccomp.a" | head -n 1)
[[ -n $member ]] || { echo "static libseccomp archive is empty" >&2; exit 4; }
ar p "$GUAMP_LIBSECCOMP_OUT/lib/libseccomp.a" "$member" > "$work/libseccomp-member.o"
readelf -h "$work/libseccomp-member.o" | grep -q 'Machine:.*AArch64' || {
  echo "static libseccomp archive does not contain AArch64 objects" >&2
  exit 4
}
sha256sum "$GUAMP_LIBSECCOMP_OUT/lib/libseccomp.a"
echo "Static ARM64 libseccomp installed at $GUAMP_LIBSECCOMP_OUT (source $actual, verified Zig $zig_version, archive SHA-256 $actual_zig_sha)."
