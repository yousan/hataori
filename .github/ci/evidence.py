"""Keep screenshot/video evidence out of the checkout (except docs/images/)."""

from pathlib import PurePosixPath
import subprocess
import sys


MEDIA_SUFFIXES = {".png", ".jpg", ".jpeg", ".gif", ".webp", ".webm", ".mp4", ".mov"}


def is_evidence(path):
    return PurePosixPath(path).suffix.lower() in MEDIA_SUFFIXES


def forbidden(paths):
    return [p for p in paths if is_evidence(p) and not p.startswith("docs/images/")]


def main():
    paths = subprocess.check_output(["git", "ls-files", "-z"]).decode().split("\0")
    rejected = forbidden(paths)
    if rejected:
        print("Image/video evidence belongs on the evidence-store branch, not main.", file=sys.stderr)
        print("Push it there and use a full commit-pinned URL; see docs/development/evidence.md.", file=sys.stderr)
        print("Only user-facing assets under docs/images/ are allowed here.", file=sys.stderr)
        for path in rejected:
            print(f"  {path}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
