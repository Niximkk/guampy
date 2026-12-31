# Assisted deployment (alpha.4 — Safe Deployment)

Alpha.4 provides read-only inventory, artifact inspection, plans, and disposable
host-fixture exercises. It is not an installer. Real device backup, runtime
replacement, kernel/module deployment, boot or partition writes, reboot, and
device recovery are not implemented.

Upstream device scope remains the Motorola Moto G9 Play (`guamp`) with the
documented Android 11 / ARM64 / `4.19.157-perf+` profile. The firmware family
recorded in the profile has unresolved provenance and did not match the
reference-device properties recorded during investigation. Do not change that
expectation to make preflight pass. A codename or matching kernel does not
establish firmware compatibility.

## Threat model and evidence

The inventory and artifact report are data inputs. Their schema validity and
SHA-256 digests do not establish who collected or created them. The plan embeds
the exact evidence and reconstructs its own semantics and blockers. Its digest
detects content changes relative to that plan. Approval is an operator's
confirmation of that digest; it is **not a digital signature**, provenance
proof, or authentication of the inventory or manifest. A real plan remains
blocked while those trust inputs and hardware prerequisites are unresolved.
Runtime validation rejects duplicate JSON keys, non-finite numbers, unknown
plan fields, and unsupported schema versions. Schema validity is structural;
the plan digest is content integrity; neither establishes provenance or
authenticity.

Fixture mode is for disposable files owned by the invoking OS account. The
workspace marker, restrictive modes, separate subtrees, no-follow file opens,
workspace lock, and digest-bound operations prevent accidental use of an
arbitrary directory through the supported CLI/API. They do not sandbox
malicious code or a privileged process running as the same OS user. Do not use
fixtures containing real secrets. Process-crash tests exercise selected host
filesystem boundaries; they do not prove power-loss durability or Android
filesystem/SELinux behavior.

## Read-only inventory

Keep reports and connection configuration outside the checkout. SSH uses
argument arrays, BatchMode, strict host-key checking, explicit identity
selection when supplied, and a timeout. It does not request a PTY. ADB uses
`su -c`, never `adb root`. Incomplete inventory output is rejected.

```sh
umask 077
mkdir -m 700 -p "$HOME/.local/state/guampy/deploy"
./scripts/guampy deploy inspect-device \
  --transport ssh --target DEVICE_SSH_ALIAS \
  --ssh-executable /mnt/c/Windows/System32/OpenSSH/ssh.exe \
  --identity 'C:\Users\OPERATOR\.ssh\DEVICE_KEY' \
  --output "$HOME/.local/state/guampy/deploy/inventory.json" --json
```

Replace the alias and identity with operator-supplied values. The inventory
omits the SSH target, identity path, raw firmware fingerprints, serials,
addresses, key contents, password verifiers, and authentication state. It still
contains security/runtime observations and must remain private. Unknown or
incompatible evidence exits with status `3`; transport failure exits with `5`.

An already-authorized ADB connection may be used read-only:

```sh
./scripts/guampy deploy inspect-device --transport adb --adb /path/to/adb \
  --output "$HOME/.local/state/guampy/deploy/inventory.json" --json
```

The profile is repository-controlled; the CLI does not accept a substitute
profile as a trust override.

## Artifact inspection

```sh
./scripts/guampy deploy verify-artifacts \
  --manifest /external/build/build-manifest.json --root /external/build \
  --inventory "$HOME/.local/state/guampy/deploy/inventory.json" --json
```

The accepted build manifest is schema v2 with the complete ordered 16-stage
pipeline and recorded output types, modes, hashes, and symlink targets. The
verifier checks ARM64 ELF metadata, kernel release, module signature presence,
PKCS#7 validity, signer-certificate identity and build-record linkage. Those
checks are distinct from proving that a certificate is embedded in the kernel
trust set or that a live kernel accepts a module; both remain unknown unless
separately evidenced. A root-owned system `modinfo` and OpenSSL selected from
fixed system locations are used with a sanitized environment. This trust model
does not defend against a compromised OS or privileged local attacker.

Legacy schema-v1 manifests are rejected because they lack the stronger stage
manifest and file-mode contract. The local historical alpha.3 manifest was
schema v1. Its recorded hashes were checked separately, but that result does
not satisfy this verifier's v2 contract. The alpha.3 manifest does not prove
boot-image firmware identity or exact partition binding. Boot provenance and
capacity therefore remain blockers.

For the specifically recognized historical alpha.3 schema-v1 manifest, a
read-only re-attestation report can record current observations without
rewriting the source manifest or artifact tree:

