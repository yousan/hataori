#!/usr/bin/env python3
"""Fixed hosted-Linux diagnostic bootstrap. No user-selected commands or source."""
import base64
import hashlib
import json
import os
from pathlib import Path
import stat
import subprocess
import sys

TARGET = "8f014546d940bcd466162021c8fff614b4922523"
TREE = "93c3c21ee9aa9a2539360806ce8b8f3893676460"
MANIFEST_SHA256 = "a8f5ac3163a124c329a47dc4eef129042d2ffc548936dbfb0eb1c1afbc63b174"
CAPSULE_SHA256 = "29440c241835afe41c3ac38cdd2250395190aef9d4ba390509c2938dc549bd2f"
PATCH_SHA256 = "999f644822c8a8300cea3829f8f03849a98070553fcafe555509a81be5333f63"
NAMES = frozenset(("manifest.json", "observer1180.patch", "capture.py", "summary.py"))
SOURCE_PINS = {'AGENTS.md': 'bc2c3728051e073f7ca0c635a14c69a230eee7251dc438915bbdcbc5a6f9b8eb', 'go.mod': 'a189a40e9e1b27bc7e136031d5f41f7bfac04a1a4a9adcf966e8c437b2e4da5d', '.github/workflows/ci.yml': '6257a3afb1531c6d5883725f8a761148390cacc48000838d2e9f124630db0116', '.github/filters.yml': '06114ebeeb6bcd196e656140fdb2630da2c103909ea6a1169ff136f90dd4ce27', 'docs/design/ci-policy.md': '5b6a9eef673e0ed7284e401d96ca76a9e791f8bd2387474c636ccd6a889fab6c', 'internal/workspace/remove.go': 'b14fdc4cb8c1d7db5edd0b27ba463a79a369f334257f94944aab749336ea2e64', 'internal/workspace/mirrorrefs_test.go': 'dd0131e1f342d56bfd5aa6ae316c2e988323461fec47d6ad3aa25d076b7254dc'}
APPLIED_PINS = {
    "internal/workspace/mirrorrefs_test.go": "e1979078276bc4df15070e42d69ca40805b7088858f3dc1c4af7600868f1012b",
    "internal/workspace/refusal_observer_test.go": "d5dab709854f99909c4531f76a217450080ad8cd6a2535b990c3bf032ebbb360",
    "internal/workspace/refusal_observer_synthetic_test.go": "fed68af28641ccd599646d1900917e70d4f37981961c5a1522cf2b87b3f534d7",
}


class Refusal(Exception):
    pass


def require(value):
    if not value:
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
        value = stream.read(maximum + 1)
    require(len(value) <= maximum)
    return value


def ordinary_env():
    return {name: os.environ[name] for name in
            ("PATH", "HOME", "CI", "LANG", "LC_ALL", "TZ", "TERM", "LD_LIBRARY_PATH") if name in os.environ}


def git(workspace, *args, metadata=False):
    env = ordinary_env()
    env.update({"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
                "GIT_TERMINAL_PROMPT": "0", "GIT_CONFIG_COUNT": "0"})
    command = ["git", "-c", "credential.helper=", "-c", "core.hooksPath=/dev/null",
               "-c", "core.fsmonitor=false", "-c", "protocol.allow=never",
               "-c", "protocol.https.allow=always", "-c", "http.followRedirects=false",
               "-C", str(workspace), *args]
    result = subprocess.run(command, env=env, stdout=subprocess.PIPE if metadata else subprocess.DEVNULL,
                            stderr=subprocess.DEVNULL, stdin=subprocess.DEVNULL)
    require(result.returncode == 0)
    if metadata:
        require(len(result.stdout) <= 1024)
        return result.stdout.decode("ascii").strip()
    return None


def validate_capsule(encoded):
    require(hashlib.sha256(encoded).hexdigest() == CAPSULE_SHA256)
    capsule = json.loads(encoded, object_pairs_hook=unique_object)
    require(set(capsule) == {"schema", "manifestSHA256", "files"} and type(capsule["schema"]) is int and capsule["schema"] == 1)
    require(capsule["manifestSHA256"] == MANIFEST_SHA256 and set(capsule["files"]) == NAMES)
    decoded = {}
    for name in sorted(NAMES):
        item = capsule["files"][name]
        require(set(item) == {"size", "sha256", "base64"})
        require(type(item["size"]) is int and 0 <= item["size"] <= 65536)
        data = base64.b64decode(item["base64"], validate=True)
        require(len(data) == item["size"] and hashlib.sha256(data).hexdigest() == item["sha256"])
        decoded[name] = data
    require(hashlib.sha256(decoded["manifest.json"]).hexdigest() == MANIFEST_SHA256)
    manifest = json.loads(decoded["manifest.json"], object_pairs_hook=unique_object)
    require(set(manifest) == {"schema", "target", "tree", "goVersion", "goPlatform", "observerManifestSHA256", "files", "appliedFiles"})
    require(type(manifest["schema"]) is int and manifest["schema"] == 1 and manifest["target"] == TARGET and manifest["tree"] == TREE)
    require(manifest["goVersion"] == "go1.27.4" and manifest["goPlatform"] == "linux/amd64")
    require(manifest["observerManifestSHA256"] == "34be6ad7124fa4a81fcee203bd9e11cf07f02d93c1800a47beb7b18d668fb9fb")
    require(manifest["appliedFiles"] == APPLIED_PINS and set(manifest["files"]) == NAMES - {"manifest.json"})
    for name, pin in manifest["files"].items():
        require(set(pin) == {"size", "sha256"})
        require(type(pin["size"]) is int and pin["size"] == len(decoded[name]))
        require(hashlib.sha256(decoded[name]).hexdigest() == pin["sha256"])
    require(hashlib.sha256(decoded["observer1180.patch"]).hexdigest() == PATCH_SHA256)
    return decoded


