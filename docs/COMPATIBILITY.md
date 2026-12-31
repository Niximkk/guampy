# Compatibility and source requirements

## Validated device profile

The upstream support scope is one Motorola Moto G9 Play (`guamp`) profile,
ARM64, Android 11, with kernel release `4.19.157-perf+`. This is not a general
Android compatibility claim. Root, a compatible kernel, matching vendor
modules, SELinux policy, cgroup layout, exact firmware, and boot integration
are device-specific prerequisites.

The alpha.3 profile contains a firmware-family string whose original OEM
package, digest, and source reference were not retained. Read-only properties
collected from the reference device did not match that family. A review of
available local history did not establish whether the profile was recorded
incorrectly or the device uses another firmware revision. Readable Magisk
`system.prop` files and captured startup scripts showed no targeted build
identity override; this does not exclude every possible property override.
The exact private firmware input provenance also remains unverified. The
profile marks provenance unresolved and alpha.4 real deployment plans fail
closed. Do not edit the expected value to make checks pass.

The machine-readable form is
[`devices/motorola/guamp/profile.json`](../devices/motorola/guamp/profile.json).
Use `scripts/guampy doctor --json` for host-only output or the alpha.4
`scripts/guampy deploy inspect-device` command for a sanitized, read-only SSH
or ADB inventory. The report classifies observed fields as verified,
incompatible, unknown, or unavailable; serials and network addresses are not
collected. Unknown boot slot, module signature, firmware provenance, or
boot-image metadata block a device-specific installation decision, not imply
support. The read-only cgroup diagnostic checks `/proc/cgroups` enabled flags
for required v1 controllers, then inspects the running Docker daemon's cgroup
path, namespace-visible mount table, cgroup v2 available controllers, and
`cgroup.subtree_control` delegation at that path. Missing process-path or
delegation evidence remains unknown. A verified snapshot is still not proof
that a future service cgroup can be created or configured successfully.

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

## Boot image capacity evidence

The sanitized read-only reference inventory recorded `boot_a` and `boot_b` at
96 MiB (100,663,296 bytes). The alpha.3 repack output is a structurally valid
Android boot header v2 image of 118,956,032 bytes, which exceeds that observed
capacity by 18,292,736 bytes. The profile labels this as a historical
observation; the firmware relationship remains unresolved. Do not flash the
historical image to the observed partition. A successful host build or repack
does not establish partition fit, firmware compatibility, AVB validity, or
bootability. Fresh target inventory and exact firmware provenance remain
required.

The recovered repack contains a gzip-compressed ramdisk. Its raw cpio is
368,685,740 bytes and the embedded ramdisk is 101,336,087 bytes. Most of the
raw payload is signed modules; the WLAN module alone is about 319.6 MB and
contains roughly 308.9 MB of DWARF/debug sections. The build now strips only
debug sections from a deployment copy before signing. It does not strip an
already signed module. This size optimization has been exercised on disposable
copies but has not been followed by a complete build or hardware validation.

The public profile records capacity evidence as historical, not as proof that
the current or future firmware uses the same partition layout.

## Firmware and licensing boundary

Motorola and Qualcomm source licensing and redistribution terms vary by tree
and file. The repository pins upstream sources and contains patches, not full
vendor trees or firmware. Obtain source from authorized upstream locations,
review each applicable license and notice, and do not publish proprietary
firmware, private trust certificates, or device images. See `NOTICE`,
`docs/UPSTREAM.md`, and `docs/reproducibility/BLOCKERS.md`.
