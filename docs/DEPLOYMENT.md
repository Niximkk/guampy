# Deployment and rollback

This is a device integration project, not an installer. Installation requires root, a compatible kernel, Magisk, persistent storage, and manual review of the scripts for the target device. Keep a recovery path and a device-specific backup before changing boot services or runtime files. Do not reuse another device's keys or state.

## Deployment outline

1. Build or obtain compatible ARM64 binaries from the pinned sources.
2. Review the `deploy/magisk/` supervisors and the scripts under `networking/guamp-netd/deploy/` for the device's paths and Magisk version.
3. Install scripts and binaries under a dedicated persistent directory with restrictive ownership and modes. Store runtime configuration separately from source.
4. Start containerd and dockerd together in the intended private mount/network namespaces. Confirm cgroup visibility, storage driver, socket permissions, and SELinux denials before starting application containers.
5. Run `guamp-netd doctor`, `preflight`, and `check` as appropriate; verify VETH, routes, forwarding, listeners, and both loopback families.
6. Add optional Portainer or application stacks only after the base runtime passes device checks.

Do not run deployment scripts on an active appliance as a test. The provided supervisors encode one device's paths and service assumptions.

## Upgrade

Save the active binaries, configuration, Magisk scripts, runtime metadata, and application data using device-appropriate methods. Build replacement components at pinned revisions, validate patch application and tests off-device, then schedule a maintenance window. Upgrade one component at a time and verify the Docker API, storage mounts, namespace relationships, and published ports before continuing.

## Rollback

Restore the prior binaries, configuration, and supervisor scripts from the device backup. Keep the Docker data root and application volumes intact; do not remove or recreate containers as a generic rollback step. Start the previous containerd and dockerd pair in their original shared namespaces, then inspect service logs and health. Kernel rollback is device-specific and requires a tested recovery image/boot path; this repository does not automate it.

## Portainer and SSH

Portainer is optional. Its HTTP endpoint does not encrypt credentials or API traffic; limit it to a trusted network or place it behind TLS authentication. SSH host keys and password verifier data must be generated on-device and excluded from source control. Configure a strong unique credential or public key, and restrict the listener to trusted interfaces.
