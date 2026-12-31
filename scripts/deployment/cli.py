"""CLI implementation. Real apply and recovery deliberately have no transport path."""
from __future__ import annotations

import argparse
import json
import os
import re
import sys
from pathlib import Path
from typing import Any

from .artifacts import verify_artifacts
from .reattest import reattest_legacy_alpha3
from .backup import backup_plan, create_fixture_backup, validate_backup
from .core import REPO_ROOT, read_json, safe_external_destination, write_json_atomic, redact_transport_error
from .inventory import collect_inventory
from .fixture import initialize as initialize_fixture, open_workspace, capture_replacements
from .planning import make_approval, make_plan, validate_approval, validate_plan
from .transaction import recover_simulated_transaction, simulate_atomic_replace
from .transport import ADBTransport, DeviceAccessError, SSHTransport


class PrivateSafeArgumentParser(argparse.ArgumentParser):
    def error(self, message: str) -> None:
        self.print_usage(sys.stderr)
        self.exit(2, f"{self.prog}: error: {redact_transport_error(message)}\n")


def _profile(path: Path | None) -> dict[str, Any]:
    return read_json(path or REPO_ROOT / "devices/motorola/guamp/profile.json", "device profile")


def _write_external(path: Path, value: dict[str, Any]) -> Path:
    dest = safe_external_destination(path)
    if not dest.parent.exists():
        dest.parent.mkdir(parents=True, mode=0o700)
    if dest.parent.is_symlink() or (dest.parent.stat().st_mode & 0o077):
        raise ValueError("output parent directory must be private (mode 0700 or stricter)")
    write_json_atomic(dest, value, 0o600)
    return dest


def _print(value: dict[str, Any], as_json: bool) -> None:
    if as_json:
        print(json.dumps(value, indent=2, sort_keys=True))
    else:
        print(f"status: {value.get('status', 'unknown')}")
        if value.get("plan_sha256"):
            print(f"plan SHA-256: {value['plan_sha256']}")
        for key in ("hard_blockers", "failures", "blockers"):
            for item in value.get(key, []):
                print(f"blocked: {item}")


def _parse_replacements(items: list[str]) -> list[dict[str, str]]:
    replacements = []
    for value in items:
        if "=" not in value:
            raise ValueError("--replace must be SOURCE_REL=TARGET_REL")
        source, target = value.split("=", 1)
        replacements.append({"source": source, "target": target})
    return replacements


def _transport(args: argparse.Namespace):
    if args.transport == "ssh":
        if not args.target:
            raise ValueError("SSH inventory requires --target (an SSH config alias or user@host)")
        return SSHTransport(args.target, args.ssh_executable, args.identity, args.ssh_config, args.timeout)
    if not args.adb:
        raise ValueError("ADB inventory requires --adb PATH; adb root is never used")
    return ADBTransport(args.adb, args.serial, args.timeout)


def cmd_inspect(args: argparse.Namespace) -> int:
    profile = _profile(args.profile)
    inventory = collect_inventory(_transport(args), profile)
    output = _write_external(args.output, inventory)
    summary = {"schema_version": inventory["schema_version"], "kind": inventory["kind"],
               "status": inventory["compatibility"]["status"], "output": str(output),
               "device": {k: inventory["device"].get(k) for k in ("model", "codename", "android_release", "architecture", "kernel_release")},
               "firmware_family_match": inventory["firmware"]["profile_family_match_status"],
               "raw_fingerprint_in_output": inventory["firmware"]["raw_fingerprint_redacted"],
               "hard_blockers": inventory["compatibility"]["hard_blockers"]}
    _print(summary, args.json)
    return 0 if summary["status"] == "compatible" else 3


def cmd_fixture_init(args: argparse.Namespace) -> int:
    workspace = initialize_fixture(args.path)
    _print({"status": "initialized", "simulation_only": True, "workspace_id": workspace.workspace_id,
            "path": str(workspace.root)}, args.json)
    return 0


