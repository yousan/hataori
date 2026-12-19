#!/usr/bin/env python3
"""Reproduce the fixed public data capsule; source draft, not executed."""
import argparse
import base64
import hashlib
import json
from pathlib import Path
import stat
import sys

MANIFEST_SHA256 = "04e2c95b9c776f6d395f9827ed8bffab68e0aa5bb6db5d5e404a39a655d337aa"
NAMES = frozenset((
    "manifest.json", "capture.py", "README.md",
    "overlays/internal/workspace/workspace.go",
    "overlays/internal/workspace/registered.go",
    "overlays/internal/worker/workspace_ops.go",
))
MAX_FILE = 131072
MAX_CAPSULE = 262144


class Refusal(Exception):
    pass


class SafeParser(argparse.ArgumentParser):
    def error(self, message):
        raise Refusal()


def require(condition):
    if not condition:
        raise Refusal()


def read_file(path):
    require(path.resolve(strict=True) == path.absolute())
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_size <= MAX_FILE)
    with path.open("rb") as stream:
        data = stream.read(MAX_FILE + 1)
    require(len(data) <= MAX_FILE)
    return data


def package(payload, output):
    # Fixed inventory excludes internal coordination/review/ownership records.
    payload = payload.absolute()
    require(payload.resolve(strict=True) == payload)
    actual = {item.relative_to(payload).as_posix() for item in payload.rglob("*") if item.is_file()}
    require(actual == NAMES)
    data = {name: read_file(payload / name) for name in sorted(NAMES)}
    require(hashlib.sha256(data["manifest.json"]).hexdigest() == MANIFEST_SHA256)
    manifest = json.loads(data["manifest.json"])
    require(set(manifest["files"]) == NAMES - {"manifest.json"})
    for name, pin in manifest["files"].items():
        require(len(data[name]) == pin["size"])
        require(hashlib.sha256(data[name]).hexdigest() == pin["sha256"])
    files = {name: {"size": len(content), "sha256": hashlib.sha256(content).hexdigest(),
                    "base64": base64.b64encode(content).decode("ascii")}
             for name, content in data.items()}
    capsule = {"schema": 1, "manifestSHA256": MANIFEST_SHA256, "files": files}
    encoded = json.dumps(capsule, sort_keys=True, separators=(",", ":")).encode("ascii") + b"\n"
    require(len(encoded) <= MAX_CAPSULE)
    output = output.absolute()
    require(output.parent.resolve(strict=True) == output.parent)
    with output.open("xb") as stream:
        stream.write(encoded)
    print("DIAG1166 capsule-created")


def main():
    try:
        parser = SafeParser(description=__doc__)
        parser.add_argument("--payload", required=True, type=Path)
        parser.add_argument("--output", required=True, type=Path)
        args = parser.parse_args()
        package(args.payload, args.output)
        return 0
    except BaseException:
        print("DIAG1166 packaging-refused")
        return 2


if __name__ == "__main__":
    sys.exit(main())
