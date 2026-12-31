# Compatibility and source requirements

## Validated device profile

The current reference device is a Motorola Moto G9 Play (`guamp`), ARM64,
Android 11, with kernel release `4.19.157-perf+`. This is not a general
Android compatibility claim. Root, a compatible kernel, matching vendor
modules, SELinux policy, cgroup layout, firmware, and boot integration are
device-specific prerequisites.

The machine-readable form is
[`devices/motorola/guamp/profile.json`](../devices/motorola/guamp/profile.json).
Use `scripts/guampy doctor --json` for host-only output or provide `--adb PATH`
to query one authorized device read-only. The report classifies observed
fields as supported, unsupported, or unknown; serials are omitted unless
`--include-serial` is explicitly supplied. Unknown boot slot, module
signature, or boot-image metadata block a device-specific installation
decision, not imply support. The read-only cgroup diagnostic compares visible
hybrid cgroup v1 mount options with cgroup v2 controller availability. It
reports unknown when the kernel does not expose enough data and does not prove
that a future service cgroup can be delegated or configured successfully.

## Recovered module set

The public build scripts reproduce the observed set: 21 Motorola modules, 29
Qualcomm audio modules, and one Qualcomm WLAN module. Source revisions and
module build order are pinned in `manifests/versions.tsv`; Kbuild's generated
`Module.symvers` dependencies are passed in the recovered sequence. Follow the
complete environment and command order in the root `BUILDING.md`.

All 51 modules compiled and were signed with a matching clean kernel build
key during local validation. Their signature algorithm and kernel `vermagic`
were checked. They were not loaded on the device; the newly built kernel was
not installed or booted. This validates compilation and module metadata, not
every firmware/device integration path.

## Firmware and licensing boundary

Motorola and Qualcomm source licensing and redistribution terms vary by tree
and file. The repository pins upstream sources and contains patches, not full
vendor trees or firmware. Obtain source from authorized upstream locations,
review each applicable license and notice, and do not publish proprietary
firmware, private trust certificates, or device images. See `NOTICE`,
`docs/UPSTREAM.md`, and `docs/reproducibility/BLOCKERS.md`.
