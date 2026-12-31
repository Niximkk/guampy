#!/usr/bin/env bash
set -euo pipefail

: "${GUAMP_MAGISKBOOT:?Set GUAMP_MAGISKBOOT to the host x86_64 magiskboot binary}"
: "${GUAMP_BASE_BOOT:?Set GUAMP_BASE_BOOT to a reviewed Magisk-patched base boot image}"
: "${GUAMP_BOOT_INPUTS_OUT:?Set GUAMP_BOOT_INPUTS_OUT to a new host output directory}"
: "${GUAMP_VINTF_MATRIX:=}"
: "${GUAMP_BASE_DTB:=}"
[[ -x $GUAMP_MAGISKBOOT ]] || { echo "host magiskboot is not executable" >&2; exit 3; }
[[ -s $GUAMP_BASE_BOOT ]] || { echo "base boot image is missing or empty" >&2; exit 3; }
[[ ! -e $GUAMP_BOOT_INPUTS_OUT ]] || { echo "refusing to overwrite boot input directory: $GUAMP_BOOT_INPUTS_OUT" >&2; exit 1; }
temporary=$(mktemp -d "${TMPDIR:-/tmp}/guampy-boot-inputs.XXXXXXXX")
trap 'rm -rf -- "$temporary"' EXIT
mkdir -m 0700 -p "$temporary/unpacked" "$GUAMP_BOOT_INPUTS_OUT"
(
  cd "$temporary/unpacked"
  "$GUAMP_MAGISKBOOT" unpack "$GUAMP_BASE_BOOT" >unpack.log 2>&1
  [[ -s ramdisk.cpio ]] || { echo "base boot image lacks a ramdisk" >&2; exit 1; }
  set +e
  "$GUAMP_MAGISKBOOT" cpio ramdisk.cpio test >/dev/null 2>&1
  cpio_status=$?
  set -e
  [[ $cpio_status -eq 1 ]] || { echo "base boot ramdisk must be Magisk-patched (test status $cpio_status)" >&2; exit 1; }
  if [[ -n $GUAMP_BASE_DTB ]]; then
    [[ -s $GUAMP_BASE_DTB ]] || { echo "supplied base DTB is missing or empty" >&2; exit 1; }
    cp "$GUAMP_BASE_DTB" dtb
  fi
  [[ -s dtb ]] || { echo "base boot image lacks DTB" >&2; exit 1; }
  if [[ -n $GUAMP_VINTF_MATRIX ]]; then
    [[ -s $GUAMP_VINTF_MATRIX ]] || { echo "supplied VINTF matrix is missing or empty" >&2; exit 1; }
    cp "$GUAMP_VINTF_MATRIX" compatibility_matrix.4.xml
  else
    "$GUAMP_MAGISKBOOT" cpio ramdisk.cpio 'extract overlay.d/system/etc/vintf/compatibility_matrix.4.xml compatibility_matrix.4.xml'
  fi
  [[ -s compatibility_matrix.4.xml ]] || { echo "base boot ramdisk lacks the Guampy VINTF matrix" >&2; exit 1; }
  install -m 0644 dtb "$GUAMP_BOOT_INPUTS_OUT/base.dtb"
  install -m 0644 compatibility_matrix.4.xml "$GUAMP_BOOT_INPUTS_OUT/compatibility_matrix.4.xml"
)
(
  cd "$GUAMP_BOOT_INPUTS_OUT"
  sha256sum base.dtb compatibility_matrix.4.xml > SHA256SUMS
)
chmod 0600 "$GUAMP_BOOT_INPUTS_OUT/SHA256SUMS"
echo "Extracted DTB and VINTF build inputs from the supplied base boot image. No device was accessed."
