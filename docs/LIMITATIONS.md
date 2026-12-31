# Limitations and troubleshooting

## Known limitations

- Only the Motorola Moto G9 Play (`guamp`), Android 11, ARM64 has been validated.
- The alpha.3 firmware-family value has unresolved provenance and differs from
  the reference device's previously captured read-only properties. It is not
  known whether this reflects profile metadata error or another firmware
  revision. Real deployment plans fail closed; matching the codename is not
  enough.
- Alpha.4 deployment inventory, artifact verification, planning, backup
  primitives, and transaction recovery are implemented for read-only checks
  or host fixtures. No real device apply, backup read, or recovery operation
  is implemented or hardware validated.
- The sanitized deployment plan does not collect a unique hardware serial by
  default. A future apply path must add a reviewed device-bound confirmation
  mechanism before it can safely target one of multiple same-profile devices.
- Firmware input provenance, installed module signer trust, historical boot
  image-to-partition association, independent recovery, and hardware rollback
  remain unresolved.
- The historical alpha.3 Android boot v2 image is 118,956,032 bytes. The
  reference inventory observed 100,663,296-byte (96 MiB) boot partitions, so
  that image exceeds the observed capacity by 18,292,736 bytes and must not be
  flashed there. Host build and repack success did not establish deployment
  compatibility. A debug-section reduction was tested only on disposable
  copies; no replacement boot image was generated or hardware-tested.
- Other Android devices are not universally supported and can require different kernel, vendor module, SELinux, cgroup, and boot adaptations.
- Root and a compatible kernel are prerequisites.
- Automatic service recovery was observed after reboot. No pre-unlock checks
  were performed, so startup before first unlock is not established.
- A WLAN IPv4 address change through Android Settings was validated on 2026-12-29 without manually restarting services. ICMP returned 4/4 replies; TCP ports 53, 8022, 8080, and 9000 were reachable; Portainer returned HTTP 200; Pi-hole Web returned HTTP 302 then 200; and Pi-hole DNS resolved A and AAAA records.
- That WLAN test does not establish SSH authentication, removal of listeners bound to the former address, DNS transport over IPv6, exit-node forwarding, or subnet routing. Switching between different WLAN networks remains unvalidated.
- SFTP is not included in the installed Dropbear build; SCP is the documented transfer method.
- The native Bash shell and configurable UID 0 SSH alias were installed and hardware-tested on the reference Moto G9 Play. Public-key login for the alias and root recovery, unknown-name rejection, incorrect-password rejection, Readline Tab/Ctrl+R, persistent history, terminal resizing, Docker/Compose, quiet remote commands, SCP, a Dropbear supervisor restart, WLAN service access, and SELinux Enforcing were confirmed.
- The operator manually validated successful password authentication with Windows OpenSSH while public-key authentication was disabled. No credential is included in the repository; the password-verifier file was preserved byte-for-byte, and an invalid password was rejected in a separate test.
- SSH host keys, authorized keys, and the password verifier matched the protected pre-deployment backup. The existing containers and two Docker volumes remained present. No reboot or flash was performed during this SSH implementation validation.
- The operator reports extended normal operation and successful external access through Tailscale, including SSH from a personal mobile phone outside the local network. This is an operator-reported observation, not independent test evidence. Remote DNS, exit-node forwarding, subnet routing, and startup before first unlock remain unvalidated. WLAN DNS tests do not establish those tailnet behaviors.
- No mDNS responder or `guamp.local` configuration is included. Android's existing mDNS service may already own UDP 5353.
- Power-on from charger mode or after power loss was not validated.
- Portainer HTTP is unencrypted.

## Troubleshooting

- **Docker fails to start:** confirm containerd and dockerd share the same mount and network namespaces; inspect their logs and socket paths.
- **Container create fails on cgroups:** compare Android's mounted cgroup hierarchy and controller paths with the Moby/containerd patches and the device kernel config.
- **OverlayFS errors:** check filesystem support, backing/upper directory placement, mount options, and persistent storage permissions. Do not delete Docker state to clear an error.
- **Container cannot create IPv4/IPv6 sockets:** on kernels with `CONFIG_ANDROID_PARANOID_NETWORK`, a non-root service may need supplementary GID 3003 (`AID_INET`). Grant it only to the affected service and ensure image startup does not later discard supplementary groups.
- **Published port is missing:** run `guamp-netd doctor` and `preflight`, inspect interface names and current addresses, and check whether another Android daemon owns the port.
- **Service returns after a crash:** inspect Magisk supervisor logs and confirm the supervisor is targeting the expected runtime instance and data root.
- **SELinux denial:** inspect device audit logs and policies. Do not disable SELinux as a troubleshooting shortcut.

Collect sanitized diagnostics only. Remove serials, IPs that identify a private network, user names, keys, tokens, and container data before sharing logs.
