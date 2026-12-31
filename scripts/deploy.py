#!/usr/bin/env python3
"""Entry point for `scripts/guampy deploy`."""
import sys
from deployment.cli import main

if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
