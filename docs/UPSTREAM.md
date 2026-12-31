# Upstream source pins

The patches in this repository were exported from the local worktrees below. The commits are immutable identifiers; use these exact revisions before applying a patch. Upstream source trees are dependencies and are intentionally not vendored here.

| Component | Upstream | Revision | Tag / branch at export |
|---|---|---|---|
| Linux kernel | `MotorolaMobilityLLC/kernel-msm` | `e033be89f350fffc8e3d8fe1f18030c97cbf46a0` | `MMI-RPX31.Q2-58-17-7-5` |
| Camera techpack | `MotorolaMobilityLLC/kernel-msm-techpack-camera` | `1a102bb84d559881cbb182ee2aed4ac1267ba8b0` | device vendor source |
| Display techpack | `MotorolaMobilityLLC/kernel-msm-techpack-display` | `546e69c54aeaf1306ab5c307084d6b345b648c87` | device vendor source |
| Video techpack | `MotorolaMobilityLLC/kernel-msm-techpack-video` | `45075fe28891953b493eeea4eacc6200bb6ff026` | device vendor source |
| Moby / Docker Engine | `moby/moby` | `4c9b3b011ae4c30145a7b344c870bdda01b454e2` | `v27.5.1` |
| Docker CLI | `docker/cli` | `9f9e4058019a37304dc6572ffcbb409d529b59d8` | `v27.5.1` |
| Docker Compose | `docker/compose` | `ef1931c8de74c96a01f5b9541f893ba6ed0d7a19` | `v2.32.4` |
| containerd | `containerd/containerd` | `bcc810d6b9066471b0b6fa75f557a15a1cbf31bb` | `v1.7.25` |
| runc | `opencontainers/runc` | `6c52b3fc541fb26fe8c374d5f58112a0a5dbda66` | `v1.2.4` |
| libseccomp (build dependency) | `seccomp/libseccomp` | `292a4aa` | `v2.5.6` |
| Dropbear (SSH) | upstream release archive | `2026.95` | release archive SHA-256 `931b8ed5e8f5493951af656bf0e52164e7cc49a073f8942fabb580472680ad36` |
| GNU Bash | `gnu.org/gnu/bash` | `5.3`, signed patches `bash53-001` through `bash53-020` | archive and patch SHA-256 values are in `networking/guamp-netd/deploy/ssh/patches/bash-5.3p20.sha256`; patch key fingerprint `7C0135FB088AAF6C66C650B9BB5869F064EA74AB` |
| GNU Readline | bundled with GNU Bash | `8.3` | bundled source is covered by the Bash archive and patch checksums above |
| bash-completion | `scop/bash-completion` | `2.16.0` | release archive, extracted core, compatibility layer, and `COPYING` hashes are pinned in `manifests/versions.tsv`; licensed GPL-2.0-or-later |
| Magisk (device integration) | `topjohnwu/Magisk` | `ccb264f33aa245aba26a9b2508a54c40041eb46e` | `v30.6` |

Moby, containerd, runc, kernel, and Magisk patches were exported from uncommitted source changes in those exact worktrees. Run `git apply --check` against pinned clean sources before building; `scripts/verify-pins.sh` covers Moby/containerd/runc after checking their revisions. The `runc-guamp` name was a local worktree/branch label for runc changes, not a distinct upstream repository.

The Go network daemon is original project source, module path `guamp-netd`, and does not import third-party Go modules. Runtime patch dependencies are declared in the respective upstream `go.mod`/vendor trees. This repository does not contain those full upstream trees.

## SSH completion licensing

The staged bash-completion core and compatibility file are extracted from the
GPL-2.0-or-later upstream release. The staging tree includes that release's
`COPYING` notice at `data/adb/homeserver/ssh/share/licenses/`.
The Docker CLI completion script comes from the pinned Docker CLI source and
is covered by that repository's Apache-2.0 `LICENSE`. These are shell scripts;
the integration adds no Android binary dependency.

## Toolchains observed

- Kernel source is a Motorola Qualcomm Android kernel tree at the commit above. The original workspace contained Android NDK r21e and a Clang r383902b archive with SHA-256 `43d1dde81fae7daeb47ebab0fd042ec992a202009f7369b3ce761ed3089c87ce`; the original URL was not recovered. Bootstrap uses the official AOSP Gitiles archive at immutable commit `0e9e7035bf8ad42437c6156e5950eab13655b26c`. Gitiles produced two different archive-wrapper hashes for the same extracted files, so the bootstrap verifies a deterministic extracted-tree digest and compiler version. The source tree matches the workspace toolchain except `bin/remote_toolchain_inputs`, a metadata list.
- Dropbear script targets Android API 30 / ARM64 using NDK r21e. The NDK archive in the source workspace had SHA-256 `ad7ce5467e18d40050dc51b8e7affc3e635c85bd8c59be62de32352328ed467e`.
- Bash targets Android API 30 / ARM64 with the same NDK r21e compiler convention. Its GNU Readline 8.3 copy is built into Bash; no separate readline runtime library is required.
- Go 1.22.11 Linux amd64 archive observed in the source workspace had SHA-256 `0fc88d966d33896384fbde56e9a8d80a305dc17a9f48f1832e061724b1719991`.
- The installed `guamp-netd` build metadata reports Go 1.26.4. Its official Linux amd64 archive SHA-256 is recorded in `docs/reproducibility/CHECKSUMS.sha256`; this is a separate toolchain from the one observed for Moby, containerd, and runc.
- The runc static cross-compiler wrapper called Zig 0.13.0 and targeted `aarch64-linux-musl`. The original workspace archive digest was not preserved. The current bootstrap pins the official Linux x86_64 archive SHA-256 from Zig's release index; this verifies the named upstream archive and does not claim historical byte identity. Set `GUAMP_RUNC_CC` explicitly and record the compiler in build provenance.

