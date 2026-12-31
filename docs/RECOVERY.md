# Recovery and rollback requirements

## Current capability

Alpha.4 has a host-fixture transaction model only. It does not provide Android
recovery, device rollback, Fastboot, partition writes, or reboot. Real
`guampy deploy recover` fails before constructing a device transport.

Fixture journals use schema v2, a workspace identity, a transaction lock,
explicit state transitions, source/target records, and content hashes. Recovery
uses observed target state plus the recorded preimage to decide whether it can
restore a fixture. Unexpected bytes are preserved and produce
`recovery_blocked`; a journal is not marked rolled back in that case. Repeated
recovery after a completed rollback returns without changing files.

Named regression tests include:

- `test_audit_regression_new_target_drift_cannot_be_reported_rolled_back`
- `test_audit_regression_new_target_same_bytes_metadata_drift_is_not_removed`
- `test_audit_regression_rollback_preserves_same_bytes_with_changed_target_metadata`
- `test_audit_regression_recovery_rejects_completed_journal_target_drift`
- `test_audit_regression_journal_rejects_malformed_nested_operation_record`
- `test_simulated_atomic_replacement_rollback_and_idempotency`
- `test_process_signals_after_replace_leave_recoverable_journal`
- `test_process_signals_during_backup_never_publish_complete_backup`
- `test_process_kill_during_json_publication_preserves_previous_file`
- `test_transaction_lock_serializes_competing_apply_attempts`
- `test_audit_regression_backup_manifest_rewrite_cannot_substitute_contents`
- `test_audit_regression_backup_directories_are_synced_before_complete_manifest`
- `test_audit_regression_atomic_json_does_not_create_through_symlinked_parent`

These are host process/filesystem tests, not hardware rollback evidence. The
signal tests cover selected copy and replacement boundaries; JSON publication
is tested with SIGKILL while writing a unique temporary file. SIGKILL can leave
that private temporary file behind, while the prior destination remains
readable. This does not prove survival through physical power loss, storage
controller cache loss, filesystem corruption, or Android SELinux and Magisk
behavior. The fixture lock serializes Guampy transactions; it is not a sandbox
against privileged or malicious code running under the same OS user.

## Blockers to real recovery

- Exact firmware provenance is unresolved. The profile's recorded family did
  not match reference-device properties, and the OEM package digest/source was
  not retained.
- The historical alpha.3 build manifests are schema v1 and do not record the
  stage/file-mode contract required by the corrected v2 verifier. A separate
  read-only check matched 130 recorded content hashes, but this is not full
  verifier acceptance.
- Module signatures from the local historical tree verified against its
  certificate, and its private key matched the certificate. This does not
  prove that the exact live OEM kernel trusts that certificate or accepted
  these artifacts.
- Boot, DTBO, and vbmeta candidates are not authoritatively bound to exact
  firmware, target partition, slot, or restore sequence. Hashes and Android
  properties do not establish a physical recovery procedure.
- No end-to-end rollback, SELinux label restoration, consistent live Docker
  state backup, or failed-boot recovery drill has been validated.

No destructive or partition operation is authorized or automated. Do not
flash, erase, switch slots, change AVB, reboot, or install a boot image based
on a profile match, filename, or codename alone.

## Evidence needed before enabling any device mutation

1. Obtain exact-firmware OEM inputs with independently verifiable provenance;
   bind kernel/module artifacts and boot image to that firmware and target
   partition.
2. Establish an independent recovery route that does not depend on Guampy,
   Dropbear, WLAN, Tailscale, or the booted Android runtime. Document and test
   its exact prerequisites without changing the active slot during preflight.
3. Define consistent backups for runtime files, persistent configuration,
   Magisk hooks, SSH authentication/host-key state, Docker metadata, and
   application data. A live file copy of active Docker volumes is not assumed
   consistent.
4. Validate capacity, ownership, modes, SELinux label handling, service
   quiescence/restart order, complete backup anchors, and target-state checks
   before approval.
5. Test each operation boundary, rollback, interrupted recovery, and repeated
   recovery on a recoverable fixture and then separately on an explicitly
   authorized hardware target. Fixture results do not authorize hardware use.

The backup manifest digest anchor is held outside its backup subtree, in the
private fixture journal area. It detects backup/manifest substitution when
that separate anchor remains unchanged. It is not a signature and does not
protect against an attacker who can modify both locations.

See [assisted deployment](DEPLOYMENT.md) for CLI gates and
[installation evidence](INSTALLATION.md) for the limited historical
containerd-only procedure.