```sh
./scripts/guampy deploy reattest-alpha3 \
  --manifest /protected/alpha3/build-manifest.json \
  --root /protected/alpha3/artifacts \
  --output "$HOME/.local/state/guampy/deploy/alpha3-reattest.json" --json
```

The output must be outside both the repository and artifact root. It records
the original manifest digest and hashes separately from currently observed
file modes/types, module checks, and boot structure/capacity. Current modes
are not represented as historical build metadata. This procedure is not a
schema-v2 migration and does not establish authenticated build provenance,
firmware identity, embedded kernel trust, or deployment compatibility.
Extra stage output records are included in current path observations but are
not all rejected by the legacy re-attester; review those observations before
using its report. The historical manifest itself is unsigned.

## Planning and operator confirmation

Real plans independently reconstruct compatibility checks from the embedded
inventory and the repository profile. They remain blocked on unresolved
firmware provenance, unattested inventory, manifest creator provenance,
module trust, boot provenance, independent recovery, and disabled apply
capability. Recomputing a plan SHA-256 after editing fields does not clear a
blocker because validation reconstructs the plan semantics.

```sh
./scripts/guampy deploy plan \
  --inventory "$HOME/.local/state/guampy/deploy/inventory.json" \
  --manifest /external/build/build-manifest.json --root /external/build \
  --output "$HOME/.local/state/guampy/deploy/plan.json" --json
```

For a disposable fixture exercise, initialize a **new** workspace. Existing
directories cannot be adopted as fixtures:

```sh
./scripts/guampy deploy fixture-init \
  --path "$HOME/.local/state/guampy/fixture-run" --json
printf 'new fixture bytes\n' > "$HOME/.local/state/guampy/fixture-run/source/demo"
printf 'old fixture bytes\n' > "$HOME/.local/state/guampy/fixture-run/target/demo"
```

Create a simulation plan using the initialized workspace and relative paths:

```sh
./scripts/guampy deploy plan --simulation --fixture "$HOME/.local/state/guampy/fixture-run" \
  --replace demo=demo --component runtime \
  --inventory "$HOME/.local/state/guampy/deploy/inventory.json" \
  --manifest /external/build/build-manifest.json --root /external/build \
  --output "$HOME/.local/state/guampy/fixture-run/plan.json" --json
```

The plan binds source content and metadata, target existence and prior state,
replacement metadata, workspace identity, backup requirements, recovery
requirements, and validation requirements. Approve only the digest you
reviewed:

```sh
./scripts/guampy deploy approve --plan "$HOME/.local/state/guampy/fixture-run/plan.json" \
  --digest PLAN_SHA256 --operator 'fixture review' \
  --output "$HOME/.local/state/guampy/fixture-run/approval.json" --json
./scripts/guampy deploy apply --simulate --fixture "$HOME/.local/state/guampy/fixture-run" \
  --plan "$HOME/.local/state/guampy/fixture-run/plan.json" \
  --approval "$HOME/.local/state/guampy/fixture-run/approval.json" --json
```

Before replacement, execution rechecks the source descriptor/hash/metadata and
target pre-state, copies through a unique exclusive no-follow temporary file,
checks the copied bytes and metadata, then performs a host-filesystem atomic
rename and directory fsync. Guampy's workspace lock serializes its own
transactions. It cannot prevent a malicious privileged process or arbitrary
same-user code from racing outside that lock.

## Backup fixture and recovery exercise

`backup` without `--fixture` writes only a backup plan. It performs no device
read. Fixture backup execution copies explicitly listed files from the
initialized fixture's `source` subtree and requires an approved simulation
plan bound to that workspace. It rejects symlinks and hardlinks, checks source
metadata before/after copying, verifies every nested directory/file, fsyncs
the copied files and directories bottom-up, publishes a separate mode-0600
manifest digest anchor in the fixture journal subtree, then atomically
publishes the complete manifest. A valid backup requires both the complete
manifest and matching anchor. The anchor is independent of the backup tree but
is not a signature; an attacker who can modify both locations can rewrite
both. A process killed during JSON publication can leave a uniquely named,
mode-0600 temporary file; the previously published file remains the one read
by the validator.

```sh
./scripts/guampy deploy backup --plan FIXTURE_PLAN.json --approval FIXTURE_APPROVAL.json \
  --fixture "$HOME/.local/state/guampy/fixture-run" \
  --fixture-file demo --destination "$HOME/.local/state/guampy/fixture-run/backup/demo" --json
```

Interrupted backups lack a valid completion pair and cannot validate as complete. No
live device backup, consistent Docker-volume backup, or restore to Android has
been implemented.