Historical archive evidence is distinguished from checksums established from
official upstream release metadata. The archives themselves are excluded.
`scripts/guampy bootstrap --download` performs those pinned checks before
extraction. The full pinned component source set now builds on the documented
Ubuntu 22.04/WSL2 host. Exact historical system-package versions remain
unknown, and device-matched firmware, VINTF, and OEM trust inputs stay private
operator inputs for any deployment.


## Additional vendor inputs

The local source workspace contained Motorola kernel modules at `ae8541f625f0bde0293c7130366f4f805954a4e0` and Qualcomm WLAN/audio trees at the revisions in `manifests/versions.tsv`. These component pins do not constitute a complete Android source manifest: the aggregate tree revision and exact acquisition URLs were not recorded. Review each component's license and official source availability before obtaining or redistributing it.

## Source and archive locations

These are the repositories configured in the inspected source worktrees or the project's established official distribution sites. Check out the immutable commits above, not default branches.

| Input | Location |
|---|---|
| Motorola kernel | [MotorolaMobilityLLC/kernel-msm](https://github.com/MotorolaMobilityLLC/kernel-msm) |
| Docker CLI | [docker/cli](https://github.com/docker/cli) |
| Docker Compose | [docker/compose](https://github.com/docker/compose) |
| Motorola camera techpack | [MotorolaMobilityLLC/kernel-msm-techpack-camera](https://github.com/MotorolaMobilityLLC/kernel-msm-techpack-camera) |
| Motorola display techpack | [MotorolaMobilityLLC/kernel-msm-techpack-display](https://github.com/MotorolaMobilityLLC/kernel-msm-techpack-display) |
| Motorola video techpack | [MotorolaMobilityLLC/kernel-msm-techpack-video](https://github.com/MotorolaMobilityLLC/kernel-msm-techpack-video) |
| Motorola kernel modules | [MotorolaMobilityLLC/motorola-kernel-modules](https://github.com/MotorolaMobilityLLC/motorola-kernel-modules) |
| Qualcomm WLAN driver | [MotorolaMobilityLLC/vendor-qcom-opensource-wlan-qcacld-3.0](https://github.com/MotorolaMobilityLLC/vendor-qcom-opensource-wlan-qcacld-3.0) |
| Qualcomm WLAN fw-api | [MotorolaMobilityLLC/vendor-qcom-opensource-wlan-fw-api](https://github.com/MotorolaMobilityLLC/vendor-qcom-opensource-wlan-fw-api) |
| Qualcomm WLAN common | [MotorolaMobilityLLC/vendor-qcom-opensource-wlan-qca-wifi-host-cmn](https://github.com/MotorolaMobilityLLC/vendor-qcom-opensource-wlan-qca-wifi-host-cmn) |
| Qualcomm audio kernel | [MotorolaMobilityLLC/vendor-qcom-opensource-audio-kernel](https://github.com/MotorolaMobilityLLC/vendor-qcom-opensource-audio-kernel) |
| Magisk | [topjohnwu/Magisk](https://github.com/topjohnwu/Magisk) |
| Android NDK downloads | [Android NDK r21e archive](https://dl.google.com/android/repository/android-ndk-r21e-linux-x86_64.zip) |
| Go | [Go 1.22.11 Linux amd64 archive](https://go.dev/dl/go1.22.11.linux-amd64.tar.gz) |
| Go for `guamp-netd` | [Go 1.26.4 Linux amd64 archive](https://go.dev/dl/go1.26.4.linux-amd64.tar.gz) |
| Dropbear | [Dropbear releases](https://matt.ucc.asn.au/dropbear/releases/) |
| GNU Bash and Readline | [GNU Bash releases and signed patches](https://ftp.gnu.org/gnu/bash/) |
| bash-completion | [bash-completion releases](https://github.com/scop/bash-completion/releases) |

The pinned Magisk `build.py` at `ccb264f33aa245aba26a9b2508a54c40041eb46e` constructs the ONDK r29.3 Linux URL. The GitHub release API reports its asset SHA-256 as `4e1a1ea10d675593621ae755a3fcc79f9a839fff0b24ef74870844fd5a025e7f`; bootstrap verifies that digest and `ONDK_VERSION`. The aggregate Android vendor manifest and firmware source remain unknown; the listed component repositories are independently pinned and must not be treated as a recovered aggregate manifest.
