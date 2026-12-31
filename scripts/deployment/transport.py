"""Read-only SSH and ADB command construction with strict input handling."""
from __future__ import annotations

import re
import shlex
import shutil
import subprocess
from pathlib import Path
from typing import Protocol

from .core import redact_transport_error


class Transport(Protocol):
    kind: str
    def read(self, script: str) -> str: ...


class DeviceAccessError(ValueError):
    """A read-only device query could not complete."""


def ssh_argv(executable: str, target: str, script: str, *, identity: str | None = None,
             config: str | None = None, connect_timeout: int = 10) -> list[str]:
    if not re.fullmatch(r"[A-Za-z0-9_.@:-]+", target) or target.startswith("-"):
        raise ValueError("SSH target must be an alias or user@host token without shell syntax")
    if not 1 <= connect_timeout <= 60:
        raise ValueError("SSH connect timeout must be between 1 and 60 seconds")
    argv = [executable, "-T", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes",
            "-oIdentitiesOnly=yes", f"-oConnectTimeout={connect_timeout}"]
    if config:
        argv.extend(["-F", config])
    if identity:
        argv.extend(["-i", identity])
    argv.extend([target, "sh -c " + shlex.quote(script)])
    return argv


def _resolve_executable(value: str, label: str) -> str:
    resolved = shutil.which(value) if not Path(value).is_file() else value
    if not resolved:
        raise ValueError(f"{label} executable not found; set the explicit executable option")
    return resolved


class SSHTransport:
    kind = "ssh"

    def __init__(self, target: str, executable: str = "ssh", identity: str | None = None,
                 config: str | None = None, timeout: int = 30):
        if not 1 <= timeout <= 300:
            raise ValueError("SSH timeout must be between 1 and 300 seconds")
        if target.startswith("-"):
            raise ValueError("SSH target cannot begin with an option prefix")
        self.executable = _resolve_executable(executable, "SSH")
        self.target, self.identity, self.config, self.timeout = target, identity, config, timeout

    def read(self, script: str) -> str:
        argv = ssh_argv(self.executable, self.target, script, identity=self.identity,
                        config=self.config, connect_timeout=min(self.timeout, 60))
        return _run_readonly(argv, self.timeout, "SSH", (self.target, self.identity or "", self.config or ""))


class ADBTransport:
    kind = "adb"

    def __init__(self, executable: str = "adb", serial: str | None = None, timeout: int = 30):
        if not 1 <= timeout <= 300:
            raise ValueError("ADB timeout must be between 1 and 300 seconds")
        self.executable = _resolve_executable(executable, "ADB")
        self.timeout, self.serial = timeout, serial
        if serial and not re.fullmatch(r"[A-Za-z0-9._:-]+", serial):
            raise ValueError("ADB serial contains unsupported characters")

    def read(self, script: str) -> str:
        if self.serial:
            selector = ["-s", self.serial]
        else:
            devices = _run_readonly([self.executable, "devices"], 15, "ADB")
            rows = [line.split()[0] for line in devices.splitlines()[1:]
                    if "\tdevice" in line and line.split()]
            if len(rows) != 1:
                raise ValueError(f"ADB expected one authorized device, found {len(rows)}")
            selector = ["-s", rows[0]]
            self.serial = rows[0]
        # Magisk su is required. Never call `adb root`.
        remote = "sh -c " + shlex.quote(script)
        su_arg = "su -c " + shlex.quote(remote)
        return _run_readonly([self.executable, *selector, "shell", su_arg], self.timeout, "ADB", (self.serial or "",))


class FastbootTransport:
    """Fastboot is deliberately unavailable to deployment code."""
    kind = "fastboot"

    @staticmethod
    def reject(*_args: object, **_kwargs: object) -> None:
        raise PermissionError("Fastboot inventory/mutation is not enabled by Guampy deployment")


def _run_readonly(argv: list[str], timeout: int, label: str, redactions: tuple[str, ...] = ()) -> str:
    try:
        result = subprocess.run(argv, capture_output=True, text=True, timeout=timeout, check=False)
    except subprocess.TimeoutExpired as exc:
        raise DeviceAccessError(f"{label} read-only command timed out after {timeout} seconds") from exc
    except OSError as exc:
        raise DeviceAccessError(f"{label} read-only command failed: {redact_transport_error(str(exc), redactions)}") from exc
    if result.returncode:
        detail = redact_transport_error(result.stderr or result.stdout or f"exit {result.returncode}", redactions)
        raise DeviceAccessError(f"{label} read-only command failed: {detail}")
    return result.stdout