def cmd_verify_artifacts(args: argparse.Namespace) -> int:
    inventory = read_json(args.inventory, "device inventory") if args.inventory else None
    profile = _profile(args.profile)
    result = verify_artifacts(args.manifest, args.root, inventory=inventory,
                              module_certificate=args.module_certificate, profile=profile)
    if args.output:
        output = _write_external(args.output, result)
        result["output"] = str(output)
    _print(result, args.json)
    return 0 if result["status"] == "verified" else 4 if result["status"] == "invalid" else 3


def cmd_reattest_alpha3(args: argparse.Namespace) -> int:
    report = reattest_legacy_alpha3(args.manifest, args.root, _profile(args.profile))
    dest = safe_external_destination(args.output, REPO_ROOT)
    root = args.root.resolve(strict=True)
    if dest.exists() or dest.is_symlink() or dest == root or root in dest.resolve(strict=False).parents:
        raise ValueError("reattestation output must be a new file outside the repository and artifact root")
    output = _write_external(dest, report)
    _print({"status": report["deployment_status"], "historical_integrity": report["historical_integrity"],
            "module_evidence": report["module_evidence"], "boot_image": report["boot_image"],
            "output": "protected external report written"}, args.json)
    return 0 if not report["historical_integrity"]["mismatches"] else 4


def cmd_plan(args: argparse.Namespace) -> int:
    inventory = read_json(args.inventory, "device inventory")
    profile = _profile(args.profile)
    report = verify_artifacts(args.manifest, args.root, inventory=inventory,
                              module_certificate=args.module_certificate, profile=profile)
    pairs = _parse_replacements(args.replace)
    workspace = None
    replacements = []
    if args.simulation:
        if not args.fixture or not pairs:
            raise ValueError("simulation plans require --fixture and one or more --replace operations")
        workspace = open_workspace(args.fixture)
        replacements = capture_replacements(workspace, pairs)
    if not args.simulation and pairs:
        raise ValueError("--replace is available only with --simulation")
    plan = make_plan(inventory, report, profile, args.component or ["runtime", "kernel", "boot"],
                     "simulation" if args.simulation else "real", replacements,
                     workspace.workspace_id if workspace else None)
    output = _write_external(args.output, plan)
    _print(dict(plan, output=str(output)), args.json)
    return 0 if not plan["hard_blockers"] else 3


def cmd_approve(args: argparse.Namespace) -> int:
    plan = read_json(args.plan, "deployment plan")
    approval = make_approval(plan, args.digest, args.operator, args.lifetime_minutes)
    output = _write_external(args.output, approval)
    _print({"status": "approved_for_exact_digest", "plan_sha256": approval["plan_sha256"], "output": str(output),
            "hard_blockers_are_non_overridable": True}, args.json)
    return 0


def cmd_backup(args: argparse.Namespace) -> int:
    plan = read_json(args.plan, "deployment plan")
    digest = validate_plan(plan)
    dest = safe_external_destination(args.destination)
    if args.fixture:
        if not args.fixture_file:
            raise ValueError("fixture backup requires at least one --fixture-file")
        workspace = open_workspace(args.fixture)
        approval = read_json(args.approval, "fixture backup approval") if args.approval else {}
        validate_approval(plan, approval)
        if plan.get("mode") != "simulation" or plan.get("request", {}).get("workspace_id") != workspace.workspace_id:
            raise ValueError("fixture backup requires an approved simulation plan bound to this workspace")
        if dest.parent != workspace.backup:
            raise ValueError("fixture backup destination must be a new child of the fixture backup subtree")
        manifest = create_fixture_backup(workspace, dest, args.fixture_file, plan=plan, approval=approval)
        result = {"status": "verified", "simulation": True, "manifest": manifest,
                  "verification": validate_backup(workspace, dest, expected_plan_digest=digest)}
        _print(result, args.json)
        return 0
    if dest.exists():
        raise ValueError("backup plan destination must not already exist; choose a new protected directory")
    dest.mkdir(parents=True, mode=0o700)
    os.chmod(dest, 0o700)
    record = backup_plan(plan, dest, REPO_ROOT)
    output = _write_external(dest / "backup-plan.json", record)
    _print({"status": "planned", "execution": "not_performed", "output": str(output),
            "note": "Real device backup reads are not executed by this alpha.4 command."}, args.json)
    return 0


