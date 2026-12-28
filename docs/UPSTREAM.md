# Upstream source pins

The patches in this repository were exported from the local worktrees below. The commits are immutable identifiers; use these exact revisions before applying a patch. Upstream source trees are dependencies and are intentionally not vendored here.

| Component | Upstream | Revision | Tag / branch at export |
|---|---|---|---|
| Linux kernel | `MotorolaMobilityLLC/kernel-msm` | `e033be89f350fffc8e3d8fe1f18030c97cbf46a0` | `MMI-RPX31.Q2-58-17-7-5` |
| Moby / Docker Engine | `moby/moby` | `4c9b3b011ae4c30145a7b344c870bdda01b454e2` | `v27.5.1` |
| containerd | `containerd/containerd` | `bcc810d6b9066471b0b6fa75f557a15a1cbf31bb` | `v1.7.25` |
| runc | `opencontainers/runc` | `6c52b3fc541fb26fe8c374d5f58112a0a5dbda66` | `v1.2.4` |
| libseccomp (build dependency) | `seccomp/libseccomp` | `292a4aa` | `v2.5.6` |
| Dropbear (SSH) | upstream release archive | `2026.95` | release archive SHA-256 `931b8ed5e8f5493951af656bf0e52164e7cc49a073f8942fabb580472680ad36` |
| Magisk (device integration) | `topjohnwu/Magisk` | `ccb264f` | `v30.6` |

Moby, containerd, runc, and kernel patches under `runtime/` and `kernel/` were generated from uncommitted source changes in those exact worktrees. Patch application is not asserted here; run `git apply --check` against the pinned sources before building. The `runc-guamp` name was a local worktree/branch label for runc changes, not a distinct upstream repository.

The Go network daemon is original project source, module path `guamp-netd`, and does not import third-party Go modules. Runtime patch dependencies are declared in the respective upstream `go.mod`/vendor trees. This repository does not contain those full upstream trees.

## Toolchains observed

- Kernel source is a Motorola Qualcomm Android kernel tree at the commit above. The source workspace contained an Android NDK r21e and Clang archive `clang-r383902b.tar.gz` (SHA-256 `43d1dde81fae7daeb47ebab0fd042ec992a202009f7369b3ce761ed3089c87ce`).
- Dropbear script targets Android API 30 / ARM64 using NDK r21e. The NDK archive in the source workspace had SHA-256 `ad7ce5467e18d40050dc51b8e7affc3e635c85bd8c59be62de32352328ed467e`.
- Go 1.22.11 Linux amd64 archive observed in the source workspace had SHA-256 `0fc88d966d33896384fbde56e9a8d80a305dc17a9f48f1832e061724b1719991`.

These checksums record observed local inputs; the archives themselves are excluded. Obtain toolchains from their official distributors and verify checksums independently before use. The kernel build's full environment, vendor source availability, and module signing inputs are not fully reconstructible from this repository alone.
