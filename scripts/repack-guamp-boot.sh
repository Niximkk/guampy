#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)

# Repack an already Magisk-patched boot image from verified build outputs.
# This script only creates a new local image; it never accesses a device.
: "${GUAMP_MAGISKBOOT:?Set GUAMP_MAGISKBOOT to the Magisk v30.6 magiskboot binary}"
: "${GUAMP_BASE_BOOT:?Set GUAMP_BASE_BOOT to the matching Magisk-patched boot image}"
: "${GUAMP_KERNEL_IMAGE:?Set GUAMP_KERNEL_IMAGE to the completed ARM64 Image}"
: "${GUAMP_RAMDISK_CPIO:?Set GUAMP_RAMDISK_CPIO to the prepared ramdisk.cpio}"
: "${GUAMP_DTB:?Set GUAMP_DTB to the matching DTB}"
: "${GUAMP_BOOT_OUT:?Set GUAMP_BOOT_OUT to a new output file path}"
: "${GUAMP_BOOT_PARTITION_CAPACITY_BYTES:?Set this from the qualified guamp profile; unknown capacity blocks the build}"
: "${GUAMP_BOOT_CAPACITY_EVIDENCE:?Set profile_declared, historically_observed, or freshly_observed}"

for input in "$GUAMP_MAGISKBOOT" "$GUAMP_BASE_BOOT" "$GUAMP_KERNEL_IMAGE" "$GUAMP_RAMDISK_CPIO" "$GUAMP_DTB"; do
  [[ -s $input ]] || { echo "missing or empty input: $input" >&2; exit 1; }
done
[[ ! -e $GUAMP_BOOT_OUT ]] || { echo "refusing to overwrite: $GUAMP_BOOT_OUT" >&2; exit 1; }

work=$(mktemp -d "${TMPDIR:-/tmp}/guamp-boot.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/base" "$work/result"

(
  cd "$work/base"
  "$GUAMP_MAGISKBOOT" unpack "$GUAMP_BASE_BOOT" >unpack.log 2>&1
)
# `test` returns 1 when the unpacked ramdisk is Magisk-patched, 0 for stock,
# and 2 for an unsupported cpio. Require the patched base explicitly.
set +e
(cd "$work/base" && "$GUAMP_MAGISKBOOT" cpio ramdisk.cpio test)
cpio_status=$?
set -e
[[ $cpio_status -eq 1 ]] || {
  echo "base boot ramdisk must be Magisk-patched (test status $cpio_status)" >&2
  exit 1
}
install -m 0644 "$GUAMP_KERNEL_IMAGE" "$work/base/kernel"
install -m 0644 "$GUAMP_RAMDISK_CPIO" "$work/base/ramdisk.cpio"
install -m 0644 "$GUAMP_DTB" "$work/base/dtb"
(
  cd "$work/base"
  "$GUAMP_MAGISKBOOT" repack "$GUAMP_BASE_BOOT" "$work/boot.img"
)
[[ -s $work/boot.img ]] || { echo "magiskboot did not create boot.img" >&2; exit 1; }
python3 "$SCRIPT_DIR/validate-android-boot.py" --image "$work/boot.img" \
  --capacity-bytes "$GUAMP_BOOT_PARTITION_CAPACITY_BYTES" \
  --capacity-evidence "$GUAMP_BOOT_CAPACITY_EVIDENCE"
(
  cd "$work/result"
  "$GUAMP_MAGISKBOOT" unpack "$work/boot.img" >unpack.log 2>&1
)
cmp -s "$GUAMP_KERNEL_IMAGE" "$work/result/kernel" || { echo "repacked kernel mismatch" >&2; exit 1; }
cmp -s "$GUAMP_RAMDISK_CPIO" "$work/result/ramdisk.cpio" || { echo "repacked ramdisk mismatch" >&2; exit 1; }
cmp -s "$GUAMP_DTB" "$work/result/dtb" || { echo "repacked DTB mismatch" >&2; exit 1; }
mkdir -p "$(dirname -- "$GUAMP_BOOT_OUT")"
install -m 0644 "$work/boot.img" "$GUAMP_BOOT_OUT"
sha256sum "$GUAMP_BOOT_OUT"
echo "Boot image repacked and its kernel, ramdisk, and DTB verified. No device was accessed."