def cmd_apply(args: argparse.Namespace) -> int:
    plan = read_json(args.plan, "deployment plan")
    digest = validate_plan(plan)
    approval = read_json(args.approval, "plan approval") if args.approval else {}
    validate_approval(plan, approval)
    if plan.get("hard_blockers"):
        raise ValueError("hard safety blockers remain; approval cannot override them")
    if not args.simulate:
        # Fail before creating any transport. There is no device mutation implementation.
        raise ValueError("real device apply is disabled in alpha.4; no transport command was issued")
    if plan.get("mode") != "simulation" or not args.fixture:
        raise ValueError("simulated apply requires a simulation plan and initialized --fixture")
    workspace = open_workspace(args.fixture)
    journal = simulate_atomic_replace(workspace, plan, approval, fault_after=args.interrupt_after)
    _print({"status": journal["state"], "simulation": True, "plan_sha256": digest}, args.json)
    return 0


def cmd_validate(args: argparse.Namespace) -> int:
    inventory = read_json(args.inventory, "device inventory")
    if inventory.get("schema_version") != 1 or inventory.get("kind") != "guampy-device-inventory":
        raise ValueError("unsupported device inventory schema")
    runtime = inventory.get("runtime", {})
    services = runtime.get("services", {})
    required = ["dockerd", "containerd", "guamp-netd", "dropbear"]
    versions = runtime.get("versions", {})
    binaries = runtime.get("binaries", {})
    checks = [{"name": "selinux", "status": "verified" if inventory.get("security", {}).get("selinux") == "Enforcing" else "incompatible"},
              {"name": "cgroup_layout", "status": inventory.get("cgroups", {}).get("status", "unknown")},
              {"name": "docker_data_root", "status": "verified" if runtime.get("docker_root_persistent") else "unknown"},
              {"name": "containers", "status": "verified" if isinstance(runtime.get("containers_running"), int) and isinstance(runtime.get("containers_total"), int) and 0 <= runtime["containers_running"] <= runtime["containers_total"] else "unknown"},
              {"name": "volumes", "status": "verified" if isinstance(runtime.get("volume_count"), int) and runtime["volume_count"] >= 0 else "unknown"},
              {"name": "runtime_versions", "status": "verified" if versions and all(isinstance(v, str) and v not in ("", "unknown", "unavailable") for v in versions.values()) else "unknown"},
              {"name": "runtime_binary_hashes", "status": "verified" if binaries and all(re.fullmatch(r"[0-9a-f]{64}", str(v.get("sha256") or "")) for v in binaries.values()) else "unknown"}]
    expected_namespaces = {"dockerd_containerd": "same", "dockerd_guamp-netd": "different",
                           "dockerd_dropbear": "different", "guamp-netd_dropbear": "same"}
    namespace_values = runtime.get("namespace_relations", {})
    ns_states = [namespace_values.get(key) for key in expected_namespaces]
    if any(value not in ("same", "different") for value in ns_states):
        ns_status = "unknown"
    elif all(namespace_values[key] == expected for key, expected in expected_namespaces.items()):
        ns_status = "verified"
    else:
        ns_status = "incompatible"
    checks.append({"name": "namespace_relationships", "status": ns_status})
    tailnet_ns = namespace_values.get("dockerd_tailscaled", "unknown")
    checks.append({"name": "optional_tailscale_namespace", "status": "verified" if tailnet_ns == "different" else "unknown",
                   "required_for_validity": False})
    checks.extend({"name": "service_" + name, "status": "verified" if services.get(name) == "running" else "unavailable"} for name in required)
    checks.append({"name": "optional_service_tailscaled", "status": "verified" if services.get("tailscaled") == "running" else "unknown",
                   "required_for_validity": False})
    if bool(args.manifest) != bool(args.root):
        raise ValueError("--manifest and --root must be provided together")
    if args.manifest:
        artifacts = verify_artifacts(args.manifest, args.root, inventory=inventory, profile=_profile(args.profile))
        checks.append({"name": "artifact_manifest", "status": "verified" if artifacts["status"] == "verified" else artifacts["status"],
                       "artifact_manifest_digest": artifacts["artifact_manifest_digest"]})
        suffixes = {"docker": "/homeserver/bin/docker", "dockerd": "/homeserver/lab/bin/dockerd",
                    "containerd": "/homeserver/lab/bin/containerd", "shim": "/homeserver/lab/bin/containerd-shim-runc-v2",
                    "runc": "/homeserver/lab/bin/runc-guamp", "netd": "/homeserver/lab/bin/guamp-netd",
                    "bash": "/homeserver/ssh/bin/bash", "dropbear": "/homeserver/ssh/bin/dropbear"}
        for name, suffix in suffixes.items():
            candidates = [item.get("sha256") for item in artifacts.get("checks", [])
                          if item.get("kind") == "file" and item.get("path", "").endswith(suffix)]
            observed = binaries.get(name, {}).get("sha256")
            match = len(candidates) == 1 and observed == candidates[0]
            checks.append({"name": "installed_hash_" + name,
                           "status": "verified" if match else "incompatible" if candidates and observed else "unknown"})
    required_checks = [x for x in checks if x.get("required_for_validity", True)]
    status = "valid" if all(x["status"] == "verified" for x in required_checks) else "blocked"
    report = {"schema_version": 1, "kind": "guampy-read-only-validation", "status": status, "scope": "local_device_state_only",
              "checks": checks, "external_networking": {"peer_tested": False, "exit_node_tested": False,
              "remote_dns_tested": False, "subnet_route_tested": False},
              "pre_unlock_startup": "not_verified"}
    _print(report, args.json)
    return 0 if status == "valid" else 3


