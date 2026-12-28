# Optional application stacks

These are templates, not part of Guampy's managed runtime. Set image variables to verified version and digest references, then provide secrets through a private Portainer environment or deployment environment. Never commit a populated `.env` file.

The Pi-hole example requests GID 3003 for Android socket compatibility and mounts the included early startup helper for images that change user accounts. Adjust interface names, ports, storage, and image-specific environment options to the chosen release.

The Tailscale example requires `/dev/net/tun` and additional capabilities. Authenticate the node, review subnet/exit-node behavior in Tailscale, and use persistent state only on the device. Do not put reusable auth keys or state files in this repository.
