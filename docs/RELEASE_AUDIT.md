# Release preparation audit

This directory is a sanitized source export prepared from the original workspace; that workspace was read only. The target device was not changed. The new repository does not import nested `.git` directories or original Git history, because the source worktrees include uncommitted edits and generated build artifacts. Upstream provenance is recorded by exact commit IDs in `UPSTREAM.md`; no commits have been invented in this export.

## Included

- Complete `guamp-netd` Go source and its tests, including local unpublished TCP/UDP and uplink changes.
- Magisk, SSH, cgroup, diagnostic, and deployment source scripts; Dropbear compatibility patches and build script.
- A captured ARM64 kernel config with local machine paths removed, plus the local NFS callback patch.
- Moby, containerd, and runc changes as patches against recorded upstream commits.
- Pi-hole and Tailscale Compose templates with secret placeholders.

## Excluded

- Kernel, Android vendor, Moby, containerd, runc, and toolchain source trees as full copies; upstream patches and revision pins are used instead.
- Toolchain archives, NDK, Go distributions, Magisk APK, compiled binaries, object files, modules, boot images, and build outputs.
- SSH binaries, host/private keys, password verifier data, Portainer/Tailscale state, container images, databases, volumes, logs, and Android backups.
- `.bak`, `.pre-*`, ZIP, Zone.Identifier, and generated files.
- Original Git metadata and history. The source contained uncommitted changes; this export does not represent those changes as an existing commit.

## Security scan

A content scan checked for private-key headers, common GitHub token forms, JWT-like strings, device-specific network address, absolute developer-machine paths, device backup names, and forbidden artifact extensions. No credential material or private key content was found in the staged files. File-name matches for `password.pbkdf2` refer only to code paths and ignore rules; no verifier file is present. Example addresses use documentation-safe or generic fixtures. The staged source has no Git history, so there is no historical commit database in this copy to scan.

Before any push, rerun a secret scanner against the actual Git index and all commits that will be pushed. Do not add files from the original workspace wholesale.

## Validation performed

- `go test -count=1 ./...` — passed for `networking/guamp-netd`.
- `go test -race -count=1 ./...` — passed for `networking/guamp-netd`.
- `go vet ./...` — passed for `networking/guamp-netd`.
- `build-guamp-netd.sh` — produced a statically linked Linux ARM64 binary; the binary was then removed from the source export.
- Shell `sh -n` checks, plus Bash syntax check for the Dropbear builder — passed.
- Kernel, Moby, containerd, and runc patches — `git apply --check` passed against their recorded commits.
- Compose YAML parsing and local documentation link checks passed. Docker Compose CLI validation was unavailable because Docker is not installed in this environment. Final staged diff checks and repository-size review passed for this export.

All tests ran in the current build environment; this is not a device integration test. The Go tests required an approved execution outside the default sandbox because they open local sockets.
