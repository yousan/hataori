#!/usr/bin/env python3
"""UNEXECUTED hosted-macOS capture payload; never a CI acceptance result."""
import argparse
import collections
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import stat
import subprocess
import sys
import tempfile

TARGET = "8a81b7b26108aa8b538497383ebbe13c3170b5a1"
TREE = "288bda14f91e8e9a0bacf143a027f65a180f8679"
INPUTS = (
    "internal/workspace/workspace.go",
    "internal/workspace/registered.go",
    "internal/worker/workspace_ops.go",
)
TESTS = ("TestFirstWorkerExpiredHeldAnswer", "TestFirstWorkerRemovalPreservesSoleCopy")
STAGES = frozenset((
    "address-validation", "target-absence", "staging-parent-create",
    "mirror-selection", "git-clone", "git-clone-subprocess", "git-clone-stderr",
    "origin-update", "git-origin-subprocess", "git-origin-stderr",
    "alternates-check", "workspace-parent-create", "staged-identity",
    "registered-callback", "pre-publication-identity", "exclusive-rename",
    "post-publication-sync", "clone-published", "sync-tree-walk",
    "sync-tree-open", "sync-tree-fsync", "sync-tree-close",
    "parent-open", "parent-fsync", "parent-close", "registered-tree-sync",
    "registered-parent-sync", "registered-journal-callback",
    "worker-clone-intent", "worker-clone-handle-save", "worker-clone-staged-save",
    "worker-clone-before-rename-hook", "worker-clone-result",
    "worker-clone-after-rename-hook", "worker-clone-placement",
    "worker-file-failure", "classifier-controls",
))
CATEGORIES = frozenset((
    "none", "deadline", "cancelled", "resource-temporary", "process-fd-limit",
    "system-fd-limit", "no-space", "memory", "permission", "operation-denied",
    "invalid-argument", "missing", "exists", "io", "cross-device", "read-only",
    "unsupported", "opaque-error", "fork-failure", "thread-failure", "fd-limit",
    "unclassified-git-error", "passed",
))
MAX_LINE = 8192
MAX_RAW = 16 * 1024 * 1024
MAX_LOG = 32768
MAX_COUNT = 1000000
MAX_SOURCE = 131072


class Refusal(Exception):
    """Only caller-supplied fixed reason codes may leave this process."""


class SafeParser(argparse.ArgumentParser):
    def error(self, message):
        raise Refusal("arguments")


def require(condition, reason):
    if not condition:
        raise Refusal(reason)


def bounded_file(path, maximum):
    require(path.resolve(strict=True) == path.absolute(), "noncanonical-payload")
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_size <= maximum, "payload-file-kind-or-size")
    with path.open("rb") as stream:
        data = stream.read(maximum + 1)
    require(len(data) <= maximum, "payload-file-size")
    return data


def private_git(workspace, *args):
    # Neither Git stdout nor stderr is forwarded or written to any file.
    result = subprocess.run(
        ["git", "-C", str(workspace), *args], stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL, check=False,
        env={key: value for key, value in {
            "PATH": os.environ.get("PATH", ""), "HOME": os.environ.get("HOME", ""),
            "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_TERMINAL_PROMPT": "0",
        }.items()},
    )
    require(result.returncode == 0 and len(result.stdout) <= 16384, "revision-preflight")
    return result.stdout.strip()


def safe_category(value):
    if value in CATEGORIES:
        return True
    match = re.fullmatch(r"child-exit-(-?[0-9]{1,3})", value)
    return match is not None and -1 <= int(match[1]) <= 255


