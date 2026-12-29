# Support

Guampy is an experimental project with one validated device profile. Support
is provided through the repository's documentation and issue tracker; there
is no guaranteed response or compatibility service.

## Where to start

- For prerequisites and deployment order, read the
  [installation workflow](docs/INSTALLATION.md) and [build guide](BUILDING.md).
- For supported hardware and vendor requirements, read
  [compatibility](docs/COMPATIBILITY.md).
- For network and port behavior, read
  [TCP/UDP publication](networking/guamp-netd/PORT_PUBLISHING.md).
- For known issues and diagnostic steps, read
  [limitations and troubleshooting](docs/LIMITATIONS.md) and
  [recovery](docs/RECOVERY.md).
- For source revisions and build evidence, see the
  [reproducibility matrix](docs/reproducibility/MATRIX.md).

## Asking for help

For a usage question that is not answered by the documentation, open a GitHub
issue titled `[Support]: short description`. Include the Guampy commit or
release, the exact command or operation, expected and observed results, and a
minimal sanitized diagnostic excerpt. Do not post credentials, keys, serials,
IMEI, private IP addresses, container data, or unredacted logs.

Use the [bug report form](.github/ISSUE_TEMPLATE/bug_report.yml) for a
reproducible defect, the [device compatibility form](.github/ISSUE_TEMPLATE/device_compatibility.yml)
for a device report, and the [feature request form](.github/ISSUE_TEMPLATE/feature_request.yml)
for a proposed capability. A user-reported device result is not an official
compatibility claim until it has been reviewed and documented as validated.

Do not report suspected vulnerabilities in a public issue. Follow
[`SECURITY.md`](SECURITY.md); private vulnerability reporting is not currently
enabled, so a public request for a private disclosure route must contain no
technical details.
