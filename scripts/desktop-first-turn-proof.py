"""Compose a disposable test tree; never import the desktop into PR history."""
import hashlib
import io
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import tarfile

# Reviewed desktop integration, including conversation provenance and the
# open-folder action (cmd/hataori/desktop_tasks.go as reviewed at this commit).
DESKTOP = "1f8e33d841b08a06d6782b8b72101973087cb202"
MAIN = "3dde8ec77e8b3a5cc2fec9a7b750c4dfc0a06df1"
TIMEOUT = "22d8cfcc86c73b00e74c80c7631b0e4499f7140a"
RUNNER = "internal/runner/runner.go"


def digest(data):
    return hashlib.sha256(data).hexdigest()


# Reproduce only the original early-return defect. Later startup prerequisites
# (including commit-error bookkeeping and bounded-read guards) must stay intact.
DEFERRED_START_CHECK = (
    b"\t// Read, replay and transaction failures must not bypass the existing\n"
    b"\t// startup deadline. The check still refuses unchecked/catching-up runs.\n"
    b"\tdefer r.checkStart(lv)\n")
NORMAL_START_ANCHOR = b"\tr.checkStale(lv, len(b.events) > 0)\n"


def startup_baseline(fixed):
    for anchor in [DEFERRED_START_CHECK, NORMAL_START_ANCHOR]:
        if fixed.count(anchor) != 1:
            raise ValueError("startup check anchor changed or ambiguous")
    return fixed.replace(DEFERRED_START_CHECK, b"", 1).replace(
        NORMAL_START_ANCHOR, b"\tr.checkStart(lv)\n" + NORMAL_START_ANCHOR, 1)


