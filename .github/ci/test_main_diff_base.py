"""Tests for main_diff_base.py against captured GitHub Actions API payloads.

testdata/main-diff-base holds real API responses (see its README).
Run: python3 -m unittest discover -s .github/ci -p 'test_main_diff_base.py'
"""

import io
import json
import os
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
DATA = os.path.join(HERE, "testdata", "main-diff-base")
sys.path.insert(0, HERE)
import main_diff_base  # noqa: E402

REPO = "yousan/hataori"
CI_ID = 415474141
DESKTOP_ID = 433954111
F18 = "f18bc4d4096024667acddec1865986ef07cf8187"


def capture(name):
    with open(os.path.join(DATA, name)) as f:
        return json.load(f)


def sha(runs, prefix):
    return next(r["head_sha"] for r in capture(runs)["workflow_runs"]
                if r["head_sha"].startswith(prefix))


class FakeAPI:
    """Serves captures by request path, as the real API would answer."""

    def __init__(self, current, runs, compare="compare-ahead.json"):
        self.current = capture(current)
        self.runs = capture(runs)
        self.compare = capture(compare)
        self.paths = []

    def __call__(self, path):
        self.paths.append(path)
        if path == f"/repos/{REPO}/actions/runs/{self.current['id']}":
            return self.current
        if path.startswith(f"/repos/{REPO}/actions/workflows/{self.current['workflow_id']}/runs?"):
            return self.runs
        if path.startswith(f"/repos/{REPO}/compare/"):
            return self.compare
        raise AssertionError(f"unexpected request {path}")


def run_main(api, head=F18):
    with tempfile.TemporaryDirectory() as d:
        out = os.path.join(d, "output")
        env = {"GITHUB_REPOSITORY": REPO, "GITHUB_RUN_ID": str(api.current["id"]),
               "GITHUB_SHA": head, "GITHUB_OUTPUT": out}
        log = io.StringIO()
        main_diff_base.main(env=env, get=api, stdout=log)
        with open(out) as f:
            return f.read(), log.getvalue()


class MainDiffBaseTest(unittest.TestCase):
    def test_docs_only_push_after_cancelled_runs_diffs_from_last_success(self):
        # CI on f18bc4d4 changed one docs file. The 17 merges before it had
        # their runs cancelled; event.before was 43c42e2d, whose run was one
        # of them. The base must be the newest successful run, bddebe12, so
        # the range holds the code of the cancelled merges.
        api = FakeAPI("ci-run-f18bc4d4.json", "ci-runs-success.json")
        output, _ = run_main(api)
        bddebe12 = sha("ci-runs-success.json", "bddebe12")
        self.assertEqual(output, f"base={bddebe12}\n")
        self.assertEqual(api.paths[-1], f"/repos/{REPO}/compare/{bddebe12}...{F18}?per_page=1")
        self.assertIn("status=success", api.paths[1])
        self.assertIn("branch=main", api.paths[1])
        self.assertIn("event=push", api.paths[1])

    def test_new_base_brings_back_the_cancelled_code(self):
        # git diff --name-only of both ranges: from event.before the push is
        # docs-only and every suite job was skipped; from the chosen base it
        # holds the cancelled merges' Go code, so the code filter is true.
        def names(name):
            with open(os.path.join(DATA, name)) as f:
                return f.read().split()
        old = names("range-43c42e2d-f18bc4d4.txt")
        new = names("range-bddebe12-f18bc4d4.txt")
        self.assertTrue(old and all(p.startswith("docs/") for p in old))
        self.assertTrue(any(p.startswith("internal/") and p.endswith(".go") for p in new))

    def test_cancelled_runs_are_passed_over(self):
        # The completed listing has the cancelled 43c42e2d..4c6a6672 runs
        # newest; none of them may serve as the base.
        api = FakeAPI("ci-run-f18bc4d4.json", "ci-runs-completed.json")
        cancelled = [r for r in api.runs["workflow_runs"] if r["conclusion"] == "cancelled"]
        self.assertGreaterEqual(len(cancelled), 17)
        output, _ = run_main(api)
        self.assertEqual(output, f"base={sha('ci-runs-success.json', 'bddebe12')}\n")

    def test_earlier_run_ignores_later_runs(self):
        # bddebe12 itself followed two cancelled runs; it must diff from
        # 6b518d8c even though the listing now holds later successes.
        api = FakeAPI("ci-run-bddebe12.json", "ci-runs-success.json")
        output, _ = run_main(api, head=api.current["head_sha"])
        self.assertEqual(output, f"base={sha('ci-runs-success.json', '6b518d8c')}\n")

    def test_desktop_uses_its_own_runs(self):
        api = FakeAPI("desktop-run-f18bc4d4.json", "desktop-runs-success.json")
        self.assertEqual(api.current["workflow_id"], DESKTOP_ID)
        output, _ = run_main(api)
        self.assertEqual(output, f"base={sha('desktop-runs-success.json', '43c42e2d')}\n")
        self.assertIn(f"/actions/workflows/{DESKTOP_ID}/runs?", api.paths[1])

    def test_other_workflow_runs_are_not_a_base(self):
        api = FakeAPI("desktop-run-f18bc4d4.json", "ci-runs-success.json")
        self.assertEqual(run_main(api)[0], "base=\n")

    def test_base_not_in_history_runs_everything(self):
        api = FakeAPI("ci-run-f18bc4d4.json", "ci-runs-success.json", "compare-behind.json")
        output, log = run_main(api)
        self.assertEqual(output, "base=\n")
        self.assertIn("::warning::", log)

    def test_identical_tree_is_a_base(self):
        self.assertTrue(main_diff_base.is_ancestor(capture("compare-identical.json")))
        self.assertTrue(main_diff_base.is_ancestor(capture("compare-ahead.json")))
        self.assertFalse(main_diff_base.is_ancestor(capture("compare-behind.json")))

    def test_no_successful_run_runs_everything(self):
        api = FakeAPI("ci-run-f18bc4d4.json", "ci-runs-completed.json")
        api.runs = {"total_count": 0, "workflow_runs": []}
        self.assertEqual(run_main(api)[0], "base=\n")

    def test_api_failure_runs_everything(self):
        def broken(path):
            raise OSError("HTTP Error 403: Forbidden")
        with tempfile.TemporaryDirectory() as d:
            out = os.path.join(d, "output")
            env = {"GITHUB_REPOSITORY": REPO, "GITHUB_RUN_ID": "1",
                   "GITHUB_SHA": F18, "GITHUB_OUTPUT": out}
            log = io.StringIO()
            main_diff_base.main(env=env, get=broken, stdout=log)
            with open(out) as f:
                self.assertEqual(f.read(), "base=\n")
        self.assertIn("403", log.getvalue())


if __name__ == "__main__":
    unittest.main()
