# Functional implementation and reproducibility inventory

The installed implementation remains the functional reference. This document
records source/config evidence recovered in the second reproducibility stage.
Personal subnets, device credentials, keys, firmware, volumes and Tailscale
state are intentionally absent.

## Runtime and deployment

| Component | Recovered evidence and status |
|---|---|
| Moby, containerd, runc | Pinned source trees and public patches were compared. Moby's nine tracked modifications and containerd's five tracked plus one untracked source file are represented. Two clean builds repeat the same output hashes: dockerd `4cae46174c0a9895f35b8d734eb50bd329c8636bbca7af2a7e5415497d42e964` (exact device match), containerd `eeb7554aaaf5be16a63ebc665dcf2aa173b4b00cb2bb538d394f5014f627eb7a`, shim `3a58d9f9f4e95e22e4c6c49e83bb09a250d801db96574b45d626f5a6e2a8a3ff`, runc `5476766c2ceae7029704df9523b086d901df4e27714731bd157ada60358f280c`. Containerd/shim match observed metadata, and runc's four functional patches are represented; the remaining device hash differences have no identified functional source delta. The original runc worktree's extra `nsexec.c` pagemap/debug trace is discarded. See `SOURCE-DIFF-AUDIT.md`. |
| Runtime Go | Two local Go 1.22.11 toolchains have matching compiler/tool hashes and differ in one source file, `net/dnsclient_unix.go`, which selects the Android Guampy resolver path. The patch and checksum-verifying build script are public. A fresh toolchain was compiled from the patched source; two clean runtime builds produced identical hashes. |
| Active containerd config | Recovered read-only from the device. SHA-256 `78341ec48755eef26b13087b56535e9890ebc848a42f69653204f4594ea81ca3`. The public `deploy/lab/containerd.toml.example` matches the active config after normalizing CRLF to LF. |
| Active guamp-netd config | Recovered read-only. The generic manual template `config.manual.example.json` represents the mode and explicit Android loopback host service while using the documentation-only subnet `192.0.2.0/24`; it contains no installation subnet. The normal example remains automatic. |
| Dockerd arguments | Read-only `/proc` evidence recorded the active data/run roots, containerd socket, `overlay2`, `cgroupfs`, `/guamp-lab`, `docker0`, iptables/NAT options, and `runc-guamp` as default runtime. The persistent supervisor constructs those arguments dynamically. |
| Startup, cgroups, namespaces, permissions | Device copies of `start-runtime.sh`, `setup-cgroups.sh`, `guamp-android-inet-groups.sh`, `guamp-lab.sh`, and `guamp-ssh.sh` match the repository after CRLF normalization. Hashes of the extracted copies and direct file comparisons are recorded in the private extraction notes; only sanitized, public templates are committed. |
| Dropbear | The active command is built by `guamp-ssh.sh`; WLAN and loopback binds are derived at runtime, and tailnet publication forwards to Android loopback. No private host key or password data is included. |
| Docker CLI | Device reports Docker CLI 27.5.1, GitCommit `9f9e405`; tag resolves to full source commit `9f9e4058019a37304dc6572ffcbb409d529b59d8`. The local Docker static archive matches the official aarch64 release URL/hash, and its extracted `docker` binary SHA-256 `3e2d3307e386e59268ab1b17c195f5f224b7c616f06c553d22c0d10f90e5e618` matches the device. A checksum-verified fetch script now reproduces it without compiling. |
| Compose CLI | Device reports Compose v2.32.4, Go 1.22.10, Docker CLI dependency v27.4.0; source tag resolves to `ef1931c8de74c96a01f5b9541f893ba6ed0d7a19`. Official Linux aarch64 release asset, device extraction, and preserved backup all hash to `0c4591cf3b1ed039adcd803dbbeddf757375fc08c11245b0154135f838495a2f`. A checksum-verified fetch script now reproduces it. |
| Magisk | The three device behavior changes in v30.6 are represented by the public patch. Recursive clean acquisition, patch, and native build scripts are present; ARM64 Magisk, magiskinit, magiskboot, and magiskpolicy targets compiled in the alpha.3 clean-room run using checksum-verified ONDK r29.3. The original download event was not recovered; the replacement official asset digest is recorded in `HOST-VALIDATION.json`. |
| SELinux and boot | The functional device was observed with SELinux Enforcing and persistent automatic service recovery after reboot. The user unlocked the device to enable ADB, so pre-unlock startup is not proven. The recovered build investigation did not reboot, flash, or write to the device. |

## Kernel, vendor modules, and boot inputs