def compose(candidate, companion, output, head):
    if not re.fullmatch(r"[0-9a-f]{40}", head):
        raise ValueError("exact candidate SHA required")
    output.mkdir()
    env = {"PATH": "/usr/bin:/bin", "LC_ALL": "C", "HOME": str(output),
           "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null"}

    def git(*args, data=None, index=None, repo=candidate):
        extra = {"GIT_INDEX_FILE": str(index)} if index else {}
        command = ["git", "-C", str(repo), *args]
        try:
            return subprocess.run(command, input=data, env=env | extra,
                                  stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                  check=True, timeout=60).stdout
        except subprocess.CalledProcessError as exc:
            print("Git command failed: " + shlex.join(command), file=sys.stderr)
            for label, stream in [("stdout", exc.stdout), ("stderr", exc.stderr)]:
                print(label + ":", file=sys.stderr)
                print((stream or b"").decode("utf-8", errors="replace"), file=sys.stderr)
            raise

    for repo, expected in [(candidate, head), (companion, DESKTOP)]:
        if git("rev-parse", "HEAD", repo=repo).decode().strip() != expected:
            raise ValueError("source identity changed")
        if git("status", "--porcelain", "--untracked-files=normal", repo=repo).strip():
            raise ValueError("source checkout is not clean")
    # Local object transfer only: no remote credential or branch ref is used.
    git("fetch", "--no-tags", str(companion), DESKTOP)
    for ancestor in [MAIN, TIMEOUT]:
        git("merge-base", "--is-ancestor", ancestor, head)
    tree = git("merge-tree", "--write-tree", head, DESKTOP).decode().strip()
    if not re.fullmatch(r"[0-9a-f]{40}", tree):
        raise ValueError("conflicted or unexpected composition")

    historical_patch = git("diff", TIMEOUT + "^1", TIMEOUT, "--", RUNNER)
    if not historical_patch or git("diff", "--name-only", TIMEOUT + "^1", TIMEOUT, "--", RUNNER).decode().splitlines() != [RUNNER]:
        raise ValueError("startup diagnostic patch identity changed")
    fixed_runner = git("show", tree + ":" + RUNNER)
    baseline_runner = startup_baseline(fixed_runner)
    index = output / "baseline.index"
    git("read-tree", tree, index=index)
    blob = git("hash-object", "-w", "--stdin", data=baseline_runner).decode().strip()
    git("update-index", "--cacheinfo", "100644," + blob + "," + RUNNER, index=index)
    baseline = git("write-tree", index=index).decode().strip()
    # Hash the actual narrow control patch, not the entire historical change.
    patch = git("diff", baseline, tree, "--", RUNNER)
    if git("diff-tree", "--no-commit-id", "--name-only", "-r", tree, baseline).decode().splitlines() != [RUNNER]:
        raise ValueError("negative control changed another path")

    archive = git("archive", tree)
    if len(archive) > 256 << 20:
        raise ValueError("source archive exceeds the proof budget")
    source = output / "source"
    source.mkdir()
    with tarfile.open(fileobj=io.BytesIO(archive)) as tar:
        for member in tar.getmembers():
            name = Path(member.name)
            if name.is_absolute() or ".." in name.parts or not (member.isdir() or member.isfile()):
                raise ValueError("unexpected source member")
        tar.extractall(source, filter="data")
    fixed = (source / RUNNER).read_bytes()
    for required in [b"PrepareSpec", b"readFollowedLines", b"defer r.checkStart(lv)", b"startCommitError"]:
        if required not in fixed:
            raise ValueError("required source boundary missing")
    desktop_runner = git("show", DESKTOP + ":" + RUNNER)
    preserved = {}
    for name, pattern in {
        "prepare_field": rb"\t// PrepareSpec may narrow.*?\n\tPrepareSpec [^\n]+\n",
        "prepare_launch": rb"\tif r\.PrepareSpec != nil \{.*?\n\t\}\n",
    }.items():
        matches = re.findall(pattern, desktop_runner, re.DOTALL)
        if len(matches) != 1 or fixed.count(matches[0]) != 1:
            raise ValueError("desktop authority hunk changed: " + name)
        preserved[name] = digest(matches[0])
    for path in ["cmd/hataori/desktop_workspaces.go", "cmd/hataori/desktop_tasks.go"]:
        expected = git("show", DESKTOP + ":" + path)
        if (source / path).read_bytes() != expected:
            raise ValueError("desktop workspace confinement changed")
        preserved[path] = digest(expected)
    followed = "internal/runner/followed_source.go"
    if (source / followed).read_bytes() != git("show", head + ":" + followed):
        raise ValueError("the main followed-source guard changed")
    for path in ["internal/forge/github/github.go", "internal/forge/github/transport_test.go"]:
        if (source / path).read_bytes() != git("show", head + ":" + path):
            raise ValueError("GitHub transport was changed by composition")

    baseline_file = output / "baseline-runner.go"
    baseline_file.write_bytes(git("show", baseline + ":" + RUNNER))
    (output / "baseline-overlay.json").write_text(json.dumps({"Replace": {str(source / RUNNER): str(baseline_file)}}) + "\n")
    files = {str(p.relative_to(source)): digest(p.read_bytes()) for p in sorted(source.rglob("*")) if p.is_file()}
    manifest = {"candidate": head, "main_prerequisite": MAIN, "desktop_companion": DESKTOP,
                "tree": tree, "baseline_tree": baseline, "negative_patch_commit": TIMEOUT,
                "negative_control": "startup-check-normal-path",
                "negative_patch_sha256": digest(patch), "baseline_runner_sha256": digest(baseline_file.read_bytes()),
                "source_sha256": files, "archive_sha256": digest(archive),
                "preserved_authority_sha256": preserved,
                "product_branch_import": False, "conflict": False}
    (output / "composition.json").write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
    print(json.dumps({key: manifest[key] for key in ["candidate", "desktop_companion", "tree", "baseline_tree"]}))
    return manifest


if __name__ == "__main__":
    if (sys.platform != "darwin" or os.getuid() == 0 or os.getuid() != os.geteuid()
            or os.environ.get("GITHUB_ACTIONS") != "true"
            or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted"):
        raise SystemExit("disposable ordinary-user macOS runner required")
    if len(sys.argv) != 5:
        raise SystemExit("candidate checkout, desktop checkout, new output, exact head required")
    compose(*(Path(x).resolve() for x in sys.argv[1:4]), sys.argv[4])
