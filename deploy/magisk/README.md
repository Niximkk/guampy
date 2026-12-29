# Magisk integration

The original device supervisors are preserved under `networking/guamp-netd/deploy/magisk/service.d/`. They target the first `guamp` profile and must be reviewed and adapted before use on another device. No Magisk APK, boot image, runtime state, host keys, or device backup is included.

The installed kernel-module overlay is carried in the patched boot ramdisk at
`overlay.d/vendor/lib/modules/`; the matching
`overlay.d/system/etc/vintf/compatibility_matrix.4.xml` is also preserved.
Magisk mounts these files over the vendor paths. Build this payload with
`scripts/build-magisk-ramdisk-overlay.sh`, then repack it with
`scripts/repack-guamp-boot.sh`. The matching boot base and VINTF matrix are
private firmware inputs and must be supplied by the device owner. No script in
this repository flashes or installs a device.
