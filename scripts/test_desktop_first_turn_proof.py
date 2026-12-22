"""Offline composition diagnostics; uses only disposable synthetic Git histories."""
import contextlib
import importlib.util
import io
import json
from pathlib import Path
import shlex
import subprocess
import tempfile
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location(
    "composition", Path(__file__).with_name("desktop-first-turn-proof.py"))
proof = importlib.util.module_from_spec(spec)
spec.loader.exec_module(proof)


class CompositionDiagnosticsTest(unittest.TestCase):
    def test_current_startup_prerequisites_survive_negative_control(self):
        repo = Path(__file__).resolve().parents[1]
        fixed = (repo / proof.RUNNER).read_bytes()
        baseline = proof.startup_baseline(fixed)
        self.assertIn(b"startCommitError bool", baseline)
        self.assertIn(b"lv.startCommitError = true", baseline)
        self.assertIn(b"lv.startCommitError = false", baseline)
        self.assertIn(b"lv.readMore && lv.readErr == nil && !lv.startCommitError", baseline)
        # The current checkStart body and all later guards remain byte-identical.
        start = b"func (r *Runner) checkStart(lv *live) {"
        self.assertEqual(baseline.split(start)[1], fixed.split(start)[1])
        restored = baseline.replace(b"\tr.checkStart(lv)\n" + proof.NORMAL_START_ANCHOR,
                                    proof.NORMAL_START_ANCHOR, 1)
        restored = restored.replace(b"\tif lv.warmPending {\n",
                                    proof.DEFERRED_START_CHECK + b"\tif lv.warmPending {\n", 1)
        self.assertEqual(restored, fixed)

    def test_negative_control_refuses_missing_or_ambiguous_anchors(self):
        fixed = proof.DEFERRED_START_CHECK + proof.NORMAL_START_ANCHOR
        for anchor in [proof.DEFERRED_START_CHECK, proof.NORMAL_START_ANCHOR]:
            for changed in [fixed.replace(anchor, b""), fixed + anchor]:
                with self.subTest(anchor=anchor, changed=changed):
                    with self.assertRaisesRegex(ValueError, "anchor changed or ambiguous"):
                        proof.startup_baseline(changed)

    def test_failed_command_reports_both_streams_and_preserves_exception(self):
        for stdout, stderr in [(b"captured stdout\xff", b"captured stderr\xfe"),
                               (b"", b"")]:
            with self.subTest(stdout=stdout), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                command = ["git", "-C", str(root / "candidate with space"),
                           "rev-parse", "HEAD"]
                failure = subprocess.CalledProcessError(17, command, stdout, stderr)
                log = io.StringIO()
                with patch.object(proof.subprocess, "run", side_effect=failure), \
                        contextlib.redirect_stderr(log):
                    with self.assertRaises(subprocess.CalledProcessError) as raised:
                        proof.compose(root / "candidate with space", root / "companion",
                                      root / "output", "a" * 40)
                self.assertIs(raised.exception, failure)
                self.assertEqual(raised.exception.returncode, 17)
                self.assertIn(shlex.join(command), log.getvalue())
                self.assertIn("stdout:\n" + stdout.decode("utf-8", errors="replace"), log.getvalue())
                self.assertIn("stderr:\n" + stderr.decode("utf-8", errors="replace"), log.getvalue())

    def test_reviewed_pin_matches_workflow_and_integrated_confinement(self):
        repo = Path(__file__).resolve().parents[1]
        workflow = (repo / ".github/workflows/desktop-first-turn.yml").read_text()
        self.assertEqual(workflow.count("ref: " + proof.DESKTOP), 2)
        for path in ["cmd/hataori/desktop_workspaces.go", "cmd/hataori/desktop_tasks.go"]:
            with self.subTest(path=path):
                reviewed = subprocess.run(["git", "-C", str(repo), "show", proof.DESKTOP + ":" + path],
                                          check=True, capture_output=True).stdout
                self.assertEqual((repo / path).read_bytes(), reviewed,
                                 "update the reviewed desktop pin before native proof")

    def test_preflight_runs_on_ready_prs_and_native_proof_only_on_push(self):
        repo = Path(__file__).resolve().parents[1]
        workflow = (repo / ".github/workflows/desktop-first-turn.yml").read_text()
        self.assertNotIn("pull_request.number ==", workflow)
        jobs = workflow.split("\njobs:\n", 1)[1]
        preflight, native = jobs.split("\n  first-local-turn:\n", 1)
        self.assertIn("github.event_name == 'pull_request' && !github.event.pull_request.draft", preflight)
        self.assertIn("\n    if: github.event_name == 'push'\n", native)

    def test_real_merge_conflict_and_successful_composition(self):
        for conflict in [True, False]:
            with self.subTest(conflict=conflict), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                candidate = root / "candidate"
                companion = root / "companion"
                candidate.mkdir()
                env = {"PATH": "/usr/bin:/bin", "HOME": str(root), "LC_ALL": "C",
                       "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null",
                       "GIT_AUTHOR_NAME": "Fixture", "GIT_AUTHOR_EMAIL": "fixture@example.invalid",
                       "GIT_COMMITTER_NAME": "Fixture", "GIT_COMMITTER_EMAIL": "fixture@example.invalid"}

                def git(*args, repo=candidate):
                    return subprocess.run(["git", "-C", str(repo), *args], env=env,
                                          check=True, capture_output=True).stdout.decode().strip()

                def write(path, text):
                    target = candidate / path
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_text(text)

                def commit(message):
                    git("add", ".")
                    git("commit", "-m", message)
                    return git("rev-parse", "HEAD")

                git("init", "--initial-branch=main")
                runner = ("package runner\n\n// diagnostic placeholder\n// readFollowedLines\n"
                          "// stable one\n// stable two\n// stable three\n")
                fixed_runner = (runner.replace("// diagnostic placeholder", "// startCommitError") +
                                proof.DEFERRED_START_CHECK.decode() + proof.NORMAL_START_ANCHOR.decode())
                write(proof.RUNNER, runner)
                for path in ["internal/runner/followed_source.go", "internal/forge/github/github.go",
                             "internal/forge/github/transport_test.go"]:
                    write(path, "fixture\n")
                write("conflict.txt", "base\n")
                main = commit("base fixture")
                write(proof.RUNNER, fixed_runner)
                timeout = commit("startup diagnostic fixture")
                git("clone", "--no-hardlinks", str(candidate), str(companion))
                desktop_runner = (fixed_runner +
                                  "\t// PrepareSpec may narrow fixture authority.\n"
                                  "\tPrepareSpec func()\n"
                                  "\tif r.PrepareSpec != nil {\n\t\tr.PrepareSpec()\n\t}\n")
                target = companion / proof.RUNNER
                target.write_text(desktop_runner)
                for path in ["cmd/hataori/desktop_workspaces.go", "cmd/hataori/desktop_tasks.go"]:
                    target = companion / path
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_text("desktop fixture\n")
                if conflict:
                    (companion / "conflict.txt").write_text("desktop\n")
                git("add", ".", repo=companion)
                git("commit", "-m", "desktop fixture", repo=companion)
                desktop = git("rev-parse", "HEAD", repo=companion)
                write("conflict.txt" if conflict else "candidate.txt", "candidate\n")
                head = commit("candidate fixture")
                log, success = io.StringIO(), io.StringIO()
                with patch.multiple(proof, MAIN=main, TIMEOUT=timeout, DESKTOP=desktop), \
                        contextlib.redirect_stderr(log), contextlib.redirect_stdout(success):
                    if conflict:
                        with self.assertRaises(subprocess.CalledProcessError) as raised:
                            proof.compose(candidate, companion, root / "output", head)
                        self.assertEqual(raised.exception.returncode, 1)
                        self.assertIn("merge-tree --write-tree " + head + " " + desktop, log.getvalue())
                        self.assertIn("conflict.txt", log.getvalue())
                        self.assertIn("CONFLICT", log.getvalue())
                        self.assertFalse((root / "output/composition.json").exists())
                    else:
                        manifest = proof.compose(candidate, companion, root / "output", head)
                        self.assertEqual(log.getvalue(), "")
                        self.assertEqual(manifest["candidate"], head)
                        self.assertFalse(manifest["conflict"])
                        self.assertFalse(manifest["product_branch_import"])
                        self.assertEqual(json.loads((root / "output/composition.json").read_text()), manifest)
                        self.assertEqual((root / "output/source" / proof.RUNNER).read_text(), desktop_runner)
                        self.assertEqual((root / "output/baseline-runner.go").read_bytes(),
                                         proof.startup_baseline(desktop_runner.encode()))
                        self.assertEqual(json.loads(success.getvalue())["tree"], manifest["tree"])
                self.assertEqual(git("rev-parse", "HEAD"), head)
                self.assertEqual(git("status", "--porcelain"), "")
                self.assertEqual(git("rev-parse", "HEAD", repo=companion), desktop)
                self.assertEqual(git("status", "--porcelain", repo=companion), "")

                if not conflict:
                    # Integration changed the confinement contract after the old
                    # companion. Reproduce the failure, then advance to reviewed
                    # integrated sources without weakening the byte check.
                    git("fetch", str(companion), desktop)
                    git("merge", "--no-edit", desktop)
                    write("cmd/hataori/desktop_workspaces.go", "integrated desktop fixture\n")
                    integrated = commit("integrated confinement contract")
                    with patch.multiple(proof, MAIN=main, TIMEOUT=timeout, DESKTOP=desktop), \
                            contextlib.redirect_stdout(io.StringIO()):
                        with self.assertRaisesRegex(ValueError, "desktop workspace confinement changed"):
                            proof.compose(candidate, companion, root / "stale-output", integrated)
                    self.assertFalse((root / "stale-output/composition.json").exists())
                    git("fetch", str(candidate), integrated, repo=companion)
                    git("checkout", "--detach", integrated, repo=companion)
                    with patch.multiple(proof, MAIN=main, TIMEOUT=timeout, DESKTOP=integrated), \
                            contextlib.redirect_stdout(io.StringIO()):
                        updated = proof.compose(candidate, companion, root / "integrated-output", integrated)
                    self.assertEqual(git("rev-parse", "HEAD"), integrated)
                    self.assertEqual(git("status", "--porcelain"), "")
                    self.assertEqual(git("rev-parse", "HEAD", repo=companion), integrated)
                    self.assertEqual(git("status", "--porcelain", repo=companion), "")
                    self.assertEqual(updated["desktop_companion"], integrated)
                    self.assertEqual(updated["tree"], git("rev-parse", integrated + "^{tree}"))
                    self.assertEqual((root / "integrated-output/source/cmd/hataori/desktop_workspaces.go").read_text(),
                                     "integrated desktop fixture\n")
                    self.assertEqual((root / "integrated-output/baseline-runner.go").read_bytes(),
                                     proof.startup_baseline(desktop_runner.encode()))


if __name__ == "__main__":
    unittest.main()
