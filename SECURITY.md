# Security policy

## Project status and supported versions

Guampy is experimental and currently has one validated device profile. There
is no stable release or long-term security-support window. Reports affecting
the current public pre-release or `main` are useful; compatibility or security
behavior on other devices is not implied by the reference profile.

## Reporting a vulnerability

Check the repository's **Security** tab for GitHub Private Vulnerability
Reporting. As of this policy's publication, private vulnerability reporting is
not enabled for this repository. Do not post exploit details, credentials, or
proof-of-concept material in a public issue or pull request.

If the feature is enabled later, use GitHub's private advisory flow. Until a
private route is available, open a public issue titled **Security disclosure
request** with no technical details and ask maintainers to arrange a private
disclosure path. Do not include affected files, impact, reproduction steps,
logs, or secrets in that request. This project does not claim a dedicated
security team or a response-time commitment.

For GitHub platform vulnerabilities, use GitHub's own security reporting
process rather than disclosing them as Guampy defects.

## Security considerations

- Installation requires Android root access and can alter the host's runtime,
  network, mount, and boot environment. Review scripts, patches, and device
  inputs before use.
- Access to the Docker daemon socket is highly privileged and can grant
  container or host-level control. Guampy does not publish that socket; do not
  expose it through a proxy or port mapping.
- Network publication makes services reachable on selected interfaces.
  Explicit Docker bind addresses are intended to retain their scope, and
  native Android services require explicit configuration. Verify the binds
  and firewall policy for each deployment.
- Portainer's direct HTTP endpoint is unencrypted. Restrict it to a trusted
  network or place it behind a separately configured TLS proxy.
- Keep SELinux Enforcing. Do not use disabling SELinux as a deployment or
  troubleshooting workaround.
- Kernel and vendor module changes are device-specific. Use matching firmware,
  source revisions, modules, and boot inputs; do not flash artifacts built for
  a different device or firmware.
- The alpha.4 assisted deployment CLI currently performs read-only inventory,
  artifact checks, planning, and host-fixture simulation. Real apply, device
  backup reads, partition operations, reboot, and real recovery are disabled.
  Do not treat a plan approval as a compatibility override. The reference
  profile's firmware provenance is unresolved and deployment fails closed.
- Alpha.4 plan digests provide content integrity for a reviewed plan, and the
  approval record documents operator confirmation of that exact digest. They
  are not digital signatures and do not prove the provenance or authenticity
  of inventory, artifacts, or the person who created an approval. Fixture
  permissions, no-follow file operations, and locks reduce accidental and
  path-based misuse; they are not a sandbox against root or arbitrary code
  running under the same OS account. The local backup digest anchor detects
  substitution only while its separate journal copy remains intact. No local
  integrity mechanism protects against an attacker who can change every local
  trust anchor. The implementation also does not claim safety against a
  compromised operating system.
- Alpha.4 inventory omits a unique hardware serial and keeps reports outside
  the repository. Its plan digest binds sanitized state but is not by itself
  a unique physical-device identity or a cryptographic author signature.
  Preserve SSH host-key checking and do not make SSH the only recovery route.
- Keep private signing keys, OEM trust material, SSH host keys, password
  verifier data, Tailscale state, credentials, firmware, and device backups
  outside the repository and public reports.
- The optional SSH administrative alias is a root-equivalent login, not a
  restricted account. It shares the existing root password verifier and
  authorized-key file. Configure it only with an operator-chosen username and
  keep its root-owned configuration at mode `0600`; retain the separate
  `root` recovery login and an ADB recovery path during rollout.
- The SSH launcher and interactive dotfiles run with UID 0. Persistent
  `.bashrc`, `.profile`, Docker config, and completion files are therefore
  privileged code. Review changes to them and keep the persistent home
  directory root-owned with mode `0700`.
- Bash is an optional staged executable. If it is absent, the native launcher
  falls back to Android `/system/bin/sh`; this fallback does not relax the
  Dropbear authentication or account allowlist.

For operational guidance, see [installation](docs/INSTALLATION.md),
[recovery](docs/RECOVERY.md), [network publication](networking/guamp-netd/PORT_PUBLISHING.md),
and [known limitations](docs/LIMITATIONS.md).
