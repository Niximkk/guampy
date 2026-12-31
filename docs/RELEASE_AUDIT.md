# Release preparation audit

This is a source and documentation review. It is not an approval to publish
or install anything. No device command, reboot, flash, or remote Git operation
was performed during this review.

## Repository contents

The repository contains Guampy source, patches against pinned upstream trees,
scripts, sanitized configuration templates, examples, documentation, and
upstream notices. It does not include complete third-party source trees,
firmware, compiled runtime binaries, boot images, modules, private signing
keys, host keys, password verifiers, volumes, container databases, or
Tailscale state. Vendor firmware and private trust certificates remain
operator-supplied inputs.

The existing visual assets and project identity were left unchanged.

## Security and artifact review

The working tree, including tracked changes and non-ignored untracked files,
was reviewed for private-key blocks, common GitHub/cloud token forms,
Tailscale auth-key patterns, device serials, private tailnet peer addresses,
user-specific LAN subnets, backup paths, and large binary/firmware artifacts.
No matches or such artifacts were found. A dedicated `gitleaks` or
`trufflehog` executable was not available, so this is a pattern-based review,
not a substitute for a dedicated secret scanner. Before publication, scan the
exact commit set and Git index with the organization's chosen secret scanner.

Generic RFC documentation networks and synthetic test addresses may appear in
examples and tests. Do not replace them with installation-specific values.

## Licensing and provenance

The root Apache-2.0 license, GPL license texts for applicable kernel/Magisk
patches, `NOTICE`, upstream revision table, and vendor-source restrictions are
present. Patch files retain upstream context and are not relicensed by the
repository. The notice is a provenance summary; file-level upstream licenses
still govern source or binary redistribution. No full vendor source or
proprietary firmware is included.

## Validation and limits

- Bash syntax checks passed for repository shell scripts.
- `git diff --check` passed.
- Selected config and patch hashes in
  `docs/reproducibility/REPOSITORY-ARTIFACTS.sha256` verified.
- The public build scripts previously compiled the runtime, kernel, all 51
  modules, Magisk native targets, and local overlay/boot artifacts. No full
  builds were repeated for this review.
- Existing device validation demonstrated automatic recovery after cold boot
  only after the user manually unlocked the phone to enable ADB. Startup
  before first unlock remains unproven.
- On 2026-12-29, a WLAN IPv4 address change through Android Settings was
  validated without manual service restarts for ICMP, TCP ports 53/8022/8080/
  9000, Portainer HTTP, Pi-hole Web, and Pi-hole DNS A/AAAA record resolution.
  This does not validate SSH authentication, old-listener removal, DNS IPv6
  transport, exit-node forwarding, or subnet routing.
- The operator reports SSH access through Tailscale from a mobile phone
  outside the local network. This is not independent validation; remote DNS,
  exit-node traffic, and subnet routing on the destination WLAN remain
  unvalidated.
- The kernel clean build has matching exports and symbol names but retains
  documented metadata/output hash differences; this is not a bit-for-bit
  reproducibility claim.

See `docs/reproducibility/MATRIX.md` for component status and concrete
blockers. Repeat this source/artifact review against the exact commit set for
each future publication.