def capture(workspace, output, manifest_digest):
    require(sys.platform == "darwin", "hosted-macos-required")
    require(os.environ.get("GITHUB_ACTIONS") == "true", "actions-context-required")
    require(os.environ.get("RUNNER_OS") == "macOS", "macos-runner-required")
    require(os.environ.get("GITHUB_EVENT_NAME") == "workflow_dispatch", "manual-entry-required")
    require(os.environ.get("GITHUB_RUN_ATTEMPT") == "1", "first-attempt-required")
    # Operator/workflow provenance must establish GitHub-hosted execution. These
    # environment checks are context checks, not an authority credential.
    require(platform.machine() in ("arm64", "x86_64"), "runner-architecture")
    require(re.fullmatch(r"[0-9a-f]{64}", manifest_digest) is not None, "manifest-pin")
    payload = Path(__file__).resolve().parent
    manifest_bytes = bounded_file(payload / "manifest.json", 16384)
    require(hashlib.sha256(manifest_bytes).hexdigest() == manifest_digest, "manifest-digest")
    manifest = json.loads(manifest_bytes)
    require(manifest["target"] == TARGET and manifest["tree"] == TREE, "manifest-revision")
    expected_files = {"capture.py", "README.md"}
    expected_files.update("overlays/" + name for name in INPUTS)
    require(set(manifest["files"]) == expected_files, "manifest-file-inventory")
    require(set(manifest["inputs"]) == set(INPUTS), "manifest-input-inventory")
    for name in sorted(expected_files):
        data = bounded_file(payload / name, MAX_SOURCE)
        require(hashlib.sha256(data).hexdigest() == manifest["files"][name]["sha256"], "payload-digest")
        require(len(data) == manifest["files"][name]["size"], "payload-size")
    workspace = workspace.absolute()
    require(workspace.resolve(strict=True) == workspace, "workspace-canonical")
    require(private_git(workspace, "rev-parse", "HEAD").decode("ascii") == TARGET, "checkout-revision")
    require(private_git(workspace, "rev-parse", "HEAD^{tree}").decode("ascii") == TREE, "checkout-tree")
    require(private_git(workspace, "status", "--porcelain", "--untracked-files=all") == b"", "checkout-dirty")
    for name in INPUTS:
        data = bounded_file(workspace / name, MAX_SOURCE)
        expected = manifest["inputs"][name]
        require(hashlib.sha256(data).hexdigest() == expected["sha256"], "source-digest")
        blob = hashlib.sha1(b"blob " + str(len(data)).encode("ascii") + b"\0" + data).hexdigest()
        require(blob == expected["gitBlob"], "source-blob")
    for command in ("go", "git", "ssh", "ssh-keygen"):
        require(shutil.which(command) is not None, "tool-prerequisite")
    require(os.access("/usr/sbin/sshd", os.X_OK), "sshd-prerequisite")
    version_env = {key: os.environ[key] for key in ("PATH", "HOME", "TMPDIR") if key in os.environ}
    version_env.update({"GOTOOLCHAIN": "local", "GOWORK": "off", "GOFLAGS": "", "GOPROXY": "off"})
    version = subprocess.run(["go", "version"], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                             env=version_env)
    require(version.returncode == 0, "toolchain-prerequisite")
    require(re.fullmatch(rb"go version go1\.27\.4 darwin/(?:amd64|arm64)\s*", version.stdout) is not None,
            "toolchain-version")
    # A fresh output directory and an exclusive marker prevent this payload
    # instance from silently repeating the invocation. No ref/run IDs are saved.
    output = output.absolute()
    require(output.parent.resolve(strict=True) == output.parent, "output-parent-canonical")
    require(output != workspace and workspace not in output.parents, "output-inside-checkout")
    require(output != payload and payload not in output.parents, "output-inside-payload")
    output.mkdir(mode=0o700, exist_ok=False)
    with (payload / "invocation-started").open("x", encoding="ascii") as marker:
        marker.write("one-invocation\n")
    runner_temp = Path(os.environ["RUNNER_TEMP"]).absolute()
    require(runner_temp.resolve(strict=True) == runner_temp, "runner-temp-canonical")
    scratch = Path(tempfile.mkdtemp(prefix="first-worker-capture-", dir=runner_temp))
    identity = scratch.lstat()
    observations = collections.Counter()
    markers = []
    reasons = set()
    current = "before-tests"
    log_bytes = 0
    dropped_lines = 0
    raw_bytes = 0
    code = None
    scratch_clean = False
    process = None
    try:
        replace = {}
        for name in INPUTS:
            overlay = scratch / name
            overlay.parent.mkdir(parents=True, exist_ok=True)
            overlay.write_bytes(bounded_file(payload / "overlays" / name, MAX_SOURCE))
            replace[str(workspace / name)] = str(overlay)
        overlay_json = scratch / "overlay.json"
        overlay_json.write_text(json.dumps({"Replace": replace}), encoding="utf-8")
        command = [
            "go", "test", "-p", "1", "-parallel", "1", "-run",
            "^(TestFirstWorkerExpiredHeldAnswer|TestFirstWorkerRemovalPreservesSoleCopy)$",
            "-count=1", "-timeout", "150s", "-v", "-overlay", str(overlay_json), "./cmd/hataori",
        ]
        # Keep the CI fixture's ordinary TMPDIR and HOME. Do not read or copy
        # credentials. Only the source-required public module proxy is allowed;
        # its output is processed by the same fixed-value filter as test output.
        env = {key: os.environ[key] for key in
               ("PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "TZ", "TERM") if key in os.environ}
        env.update({"CI": "true", "GOMAXPROCS": "2", "GOTOOLCHAIN": "local",
               "GOPROXY": "https://proxy.golang.org", "GOSUMDB": "sum.golang.org",
               "GOPRIVATE": "", "GONOPROXY": "", "GONOSUMDB": "", "GOINSECURE": "",
               "GOFLAGS": "", "GOWORK": "off", "GIT_TERMINAL_PROMPT": "0"})
        with (output / "sanitized.log").open("x", encoding="ascii") as log:
            def emit(value):
                nonlocal log_bytes
                data = (value + "\n").encode("ascii")
                if log_bytes + len(data) <= MAX_LOG:
                    log.write(value + "\n")
                    log_bytes += len(data)
                else:
                    reasons.add("sanitized-log-limit")

            def line(value):
                nonlocal current, dropped_lines
                match = re.fullmatch(rb"DIAG1166 stage=([a-z0-9-]+) category=([a-z0-9-]+)", value)
                if match:
                    stage, category = (part.decode("ascii") for part in match.groups())
                    if stage in STAGES and safe_category(category):
                        key = (current, stage, category)
                        if key not in observations and len(observations) >= 64:
                            reasons.add("observation-volume")
                            return
                        observations[key] = min(MAX_COUNT, observations[key] + 1)
                        emit("DIAG1166 stage=" + stage + " category=" + category)
                        return
                for name in TESTS:
                    if value == ("=== RUN   " + name).encode("ascii"):
                        current = name
                        if len(markers) < 8:
                            markers.append("RUN " + name)
                        else:
                            reasons.add("marker-volume")
                        emit("RUN " + name)
                        return
                    if re.fullmatch((r"--- (PASS|FAIL): " + name + r" \([0-9.]+s\)").encode("ascii"), value):
                        outcome = "PASS" if value.startswith(b"--- PASS") else "FAIL"
                        if len(markers) < 8:
                            markers.append(outcome + " " + name)
                        else:
                            reasons.add("marker-volume")
                        emit(outcome + " " + name)
                        return
                if value == b"PASS" or value == b"FAIL":
                    if len(markers) < 8:
                        markers.append(value.decode("ascii"))
                    else:
                        reasons.add("marker-volume")
                    emit(value.decode("ascii"))
                    return
                if b"test timed out after" in value:
                    reasons.add("test-timeout")
                dropped_lines = min(MAX_COUNT, dropped_lines + 1)

            # Fixed-size reads and an 8-KiB line buffer avoid retaining arbitrary
            # output. Oversized lines are discarded completely, never truncated
            # into a valid-looking observation. Raw bytes never reach logs/files.
            process = subprocess.Popen(command, cwd=workspace, env=env, stdout=subprocess.PIPE,
                                       stderr=subprocess.STDOUT)
            buffer = bytearray()
            discard = False
            while True:
                chunk = os.read(process.stdout.fileno(), 4096)
                if not chunk:
                    break
                raw_bytes += len(chunk)
                if raw_bytes > MAX_RAW:
                    reasons.add("raw-output-volume-limit")
                    buffer.clear()
                    continue  # Drain; do not signal fixture/unknown processes.
                for value in chunk:
                    if value == 10:
                        if not discard:
                            line(bytes(buffer).rstrip(b"\r"))
                        buffer.clear()
                        discard = False
                    elif not discard:
                        if len(buffer) < MAX_LINE:
                            buffer.append(value)
                        else:
                            reasons.add("raw-line-limit")
                            buffer.clear()
                            discard = True
            if buffer and not discard and raw_bytes <= MAX_RAW:
                line(bytes(buffer).rstrip(b"\r"))
            code = process.wait()
    finally:
        # Only remove this invocation's newly created instrumentation directory,
        # after its command exits and the recorded directory identity still agrees.
        # Never delete the checkout, payload, output or fixture-created work roots.
        now = scratch.lstat()
        exited = process is None or process.poll() is not None
        if exited and stat.S_ISDIR(now.st_mode) and (now.st_dev, now.st_ino) == (identity.st_dev, identity.st_ino):
            shutil.rmtree(scratch)
            scratch_clean = True
    for name in TESTS:
        if markers.count("RUN " + name) != 1:
            reasons.add("missing-or-duplicate-test-start")
        endings = markers.count("PASS " + name) + markers.count("FAIL " + name)
        if endings != 1:
            reasons.add("missing-or-duplicate-test-end")
    if len(markers) > 8:
        reasons.add("marker-volume")
    summary = {
        "target": TARGET, "tree": TREE, "manifestSHA256": manifest_digest,
        "platform": "darwin", "architecture": platform.machine(), "goVersion": "go1.27.4",
        "invocations": 1, "exitCode": code, "markers": markers[:8],
        "observations": [{"test": test, "stage": stage, "category": category, "count": count}
                         for (test, stage, category), count in sorted(observations.items())],
        "droppedLines": dropped_lines, "rawOutputPersisted": False,
        "instrumentationScratchRemoved": scratch_clean,
        "fixtureCleanup": "unchanged-test-owned-cleanup; not-independently-verified",
        "reasons": sorted(reasons), "ciAcceptance": False,
    }
    encoded = json.dumps(summary, sort_keys=True, indent=2).encode("ascii") + b"\n"
    require(len(encoded) <= 16384, "summary-size")
    with (output / "summary.json").open("xb") as stream:
        stream.write(encoded)
    # No live paths, raw command errors, Git output or test identifiers beyond the
    # two fixed public test names are emitted. Full details are bounded safe files.
    print("DIAG1166 capture-complete")
    return 0 if code == 0 and not reasons else 1


def main():
    try:
        parser = SafeParser(description=__doc__)
        parser.add_argument("--workspace", required=True, type=Path)
        parser.add_argument("--output", required=True, type=Path)
        parser.add_argument("--manifest-sha256", required=True)
        args = parser.parse_args()
        return capture(args.workspace, args.output, args.manifest_sha256)
    except Refusal:
        print("DIAG1166 capture-refused")
        return 2
    except BaseException:
        # Never stringify exceptions or expose a traceback (paths/error payloads).
        print("DIAG1166 capture-incomplete")
        return 2


if __name__ == "__main__":
    sys.exit(main())
