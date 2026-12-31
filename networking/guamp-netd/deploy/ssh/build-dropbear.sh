#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
SOURCE_DIR=${GUAMP_DROPBEAR_SOURCE_DIR:-"$SCRIPT_DIR/source"}
PATCH_FILE="$SCRIPT_DIR/patches/android-native-compat.patch"
ADMIN_ALIAS_PATCH="$SCRIPT_DIR/patches/admin-alias.patch"
OUT_DIR=${GUAMP_DROPBEAR_OUT_DIR:-"$SCRIPT_DIR/bin"}
BUILD_DIR=${GUAMP_BUILD_DIR:-"$SCRIPT_DIR/build/dropbear-2026.95"}
NDK_ROOT=${GUAMP_ANDROID_NDK:?Set GUAMP_ANDROID_NDK to an Android NDK r21e installation}
TOOLCHAIN="$NDK_ROOT/toolchains/llvm/prebuilt/linux-x86_64/bin"
ARCHIVE=dropbear-2026.95.tar.bz2
EXPECTED_SHA256=931b8ed5e8f5493951af656bf0e52164e7cc49a073f8942fabb580472680ad36
EXPECTED_SIGNER=F7347EF2EE2E07A267628CA944931494F29C6773

test -x "$TOOLCHAIN/aarch64-linux-android30-clang"
test -f "$SOURCE_DIR/$ARCHIVE"
mkdir -m 700 -p "$BUILD_DIR" "$OUT_DIR"

gpg --batch --dearmor --yes --output "$BUILD_DIR/upstream-keyring.gpg" \
    "$SOURCE_DIR/dropbear-key-2015.asc"
gpgv --keyring "$BUILD_DIR/upstream-keyring.gpg" "$SOURCE_DIR/SHA256SUM.asc" \
    > "$BUILD_DIR/checksum-signature.log" 2>&1
gpgv --keyring "$BUILD_DIR/upstream-keyring.gpg" "$SOURCE_DIR/$ARCHIVE.asc" "$SOURCE_DIR/$ARCHIVE" \
    > "$BUILD_DIR/release-signature.log" 2>&1
grep -qi "$EXPECTED_SIGNER" "$BUILD_DIR/checksum-signature.log"
grep -qi "$EXPECTED_SIGNER" "$BUILD_DIR/release-signature.log"
printf '%s  %s\n' "$EXPECTED_SHA256" "$SOURCE_DIR/$ARCHIVE" | sha256sum -c -

tar -xjf "$SOURCE_DIR/$ARCHIVE" -C "$BUILD_DIR"
cd "$BUILD_DIR/dropbear-2026.95"
patch --batch --forward -p1 < "$PATCH_FILE"
patch --batch --forward -p1 < "$ADMIN_ALIAS_PATCH"
cat > localoptions.h <<'EOF'
/* Passwords use the GUAMP PBKDF2 verifier, not Android's account database. */
#define DROPBEAR_SVR_PASSWORD_AUTH 1
#define DROPBEAR_SVR_PAM_AUTH 0
#define DROPBEAR_SVR_PUBKEY_AUTH 1
#define MAX_AUTH_TRIES 3
#define DEFAULT_ROOT_PATH "/data/adb/homeserver/ssh/bin:/system/bin:/system/xbin"
EOF
patch --batch --forward -p1 < "$SCRIPT_DIR/patches/password-auth.patch"

CC="$TOOLCHAIN/aarch64-linux-android30-clang" \
AR="$TOOLCHAIN/llvm-ar" \
RANLIB="$TOOLCHAIN/llvm-ranlib" \
CFLAGS='-O2 -fstack-protector-strong -D_FORTIFY_SOURCE=2' \
    ./configure --host=aarch64-linux-android --disable-zlib --enable-bundled-libtom \
        --disable-lastlog --disable-utmp --disable-utmpx --disable-wtmp --disable-wtmpx \
        --disable-loginfunc --disable-pututline --disable-pututxline \
        > "$BUILD_DIR/configure.log" 2>&1
# Android bionic has no crypt(). The patched svr-authpasswd.c verifies its own
# PBKDF2 hash, so satisfy Dropbear's legacy feature guard without linking crypt.
sed -i 's@^/\* #undef HAVE_CRYPT \*/$@#define HAVE_CRYPT 1@' config.h
grep -q '^#define HAVE_CRYPT 1$' config.h
grep -q 'GUAMP_ADMIN_USER_FILE' src/android-passwd.h
grep -q 'guamp_is_admin_alias' src/svr-auth.c
grep -q 'guamp_getpwnam(li->username)' src/loginrec.c
make -j"${GUAMP_BUILD_JOBS:-2}" PROGRAMS='dropbear dropbearkey scp' \
    > "$BUILD_DIR/build.log" 2>&1

install -m 0755 dropbear "$OUT_DIR/dropbear"
install -m 0755 dropbearkey "$OUT_DIR/dropbearkey"
install -m 0755 scp "$OUT_DIR/scp"
"$TOOLCHAIN/aarch64-linux-android30-clang" \
    -O2 -fstack-protector-strong -D_FORTIFY_SOURCE=2 \
    -Ilibtomcrypt/src/headers -I. -Isrc "$SCRIPT_DIR/set-password.c" \
    libtomcrypt/libtomcrypt.a libtommath/libtommath.a \
    -o "$OUT_DIR/guamp-ssh-password"
file "$OUT_DIR/dropbear" "$OUT_DIR/dropbearkey" "$OUT_DIR/scp" "$OUT_DIR/guamp-ssh-password"
sha256sum "$OUT_DIR/dropbear" "$OUT_DIR/dropbearkey" "$OUT_DIR/scp" "$OUT_DIR/guamp-ssh-password"
