"""Tests for test_timing.py and go-test-timing.sh against captured `go test -json`.

testdata/test-timing holds real output of Go 1.27.4 (see its README).
Run: python3 -m unittest discover -s .github/ci -p 'test_test_timing.py'
"""

import contextlib
import io
import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
DATA = os.path.join(HERE, "testdata", "test-timing")
sys.path.insert(0, HERE)
import test_timing  # noqa: E402

ENV = {
    "GITHUB_SHA": "d27bc14e912b6235038aea1919c30ddace669d7d",
    "GITHUB_RUN_ID": "47601443665",
    "GITHUB_RUN_ATTEMPT": "1",
    "RUNNER_OS": "Linux",
}
PRIVATE = ("private-log-marker", "private-failure-text", "private-skip-reason", "sub case")


def capture(name):
    with open(os.path.join(DATA, name), "rb") as f:
        return f.read()


def collect(data, tests_for, env=ENV):
    """Runs the collector; returns (status, log, summary text or None)."""
    with tempfile.TemporaryDirectory() as d:
        out = os.path.join(d, "summary.json")
        log = io.StringIO()
        status = test_timing.main(["--run", "all", "--out", out, "--tests-for", tests_for],
                                  stdin=io.BytesIO(data), stdout=log, env=env)
        text = None
        if os.path.exists(out):
            with open(out, encoding="utf-8") as f:
                text = f.read()
        return status, log.getvalue(), text


class Summary(unittest.TestCase):
    def test_pass_fail_skip_and_parallel(self):
        status, log, text = collect(capture("pass-fail.jsonl"), "example.com/m/a")
        self.assertEqual(status, 0)
        s = json.loads(text)
        self.assertEqual((s["schema"], s["sha"], s["run_id"], s["attempt"], s["os"], s["run"]),
                         ("hataori-test-timing/1", ENV["GITHUB_SHA"], "47601443665", "1", "Linux", "all"))
        a = s["packages"]["example.com/m/a"]
        self.assertEqual((a["result"], a["cached"], a["timing_sample"]), ("fail", False, False))
        self.assertEqual({k: v["result"] for k, v in a["tests"].items()}, {
            "TestSerial": "pass", "TestParallelOne": "pass", "TestParallelTwo": "pass",
            "TestSkipped": "skip", "TestFails": "fail"})
        self.assertEqual([e[0] for e in a["tests"]["TestParallelOne"]["events"]],
                         ["run", "pause", "cont", "pass"])
        self.assertGreaterEqual(a["tests"]["TestSerial"]["elapsed"], 0.02)
        self.assertEqual(a["subtests"], 2)
        b = s["packages"]["example.com/m/b"]
        self.assertEqual((b["result"], b["cached"], b["timing_sample"]), ("pass", False, True))
        self.assertNotIn("tests", b)
        # The log is plain `go test`: result lines, and the failing test's output only.
        self.assertIn("ok  \texample.com/m/b\t", log)
        self.assertIn("FAIL\texample.com/m/a\t", log)
        self.assertIn("private-failure-text", log)
        self.assertNotIn("private-log-marker", log)
        self.assertNotIn("private-skip-reason", log)

    def test_no_output_leaks_into_the_summary(self):
        for name in ("pass-fail.jsonl", "timeout.jsonl", "buildfail.jsonl", "vetfail.jsonl", "cached.jsonl"):
            for pkg in ("example.com/m/a", "example.com/m/c"):
                _, _, text = collect(capture(name), pkg)
                for private in PRIVATE + ("panic", "goroutine", "syntax error", "=== RUN", "--- "):
                    self.assertNotIn(private, text, (name, pkg, private))

    def test_cached_is_never_a_sample(self):
        status, log, text = collect(capture("cached.jsonl"), "example.com/m/b")
        b = json.loads(text)["packages"]["example.com/m/b"]
        self.assertEqual((status, b["result"], b["cached"], b["timing_sample"]), (0, "pass", True, False))
        self.assertIn("(cached)", log)

    def test_timeout_leaves_the_test_incomplete_and_shows_its_output(self):
        status, log, text = collect(capture("timeout.jsonl"), "example.com/m/c")
        c = json.loads(text)["packages"]["example.com/m/c"]
        self.assertEqual((status, c["result"], c["timing_sample"]), (0, "fail", False))
        self.assertEqual(c["tests"]["TestHangs"]["result"], "incomplete")
        self.assertIsNone(c["tests"]["TestHangs"]["elapsed"])
        self.assertEqual(c["tests"]["TestQuick"]["result"], "pass")
        self.assertIn("panic: test timed out", log)
        self.assertLess(log.index("panic: test timed out"), log.index("FAIL\texample.com/m/c"))

    def test_build_failure(self):
        status, log, text = collect(capture("buildfail.jsonl"), "example.com/m/d")
        d = json.loads(text)["packages"]["example.com/m/d"]
        self.assertEqual((status, d["result"], d["timing_sample"], d["tests"]), (0, "fail", False, {}))
        self.assertIn("syntax error", log)

    def test_build_diagnostics_are_events(self):
        status, log, text = collect(capture("vetfail.jsonl"), "example.com/m/e")
        e = json.loads(text)["packages"]["example.com/m/e"]
        self.assertEqual((status, e["result"], e["timing_sample"]), (0, "fail", False))
        self.assertIn("wrong type string", log)
        self.assertIn("FAIL\texample.com/m/e [build failed]", log)

    def test_missing_terminal_is_incomplete(self):
        # The capture, cut before package b's terminal event.
        lines = capture("pass-fail.jsonl").splitlines(keepends=True)
        cut = next(i for i, l in enumerate(lines)
                   if json.loads(l).get("Package") == "example.com/m/b"
                   and json.loads(l)["Action"] == "pass" and "Test" not in json.loads(l))
        status, _, text = collect(b"".join(lines[:cut]), "example.com/m/b")
        b = json.loads(text)["packages"]["example.com/m/b"]
        self.assertEqual((status, b["result"], b["elapsed"], b["timing_sample"]),
                         (0, "incomplete", None, False))
        self.assertEqual(b["tests"]["TestOK"]["result"], "pass")

    def test_invalid_names_are_counted_not_kept(self):
        # The capture with test and package names that are not plain names.
        out = []
        for line in capture("pass-fail.jsonl").splitlines(keepends=True):
            e = json.loads(line)
            if e.get("Test") == "TestSerial":
                e["Test"] = "Test<script>alert(1)</script>"
            if e.get("Package") == "example.com/m/b":
                e["Package"] = "example.com/m/b; rm -rf"
            out.append((json.dumps(e) + "\n").encode())
        status, _, text = collect(b"".join(out), "example.com/m/a")
        s = json.loads(text)
        self.assertEqual(status, 0)
        self.assertEqual(s["packages"]["example.com/m/a"]["rejected_names"], 1)
        self.assertNotIn("TestSerial", s["packages"]["example.com/m/a"]["tests"])
        self.assertEqual(s["rejected_packages"], 1)
        self.assertNotIn("script", text)
        self.assertNotIn("rm -rf", text)

    def test_invalid_metadata_is_dropped(self):
        env = {"GITHUB_SHA": "HEAD", "GITHUB_RUN_ID": "1;x", "GITHUB_RUN_ATTEMPT": "", "RUNNER_OS": "Windows"}
        _, _, text = collect(capture("cached.jsonl"), "example.com/m/b", env)
        s = json.loads(text)
        self.assertEqual((s["sha"], s["run_id"], s["attempt"], s["os"]), (None, None, None, None))


