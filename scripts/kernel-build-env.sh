#!/usr/bin/env bash
set -euo pipefail
: "${GUAMP_KERNEL_SRC:?Set GUAMP_KERNEL_SRC}"
: "${GUAMP_KERNEL_BUILD_DIR:?Set GUAMP_KERNEL_BUILD_DIR to the prepared kernel output directory}"
: "${GUAMP_ANDROID_TOP:?Set GUAMP_ANDROID_TOP to the complete matching Android vendor source tree}"
: "${GUAMP_CLANG_BIN:?Set GUAMP_CLANG_BIN to verified clang-r383902b/bin}"
: "${GUAMP_NDK_BIN:?Set GUAMP_NDK_BIN to verified NDK r21e toolchain bin}"
export PATH="$GUAMP_CLANG_BIN:$PATH"
KBUILD_ARGS=(
  ARCH=arm64 LLVM=1 CC=clang HOSTCC=gcc HOSTCXX=g++
  CROSS_COMPILE=aarch64-linux-gnu- CROSS_COMPILE_COMPAT=arm-linux-gnueabi-
  KCFLAGS=-I"$GUAMP_KERNEL_SRC/drivers/base"
  PYTHON=python3 LOCALVERSION=+
  LD="$GUAMP_NDK_BIN/aarch64-linux-android-ld"
  LD_COMPAT=arm-linux-gnueabi-ld
)

check_source() {
  local path=$1 expected=$2 label=$3 actual
  [[ -d "$path/.git" || -f "$path/.git" ]] || { echo "$label source is not a Git checkout: $path" >&2; exit 1; }
  actual=$(git -C "$path" rev-parse HEAD)
  [[ "$actual" == "$expected" ]] || { echo "$label revision mismatch: $actual" >&2; exit 1; }
}
check_source "$GUAMP_ANDROID_TOP/motorola/kernel/modules" ae8541f625f0bde0293c7130366f4f805954a4e0 motorola-modules
check_source "$GUAMP_ANDROID_TOP/vendor/qcom/opensource/wlan/qcacld-3.0" 582d820cb1eff19e80ff14601b07bdb7682b1d27 qcacld-3.0
check_source "$GUAMP_ANDROID_TOP/vendor/qcom/opensource/wlan/fw-api" b1609c6815b485f74c96666c0d29113e556f9c77 fw-api
check_source "$GUAMP_ANDROID_TOP/vendor/qcom/opensource/wlan/qca-wifi-host-cmn" 20defe18a320d528b1c3dfe820e2526be80cde0a qca-wifi-host-cmn
check_source "$GUAMP_ANDROID_TOP/vendor/qcom/opensource/audio-kernel" c4745e4e63c744de5f75aa258cb580cb651af8c1 audio-kernel
[[ -f "$GUAMP_KERNEL_BUILD_DIR/Module.symvers" ]] || { echo "kernel Module.symvers missing; build kernel first" >&2; exit 1; }
