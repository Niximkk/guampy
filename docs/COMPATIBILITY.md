# Compatibility and source requirements

## Validated device profile

The current reference device is a Motorola Moto G9 Play (`guamp`), ARM64,
Android 11, with kernel release `4.19.157-perf+`. This is not a general
Android compatibility claim. Root, a compatible kernel, matching vendor
modules, SELinux policy, cgroup layout, firmware, and boot integration are
device-specific prerequisites.

## Recovered module set

The public build scripts reproduce the observed set: 21 Motorola modules, 29
Qualcomm audio modules, and one Qualcomm WLAN module. Source revisions and
module build order are pinned in `manifests/versions.tsv`; Kbuild's generated
`Module.symvers` dependencies are passed in the recovered sequence. Follow the
complete environment and command order in the root `BUILDING.md`.

All 51 modules compiled and were signed with a matching clean kernel build
key during local validation. Their signature algorithm and kernel `vermagic`
were checked. They were not loaded on the device because this stage did not
install or boot the newly built kernel. This validates compilation and module
metadata, not every firmware/device integration path.

## Firmware and licensing boundary

Motorola and Qualcomm source licensing and redistribution terms vary by tree
and file. The repository pins upstream sources and contains patches, not full
vendor trees or firmware. Obtain source from authorized upstream locations,
review each applicable license and notice, and do not publish proprietary
firmware, private trust certificates, or device images. See `NOTICE`,
`docs/UPSTREAM.md`, and `docs/reproducibility/BLOCKERS.md`.
