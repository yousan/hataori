"""Verify a migration against Git objects, without checking out binary evidence.

Run after fetching the source and evidence-store commits:
  python3 .github/ci/verify_evidence_migration.py SOURCE EVIDENCE_COMMIT

Every source media blob must survive byte-for-byte at the same path, and every
Markdown reference to it must become a full commit-pinned raw URL.
"""

import argparse
from pathlib import Path
import posixpath
import re
import subprocess
from urllib.parse import quote, unquote, urlsplit

from evidence import forbidden


# Includes inline images/links, reference definitions, HTML attributes, and
# literal filenames. The migration's existing media paths contain no spaces.
REFERENCE = re.compile(r"[^\s<>()\"'`]*\.(?:png|jpg|jpeg|gif|webp|webm|mp4|mov)(?:[?#][^\s<>()\"'`]*)?", re.I)


def git(*args):
    return subprocess.check_output(["git", *args])


def tree(ref):
    entries = {}
    for entry in git("ls-tree", "-r", "-z", ref).split(b"\0"):
        if entry:
            metadata, path = entry.split(b"\t", 1)
            entries[path.decode()] = metadata.split()[2].decode()
    return entries


def local_target(document, reference):
    url = urlsplit(reference)
    if url.scheme or url.netloc:
        return None
    path = unquote(url.path)
    return posixpath.normpath(path.lstrip("/") if path.startswith("/") else
                              posixpath.join(posixpath.dirname(document), path))


def pinned_url(commit, path):
    return f"https://raw.githubusercontent.com/yousan/hataori/{commit}/{quote(path)}"


def evidence_target(document, reference):
    url = urlsplit(reference)
    if url.scheme == "https":
        patterns = {
            "raw.githubusercontent.com": r"/yousan/hataori/[^/]+/(.+)",
            "github.com": r"/yousan/hataori/blob/[^/]+/(.+)",
        }
        pattern = patterns.get(url.netloc)
        match = re.fullmatch(pattern, unquote(url.path)) if pattern else None
        return match[1] if match else None
    return local_target(document, reference)


def verify(source, commit):
    original, stored = tree(source), tree(commit)
    moved = forbidden(original)
    if not moved:
        raise ValueError("source has no evidence to migrate")
    for path in moved:
        if stored.get(path) != original[path]:
            raise ValueError(f"missing or changed evidence: {path}")
    references = 0
    for document in original:
        if Path(document).suffix.lower() not in {".md", ".markdown"}:
            continue
        before = git("show", f"{source}:{document}").decode()
        after = Path(document).read_text()
        expected = []
        def replace(match):
            target = evidence_target(document, match.group())
            if target not in moved:
                return match.group()
            url = urlsplit(match.group())
            replacement = pinned_url(commit, target)
            if url.query:
                replacement += "?" + url.query
            if url.fragment:
                replacement += "#" + url.fragment
            expected.append(replacement)
            return replacement
        REFERENCE.sub(replace, before)
        for url in set(expected):
            if after.count(url) < expected.count(url):
                raise ValueError(f"missing pinned reference in {document}: {url}")
        for match in REFERENCE.finditer(after):
            target = evidence_target(document, match.group())
            if target in moved and not match.group().startswith(pinned_url(commit, target)):
                raise ValueError(f"stale reference in {document}: {match.group()}")
        references += len(expected)
    print(f"Verified {len(moved)} identical evidence blobs and {references} pinned references.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source")
    parser.add_argument("evidence_commit")
    args = parser.parse_args()
    if not re.fullmatch(r"[0-9a-f]{40}", args.evidence_commit):
        parser.error("evidence_commit must be a full commit SHA")
    verify(args.source, args.evidence_commit)
