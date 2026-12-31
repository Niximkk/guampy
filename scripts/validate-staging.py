#!/usr/bin/env python3
"""Validate a host-only Guampy stage tree, hashes, and sanitized configs."""
import argparse, hashlib, json, os, sys
from pathlib import Path, PurePosixPath

REQUIRED = [
    "data/adb/homeserver/bin/docker",
    "data/adb/homeserver/lab/bin/dockerd",
    "data/adb/homeserver/lab/bin/containerd",
    "data/adb/homeserver/lab/bin/containerd-shim-runc-v2",
    "data/adb/homeserver/lab/bin/runc-guamp",
    "data/adb/homeserver/lab/bin/guamp-netd",
    "data/adb/homeserver/lab/config/containerd.toml",
    "data/adb/homeserver/lab/config/netd.json",
    "data/adb/homeserver/ssh/guampy-version",
    "data/adb/homeserver/ssh/bin/dropbear",
    "data/adb/homeserver/ssh/bin/dropbearkey",
    "data/adb/homeserver/ssh/bin/guampy-motd",
    "data/adb/homeserver/ssh/bin/guampy-hostname",
    "data/adb/homeserver/ssh/bin/docker",
    "data/adb/homeserver/ssh/bin/docker-compose",
    "data/adb/homeserver/ssh/bin/scp",
    "data/adb/homeserver/ssh/configure-admin-username.sh",
    "data/adb/homeserver/ssh/configure-prompt-hostname.sh",
    "data/adb/homeserver/ssh/configure-shell-environment.sh",
    "data/adb/homeserver/ssh/share/shell/.profile",
    "data/adb/homeserver/ssh/share/shell/.bash_profile",
    "data/adb/homeserver/ssh/share/shell/.bashrc",
    "data/adb/homeserver/ssh/share/shell/.inputrc",
    "data/adb/service.d/guamp-lab.sh",
    "data/adb/service.d/guamp-ssh.sh",
    "SHA256SUMS",
]
def sha(path):
    h=hashlib.sha256()
    with path.open("rb") as f:
        for b in iter(lambda:f.read(1024*1024),b""): h.update(b)
    return h.hexdigest()
def main():
    p=argparse.ArgumentParser(); p.add_argument("stage",type=Path); p.add_argument("--json",action="store_true"); a=p.parse_args(); root=a.stage.resolve(); failures=[]; checks=[]
    for rel in REQUIRED:
        target=root/rel
        ok=target.is_file()
        checks.append({"name":"required_file","path":rel,"status":"ok" if ok else "missing"})
        if not ok: failures.append(f"missing required staged file: {rel}")
        elif ("/bin/" in rel or rel.startswith("data/adb/service.d/") or rel.endswith(".sh")) and not os.access(target,os.X_OK):
            failures.append(f"staged executable lacks execute permission: {rel}")
    netd=root/"data/adb/homeserver/lab/config/netd.json"
    if netd.is_file():
        try: json.loads(netd.read_text())
        except (OSError,json.JSONDecodeError) as e: failures.append(f"netd config is invalid JSON: {e}")
    bash=root/"data/adb/homeserver/ssh/bin/bash"
    launcher=root/"data/adb/homeserver/ssh/bin/guampy-shell"
    if bash.exists() and not launcher.is_file(): failures.append("native Bash is staged without the Android login-shell launcher")
    sums=root/"SHA256SUMS"
    if sums.is_file():
        listed=set()
        for no,line in enumerate(sums.read_text(errors="replace").splitlines(),1):
            parts=line.split(None,1)
            if len(parts)!=2 or len(parts[0])!=64: failures.append(f"invalid SHA256SUMS entry at line {no}"); continue
            rel=parts[1].lstrip("* "); path=PurePosixPath(rel)
            if path.is_absolute() or ".." in path.parts: failures.append(f"unsafe checksum path at line {no}"); continue
            listed.add(rel); target=root.joinpath(*path.parts)
            if not target.is_file() or sha(target)!=parts[0]: failures.append(f"checksum mismatch or missing file: {rel}")
        for rel in REQUIRED:
            if rel != "SHA256SUMS" and rel not in listed: failures.append(f"required file omitted from SHA256SUMS: {rel}")
    report={"schema_version":1,"stage":root.name,"read_only":True,"checks":checks,"failures":failures,"status":"valid" if not failures else "invalid"}
    print(json.dumps(report,indent=2,sort_keys=True) if a.json else report["status"]+ ("\n"+"\n".join(failures) if failures else ""))
    return 0 if not failures else 4
if __name__=="__main__": sys.exit(main())
