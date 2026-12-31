#!/usr/bin/env python3
"""Validate hashes and ARM64 ELF/module metadata using local binutils."""
import argparse, hashlib, json, re, subprocess, sys
from pathlib import Path
def sha(path):
    h=hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda:f.read(1024*1024),b""): h.update(block)
    return h.hexdigest()
def main():
    p=argparse.ArgumentParser(); p.add_argument("manifest",type=Path); p.add_argument("--artifact-path",action="append",default=[],metavar="KEY=FILE",help="local file corresponding to an artifact manifest entry"); p.add_argument("--elf",action="append",default=[],help="artifact key expected to be AArch64 ELF"); p.add_argument("--module",action="append",default=[],help="artifact key expected to be a signed kernel module"); p.add_argument("--vermagic"); p.add_argument("--json",action="store_true"); a=p.parse_args()
    m=json.loads(a.manifest.read_text()); failures=[]; paths={}
    for item in a.artifact_path:
        if "=" not in item: failures.append(f"invalid --artifact-path: {item}"); continue
        key,value=item.split("=",1); paths[key]=Path(value)
    for key,item in m.get("artifacts",{}).items():
        path=paths.get(key)
        if path is None: failures.append(f"{key}: no local --artifact-path supplied"); continue
        if not path.is_file(): failures.append(f"{key}: file not found: {path}"); continue
        h=sha(path)
        if h != item["sha256"]: failures.append(f"{key}: SHA-256 mismatch")
    for key in a.elf:
        item=m.get("artifacts",{}).get(key)
        if not item: failures.append(f"{key}: missing artifact entry"); continue
        path=paths.get(key)
        if path is None or not path.is_file(): failures.append(f"{key}: provide an existing --artifact-path"); continue
        out=subprocess.run(["readelf","-h",str(path)],text=True,capture_output=True)
        if out.returncode or "AArch64" not in out.stdout: failures.append(f"{key}: not a valid AArch64 ELF")
    for key in a.module:
        item=m.get("artifacts",{}).get(key); path=paths.get(key)
        if not item or path is None or not path.is_file(): failures.append(f"{key}: provide an existing --artifact-path"); continue
        info=subprocess.run(["modinfo",str(path)],text=True,capture_output=True)
        if info.returncode: failures.append(f"{key}: modinfo failed"); continue
        fields=dict(line.split(":",1) for line in info.stdout.splitlines() if ":" in line)
        if not fields.get("sig_id"): failures.append(f"{key}: module signature metadata missing")
        if a.vermagic and not fields.get("vermagic","").startswith(a.vermagic): failures.append(f"{key}: vermagic mismatch")
    report={"schema_version":1,"manifest":a.manifest.name,"artifact_count":len(m.get("artifacts",{})),"validated_artifacts":sorted(paths),"failures":failures,"status":"valid" if not failures else "invalid"}
    if a.json: print(json.dumps(report,indent=2,sort_keys=True))
    elif failures: print("\n".join(f"FAIL: {x}" for x in failures))
    else: print("Manifest hashes passed. ELF/module validation ran only for explicitly selected keys.")
    return 0 if not failures else 4
if __name__=="__main__": sys.exit(main())
