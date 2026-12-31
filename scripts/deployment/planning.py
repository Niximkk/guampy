"""Deterministic deployment plans and digest-bound operator approvals."""
from __future__ import annotations

import hashlib
from datetime import datetime, timedelta, timezone
from pathlib import PurePosixPath
from typing import Any

from .core import (PLAN_SCHEMA, REPO_ROOT, canonical_json, digest_json, profile_compatibility,
                   semantic_inventory, read_json, validate_json_schema)


def validate_nonoverlapping_targets(values: list[str]) -> None:
    parts_list: list[tuple[str, ...]] = []
    for value in values:
        if not isinstance(value, str) or not value or "\\" in value:
            raise ValueError("replacement target must be a canonical relative POSIX path")
        path = PurePosixPath(value)
        if path.is_absolute() or not path.parts or any(part in ("", ".", "..") for part in path.parts) or path.as_posix() != value:
            raise ValueError("replacement target must be a canonical relative POSIX path")
        parts = path.parts
        if any(parts[:len(previous)] == previous or previous[:len(parts)] == parts for previous in parts_list):
            raise ValueError("replacement targets must be unique and cannot overlap by ancestry")
        parts_list.append(parts)


def plan_payload(inventory: dict[str, Any], artifact_report: dict[str, Any], profile: dict[str, Any],
                 components: list[str], mode: str = "real",
                 replacements: list[dict[str, Any]] | None = None, workspace_id: str | None = None) -> dict[str, Any]:
    _validate_inventory(inventory)
    _validate_artifact_report(artifact_report)
    trusted_profile = read_json(REPO_ROOT / "devices/motorola/guamp/profile.json", "trusted guamp profile")
    if profile != trusted_profile:
        raise ValueError("device profile differs from the repository trust input")
    allowed = {"runtime", "kernel", "boot"}
    if (not isinstance(components, list) or not components or
            any(not isinstance(x, str) or x not in allowed for x in components) or
            len(set(components)) != len(components)):
        raise ValueError("components must be unique values from runtime, kernel, boot")
    if mode not in {"real", "simulation"}:
        raise ValueError("plan mode must be real or simulation")
    replacements = replacements or []
    if not isinstance(replacements, list):
        raise ValueError("replacements must be a JSON array")
    if mode == "real" and replacements:
        raise ValueError("real deployment plans cannot include fixture replacement paths")
    if mode == "simulation":
        targets: list[str] = []
        for item in replacements:
            required_replacement = {"source", "target", "source_sha256", "source_mode", "source_uid", "source_gid",
                                    "source_size_bytes", "source_mtime_ns", "target_exists", "target_sha256",
                                    "target_mode", "target_uid", "target_gid", "target_size_bytes", "target_mtime_ns",
                                    "replacement_mode", "replacement_uid", "replacement_gid", "replacement_mtime_ns"}
            if not isinstance(item, dict) or set(item) != required_replacement:
                raise ValueError("each simulated replacement must bind source and expected target metadata")
            for path_value in (item["source"], item["target"]):
                if not isinstance(path_value, str) or not path_value or any(ord(char) < 32 or ord(char) == 127 for char in path_value):
                    raise ValueError("simulated replacement paths must be printable relative POSIX paths")
                path = PurePosixPath(path_value)
                if not path_value or "\\" in path_value or path.is_absolute() or any(x in ("", ".", "..") for x in path.parts):
                    raise ValueError("simulated replacement paths must be safe relative POSIX paths")
                if path.as_posix() != path_value:
                    raise ValueError("simulated replacement paths must use canonical POSIX spelling")
            targets.append(item["target"])
            if (not re_full_digest(item["source_sha256"]) or not isinstance(item["source_mode"], str) or
                    not re_mode(item["source_mode"]) or type(item["source_uid"]) is not int or
                    type(item["source_gid"]) is not int or type(item["source_size_bytes"]) is not int or
                    type(item["source_mtime_ns"]) is not int or not isinstance(item["target_exists"], bool) or
                    not re_mode(item["replacement_mode"]) or
                    any(type(item[k]) is not int or item[k] < 0 for k in ("source_uid", "source_gid", "source_size_bytes", "source_mtime_ns",
                                                                           "replacement_uid", "replacement_gid", "replacement_mtime_ns"))):
                raise ValueError("simulated replacement metadata is malformed")
            if item["target_exists"]:
                if not re_full_digest(item["target_sha256"]) or not re_mode(item["target_mode"]) or \
                        any(not isinstance(item[k], int) or item[k] < 0 for k in ("target_uid", "target_gid", "target_size_bytes", "target_mtime_ns")):
                    raise ValueError("existing target metadata is malformed")
            elif any(item[k] is not None for k in ("target_sha256", "target_mode", "target_uid", "target_gid", "target_size_bytes", "target_mtime_ns")):
                raise ValueError("nonexistent target must not have target metadata")
        validate_nonoverlapping_targets(targets)
        if replacements and (not isinstance(workspace_id, str) or not workspace_id):
            raise ValueError("simulated replacements require an initialized fixture workspace identity")
    blockers = []
    if mode == "real":
        blockers.append("inventory evidence is operator-supplied and is not authenticated by its schema or digest")
        blockers.append("artifact manifest digest proves integrity only, not creator identity or provenance")
        compatibility = profile_compatibility(inventory, profile)
        if compatibility.get("status") != "compatible":
            blockers.extend("compatibility: " + x for x in compatibility.get("hard_blockers", ["compatibility is unresolved"]))
        if artifact_report.get("status") != "verified":
            issues = artifact_report.get("failures", []) + artifact_report.get("blockers", [])
            blockers.extend("artifacts: " + x for x in issues or ["artifact verification is unresolved"])
    expected_kernel = profile.get("reported_device", {}).get("kernel_release")
    if mode == "real" and artifact_report.get("kernel_release") not in (None, "unknown", expected_kernel):
        blockers.append("artifact kernel release does not match the supported guamp profile")
    observed_kernel = inventory.get("device", {}).get("kernel_release")
    if mode == "real" and artifact_report.get("kernel_release") not in (None, "unknown") and observed_kernel != artifact_report.get("kernel_release"):
        blockers.append("artifact kernel release does not match the observed device kernel")
    if mode == "real" and artifact_report.get("module_signature_status") not in ("verified", "not_applicable") and "kernel" in components:
        blockers.append("module signer relationship is not cryptographically verified")
    if mode == "real" and "kernel" in components and artifact_report.get("module_signature_presence_count") != artifact_report.get("module_count"):
        blockers.append("one or more kernel modules lack a complete signature trailer")
    if mode == "real" and "kernel" in components:
        if artifact_report.get("embedded_kernel_trust_status") != "verified":
            blockers.append("embedded kernel trust certificate is not verified")
        if artifact_report.get("live_kernel_acceptance_status") != "verified":
            blockers.append("live kernel module acceptance has not been hardware validated")
    if mode == "real" and not inventory.get("runtime", {}).get("docker_root_persistent"):
        blockers.append("persistent Docker data-root evidence is unavailable")
    if mode == "real":
        blockers.append("unique device-bound identity and confirmation are unavailable; hardware apply remains disabled")
    if "runtime" in components and mode == "real":
        blockers.append("independent ADB recovery and runtime rollback have not been validated")
        blockers.append("runtime replacement capability is disabled pending service-quiesce and SELinux-label validation")
    if "kernel" in components and mode == "real":
        blockers.append("fresh kernel and modules have not been installed and validated on hardware")
        blockers.append("module signer trust relationship for the exact target firmware is unresolved")
    if "boot" in components and mode == "real":
        blockers.append("boot/DTBO/vbmeta partition sequence and physical recovery path are unvalidated")
        if artifact_report.get("boot_image", {}).get("provenance") != "verified":
            blockers.append("boot image firmware and partition provenance is unresolved")
    blockers = sorted(set(blockers))
    target = {"profile_id": profile.get("profile_id"), "codename": inventory.get("device", {}).get("codename"),
              "identity_scope": "sanitized_state_profile_not_unique_hardware_identity",
              "device_state_digest": digest_json(semantic_inventory(inventory)),
              "active_slot": inventory.get("boot", {}).get("active_slot"),
              "kernel_release": inventory.get("device", {}).get("kernel_release"),
              "inventory_digest": digest_json(semantic_inventory(inventory)),
              "artifact_manifest_digest": artifact_report.get("artifact_manifest_digest")}
    operations = ([{"component": component, "operation": "review_and_stage_only", "mutating": False} for component in components]
                  if mode == "real" else
                  [{"component": "fixture", "operation": "atomic_replace", **item, "mutating": True} for item in replacements])
    preservation = ["SSH host keys and authentication configuration", "persistent Guampy configuration and Magisk hooks",
                    "Docker data root, containers, networks, and volumes"]
    backup_requirements = [{"resource": name, "required": True, "strategy": "preserve_and_hash_before_any_future_apply"}
                           for name in preservation]
    validation = ["SELinux remains Enforcing", "runtime service and namespace health", "Docker daemon and container/volume state",
                  "listener and publication state", "no stale service processes"]
    semantic_inv = semantic_inventory(inventory)
    return {"schema_version": PLAN_SCHEMA, "kind": "guampy-deployment-plan", "mode": mode, "profile_id": profile.get("profile_id"),
            "target": target, "components": sorted(components), "operations": operations,
            "backup_requirements": backup_requirements, "validation_requirements": validation,
            "recovery_prerequisites": ["independent recovery access verified", "firmware-matched recovery image provenance verified",
                                       "component rollback tested", "physical recovery route documented and available"],
            "hard_blockers": blockers, "apply_capability": "simulation_only" if mode == "simulation" else "disabled",
            "evidence_assurance": {"inventory": "operator_supplied_unattested", "artifact_manifest": "integrity_only_not_signed",
                                   "profile": "repository_content_digest_bound_by_plan"},
            "evidence": {"inventory": semantic_inv, "artifact_report": artifact_report, "profile": profile},
            "request": {"components": sorted(components), "mode": mode, "replacements": replacements,
                        "workspace_id": workspace_id}}