def bootstrap():
    require(len(sys.argv) == 1 and sys.platform == "linux")
    require(os.environ.get("GITHUB_ACTIONS") == "true" and os.environ.get("RUNNER_OS") == "Linux")
    require(os.environ.get("GITHUB_REPOSITORY") == "yousan/hataori")
    require(os.environ.get("GITHUB_REF") == "refs/heads/main")
    require(os.environ.get("GITHUB_EVENT_NAME") == "workflow_dispatch" and os.environ.get("GITHUB_RUN_ATTEMPT") == "1")
    parent = Path(os.environ["RUNNER_TEMP"]).resolve(strict=True)
    root = parent / "mirror-process-refusal-1180"
    require(root.resolve(strict=True) == root)
    info = root.lstat()
    require(stat.S_ISDIR(info.st_mode) and info.st_uid == os.geteuid() and stat.S_IMODE(info.st_mode) == 0o700)
    require({item.name for item in root.iterdir()} == {"bootstrap.py", "capsule.json"})
    with (root / "bootstrap-started").open("xb") as stream:
        stream.write(b"one-invocation\n")
    decoded = validate_capsule(read_file(root / "capsule.json", 262144))
    payload = root / "payload"
    payload.mkdir(mode=0o700, exist_ok=False)
    for name, data in decoded.items():
        with (payload / name).open("xb") as stream:
            stream.write(data)
    workspace = root / "baseline"
    workspace.mkdir(mode=0o700, exist_ok=False)
    git(workspace, "init", "--quiet")
    git(workspace, "fetch", "--quiet", "--depth=1", "--no-tags", "--no-recurse-submodules",
        "--no-write-fetch-head", "--", "https://github.com/yousan/hataori.git", TARGET)
    git(workspace, "checkout", "--quiet", "--detach", TARGET)
    require(git(workspace, "rev-parse", "HEAD", metadata=True) == TARGET)
    require(git(workspace, "rev-parse", "HEAD^{tree}", metadata=True) == TREE)
    for name, digest in SOURCE_PINS.items():
        require(hashlib.sha256(read_file(workspace / name, 131072)).hexdigest() == digest)
    require(git(workspace, "status", "--porcelain=v1", "--untracked-files=all", metadata=True) == "")
    git(workspace, "apply", "--check", str(payload / "observer1180.patch"))
    git(workspace, "apply", "--whitespace=error", str(payload / "observer1180.patch"))
    expected = [" M internal/workspace/mirrorrefs_test.go", "?? internal/workspace/refusal_observer_synthetic_test.go", "?? internal/workspace/refusal_observer_test.go"]
    # strip() above removes only the first status line's leading space.
    actual = git(workspace, "status", "--porcelain=v1", "--untracked-files=all", metadata=True).splitlines()
    require(actual == [expected[0].lstrip(), *expected[1:]])
    for name, digest in APPLIED_PINS.items():
        require(hashlib.sha256(read_file(workspace / name, 65536)).hexdigest() == digest)
    for name, digest in SOURCE_PINS.items():
        if name not in APPLIED_PINS:
            require(hashlib.sha256(read_file(workspace / name, 131072)).hexdigest() == digest)
    version = subprocess.run(["go", "version"], env=ordinary_env(), stdin=subprocess.DEVNULL,
                             stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    require(version.returncode == 0 and version.stdout.strip() == b"go version go1.27.4 linux/amd64")
    env = ordinary_env()
    process = subprocess.Popen([sys.executable, str(payload / "capture.py")], env=env,
                               stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    # Never forward child output, including tracebacks or private paths.
    while os.read(process.stdout.fileno(), 4096):
        pass
    code = process.wait()
    sys.path.insert(0, str(payload))
    from summary import validate_summary
    output = root / "output"
    require({p.name for p in output.iterdir()} == {"summary.txt"})
    require(validate_summary(read_file(output / "summary.txt", 1024)))
    print("DIAG1180 artifacts-validated")
    return code if code in (0, 1, 2) else 2


def main():
    try:
        return bootstrap()
    except BaseException:
        print("DIAG1180 bootstrap-incomplete")
        return 2


if __name__ == "__main__":
    sys.exit(main())