For a deliberately interrupted simulation, `apply --simulate` supports the
hidden test-only `--interrupt-after N` hook. The journal is stored within the
fixture's `journal` subtree. Recover with the exact journal path:

```sh
./scripts/guampy deploy recover --simulate \
  --fixture "$HOME/.local/state/guampy/fixture-run" \
  --journal "$HOME/.local/state/guampy/fixture-run/journal/PLAN_SHA256.json" --json
```

Recovery checks the journal schema, workspace identity, transition history,
operation records, target state, and preimage hashes. Unexpected bytes or
metadata drift are preserved and leave the journal in a blocked state. Process
termination tests cover SIGINT, SIGTERM, and SIGKILL during backup copying and
after replacement but before the final journal update; a separate SIGKILL test
covers JSON publication. These tests do not establish power-loss durability.
Fixture rollback does not model
SELinux labels, Magisk, Android ownership mappings, service ordering, or live
Docker consistency.

## Real device gates and capability status

`apply` without `--simulate` and `recover` without `--simulate` fail before
constructing SSH, ADB, or Fastboot transports. There is no force option or
alternate real mutation entry point in this alpha. Approval never overrides a
hard blocker.

| Capability | State |
|---|---|
| Read-only SSH/ADB inventory | Implemented; transport not hardware-tested in this remediation turn |
| Alpha.3 schema-v2 artifact verification | Implemented; historical local manifest is legacy v1 and does not pass |
| Alpha.3 historical re-attestation | Read-only report: 130/130 original hashes match; current modes are newly observed, not historical |
| Distinct alpha.3 module inventory and signatures | 51 distinct recorded module files; 51/51 signatures verified against recorded certificate; key/certificate public-key match observed |
| Alpha.3 boot structure and capacity | Header v2 structure valid; historical image exceeds observed 96 MiB capacity by 18,292,736 bytes; deployment incompatible |
| Embedded kernel trust and live module acceptance | Unknown / not hardware-validated by this verifier |
| Deterministic plan and approval | Implemented with v2 schemas and reconstructed semantics; evidence provenance is not authenticated |
| Fixture backup/replacement/recovery | Implemented; fixture-tested and adversarially tested, including SIGINT/SIGTERM/SIGKILL process termination and drift checks; not an OS sandbox or power-loss test |
| Real device backup/apply/recovery | Blocked / not implemented |
| Kernel, module, boot, partition, slot, reboot operations | Blocked |
| Exit-node, remote DNS, subnet routing, pre-unlock startup | Not established by this tooling |

The exact-firmware reference installation, independent recovery route,
service-quiescence procedure, Android SELinux-label restoration, boot-image
partition binding, and physical recovery sequence remain blockers. See
[installation evidence](INSTALLATION.md), [recovery requirements](RECOVERY.md),
and [compatibility notes](COMPATIBILITY.md).

The build-side module signing guard uses host `modinfo` to recognize an
already-signed input. The build host and PATH-resolved utilities are assumed
trusted; a misleading `modinfo` can defeat that precheck. Stage fingerprints
include the signing script and changed execution plan, so historical
unoptimized stage outputs are not silently accepted as current outputs. The
legacy stage-cache migration helper still calls OpenSSL through PATH. The
final deployment artifact verifier resolves its OpenSSL executable from fixed
system locations and independently checks key/certificate linkage.

## Named security regression evidence

The repository suite names the key boundaries directly:

- Plan blocker reconstruction and path types:
  `test_audit_regression_recomputed_digest_cannot_remove_reconstructed_blockers`
  and `test_audit_regression_plan_rejects_nonstring_paths_even_with_recomputed_digest`.
- Trusted module verification and signer identity:
  `test_audit_regression_fake_path_tools_cannot_verify_invalid_module_signature`
  and `test_audit_regression_module_verifier_requires_exact_signer_certificate`.
- Effective cgroup evidence and transport redaction:
  `test_audit_regression_cgroup_disabled_v1_controller_is_incompatible`,
  `test_inventory_missing_values_remain_unknown`, and
  `test_transport_failure_redacts_serial_address_and_private_path`.
- Backup publication, metadata drift, and process interruption are listed in
  [recovery requirements](RECOVERY.md).
- Module aliases, nested replacement targets, boot-header boundaries, and
  capacity behavior are covered by the deployment regression tests in
  `tests/test_deployment.py`.

These are tests of the current host implementation and disposable fixtures.
They do not prove security against a compromised host, privileged same-user
processes, filesystem power loss, an Android kernel, or a failed device boot.
