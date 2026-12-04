#!/usr/bin/env python3
"""Fixed hosted diagnostic bootstrap; unexecuted source-only draft."""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys

TARGET = "8a81b7b26108aa8b538497383ebbe13c3170b5a1"
TREE = "288bda14f91e8e9a0bacf143a027f65a180f8679"
MANIFEST_SHA256 = "04e2c95b9c776f6d395f9827ed8bffab68e0aa5bb6db5d5e404a39a655d337aa"
CAPSULE_SHA256 = "db17e759a4a60b4e657fc70b832fa0e652e0471d12da1a01db1c7e4c27723a45"
NAMES = frozenset((
    "manifest.json", "capture.py", "README.md",
    "overlays/internal/workspace/workspace.go",
    "overlays/internal/workspace/registered.go",
    "overlays/internal/worker/workspace_ops.go",
))
TESTS = frozenset(("TestFirstWorkerExpiredHeldAnswer", "TestFirstWorkerRemovalPreservesSoleCopy"))
STAGES = frozenset((
    "address-validation", "target-absence", "staging-parent-create", "mirror-selection",
    "git-clone", "git-clone-subprocess", "git-clone-stderr", "origin-update",
    "git-origin-subprocess", "git-origin-stderr", "alternates-check", "workspace-parent-create",
    "staged-identity", "registered-callback", "pre-publication-identity", "exclusive-rename",
    "post-publication-sync", "clone-published", "sync-tree-walk", "sync-tree-open",
    "sync-tree-fsync", "sync-tree-close", "parent-open", "parent-fsync", "parent-close",
    "registered-tree-sync", "registered-parent-sync", "registered-journal-callback",
    "worker-clone-intent", "worker-clone-handle-save", "worker-clone-staged-save",
    "worker-clone-before-rename-hook", "worker-clone-result", "worker-clone-after-rename-hook",
    "worker-clone-placement", "worker-file-failure", "classifier-controls",
))
CATEGORIES = frozenset((
    "none", "deadline", "cancelled", "resource-temporary", "process-fd-limit", "system-fd-limit",
    "no-space", "memory", "permission", "operation-denied", "invalid-argument", "missing",
    "exists", "io", "cross-device", "read-only", "unsupported", "opaque-error", "fork-failure",
    "thread-failure", "fd-limit", "unclassified-git-error", "passed",
))
REASONS = frozenset((
    "sanitized-log-limit", "observation-volume", "marker-volume", "test-timeout",
    "raw-output-volume-limit", "raw-line-limit", "missing-or-duplicate-test-start",
    "missing-or-duplicate-test-end",
))


class Refusal(Exception):
    pass


class SafeParser(argparse.ArgumentParser):
    def error(self, message):
        raise Refusal()


def require(condition):
    if not condition:
        raise Refusal()


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        require(key not in result)
        result[key] = value
    return result


def read_file(path, maximum):
    require(path.resolve(strict=True) == path.absolute())
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_size <= maximum)
    with path.open("rb") as stream:
        data = stream.read(maximum + 1)
    require(len(data) <= maximum)
    return data


