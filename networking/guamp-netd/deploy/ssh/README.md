# Native Android SSH

Dropbear is built for Android ARM64 using the pinned upstream 2026.95 release and the Android NDK. The build verifies the upstream signatures and signed archive checksum when the release files and signing key are obtained from the official project. Review `build-dropbear.sh` and upstream license notices before redistribution.

The device supervisor is [`../magisk/service.d/guamp-ssh.sh`](../magisk/service.d/guamp-ssh.sh). It expects SSH host keys and the optional PBKDF2 password verifier to be generated locally with restrictive permissions. Those files are deliberately absent from this repository. Prefer public-key authentication and limit the listener to trusted interfaces. The supervisor binds loopback and the current private `wlan0` address. An explicit `host_services` entry can publish the loopback listener into the Tailscale namespace without depending on WLAN or container addresses. The included build does not provide SFTP; use SCP.

To build, set `GUAMP_ANDROID_NDK` to a local NDK r21e directory and place the signed Dropbear release inputs in this directory's `source/` subdirectory. Build outputs are local and ignored.