def re_full_digest(value: Any) -> bool:
    import re
    return isinstance(value, str) and bool(re.fullmatch(r"[0-9a-f]{64}", value))


def re_mode(value: Any) -> bool:
    import re
    return isinstance(value, str) and bool(re.fullmatch(r"[0-7]{4}", value))


def _validate_inventory(value: Any) -> None:
    validate_json_schema(value, REPO_ROOT / "schemas/deployment-inventory-v1.schema.json", "inventory")
    required = {"schema_version", "kind", "read_only", "transport", "device", "firmware", "boot",
                "security", "kernel", "magisk", "cgroups", "runtime", "privacy", "compatibility"}
    if (not isinstance(value, dict) or set(value) not in (required, required | {"collected_utc"}) or
            value.get("schema_version") != 1 or value.get("kind") != "guampy-device-inventory"):
        raise ValueError("inventory schema or fields are unsupported")
    if value.get("read_only") is not True or not isinstance(value.get("device"), dict) or not isinstance(value.get("compatibility"), dict):
        raise ValueError("inventory evidence is malformed")
    if value["compatibility"].get("status") not in {"compatible", "unknown", "incompatible"}:
        raise ValueError("inventory compatibility status is malformed")


def _validate_artifact_report(value: Any) -> None:
    validate_json_schema(value, REPO_ROOT / "schemas/deployment-artifact-report-v2.schema.json", "artifact report")
    required = {"schema_version", "kind", "status", "artifact_manifest_digest", "manifest_schema_version", "artifact_count",
                "architecture_status", "architecture_checks", "module_inventory_status", "module_signature_status", "module_count",
                "kernel_signer_linkage_status", "module_signature_presence", "module_signature_presence_count", "signer_certificate_sha256",
                "embedded_kernel_trust_status", "live_kernel_acceptance_status",
                "kernel_release", "boot_image", "device_compatibility", "profile_id", "checks", "failures", "blockers", "limits"}
    if not isinstance(value, dict) or set(value) != required or value.get("schema_version") != 2 or value.get("kind") != "guampy-artifact-verification":
        raise ValueError("artifact report schema or fields are unsupported")
    if value.get("status") not in {"verified", "blocked", "invalid"} or not isinstance(value.get("failures"), list) or not isinstance(value.get("blockers"), list):
        raise ValueError("artifact report fields are malformed")