def cmd_recover(args: argparse.Namespace) -> int:
    if not args.simulate:
        raise ValueError("real device recovery is disabled in alpha.4; use a separately verified physical recovery path")
    if not args.journal or not args.fixture:
        raise ValueError("simulated recovery requires --fixture and --journal")
    workspace = open_workspace(args.fixture)
    result = recover_simulated_transaction(workspace, args.journal)
    _print({"status": result["status"], "changed": result["changed"], "simulation": True}, args.json)
    return 0


def parser() -> argparse.ArgumentParser:
    ap = PrivateSafeArgumentParser(prog="guampy deploy", description="Fail-closed assisted deployment planning. Real device apply/recovery remain disabled.")
    sub = ap.add_subparsers(dest="action", required=True)
    fixture_init = sub.add_parser("fixture-init", help="initialize a new disposable host simulation workspace")
    fixture_init.add_argument("--path", type=Path, required=True)
    fixture_init.add_argument("--json", action="store_true")
    fixture_init.set_defaults(func=cmd_fixture_init)
    inspect = sub.add_parser("inspect-device", help="collect sanitized read-only Android inventory")
    inspect.add_argument("--transport", choices=("ssh", "adb"), default="ssh")
    inspect.add_argument("--target", help="SSH config alias or user@host; never stored in inventory")
    inspect.add_argument("--ssh-executable", default="ssh")
    inspect.add_argument("--ssh-config")
    inspect.add_argument("--identity", help="external SSH identity path; never copied or stored")
    inspect.add_argument("--adb", help="explicit ADB executable; uses su -c, never adb root")
    inspect.add_argument("--serial", help="explicit ADB selector; never stored")
    inspect.add_argument("--timeout", type=int, default=30)
    inspect.add_argument("--profile", type=Path)
    inspect.add_argument("--output", type=Path, required=True, help="sensitive inventory file outside repository, mode 0600")
    inspect.add_argument("--json", action="store_true")
    inspect.set_defaults(func=cmd_inspect)

    verify = sub.add_parser("verify-artifacts", help="verify alpha.3 build manifest outputs, modes, modules, and boot capacity")
    verify.add_argument("--manifest", type=Path, required=True)
    verify.add_argument("--root", type=Path, required=True)
    verify.add_argument("--inventory", type=Path)
    verify.add_argument("--module-certificate", type=Path)
    verify.add_argument("--profile", type=Path)
    verify.add_argument("--output", type=Path)
    verify.add_argument("--json", action="store_true")
    verify.set_defaults(func=cmd_verify_artifacts)

    reattest = sub.add_parser("reattest-alpha3", help="read-only legacy manifest hash and current metadata re-attestation")
    reattest.add_argument("--manifest", type=Path, required=True)
    reattest.add_argument("--root", type=Path, required=True)
    reattest.add_argument("--profile", type=Path)
    reattest.add_argument("--output", type=Path, required=True, help="new report path outside repository and artifact root")
    reattest.add_argument("--json", action="store_true")
    reattest.set_defaults(func=cmd_reattest_alpha3)

    plan = sub.add_parser("plan", help="create deterministic digest-bound deployment plan")
    plan.add_argument("--inventory", type=Path, required=True)
    plan.add_argument("--manifest", type=Path, required=True)
    plan.add_argument("--root", type=Path, required=True)
    plan.add_argument("--module-certificate", type=Path)
    plan.add_argument("--profile", type=Path)
    plan.add_argument("--component", action="append", choices=("runtime", "kernel", "boot"))
    plan.add_argument("--simulation", action="store_true", help="plan fixture-only simulated operations")
    plan.add_argument("--fixture", type=Path, help="initialized disposable fixture workspace")
    plan.add_argument("--replace", action="append", default=[], metavar="SOURCE_REL=TARGET_REL",
                      help="fixture-only replacement included in the plan digest; requires --simulation")
    plan.add_argument("--output", type=Path, required=True)
    plan.add_argument("--json", action="store_true")
    plan.set_defaults(func=cmd_plan)

    approve = sub.add_parser("approve", help="record operator approval for an exact plan SHA-256")
    approve.add_argument("--plan", type=Path, required=True)
    approve.add_argument("--digest", required=True)
    approve.add_argument("--operator", required=True)
    approve.add_argument("--lifetime-minutes", type=int, default=30)
    approve.add_argument("--output", type=Path, required=True)
    approve.add_argument("--json", action="store_true")
    approve.set_defaults(func=cmd_approve)

    backup = sub.add_parser("backup", help="write an external backup plan; fixture execution is simulation-only")
    backup.add_argument("--plan", type=Path, required=True)
    backup.add_argument("--destination", type=Path, required=True)
    backup.add_argument("--fixture", type=Path, help="initialized disposable fixture workspace")
    backup.add_argument("--fixture-file", action="append", default=[])
    backup.add_argument("--approval", type=Path, help="required for fixture backup execution")
    backup.add_argument("--json", action="store_true")
    backup.set_defaults(func=cmd_backup)

    apply = sub.add_parser("apply", help="real device apply is blocked; fixture-only atomic replacement is supported")
    apply.add_argument("--plan", type=Path, required=True)
    apply.add_argument("--approval", type=Path, required=True)
    apply.add_argument("--simulate", action="store_true")
    apply.add_argument("--fixture", type=Path)
    apply.add_argument("--interrupt-after", type=int, help=argparse.SUPPRESS)
    apply.add_argument("--json", action="store_true")
    apply.set_defaults(func=cmd_apply)

    validate = sub.add_parser("validate", help="read-only local service and persistence validation from inventory")
    validate.add_argument("--inventory", type=Path, required=True)
    validate.add_argument("--manifest", type=Path, help="optional alpha.3 build manifest for installed binary hash comparison")
    validate.add_argument("--root", type=Path, help="artifact root paired with --manifest")
    validate.add_argument("--profile", type=Path)
    validate.add_argument("--json", action="store_true")
    validate.set_defaults(func=cmd_validate)

    recover = sub.add_parser("recover", help="real device recovery is blocked; simulated journals can be rolled back")
    recover.add_argument("--simulate", action="store_true")
    recover.add_argument("--fixture", type=Path)
    recover.add_argument("--journal", type=Path)
    recover.add_argument("--json", action="store_true")
    recover.set_defaults(func=cmd_recover)
    return ap


def main(argv: list[str] | None = None) -> int:
    try:
        args = parser().parse_args(argv)
        return args.func(args)
    except DeviceAccessError as exc:
        print(f"guampy deploy: device access failed: {redact_transport_error(str(exc))}", file=sys.stderr)
        return 5
    except (OSError, ValueError, KeyError, TypeError) as exc:
        print(f"guampy deploy: blocked: {redact_transport_error(str(exc))}", file=sys.stderr)
        return 3
