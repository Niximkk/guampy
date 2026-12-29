# Troubleshooting

Start with read-only diagnostics from `networking/guamp-netd/deploy/tools/guamp-diagnose.sh`. Review logs locally before sharing; logs may disclose network and device details.

- **Patch check fails:** confirm the exact source commit in `manifests/versions.tsv`; do not force-apply to a nearby tag.
- **Kernel config changes after `olddefconfig`:** inspect the selected compiler/Kconfig dependencies and compare the resulting `.config` with the captured config. Do not assume a changed config is equivalent.
- **Module `invalid module format` or unknown symbols:** verify kernel release/vermagic, exact `Module.symvers`, architecture, compiler ABI and dependency order. Do not load modules built against another output tree.
- **No published port:** inspect daemon state, Docker labels `net.guamp.publish.*`, VETH/routes/NAT and current `wlan0` address. Android network permission compatibility may require GID 3003.
- **Containers fail during boot:** inspect Magisk service logs, runtime socket ordering, cgroup mounts and SELinux denials. Keep SELinux Enforcing; do not treat disabling it as a fix.
- **SSH unavailable:** check Dropbear process/listener and user-provided host keys locally. Never share private host keys or password verifier files.
- **Portainer access:** HTTP is unencrypted. Restrict it to a trusted network or use a separately configured TLS proxy.

Network transitions, long-duration stability, SFTP, mDNS and charger-triggered startup have not been established as completed capabilities.
