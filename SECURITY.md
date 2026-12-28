# Security policy

Report suspected vulnerabilities privately to the repository maintainer through GitHub's private vulnerability reporting feature when available. Do not include exploit details, credentials, personal device identifiers, or sensitive logs in a public issue.

Guampy requires root and changes the host's container and network environment. Review scripts and patches before use. Keep SSH private keys, host keys, password verifier data, Portainer databases, Tailscale state, and application secrets outside source control. Portainer's direct HTTP endpoint is not encrypted; restrict access or use a separately configured TLS proxy.
