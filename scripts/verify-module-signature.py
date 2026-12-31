#!/usr/bin/env python3
"""Cryptographically verify Linux module PKCS#7 signatures and their signer."""
import argparse
import struct
import subprocess
import sys
import tempfile
from pathlib import Path

TRAILER = b"~Module signature appended~\n"
HEADER_SIZE = 12


def verify(module: Path, certificate: Path) -> None:
    data = module.read_bytes()
    if len(data) < len(TRAILER) + HEADER_SIZE or not data.endswith(TRAILER):
        raise ValueError(f"{module}: Linux module signature trailer not found")
    header_at = len(data) - len(TRAILER) - HEADER_SIZE
    signature_len = struct.unpack(">I", data[header_at + 8 : header_at + 12])[0]
    signature_at = header_at - signature_len
    if not signature_len or signature_at <= 0:
        raise ValueError(f"{module}: invalid PKCS#7 signature length")
    with tempfile.TemporaryDirectory(prefix="guamp-module-signature-") as temp:
        root = Path(temp)
        payload = root / "payload.ko"
        signature = root / "signature.der"
        trust_cert = root / "signer.pem"
        payload.write_bytes(data[:signature_at])
        signature.write_bytes(data[signature_at:header_at])
        converted = subprocess.run(
            ["openssl", "x509", "-in", str(certificate), "-out", str(trust_cert)],
            capture_output=True,
            check=False,
        )
        if converted.returncode:
            converted = subprocess.run(
                ["openssl", "x509", "-inform", "DER", "-in", str(certificate), "-out", str(trust_cert)],
                capture_output=True,
                check=False,
            )
        if converted.returncode:
            raise ValueError(f"{certificate}: cannot decode X.509 signer certificate")
        result = subprocess.run(
            [
                "openssl", "cms", "-verify", "-binary", "-inform", "DER",
                "-in", str(signature), "-content", str(payload),
                "-certfile", str(trust_cert), "-CAfile", str(trust_cert),
                "-purpose", "any", "-out", "/dev/null",
            ],
            text=True,
            capture_output=True,
            check=False,
        )
        if result.returncode:
            detail = (result.stderr or result.stdout).strip()
            raise ValueError(f"{module}: PKCS#7 verification failed: {detail}")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--certificate", required=True, type=Path)
    parser.add_argument("module", nargs="+", type=Path)
    args = parser.parse_args()
    if not args.certificate.is_file():
        parser.error("certificate must be a readable public X.509 certificate")
    try:
        for module in args.module:
            verify(module, args.certificate)
            print(f"verified {module.name}")
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        print(f"error: {error}", file=sys.stderr)
        return 4
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
