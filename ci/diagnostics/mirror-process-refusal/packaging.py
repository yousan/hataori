"""Pure deterministic packaging. No file access, transport or execution."""
import base64
import hashlib
import json

TARGET = "8f014546d940bcd466162021c8fff614b4922523"
TREE = "93c3c21ee9aa9a2539360806ce8b8f3893676460"
PATCH_SHA256 = "999f644822c8a8300cea3829f8f03849a98070553fcafe555509a81be5333f63"
APPLIED_PINS = {
    "internal/workspace/mirrorrefs_test.go": "e1979078276bc4df15070e42d69ca40805b7088858f3dc1c4af7600868f1012b",
    "internal/workspace/refusal_observer_test.go": "d5dab709854f99909c4531f76a217450080ad8cd6a2535b990c3bf032ebbb360",
    "internal/workspace/refusal_observer_synthetic_test.go": "fed68af28641ccd599646d1900917e70d4f37981961c5a1522cf2b87b3f534d7",
}


def encoded(value):
    return (json.dumps(value, sort_keys=True, indent=2) + "\n").encode("ascii")


def build(files):
    if set(files) != {"observer1180.patch", "capture.py", "summary.py"}:
        raise ValueError("invalid payload inventory")
    if any(type(data) is not bytes or len(data) > 65536 for data in files.values()):
        raise ValueError("invalid payload size")
    if hashlib.sha256(files["observer1180.patch"]).hexdigest() != PATCH_SHA256:
        raise ValueError("observer changed")
    manifest = encoded({"schema": 1, "target": TARGET, "tree": TREE,
                        "goVersion": "go1.27.4", "goPlatform": "linux/amd64",
                        "observerManifestSHA256": "34be6ad7124fa4a81fcee203bd9e11cf07f02d93c1800a47beb7b18d668fb9fb",
                        "appliedFiles": APPLIED_PINS,
                        "files": {name: {"size": len(data), "sha256": hashlib.sha256(data).hexdigest()}
                                  for name, data in sorted(files.items())}})
    all_files = dict(files, **{"manifest.json": manifest})
    capsule = encoded({"schema": 1, "manifestSHA256": hashlib.sha256(manifest).hexdigest(),
                       "files": {name: {"size": len(data), "sha256": hashlib.sha256(data).hexdigest(),
                                        "base64": base64.b64encode(data).decode("ascii")}
                                 for name, data in sorted(all_files.items())}})
    if len(capsule) > 262144:
        raise ValueError("invalid capsule size")
    return manifest, capsule
