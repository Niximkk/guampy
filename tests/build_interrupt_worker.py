#!/usr/bin/env python3
"""Small real-process fixture used to test interrupt forwarding and resume."""
import signal
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))
import build_all


def main() -> int:
    config_path = Path(sys.argv[1])
    marker = Path(sys.argv[2])
    cfg, workspace = build_all.load_config(config_path)
    runner = build_all.Orchestrator(cfg, workspace, False)
    one, two = workspace / "one.bin", workspace / "two.bin"
    runner.plan = [("one", [("one", {})], ["one.bin"], [one]),
                   ("two", [("two", {})], ["two.bin"], [two])]
    runner._preflight = lambda: None

    def command(title: str) -> list[str]:
        output = one if title == "one" else two
        return [str(Path(__file__).resolve()), "--child", str(marker), str(output), title]

    runner._script = command
    return runner.execute()


def run_child() -> None:
    marker = Path(sys.argv[2])
    output = Path(sys.argv[3])
    mode = sys.argv[4]
    if mode == "one":
        output.write_bytes(b"one")
        return
    if marker.exists() and marker.read_text() == "interrupted":
        output.write_bytes(b"two")
        return
    output.write_bytes(b"partial")
    marker.write_text("started")

    def stop(_signum, _frame):
        marker.write_text("interrupted")
        raise SystemExit(130)

    signal.signal(signal.SIGINT, stop)
    while True:
        time.sleep(.05)


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] == "--child":
        run_child()
        raise SystemExit(0)
    try:
        raise SystemExit(main())
    except KeyboardInterrupt:
        raise SystemExit(130)
