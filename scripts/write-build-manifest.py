#!/usr/bin/env python3
"""Write a privacy-conscious JSON provenance manifest from explicit inputs."""
import argparse, hashlib, json, os, platform, subprocess, sys
import re
from pathlib import Path

def sha(path):
    h=hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda:f.read(1024*1024),b""): h.update(block)
    return h.hexdigest()
def redact_command(command):
    marker="__GUAMP_URL_SEPARATOR__"
    command=command.replace("://",marker)
    command=re.sub(r'(?<![A-Za-z0-9_])/(?:[^\s"\'=]+(?:/[^\s"\'=]+)*)',"<absolute-path>",command)
    return command.replace(marker,"://")
def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("--output",required=True,type=Path)
    p.add_argument("--source",action="append",default=[],metavar="NAME=GIT_DIR")
    p.add_argument("--artifact",action="append",default=[],metavar="NAME=FILE")
    p.add_argument("--tool",action="append",default=[],metavar="NAME=COMMAND")
    p.add_argument("--input",action="append",default=[],metavar="NAME=FILE")
    p.add_argument("--build-command",action="append",default=[],help="record a build invocation/flags string without shell expansion")
    a=p.parse_args(); os_release={}
    try:
        for line in Path("/etc/os-release").read_text().splitlines():
            if "=" in line:
                k,v=line.split("=",1); os_release[k]=v.strip().strip('"')
    except OSError: pass
    data={"schema_version":1,"manifest_kind":"build-provenance","reproducibility_claim":"functional inputs recorded; byte-identical output is not implied","host":{"system":platform.system(),"machine":platform.machine(),"kernel":platform.release(),"distribution_id":os_release.get("ID","unknown"),"distribution_version":os_release.get("VERSION_ID","unknown")},"build_commands":[redact_command(x) for x in a.build_command],"sources":{},"tools":{},"inputs":{},"artifacts":{}}
    def pairs(items):
        for item in items:
            if "=" not in item: raise ValueError(f"expected NAME=VALUE, got {item}")
            yield item.split("=",1)
    for name,raw in pairs(a.source):
        path=Path(raw).resolve(); rev=subprocess.check_output(["git","-C",str(path),"rev-parse","HEAD"],text=True).strip()
        dirty=bool(subprocess.check_output(["git","-C",str(path),"status","--porcelain","--untracked-files=normal"],text=True).strip())
        data["sources"][name]={"revision":rev,"worktree_dirty":dirty}
    for name,raw in pairs(a.tool):
        cmd=raw.split()
        result=subprocess.run(cmd+["--version"],capture_output=True,text=True,timeout=10)
        if result.returncode != 0:
            result=subprocess.run(cmd+["version"],capture_output=True,text=True,timeout=10)
        data["tools"][name]={"command":Path(cmd[0]).name,"version_output":(result.stdout or result.stderr).splitlines()[:3],"version_exit_code":result.returncode}
    for kind,items in (("inputs",a.input),("artifacts",a.artifact)):
        for name,raw in pairs(items):
            path=Path(raw).resolve(strict=True)
            if not path.is_file(): raise ValueError(f"not a regular file: {path}")
            data[kind][name]={"sha256":sha(path),"size_bytes":path.stat().st_size}
    a.output.parent.mkdir(parents=True,exist_ok=True)
    a.output.write_text(json.dumps(data,indent=2,sort_keys=True)+"\n")
    print(str(a.output))
if __name__=="__main__":
    try: main()
    except (OSError,ValueError,subprocess.SubprocessError) as e: print(f"error: {e}",file=sys.stderr); sys.exit(2)
