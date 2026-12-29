# Source and toolchain difference audit

This audit compares the preserved original worktrees with the public patches
at their pinned upstream revisions. It does not include generated binaries,
kernel images, module files, device state, or signing secrets.

## Runtime source trees

| Tree | Original-worktree differences | Public representation | Classification |
|---|---|---|---|
| Moby `4c9b3b011ae4c30145a7b344c870bdda01b454e2` | Nine modified tracked files; no untracked source files. A clean clone plus the public patch had no source-tree differences from the preserved patched worktree. | `runtime/docker/patches/0001-android-runtime-compat.patch` | Functional changes are represented. No missing runtime patch found. |
| containerd `bcc810d6b9066471b0b6fa75f557a15a1cbf31bb` | Five modified tracked files and one untracked source file, `vendor/github.com/containerd/cgroups/v3/cgroup1/guamp_hybrid.go`. | `runtime/containerd/patches/0001-android-runtime-compat.patch` includes all six files. Clean patched comparison matched. | Functional changes are represented. The untracked Go file was necessary source, not generated output. |
| runc `6c52b3fc541fb26fe8c374d5f58112a0a5dbda66` | The preserved source worktree has one modified file, `libcontainer/nsenter/nsexec.c`, containing `GUAMP_TRACE` diagnostics and `/proc/self/pagemap` instrumentation. | The public runc patch does not contain that instrumentation. It contains the four Android compatibility changes in cpuset handling, hybrid cgroup path selection, cgroup mount filtering, and disk-backed DMZ fallback. A preserved local binary hash-matched the installed device runc (`9f96b930…c78a`) and contains those four changes, but not `GUAMP_TRACE`. | `nsexec.c` is an experiment discarded from the functional binary. The four public changes are functional and represented. Do not copy the diagnostic experiment into the release patch. |

The public patches were applied to fresh clones at each recorded commit and
all three runtime components compiled in the first clean build. The original
Moby and containerd worktrees contain no additional untracked runtime source.
Untracked `.o`, `.ko`, `.cmd`, `Module.symvers`, and `modules.order` files in
kernel/vendor trees are build products, classified as generated artifacts.

## Magisk and kernel source

| Tree | Difference | Classification and result |
|---|---|---|
| Magisk v30.6 `ccb264f33aa245aba26a9b2508a54c40041eb46e` | Three tracked changes: retain replacement vendor module/VINTF mounts, mount overlay before the SELinux worker forks, and restore explicit SELinux types for vendor modules and the VINTF matrix. | All three are exactly represented by `deploy/magisk/patches/0001-guamp-magisk-boot-compat.patch`; reverse-apply check passed. Necessary functional changes recovered. |
| Motorola kernel `e033be89f350fffc8e3d8fe1f18030c97cbf46a0` | One tracked source modification, `fs/nfs/read.c`. | Represented by `kernel/patches/0001-nfs-readpage-callback-type.patch`. Necessary functional change. |
| Motorola camera/display/video techpacks | Three separate nested Git repositories under `source/techpack/{camera,display,video}` were hidden by the kernel root `.gitignore`; their worktrees are clean at commits `1a102bb84d559881cbb182ee2aed4ac1267ba8b0`, `546e69c54aeaf1306ab5c307084d6b345b648c87`, and `45075fe28891953b493eeea4eacc6200bb6ff026`. They are not tracked by the kernel repository and were omitted from the first clean build. | All three upstreams are now pinned in `manifests/versions.tsv`; the source fetcher obtains them and `prepare-kernel-source.sh` validates and links them into the kernel tree. Necessary functional source: read-only `/proc/modules` showed `cci_intf` loaded, and the v5 kernel exports camera symbols it consumes. Their Bengal Makefiles set additional build-time variables. |
| Final kernel config | Compared with the sanitized public config, the observed output config has `CONFIG_SPECULATIVE_PAGE_FAULT=y`; the other functional option values matched. The output also contains an absolute signing-key path and an external trusted-certificate path. | The public config now retains the observed page-fault option. Developer paths were not copied. Signing input is supplied outside the public tree. |
| Kernel output versus clean output | The original v5 output contains techpack objects in `vmlinux` and exports such as `cam_smmu_map_user_iova` and `cam_cpas_register_client`, while the first clean build without techpack inputs omitted them. | The complete clean build includes all pinned techpacks. Its `Module.symvers` SHA-256 exactly matches v5 (`638c4979...0b1b`), and the sorted `System.map` symbol-name sets are identical. `size` totals are identical; `vmlinux` `.text` and `.rodata` differ by 256 bytes in opposite directions. `Image` hashes still differ (`a0c4c57d...16df` v5 versus `5f035dfd...794` clean), and the section delta is not attributed yet. The old `.o` files are generated artifacts; the techpack source and exports are functional requirements. |

The original runc diagnostic worktree, all compiler outputs, intermediate
boot images, APKs, and certificates remain private. The fact that an artifact
exists does not make it a source input suitable for public distribution.

## Go toolchain delta

The two local Go 1.22.11 installations have identical `bin/go` and host tool
hashes. A recursive source comparison, excluding generated `pkg` files,
found one difference: `src/net/dnsclient_unix.go`. The runtime toolchain changes
the resolver file from `/etc/resolv.conf` to
`/data/adb/homeserver/config/resolv.conf` in initialization and reload paths.
The final Moby build log names the `go-guamp` toolchain, and the installed
runtime behavior depends on this path. This is a functional toolchain patch,
now represented by `toolchains/go/patches/0001-guamp-resolver-path.patch` and
`scripts/build-runtime-go-toolchain.sh`.

The stock and modified Go compiler executables are the same; the source patch
is what changes the Go `net` package included in built runtime binaries.
Using stock Go is rejected by the runtime build script, which checks both the
toolchain source and the resolver string in each output binary.

## Generated and irrelevant files

The `output/docker-v5` kernel tree contains Kbuild `.cmd`, `.o`, `.a`, `vmlinux`,
`System.map`, `Module.symvers`, generated headers, and module staging copies.
These are generated evidence, not source patches. Vendor worktrees have
untracked Kbuild outputs but no tracked source changes. CRLF line endings in
the installed Magisk scripts are normalized to the public LF files; that is a
line-ending artifact, not a functional delta. No other irrelevant tracked
source delta was found in the audited runtime, kernel, or Magisk roots.

## Remaining provenance boundary

Docker CLI and Compose source commits were recovered from release tags. The
official Docker static ARM64 archive and Docker Compose ARM64 release asset
were downloaded and their hashes matched the binaries extracted from the
device; Compose also matched the preserved backup copy. Keep these as verified
release artifact inputs; no source compilation claim is made for either.
The boot-image repack command is now recovered and validated by
`scripts/repack-guamp-boot.sh`; the compatible base image and all firmware
remain user-supplied private inputs.
