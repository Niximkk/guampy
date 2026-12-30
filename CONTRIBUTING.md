# Contributing

Guampy contributions should be focused, reproducible, and explicit about the
device profile and upstream revision they affect. The project is experimental
and currently has one validated device profile. A report from another device
is useful evidence, but does not by itself establish official compatibility.

## Contribution workflow

1. Check the existing documentation, issues, and source pins before starting.
2. For a significant behavior or architecture change, open an issue first to
   discuss scope and device impact. Small documentation corrections can go
   directly to a pull request.
3. Fork the repository and make a topic branch from `main`.
4. Keep the change focused. Update tests, documentation, and relevant source
   pins or provenance records together.
5. Run the checks relevant to the changed files. Include exact commands and
   results in the pull request; state clearly when a check was not run.
6. Open a pull request using the repository template.

## Development environment and repository map

The validated build workflow uses a Linux host. Go-only daemon work needs a Go
toolchain; the verified `guamp-netd` build uses Go 1.26.4. Kernel and runtime
work require the pinned toolchains, source revisions, and host tools documented
in [`BUILDING.md`](BUILDING.md). No toolchain, firmware, or device state is
bundled as a development shortcut.

- `networking/guamp-netd/`: Go daemon, tests, configuration, and deployment
  integration for namespaces, routing, and TCP/UDP publication.
- `kernel/configs/` and `kernel/patches/`: the Moto G9 Play kernel config and
  the source patch.
- `runtime/{docker,containerd,runc}/patches/`: focused patches against pinned
  upstream source trees.
- `scripts/`: host-side source, build, staging, and verification scripts.
- `deploy/` and `networking/guamp-netd/deploy/`: Magisk and service integration
  references for the validated device profile.
- `devices/`: device-specific profile notes.
- `examples/stacks/`: optional Compose templates; secrets are operator input.
- `docs/` and `manifests/`: operational guidance, validation boundaries, and
  pinned source/toolchain metadata.

## Coding and patch conventions

### Go

Run `gofmt` on changed Go files. Keep code in the existing package structure,
prefer the standard library already used by the package, and add or update
focused tests for behavior changes. Avoid introducing a runtime dependency on
optional integrations such as Tailscale.

### Shell

Follow the interpreter in the changed file's shebang (`bash`, `sh`, or Android
`/system/bin/sh`). Preserve the scripts' explicit inputs, refusal to overwrite
existing build outputs, and host-only behavior. Do not add implicit ADB,
installation, reboot, flash, or SELinux changes to build workflows.

### Kernel and runtime patches

Apply changes to clean source trees at the exact immutable revisions in
[`manifests/versions.tsv`](manifests/versions.tsv). Keep patches narrow and
reviewable, preserve upstream copyright and license notices, and record why a
change is needed. Check patches against their pinned trees before submitting;
do not use a nearby tag or a dirty historical workspace as the patch base.
Follow the relevant source project's style for C, Go, and kernel code rather
than reformatting unrelated upstream code.

Do not commit generated Kbuild files, object files, modules, binaries, boot
images, source archives, or local build logs. See `AGENTS.md` for recovered
build constraints that are easy to break.

### Documentation and examples

Write documentation in professional English. Use repository-relative links,
language-tagged fenced code blocks, exact commands, and explicit prerequisites
and outputs. Distinguish hardware evidence from host-only build checks. Use
documentation-only address ranges and placeholders; never copy a private
installation value into an example. Compose examples must keep secrets outside
the repository and respect explicit Docker bind scopes.

## Testing and validation

For Go daemon changes, run from the repository root:

```sh
go -C networking/guamp-netd test -count=1 ./...
go -C networking/guamp-netd test -race -count=1 ./...
go -C networking/guamp-netd vet ./...
```

For changed shell scripts, use the interpreter matching each script:

```sh
bash -n scripts/example-bash-script.sh
sh -n scripts/example-posix-script.sh
```

For upstream patches, verify the target checkout against its manifest revision
and run `git apply --check` from that source tree. Use
[`BUILDING.md`](BUILDING.md) for the supported source preparation and build
commands when a patch requires compilation. For documentation-only changes,
check links, code fences, and `git diff --check`.

Dropbear patches must preserve both password and public-key authentication,
retain the `root` recovery login, and fail closed for unknown SSH names.
Administrative aliases are explicit UID 0 aliases, not isolated accounts;
never hardcode a contributor's username. Treat SSH startup scripts, shell
wrappers, and root-owned dotfiles as privileged code. Bash and completion
sources must remain pinned and checksum/signature verified; do not check in
compiled shell binaries or fetched source caches.

Do not claim a host test proves Android behavior. Hardware checks must be
performed by the device owner and reported with the exact profile and sanitized
evidence; contributors are not expected to flash or change a device to get a
pull request reviewed.

## Commit messages

Use a short imperative summary with a conventional type and optional scope,
for example:

```text
fix(netd): close listeners after namespace replacement
docs: clarify device compatibility status
build: verify the pinned kernel patch
```

Useful types include `feat`, `fix`, `docs`, `build`, `test`, and `chore`.
Keep each commit focused and avoid bundling generated artifacts.

## Pull request requirements

- Explain the problem, the change, and any compatibility or security impact.
- List exact validation commands and outcomes, including checks not run.
- For upstream code, identify the pinned revision and the patch affected.
- Link relevant issues and update related documentation or examples.
- Mark device results as reported or independently reproduced; do not call a
  device officially supported based only on an unverified report.
- Confirm no credentials, private keys, firmware, device backups, local paths,
  unsanitized logs, or generated build outputs are included.
- Preserve file-level license and attribution notices.

## Device compatibility reports

Use the [device compatibility issue form](.github/ISSUE_TEMPLATE/device_compatibility.yml).
Include model, codename, Android and kernel versions, architecture, firmware
build, root solution, SELinux mode, cgroup layout, tested runtime components,
and sanitized diagnostics when available. Do not include serial numbers, IMEI,
private addresses, authentication state, or keys.

A report records what a contributor observed on a stated device. Guampy's
officially validated compatibility list changes only when maintainers review
reproducible evidence and document the result.

## Sensitive and proprietary material

Never submit proprietary firmware, boot images, DTBO/vbmeta images, vendor
blobs, private signing keys, SSH host keys, password verifier data, Tailscale
state, Docker socket data, volume contents, serials, IMEI, or unredacted
diagnostic logs. Provide hashes and sanitized summaries where useful. Keep
operator-specific trust certificates and credentials outside the repository.
