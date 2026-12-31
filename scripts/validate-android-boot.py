#!/usr/bin/env python3
"""Validate an Android boot v2 image structure and a qualified size bound."""
from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))
from deployment.bootimg import BootImageError, check_capacity, inspect_boot_image  # noqa: E402


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--image", type=Path, required=True)
    parser.add_argument("--capacity-bytes", type=int)
    parser.add_argument("--capacity-evidence", default="unknown",
                        choices=("profile_declared", "historically_observed", "freshly_observed", "unknown"))
    parser.add_argument("--json", action="store_true")
    args = parser.parse_args(argv)
    try:
        info = inspect_boot_image(args.image)
        capacity = check_capacity(info, args.capacity_bytes, evidence=args.capacity_evidence)
        report = {"schema_version": 1, "kind": "guampy-boot-image-validation",
                  "structural_status": "valid", "capacity": capacity,
                  "deployment_compatibility": "blocked" if capacity["status"] != "fits_observed_capacity" else "not_established",
                  "limits": ["partition fit does not establish firmware provenance, AVB verification, or boot compatibility"]}
        report["image"] = info
        status = 0 if capacity["status"] == "fits_observed_capacity" else 3
    except (OSError, BootImageError) as exc:
        report = {"schema_version": 1, "kind": "guampy-boot-image-validation",
                  "structural_status": "invalid", "error": str(exc), "deployment_compatibility": "blocked"}
        status = 4
    if args.json:
        print(json.dumps(report, sort_keys=True, indent=2))
    elif status:
        message = report.get("error") or report.get("capacity", {}).get("reason") or report.get("capacity", {}).get("status", "blocked")
        print(message, file=sys.stderr)
    else:
        print(f"Android boot v2 structure valid; image fits {args.capacity_evidence} capacity. Deployment compatibility remains unestablished.")
    return status


if __name__ == "__main__":
    raise SystemExit(main())
