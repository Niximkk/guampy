#!/usr/bin/env bash
set -euo pipefail

# Build only; never installs or flashes a device.
ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
: "${GUAMP_KERNEL_SRC:?Set GUAMP_KERNEL_SRC to clean Motorola kernel source at the pinned revision}"
: "${GUAMP_CLANG_BIN:?Set GUAMP_CLANG_BIN to verified clang-r383902b/bin}"
: "${GUAMP_NDK_BIN:?Set GUAMP_NDK_BIN to verified NDK r21e toolchain bin}"
BUILD_DIR=${GUAMP_BUILD_DIR:-"$ROOT/build/kernel"}

expected=e033be89f350fffc8e3d8fe1f18030c97cbf46a0
actual=$(git -C "$GUAMP_KERNEL_SRC" rev-parse HEAD)
[[ "$actual" == "$expected" ]] || { echo "kernel revision mismatch: $actual" >&2; exit 1; }
[[ ! -e "$BUILD_DIR" ]] || {
  echo "refusing to reuse an existing kernel build directory (it may contain a private signing key): $BUILD_DIR" >&2
  exit 1
}
command -v make >/dev/null
[[ -x "$GUAMP_CLANG_BIN/clang" && -x "$GUAMP_NDK_BIN/aarch64-linux-android-ld" ]] || {
  echo "required pinned clang/NDK tools are missing" >&2; exit 1;
}
"$ROOT/scripts/prepare-kernel-source.sh"
mkdir -p "$BUILD_DIR"
cp "$ROOT/kernel/configs/guamp-arm64.config" "$BUILD_DIR/.config"
if [[ -n ${GUAMP_SYSTEM_TRUSTED_KEYS:-} ]]; then
  [[ -f $GUAMP_SYSTEM_TRUSTED_KEYS ]] || {
    echo "GUAMP_SYSTEM_TRUSTED_KEYS must name a certificate PEM file" >&2
    exit 1
  }
  mkdir -p "$BUILD_DIR/certs"
  trusted_cert="$BUILD_DIR/certs/guamp-system-trusted-keys.pem"
  install -m 0644 "$GUAMP_SYSTEM_TRUSTED_KEYS" "$trusted_cert"
  sed -i "s|^CONFIG_SYSTEM_TRUSTED_KEYS=.*|CONFIG_SYSTEM_TRUSTED_KEYS=\"$trusted_cert\"|" "$BUILD_DIR/.config"
else
  echo "WARNING: no external OEM module trust certificates supplied; only the new build signer is trusted." >&2
fi
export PATH="$GUAMP_CLANG_BIN:$PATH"
make -C "$GUAMP_KERNEL_SRC" O="$BUILD_DIR" ARCH=arm64 LLVM=1 CC=clang \
  HOSTCC=gcc HOSTCXX=g++ CROSS_COMPILE=aarch64-linux-gnu- \
  CROSS_COMPILE_COMPAT=arm-linux-gnueabi- \
  LD="$GUAMP_NDK_BIN/aarch64-linux-android-ld" \
  LD_COMPAT=arm-linux-gnueabi- PYTHON=python3 LOCALVERSION=+ olddefconfig
make -C "$GUAMP_KERNEL_SRC" O="$BUILD_DIR" ARCH=arm64 LLVM=1 CC=clang \
  HOSTCC=gcc HOSTCXX=g++ CROSS_COMPILE=aarch64-linux-gnu- \
  CROSS_COMPILE_COMPAT=arm-linux-gnueabi- \
  LD="$GUAMP_NDK_BIN/aarch64-linux-android-ld" \
  LD_COMPAT=arm-linux-gnueabi- PYTHON=python3 LOCALVERSION=+ -j"${JOBS:-$(nproc)}" Image dtbs modules