def make_plan(inventory: dict[str, Any], artifact_report: dict[str, Any], profile: dict[str, Any],
              components: list[str], mode: str = "real",
              replacements: list[dict[str, Any]] | None = None, workspace_id: str | None = None) -> dict[str, Any]:
    payload = plan_payload(inventory, artifact_report, profile, components, mode, replacements, workspace_id)
    digest = hashlib.sha256(canonical_json(payload)).hexdigest()
    return {**payload, "plan_sha256": digest,
            "presentation": {"created_utc": datetime.now(timezone.utc).isoformat(),
                             "digest_contract": "SHA-256 of canonical sorted compact JSON excluding plan_sha256 and presentation"}}


def validate_plan(plan: dict[str, Any]) -> str:
    validate_json_schema(plan, REPO_ROOT / "schemas/deployment-plan-v2.schema.json", "deployment plan")
    if plan.get("schema_version") != PLAN_SCHEMA or plan.get("kind") != "guampy-deployment-plan":
        raise ValueError("unsupported deployment plan schema")
    allowed = {"schema_version", "kind", "mode", "profile_id", "target", "components", "operations",
               "backup_requirements", "validation_requirements", "recovery_prerequisites", "hard_blockers",
               "apply_capability", "evidence_assurance", "evidence", "request", "plan_sha256", "presentation"}
    if set(plan) != allowed:
        raise ValueError("deployment plan contains missing or unknown fields")
    evidence, request = plan.get("evidence"), plan.get("request")
    if not isinstance(evidence, dict) or set(evidence) != {"inventory", "artifact_report", "profile"} or \
            not isinstance(request, dict) or set(request) != {"components", "mode", "replacements", "workspace_id"}:
        raise ValueError("deployment plan evidence or request is malformed")
    trusted_profile = read_json(REPO_ROOT / "devices/motorola/guamp/profile.json", "trusted guamp profile")
    if evidence["profile"] != trusted_profile:
        raise ValueError("embedded device profile differs from the repository trust input")
    rebuilt = plan_payload(evidence["inventory"], evidence["artifact_report"], evidence["profile"],
                           request["components"], request["mode"], request["replacements"], request["workspace_id"])
    payload = {k: v for k, v in plan.items() if k not in {"plan_sha256", "presentation"}}
    if payload != rebuilt:
        raise ValueError("deployment plan semantic fields or blockers do not match embedded evidence")
    presentation = plan.get("presentation")
    if (not isinstance(presentation, dict) or set(presentation) != {"created_utc", "digest_contract"} or
            presentation.get("digest_contract") != "SHA-256 of canonical sorted compact JSON excluding plan_sha256 and presentation"):
        raise ValueError("deployment plan presentation metadata is malformed")
    try:
        created = datetime.fromisoformat(presentation["created_utc"].replace("Z", "+00:00"))
    except (ValueError, TypeError, AttributeError):
        raise ValueError("deployment plan timestamp is malformed")
    if created.tzinfo is None:
        raise ValueError("deployment plan timestamp must include a timezone")
    actual = hashlib.sha256(canonical_json(payload)).hexdigest()
    if actual != plan.get("plan_sha256"):
        raise ValueError("deployment plan digest mismatch; plan is stale or modified")
    return actual


