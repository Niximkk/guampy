#!/usr/bin/env python3
"""Print a deterministic SHA-256 over extracted paths, modes, contents, and symlinks."""
import hashlib
import os
import stat
import sys
from pathlib import Path


def digest(root: Path) -> str:
    root = root.resolve()
    h = hashlib.sha256()
    entries = sorted(root.rglob("*"), key=lambda p: p.relative_to(root).as_posix())
    for path in entries:
        info = path.lstat()
        rel = path.relative_to(root).as_posix().encode()
        kind = b"d" if stat.S_ISDIR(info.st_mode) else b"f" if stat.S_ISREG(info.st_mode) else b"l" if stat.S_ISLNK(info.st_mode) else b"o"
        h.update(kind + b"\0" + rel + b"\0" + format(stat.S_IMODE(info.st_mode), "04o").encode() + b"\0")
        if kind == b"f":
            item = hashlib.sha256()
            with path.open("rb") as stream:
                for block in iter(lambda: stream.read(1024 * 1024), b""):
                    item.update(block)
            h.update(item.digest())
        elif kind == b"l":
            h.update(os.readlink(path).encode())
        h.update(b"\0")
    return h.hexdigest()


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("usage: hash-tree.py DIRECTORY")
    print(digest(Path(sys.argv[1])))