| Component | Recovered evidence and status |
|---|---|
| Motorola kernel | Source commit `e033be89f350fffc8e3d8fe1f18030c97cbf46a0`; one tracked `fs/nfs/read.c` change is represented by the public patch. Device runs Linux `4.19.157-perf+`. |
| Kernel config | `output/docker-v5/.config` differs from the public config in three lines: `CONFIG_SPECULATIVE_PAGE_FAULT=y` (now recovered), an absolute private build key path, and an absolute external trusted-certificate path. The latter two are represented with generic build-time inputs; no private key or certificate is copied. Techpack Makefiles set additional Bengal options while Kbuild runs. |
| Kernel toolchain | Build logs and `.cmd` files prove Android Clang 11.0.2 (`clang-r383902b`, revision `b397f81060ce6d701042b782172ed13bee898b79`), Android NDK r21e / 21.4.7075529 for the linker, `ARCH=arm64`, `LLVM=1`, `CC=clang`, host GCC/G++, ARM64/compat cross prefixes, `PYTHON=python3`, and `LOCALVERSION=+`. Exact host GCC/binutils package versions are not captured. |
| Kernel output | Preserved v5 `Image` SHA-256 `a0c4c57d68a5fb4505ee564a183ed100f8b9c5a835d4df27e4386735bbde16df`; `Module.symvers` SHA-256 `638c4979ca4fc564fa8ef08422a24ba23197b0f79e887a032f914088b9df0b1b`. The first clean build omitted required nested techpacks and is invalid as a functional comparison (`Image` `2ce2bd809e2831ce0118a56c3ce21853d5f8da2fda77985c3339275da5037516`, `Module.symvers` `24462e6c16f9eba47f701d426db0d5d0e07ecb923cb1db615928edd87d5c96ff`). The complete clean build with all pinned techpacks has exactly the v5 `Module.symvers` hash and identical `System.map` symbol names. ELF `.text` lengths and overall `size` match; `.rodata` differs by 256 bytes, and embedded `kernel_config_data` by one byte. The embedded build timestamp, generated signer certificate, and DWARF source paths differ. Exact byte accounting for `.rodata` remains a provenance detail; export CRCs and symbol names match and no functional source delta is evidenced. `scripts/build-kernel.sh` now builds `Image`, DTBs, and in-tree modules so it produces the same export manifest. |
| Vendor source revisions | Motorola modules `ae8541f625f0bde0293c7130366f4f805954a4e0`; Qualcomm qcacld `582d820cb1eff19e80ff14601b07bdb7682b1d27`, WLAN fw-api `b1609c6815b485f74c96666c0d29113e556f9c77`, WLAN common `20defe18a320d528b1c3dfe820e2526be80cde0a`, audio-kernel `c4745e4e63c744de5f75aa258cb580cb651af8c1`. Required techpacks are camera `1a102bb84d559881cbb182ee2aed4ac1267ba8b0`, display `546e69c54aeaf1306ab5c307084d6b345b648c87`, and video `45075fe28891953b493eeea4eacc6200bb6ff026`. These are separate nested Git roots ignored by the kernel's root `.gitignore`, not generated outputs. |
| External modules | Clean validation compiled all 21 Motorola, 29 Qualcomm audio, and one WLAN module against the complete kernel output, preserving the recovered Motorola `Module.symvers` dependency order. All 51 were signed with the fresh matching kernel key; each reports kernel release `4.19.157-perf+` and `sha512`. The Magisk `overlay.d` ramdisk was assembled, and extraction checks matched all 51 modules and the private firmware VINTF input. A local boot image was repacked and its kernel, ramdisk, and DTB re-extracted byte-identically. No fresh module or image was installed or loaded on the device. |
| Module signer trust | The config has `CONFIG_MODULE_SIG_FORCE=y`, `CONFIG_MODULE_SIG_ALL=y`, SHA-512. Kernel build output shows Kbuild generates its own signer. The private backup PEM is a public certificate bundle (not a private key) whose fingerprint differs from the generated build signer; it is not Motorola firmware material to publish. A compatible build must receive any required vendor trust certificates from the operator. New modules must be signed with the new kernel's matching build key using that kernel tree's `scripts/sign-file`. |
| Magisk overlay and boot | Read-only boot ramdisk inspection recovered the installed `overlay.d/vendor/lib/modules/*.ko` and matching VINTF matrix layout; read-only mount data showed Magisk tmpfs mounts for each module. `scripts/build-magisk-ramdisk-overlay.sh` creates and extracts back each newly signed module and matrix for byte checks. A local test overlay containing all 51 fresh modules passed those checks using `magiskboot` built from the clean pinned Magisk checkout. The exact `magiskboot repack` procedure is validated: the private v5 input re-created the existing boot hash exactly; a local repack with the fresh kernel/ramdisk/DTB re-extracted those three components byte-identically. Base firmware, VINTF matrix, and DTBO/vbmeta deployment relationship remain private/operator inputs. |

## Earlier binary comparison

Two clean runtime builds using the recovered custom Go toolchain produced
identical hashes for all four outputs. `dockerd` matches the installed device
hash exactly. Containerd and shim match the recovered source revision, Go
version, tags, resolver, and embedded version/revision but not device hashes.
Runc source changes match the installed functional patch but its hash differs;
exact remaining build/link inputs remain unknown.

The installed ARM64 `guamp-netd` metadata reports Go 1.26.4, CGO disabled,
trimpath, and `vcs.modified=true`; its exact final source delta is still not
reconstructed from source history. The alpha.3 clean-room build compiled the
public source as ARM64, but does not establish byte equality with the device.
Current clean-room artifact hashes and results supersede earlier clean-build
hashes in `RUNTIME-BINARY-AUDIT.md` and are recorded in `HOST-VALIDATION.json`.

## Tests and boundaries

Device cold-boot recovery, runtime persistence, dynamic publications, volumes,
authentication persistence, and SELinux Enforcing were observed in the prior
authorized test. External peer access, real exit-node traffic, and subnet
routing on the intended WLAN remain pending. They do not block local source
and build reproduction.

The recovered build investigation did not modify or reboot the device, flash
it, or publish private-history sources. Keep firmware images, device
backups, generated artifacts, private keys, credentials and Tailscale state
outside the public repository.
