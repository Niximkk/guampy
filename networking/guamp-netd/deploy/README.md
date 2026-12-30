# Deployment components

The Magisk service scripts in this directory are the device integration used by the first Guampy target. Review paths, permissions, and service names for the target before installation. They are not a universal Android installer.

`lab/start-runtime.sh` starts containerd and dockerd in a shared private mount and network namespace. `magisk/service.d/guamp-lab.sh` supervises the runtime and the optional Portainer service. `guamp-ssh.sh` is a separate native SSH supervisor. Its optional Bash/Readline environment and configurable UID 0 alias are documented in [`ssh/README.md`](ssh/README.md).

Do not put credentials, generated SSH host keys, password verifier files, container state, or runtime logs in source control. Configure secrets on-device with restrictive permissions. For user-managed applications, use interface publishing labels documented in `../../PORT_PUBLISHING.md`.

The source installation was validated on an Android 11 ARM64 target with SELinux Enforcing. After a controlled cold boot, services recovered automatically; the user manually unlocked the device to make ADB available. Startup before first unlock was not established. This does not imply universal Android support.
