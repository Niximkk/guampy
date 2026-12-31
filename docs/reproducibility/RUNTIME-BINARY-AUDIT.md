# Runtime binary audit

Read-only device extracts were inspected with `sha256sum`, `file`,
`readelf -l`, and `go version -m`. All six executables are ELF64 AArch64,
Linux, statically linked. These are the public, non-secret build facts:

| Binary | Device SHA-256 | Go/build metadata | Clean result |
|---|---|---|---|
| `dockerd` | `4cae46174c0a9895f35b8d734eb50bd329c8636bbca7af2a7e5415497d42e964` | Go 1.22.11; source `moby/moby` `4c9b3b011ae4c30145a7b344c870bdda01b454e2`; tags `netgo,osusergo,static_build,exclude_graphdriver_btrfs,exclude_graphdriver_devicemapper,exclude_graphdriver_zfs`; CGO off; trimpath; `vcs.modified=true`; Guamp resolver path | Two clean builds match the device hash exactly. |
| `containerd` | `77f4a32991d4bcf0afd98a95c4b457e0029e3e775f29411d71f1dde20f4f492b` | Go 1.22.11; source `containerd/containerd` `bcc810d6b9066471b0b6fa75f557a15a1cbf31bb`; tags `no_btrfs,no_devmapper`; CGO off; trimpath; Guamp resolver; embedded version `1.7.25-guamp.2` | Two clean builds repeat hash `eeb7554aaaf5be16a63ebc665dcf2aa173b4b00cb2bb538d394f5014f627eb7a`. Source revision, version, tags, resolver, and architecture match; byte delta remains unexplained. |
| `containerd-shim-runc-v2` | `6936be3d845e090919e2214277f576ec8180663ebbdba5a7d4e0fe6946d2c0c3` | Same Go/source/tags/CGO/resolver as containerd; static external link | Two clean builds repeat hash `3a58d9f9f4e95e22e4c6c49e83bb09a250d801db96574b45d626f5a6e2a8a3ff`; byte delta remains unexplained. |
| `runc-guamp` | `9f96b930ab1f62fcdbaa0cd77ce8474f4cf977b7efbcdc70ea60959b9cc5c78a` | Go 1.22.11; source `opencontainers/runc` `6c52b3fc541fb26fe8c374d5f58112a0a5dbda66`; tags `seccomp,netgo,osusergo`; CGO on; static link; ARM64 musl cross compiler | Two clean builds repeat hash `5476766c2ceae7029704df9523b086d901df4e27714731bd157ada60358f280c`. Public functional patch is represented; exact compiler/link environment delta remains unknown. |
| Docker CLI | `3e2d3307e386e59268ab1b17c195f5f224b7c616f06c553d22c0d10f90e5e618` | Go 1.22.11; source commit `9f9e4058019a37304dc6572ffcbb409d529b59d8`; PIE; tags `osusergo,pkcs11`; CGO on; static extld; version 27.5.1 | Official Docker static ARM64 archive and extracted CLI both hash-match the device; `scripts/fetch-docker-cli.sh` reproduces it. |
| Docker Compose | `0c4591cf3b1ed039adcd803dbbeddf757375fc08c11245b0154135f838495a2f` | Go 1.22.10; source commit `ef1931c8de74c96a01f5b9541f893ba6ed0d7a19`; tag `e2e`; CGO off; trimpath; ARM64 | Official Compose ARM64 release asset, read-only device extract, and preserved backup are identical; `scripts/fetch-docker-compose.sh` reproduces it. |

Containerd's resolved module graph and runc's vendored dependencies are pinned
by their source commits. Runc also requires the observed static libseccomp
2.5.6 build and Zig 0.13.0 ARM64-musl wrapper. The original Zig archive hash
was not saved; current bootstrap verifies the official release archive by the
SHA-256 published in Zig's download index. Docker CLI and Compose use checksum-verified official release
artifacts, so this project does not claim those two were rebuilt from source.

No source change is considered missing merely because the containerd, shim,
or runc device hash differs. The observed Go metadata, flags, tags, versions,
ELF properties, preserved binaries, patches, and clean output hashes are the
evidence used to bound those differences. A full dependency listing remains
recoverable by extracting the binaries and running `go version -m`.

## Alpha.3 clean-room rebuild update

The table above preserves the first-stage comparison with device binaries. A
later alpha.3 clean-room run rebuilt the patched Go toolchain, Moby, containerd,
shim, runc, and `guamp-netd` from fresh pinned source trees. The resulting
hashes are `dockerd`
`3a1f595c8f14a154c7f7d76d1086b5eb4beb4a4fda67edc98287ad3c4819e834`,
`containerd` `eeb7554aaaf5be16a63ebc665dcf2aa173b4b00cb2bb538d394f5014f627eb7a`,
shim `3a58d9f9f4e95e22e4c6c49e83bb09a250d801db96574b45d626f5a6e2a8a3ff`,
`runc-guamp` `9b67b217c7e9512833c3a44614b56d3ec91619348df71bbbb40cfcf555c05a0b`,
and `guamp-netd`
`59861a43fa750ee36dc9f1fa2cfa39cd102049b730bea0835ad28a86b0bfc372`.
The Moby build used an explicit build-time metadata value; this is not evidence
of a functional change. See `HOST-VALIDATION.json` for complete artifact hashes
and toolchain provenance. No fresh binary was installed or tested on hardware.