class Failure(unittest.TestCase):
    def test_malformed_event_fails_and_still_shows_the_rest(self):
        # The capture with one event's Elapsed changed to text.
        lines = capture("pass-fail.jsonl").splitlines(keepends=True)
        bad = json.loads(lines[10])
        bad["Elapsed"] = "soon"
        lines[10] = (json.dumps(bad) + "\n").encode()
        status, log, text = collect(b"".join(lines), "example.com/m/a")
        self.assertNotEqual(status, 0)
        self.assertIsNone(text)
        self.assertIn("private-failure-text", log)
        self.assertIn("FAIL\texample.com/m/a\t", log)
        self.assertIn("ok  \texample.com/m/b\t", log)

    def assert_fails_and_shows(self, data, *shown):
        status, log, text = collect(data, "example.com/m/a")
        self.assertNotEqual(status, 0)
        self.assertIsNone(text)
        for s in shown:
            self.assertIn(s, log)

    def test_event_cut_short_fails(self):
        # The capture, cut inside its last event, inside an earlier event, and
        # just before the newline that ends every event.
        data = capture("pass-fail.jsonl")
        last = data.rstrip(b"\n").rfind(b"\n") + 1
        self.assertFalse(data[:-1].endswith(b"\n"))
        terminal = json.loads(data[last:])  # package a's own result
        self.assertEqual((terminal["Package"], terminal["Action"], "Test" in terminal),
                         ("example.com/m/a", "fail", False))
        for cut in (data[:last + 11], data[:-1]):
            self.assert_fails_and_shows(cut, "private-failure-text", "FAIL\texample.com/m/a\t")
        middle = data.index(b"\n", len(data) // 2) + 1
        cut = data[:middle + 11] + b"\n" + data[middle:]
        self.assert_fails_and_shows(cut, "private-failure-text", "FAIL\texample.com/m/a\t",
                                    "ok  \texample.com/m/b\t")

    def test_line_that_is_not_json_fails(self):
        lines = capture("pass-fail.jsonl").splitlines(keepends=True)
        for bad in (b"ok  \texample.com/m/b\t0.003s\n", b"\n", b"null\n"):
            self.assert_fails_and_shows(b"".join(lines[:5] + [bad] + lines[5:]),
                                        "private-failure-text", "ok  \texample.com/m/b\t")

    def test_elapsed_that_is_not_finite_fails(self):
        # The capture with the last terminal Elapsed changed.
        lines = capture("pass-fail.jsonl").splitlines(keepends=True)
        last = json.loads(lines[-1])
        self.assertIn("Elapsed", last)
        for value in (b"NaN", b"Infinity", b"-Infinity", b"1e999"):
            bad = json.dumps(dict(last, Elapsed=0)).replace('"Elapsed": 0', '"Elapsed": ' + value.decode())
            self.assert_fails_and_shows(b"".join(lines[:-1]) + bad.encode() + b"\n",
                                        "private-failure-text")

    def test_unwritable_summary_fails(self):
        log = io.StringIO()
        status = test_timing.main(["--run", "all", "--out", os.path.join(DATA, "no-such-dir", "s.json")],
                                  stdin=io.BytesIO(capture("cached.jsonl")), stdout=log, env=ENV)
        self.assertNotEqual(status, 0)
        self.assertIn("(cached)", log.getvalue())


class Required(unittest.TestCase):
    """--require: a required test that skips, fails or never runs fails the run (#1952)."""

    def check(self, data, *required):
        with tempfile.TemporaryDirectory() as d:
            out = os.path.join(d, "summary.json")
            log, err = io.StringIO(), io.StringIO()
            argv = ["--run", "all", "--out", out]
            for r in required:
                argv += ["--require", r]
            with contextlib.redirect_stderr(err):
                status = test_timing.main(argv, stdin=io.BytesIO(data), stdout=log, env=ENV)
            with open(out, encoding="utf-8") as f:
                summary = json.load(f)
            return status, err.getvalue(), summary["required"]

    def test_passing_subtests_are_met(self):
        status, err, required = self.check(capture("subtests.jsonl"), "example.com/m/f.TestSubtestsPass")
        self.assertEqual((status, err), (0, ""))
        self.assertEqual(required, {"example.com/m/f.TestSubtestsPass":
                                    {"result": "pass", "subtests": {"pass": 2}}})

    def test_cached_run_is_met(self):
        status, _, required = self.check(capture("cached.jsonl"), "example.com/m/b.TestOK")
        self.assertEqual((status, required["example.com/m/b.TestOK"]["result"]), (0, "pass"))

    def test_skipped_subtest_of_a_passing_test_fails(self):
        status, err, required = self.check(capture("subtests.jsonl"), "example.com/m/f.TestSubtestSkips")
        self.assertEqual(status, test_timing.UNMET)
        self.assertEqual(required["example.com/m/f.TestSubtestSkips"],
                         {"result": "pass", "subtests": {"pass": 1, "skip": 1}})
        self.assertIn("required test example.com/m/f.TestSubtestSkips did not pass: pass, 1 subtest skip",
                      err)
        self.assertNotIn("private-skip-reason", err)
        self.assertNotIn("skips", err.replace("TestSubtestSkips", ""))  # no subtest names

    def test_skipped_failed_missing_and_unfinished_tests_fail(self):
        status, err, required = self.check(
            capture("pass-fail.jsonl"), "example.com/m/a.TestSkipped", "example.com/m/a.TestFails",
            "example.com/m/a.TestGone", "example.com/m/c.TestGone", "example.com/m/a.TestSerial")
        self.assertEqual(status, test_timing.UNMET)
        self.assertEqual({k: v["result"] for k, v in required.items()}, {
            "example.com/m/a.TestSkipped": "skip", "example.com/m/a.TestFails": "fail",
            "example.com/m/a.TestGone": "missing", "example.com/m/c.TestGone": "missing",
            "example.com/m/a.TestSerial": "pass"})
        for line in ("example.com/m/a.TestSkipped did not pass: skip\n",
                     "example.com/m/a.TestFails did not pass: fail, 1 subtest fail\n",
                     "example.com/m/a.TestGone did not pass: missing\n"):
            self.assertIn(line, err)
        self.assertNotIn("TestSerial", err)
        status, err, required = self.check(capture("timeout.jsonl"), "example.com/m/c.TestHangs")
        self.assertEqual((status, required["example.com/m/c.TestHangs"]["result"]),
                         (test_timing.UNMET, "incomplete"))

    def test_malformed_requirement_is_refused(self):
        for bad in ("TestSkipped", "example.com/m/a.", "example.com/m/a.TestX/sub", "a b.TestX"):
            with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                test_timing.main(["--run", "all", "--out", os.devnull, "--require", bad],
                                 stdin=io.BytesIO(b""), stdout=io.StringIO(), env=ENV)


class Wrapper(unittest.TestCase):
    """go-test-timing.sh: neither a failing test nor a failing summary is hidden."""

    def run_wrapper(self, command, out_dir, *options):
        out = os.path.join(out_dir, "s.json")
        p = subprocess.run(["bash", os.path.join(HERE, "go-test-timing.sh"), "all", out, *options, "--",
                            "sh", "-c", command], capture_output=True, text=True, env=dict(os.environ, **ENV))
        return p.returncode, p.stdout, p.stderr, os.path.exists(out)

    def test_both_succeed(self):
        with tempfile.TemporaryDirectory() as d:
            code, out, _, summary = self.run_wrapper(f"cat {DATA}/cached.jsonl", d)
            self.assertEqual((code, summary), (0, True))
            self.assertIn("(cached)", out)

    def test_failing_tests_keep_their_status(self):
        with tempfile.TemporaryDirectory() as d:
            code, out, err, summary = self.run_wrapper(f"cat {DATA}/pass-fail.jsonl; exit 3", d)
            self.assertEqual((code, summary), (3, True))
            self.assertIn("go test failed: exit 3", err)

    def test_failing_summary_fails_the_run(self):
        with tempfile.TemporaryDirectory() as d:
            code, out, err, summary = self.run_wrapper(f"cat {DATA}/cached.jsonl; echo '{{\"Action\":1}}'", d)
            self.assertNotEqual(code, 0)
            self.assertFalse(summary)
            self.assertIn("test timing summary failed", err)

    def test_both_fail_reports_both(self):
        with tempfile.TemporaryDirectory() as d:
            code, _, err, _ = self.run_wrapper("echo '{\"Action\":1}'; exit 4", d)
            self.assertEqual(code, 4)
            self.assertIn("go test failed: exit 4", err)
            self.assertIn("test timing summary failed", err)

    def test_required_test_that_skips_fails_the_run(self):
        with tempfile.TemporaryDirectory() as d:
            code, _, err, summary = self.run_wrapper(
                f"cat {DATA}/subtests.jsonl", d, "--require", "example.com/m/f.TestSubtestsPass",
                "--require", "example.com/m/f.TestSubtestSkips")
            self.assertEqual((code, summary), (3, True))
            self.assertIn("example.com/m/f.TestSubtestSkips did not pass", err)
            self.assertNotIn("example.com/m/f.TestSubtestsPass did not pass", err)
            self.assertIn("a required test did not pass", err)
            self.assertNotIn("test timing summary failed", err)

    def test_required_tests_that_pass_succeed(self):
        with tempfile.TemporaryDirectory() as d:
            code, _, err, summary = self.run_wrapper(
                f"cat {DATA}/subtests.jsonl", d, "--require", "example.com/m/f.TestSubtestsPass")
            self.assertEqual((code, summary, err), (0, True, ""))

    def test_failing_tests_come_before_a_required_test(self):
        with tempfile.TemporaryDirectory() as d:
            code, _, err, _ = self.run_wrapper(f"cat {DATA}/pass-fail.jsonl; exit 1", d,
                                               "--require", "example.com/m/a.TestSkipped")
            self.assertEqual(code, 1)
            self.assertIn("go test failed: exit 1", err)
            self.assertIn("a required test did not pass", err)

    def test_bad_usage_is_refused(self):
        with tempfile.TemporaryDirectory() as d:
            for options in (("--require",), ("--required", "example.com/m/a.TestX")):
                code, _, err, summary = self.run_wrapper("true", d, *options)
                self.assertEqual((code, summary), (2, False), options)
                self.assertIn("usage:", err)


if __name__ == "__main__":
    unittest.main()
