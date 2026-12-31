# Recovery and rollback notes

## What is verified

The historical reference installation used Magisk startup, persistent state
under `/data/adb/homeserver`, and a preserved ADB recovery path. Host-side
runtime staging and local boot-image repacking were validated. These facts do
not validate a generic partition-write or rollback command for another
firmware build.

No automated flashing or bootloader recovery is provided. Build scripts only
create host-side artifacts. The device tested by the original project was not
changed during this repository preparation. The boot repack sequence is now
verified locally by `scripts/repack-guamp-boot.sh`, but this does not establish
the correct partition, slot, vbmeta/DTBO handling, or a device recovery path.

Before any future manual device maintenance, the operator must independently identify the exact device variant, firmware fingerprint, boot slot behavior, current boot image and recovery path. Keep an original device-matched boot image and any required partition backups offline; do not add them to Git. Preserve the ability to restore the original boot image through the device's supported recovery/bootloader workflow. Confirm that a candidate kernel and all required modules match the exact ABI before installation.

A safe rollback plan requires a working recovery path and a copy of the exact
original image. The operator must keep the device-matched original boot image
and firmware backups offline. The local v5 boot image format and repack were
verified from a Magisk-patched base, but no generic restore/flash command is
provided because the target partition, slot, signing requirements, and
recovery procedure must be confirmed for each device. Do not install until
those facts are verified by the device owner.