def make_approval(plan: dict[str, Any], typed_digest: str, operator: str, lifetime_minutes: int = 30) -> dict[str, Any]:
    digest = validate_plan(plan)
    if plan.get("hard_blockers"):
        raise ValueError("cannot approve a plan with hard safety blockers")
    if typed_digest != digest:
        raise ValueError("typed approval digest does not match the plan")
    if not operator or len(operator) > 80 or any(ord(c) < 32 for c in operator):
        raise ValueError("operator label is required and must be printable")
    if not 1 <= lifetime_minutes <= 120:
        raise ValueError("approval lifetime must be 1..120 minutes")
    created = datetime.now(timezone.utc)
    return {"schema_version": 2, "kind": "guampy-plan-approval", "plan_sha256": digest,
            "operator_label": operator, "created_utc": created.isoformat(),
            "expires_utc": (created + timedelta(minutes=lifetime_minutes)).isoformat(),
            "approval_scope": "exact_plan_digest_only; hard blockers remain non-overridable"}


def validate_approval(plan: dict[str, Any], approval: dict[str, Any]) -> None:
    digest = validate_plan(plan)
    validate_json_schema(approval, REPO_ROOT / "schemas/deployment-approval-v2.schema.json", "approval")
    if not isinstance(approval, dict) or set(approval) != {"schema_version", "kind", "plan_sha256", "operator_label", "created_utc", "expires_utc", "approval_scope"} or \
            approval.get("schema_version") != 2 or approval.get("kind") != "guampy-plan-approval":
        raise ValueError("unsupported approval schema")
    if approval.get("plan_sha256") != digest:
        raise ValueError("approval is stale or bound to a different plan")
    if (not re_full_digest(approval.get("plan_sha256")) or not isinstance(approval.get("operator_label"), str) or
            not approval["operator_label"] or len(approval["operator_label"]) > 80 or
            any(ord(c) < 32 for c in approval["operator_label"]) or
            approval.get("approval_scope") != "exact_plan_digest_only; hard blockers remain non-overridable"):
        raise ValueError("approval contents are malformed")
    try:
        created = datetime.fromisoformat(approval["created_utc"].replace("Z", "+00:00"))
        expires = datetime.fromisoformat(approval["expires_utc"].replace("Z", "+00:00"))
    except (KeyError, ValueError, AttributeError, TypeError) as exc:
        raise ValueError("approval expiry is malformed") from exc
    if created.tzinfo is None or expires.tzinfo is None or expires <= created or \
            created > datetime.now(timezone.utc) + timedelta(minutes=1) or expires - created > timedelta(minutes=120):
        raise ValueError("approval timestamps are malformed")
    if expires <= datetime.now(timezone.utc):
        raise ValueError("approval has expired")
    if plan.get("hard_blockers"):
        raise ValueError("approval cannot override hard safety blockers")
