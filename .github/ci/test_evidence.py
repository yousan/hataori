"""Exercise the guard with real Git indexes, as a PR checkout supplies them."""

from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from evidence import forbidden
from verify_evidence_migration import evidence_target, local_target, pinned_url


CHECK = Path(__file__).with_name("evidence.py").resolve()


class EvidenceTests(unittest.TestCase):
    def check_index(self, paths):
        with tempfile.TemporaryDirectory() as directory:
            subprocess.run(["git", "init", "-q", directory], check=True)
            for name in paths:
                path = Path(directory, name)
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(b"\x89PNG\r\n\x1a\n")
            subprocess.run(["git", "-C", directory, "add", "."], check=True)
            return subprocess.run([sys.executable, str(CHECK)], cwd=directory,
                                  capture_output=True, text=True)

    def test_pr_adding_note_png_fails(self):
        result = self.check_index(["docs/notes/new/screenshot.png"])
        self.assertEqual(result.returncode, 1)
        self.assertIn("evidence-store", result.stderr)
        self.assertIn("docs/notes/new/screenshot.png", result.stderr)

    def test_pr_adding_user_facing_png_passes(self):
        self.assertEqual(self.check_index(["docs/images/guide.png"]).returncode, 0)

    def test_all_extensions_and_allowlist_boundary(self):
        paths = [f"capture.{ext}" for ext in ("png", "jpg", "jpeg", "gif", "webp", "webm", "mp4", "mov", "PNG")]
        self.assertEqual(forbidden(paths), paths)
        self.assertEqual(forbidden(["docs/images-other/a.png", "other/docs/images/a.png"]),
                         ["docs/images-other/a.png", "other/docs/images/a.png"])
        self.assertEqual(forbidden(["docs/images/a.png", "docs/images/nested/a.mov", "notes.md"]), [])

    def test_reference_paths(self):
        self.assertEqual(local_target("docs/notes/a/README.md", "../b/a%20b.png?raw=1#view"),
                         "docs/notes/b/a b.png")
        self.assertEqual(local_target("README.md", "/docs/notes/a.png"), "docs/notes/a.png")
        self.assertIsNone(local_target("README.md", "https://example.com/a.png"))
        self.assertEqual(evidence_target("README.md", "https://raw.githubusercontent.com/yousan/hataori/abc/docs/notes/a.png"),
                         "docs/notes/a.png")
        self.assertEqual(evidence_target("README.md", "https://github.com/yousan/hataori/blob/abc/docs/notes/a.png"),
                         "docs/notes/a.png")
        self.assertIsNone(evidence_target("README.md", "https://example.com/yousan/hataori/abc/a.png"))
        self.assertEqual(pinned_url("a" * 40, "docs/notes/a b.png"),
                         "https://raw.githubusercontent.com/yousan/hataori/" + "a" * 40 + "/docs/notes/a%20b.png")


if __name__ == "__main__":
    unittest.main()