def ordinary_env():
    return {name: os.environ[name] for name in
            ("PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "TZ", "TERM") if name in os.environ}


def git(workspace, *args, metadata=False):
    env = ordinary_env()
    env.update({"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
                "GIT_TERMINAL_PROMPT": "0", "GIT_CONFIG_COUNT": "0"})
    command = ["git", "-c", "credential.helper=", "-c", "core.hooksPath=/dev/null",
               "-c", "core.fsmonitor=false", "-c", "protocol.allow=never",
               "-c", "protocol.https.allow=always", "-c", "http.followRedirects=false",
               "-C", str(workspace), *args]
    result = subprocess.run(command, env=env, stdout=subprocess.PIPE if metadata else subprocess.DEVNULL,
                            stderr=subprocess.DEVNULL)
    require(result.returncode == 0)
    if metadata:
        require(len(result.stdout) <= 128)
        return result.stdout.strip().decode("ascii")
    return None


def unpack(root):
    capsule_bytes = read_file(root / "capsule.json", 262144)
    require(hashlib.sha256(capsule_bytes).hexdigest() == CAPSULE_SHA256)
    capsule = json.loads(capsule_bytes, object_pairs_hook=unique_object)
    require(set(capsule) == {"schema", "manifestSHA256", "files"} and capsule["schema"] == 1)
    require(capsule["manifestSHA256"] == MANIFEST_SHA256 and set(capsule["files"]) == NAMES)
    decoded = {}
    for name in sorted(NAMES):
        item = capsule["files"][name]
        require(set(item) == {"size", "sha256", "base64"})
        require(type(item["size"]) is int and 0 <= item["size"] <= 131072)
        content = base64.b64decode(item["base64"], validate=True)
        require(len(content) == item["size"])
        require(hashlib.sha256(content).hexdigest() == item["sha256"])
        decoded[name] = content
    require(hashlib.sha256(decoded["manifest.json"]).hexdigest() == MANIFEST_SHA256)
    manifest = json.loads(decoded["manifest.json"], object_pairs_hook=unique_object)
    require(manifest["target"] == TARGET and manifest["tree"] == TREE)
    require(set(manifest["files"]) == NAMES - {"manifest.json"})
    for name, pin in manifest["files"].items():
        require(hashlib.sha256(decoded[name]).hexdigest() == pin["sha256"])
        require(len(decoded[name]) == pin["size"])
    payload = root / "payload"
    payload.mkdir(mode=0o700, exist_ok=False)
    for name, content in decoded.items():
        path = payload / name
        path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        with path.open("xb") as stream:
            stream.write(content)
    return payload


def category(value):
    if value in CATEGORIES:
        return True
    match = re.fullmatch(r"child-exit-(-?[0-9]{1,3})", value)
    return match is not None and -1 <= int(match[1]) <= 255


def valid_marker(value):
    return value in {"PASS", "FAIL"} | {prefix + " " + name for prefix in ("RUN", "PASS", "FAIL") for name in TESTS}


def validate_artifacts(output):
    log = read_file(output / "sanitized.log", 32768).decode("ascii")
    for line in log.splitlines():
        if valid_marker(line):
            continue
        match = re.fullmatch(r"DIAG1166 stage=([a-z0-9-]+) category=([a-z0-9-]+)", line)
        require(match is not None and match[1] in STAGES and category(match[2]))
    encoded = read_file(output / "summary.json", 16384)
    summary = json.loads(encoded, object_pairs_hook=unique_object)
    require(set(summary) == {"target", "tree", "manifestSHA256", "platform", "architecture",
            "goVersion", "invocations", "exitCode", "markers", "observations", "droppedLines",
            "rawOutputPersisted", "instrumentationScratchRemoved", "fixtureCleanup", "reasons", "ciAcceptance"})
    require(summary["target"] == TARGET and summary["tree"] == TREE)
    require(summary["manifestSHA256"] == MANIFEST_SHA256)
    require(summary["platform"] == "darwin" and summary["architecture"] in ("arm64", "x86_64"))
    require(summary["goVersion"] == "go1.27.4" and type(summary["invocations"]) is int and summary["invocations"] == 1)
    require(type(summary["exitCode"]) is int and -255 <= summary["exitCode"] <= 255)
    require(summary["rawOutputPersisted"] is False and summary["ciAcceptance"] is False)
    require(type(summary["instrumentationScratchRemoved"]) is bool)
    require(summary["fixtureCleanup"] == "unchanged-test-owned-cleanup; not-independently-verified")
    require(type(summary["droppedLines"]) is int and 0 <= summary["droppedLines"] <= 1000000)
    require(type(summary["markers"]) is list and len(summary["markers"]) <= 8)
    require(all(type(value) is str and valid_marker(value) for value in summary["markers"]))
    require(type(summary["reasons"]) is list and len(summary["reasons"]) <= len(REASONS))
    require(all(type(value) is str and value in REASONS for value in summary["reasons"]))
    require(type(summary["observations"]) is list and len(summary["observations"]) <= 64)
    for item in summary["observations"]:
        require(set(item) == {"test", "stage", "category", "count"})
        require(item["test"] in TESTS | {"before-tests"} and item["stage"] in STAGES)
        require(category(item["category"]))
        require(type(item["count"]) is int and 1 <= item["count"] <= 1000000)


def bootstrap(root):
    require(sys.platform == "darwin" and os.environ.get("GITHUB_ACTIONS") == "true")
    require(os.environ.get("RUNNER_OS") == "macOS")
    require(os.environ.get("GITHUB_EVENT_NAME") == "workflow_dispatch")
    require(os.environ.get("GITHUB_RUN_ATTEMPT") == "1")
    runner_temp = Path(os.environ["RUNNER_TEMP"]).resolve(strict=True)
    root = root.absolute()
    require(root == runner_temp / "first-worker-diagnostic" and root.resolve(strict=True) == root)
    info = root.lstat()
    require(stat.S_ISDIR(info.st_mode) and info.st_uid == os.geteuid() and stat.S_IMODE(info.st_mode) == 0o700)
    require({item.name for item in root.iterdir()} == {"bootstrap.py", "capsule.json"})
    with (root / "bootstrap-started").open("x", encoding="ascii") as stream:
        stream.write("one-invocation\n")
    payload = unpack(root)
    workspace = root / "baseline"
    workspace.mkdir(mode=0o700, exist_ok=False)
    git(workspace, "init", "--quiet")
    git(workspace, "fetch", "--quiet", "--depth=1", "--no-tags", "--no-recurse-submodules",
        "--no-write-fetch-head", "--", "https://github.com/yousan/hataori.git", TARGET)
    git(workspace, "checkout", "--quiet", "--detach", TARGET)
    require(git(workspace, "rev-parse", "HEAD", metadata=True) == TARGET)
    require(git(workspace, "rev-parse", "HEAD^{tree}", metadata=True) == TREE)
    output = root / "output"
    env = ordinary_env()
    for name in ("GITHUB_ACTIONS", "RUNNER_OS", "GITHUB_EVENT_NAME", "GITHUB_RUN_ATTEMPT", "RUNNER_TEMP"):
        env[name] = os.environ[name]
    command = [sys.executable, str(payload / "capture.py"), "--workspace", str(workspace),
               "--output", str(output), "--manifest-sha256", MANIFEST_SHA256]
    # Capture emits fixed status lines, but none are forwarded. Unexpected child
    # bytes are bounded in memory and discarded; no traceback/path is retained.
    process = subprocess.Popen(command, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    while process.stdout.read(4096):
        pass
    code = process.wait()
    validate_artifacts(output)
    print("DIAG1166 artifacts-validated")
    return 0 if code == 0 else 1


def main():
    try:
        parser = SafeParser(description=__doc__)
        parser.add_argument("--root", required=True, type=Path)
        args = parser.parse_args()
        return bootstrap(args.root)
    except BaseException:
        print("DIAG1166 bootstrap-incomplete")
        return 2


if __name__ == "__main__":
    sys.exit(main())
