#!/usr/bin/env python3
"""Summarize one `go test -json` run as per-test timing (#1655).

Reads the run on stdin and prints it as plain `go test` would: package
result lines, package output, and the output of tests that failed or never
finished. Writes a summary of times, never of output, to --out.

The summary keeps, for each package, its result, its elapsed time and
whether it came from the test cache, and for the package named by
--tests-for, each top-level test's run, pause, cont and result events as
offsets from the package's start. It keeps no output, environment, subtest
names or names that are not plain test names: those are only counted.

Every line is read to the end, so the tests are never stopped early. Every
line `go test -json` writes on stdout is one JSON event ending in a newline,
build output included. When the run cannot be summarized (a line that is
not such an event, cut short or not JSON at all, a number that is not
finite, or a summary that cannot be written), every line is still shown, no
summary is written, and the exit status is not 0. A run that stops between
two events is summarized: what never finished is incomplete.

Each --require PACKAGE.TEST names a top-level test that must run and pass,
with every subtest it starts passing too (#1952). A test that skips, fails,
never finishes or never runs is told on stderr, the summary keeps each
required test's result, and the exit status is 3. A test gated on the CI
environment skips quietly when the job's environment stops reaching it;
this is what makes such a skip fail the job.
"""

import argparse
import json
import math
import os
import re
import sys
from datetime import datetime, timezone

SCHEMA = "hataori-test-timing/1"
TEST_NAME = re.compile(r"(Test|Example|Fuzz)[A-Za-z0-9_]{0,195}\Z")
PACKAGE = re.compile(r"[A-Za-z0-9._~/-]{1,300}\Z")
SHA = re.compile(r"([0-9a-f]{40}|[0-9a-f]{64})\Z")
DIGITS = re.compile(r"[0-9]{1,20}\Z")
OSES = ("Linux", "macOS")
TEST_ACTIONS = ("run", "pause", "cont", "pass", "fail", "skip")
DONE = ("pass", "fail", "skip")
MAX_EVENTS = 64
TIME = re.compile(r"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?(Z|[+-]\d\d:\d\d)\Z")
RESULT_LINE = re.compile(r"(ok|FAIL)\s")
UNMET = 3  # exit status when a required test did not pass


class Malformed(Exception):
    """An event that `go test -json` does not write."""


def parse_time(value):
    m = TIME.match(value) if isinstance(value, str) else None
    if not m:
        raise Malformed("Time")
    zone = "+00:00" if m.group(3) == "Z" else m.group(3)
    frac = (m.group(2) or "").ljust(6, "0")[:6]
    return datetime.fromisoformat(f"{m.group(1)}.{frac}{zone}").astimezone(timezone.utc)


def elapsed_of(event):
    value = event.get("Elapsed")
    if value is None:
        return None
    if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value) or value < 0:
        raise Malformed("Elapsed")
    return round(float(value), 3)


class Collector:
    def __init__(self, tests_for, write, required=()):
        self.tests_for = tests_for
        # (package, test) -> its result and its subtests' results
        self.required = {key: {"result": "missing", "subtests": {}} for key in required}
        self.write = write  # shows one piece of the log
        self.packages = {}
        self.rejected_packages = set()
        self.buffers = {}  # (package, test) -> output held until the test ends

    def package(self, name):
        if name not in self.packages:
            self.packages[name] = {
                "start": None, "result": "incomplete", "elapsed": None,
                "cached": False, "tests": {}, "subtests": set(),
                "rejected_names": set(),
            }
        return self.packages[name]

    def line(self, raw):
        if not raw.endswith("\n"):
            raise Malformed("cut short")
        event = parse_event(raw)
        if not isinstance(event, dict):
            raise Malformed("event")
        action = event.get("Action")
        if not isinstance(action, str):
            raise Malformed("Action")
        output = event.get("Output")
        if output is not None and not isinstance(output, str):
            raise Malformed("Output")
        if action in ("build-output", "build-fail"):
            if output:
                self.write(output)
            return
        name = event.get("Package")
        if not isinstance(name, str):
            raise Malformed("Package")
        test = event.get("Test")
        if test is not None and not isinstance(test, str):
            raise Malformed("Test")
        at = parse_time(event.get("Time"))
        elapsed = elapsed_of(event)
        if action == "output":
            self.show(name, test, output or "")
        valid = bool(PACKAGE.match(name))
        if not valid:
            self.rejected_packages.add(name)
        if test is None:
            if valid:
                self.package_event(name, action, at, elapsed, output)
            elif action in DONE:
                self.flush(name)
            return
        if action in DONE:
            text = "".join(self.buffers.pop((name, test), []))
            if action == "fail":
                self.write(text)
        if valid and name == self.tests_for:
            self.test_event(self.package(name), test, action, at, elapsed)
        self.required_event(name, test, action)

    def required_event(self, name, test, action):
        top, _, sub = test.partition("/")
        r = self.required.get((name, top))
        if r is None or action not in ("run",) + DONE:
            return
        if not sub:
            r["result"] = "incomplete" if action == "run" else action
        else:
            r["subtests"][sub] = "incomplete" if action == "run" else action

    def unmet(self):
        """Each required test that did not pass, with why, in the given order."""
        out = []
        for (name, test), r in self.required.items():
            counts = required_counts(r)
            bad = {k: v for k, v in counts.items() if k != "pass"}
            if r["result"] != "pass" or bad:
                why = r["result"] + "".join(f", {n} subtest {k}" for k, n in sorted(bad.items()))
                out.append((f"{name}.{test}", why))
        return out

    def show(self, name, test, output):
        if test is not None:
            self.buffers.setdefault((name, test), []).append(output)
            return
        if RESULT_LINE.match(output):
            self.flush(name)
        if output != "PASS\n":
            self.write(output)

    def flush(self, name):
        for key in [k for k in self.buffers if k[0] == name]:
            self.write("".join(self.buffers.pop(key)))

    def package_event(self, name, action, at, elapsed, output):
        p = self.package(name)
        if action == "start":
            p["start"] = at
        elif action == "output" and re.match(r"ok\s+\S+\s+\(cached\)", output or ""):
            p["cached"] = True
        elif action in DONE:
            self.flush(name)
            p["result"] = action
            p["elapsed"] = elapsed

    def test_event(self, p, test, action, at, elapsed):
        if not TEST_NAME.match(test.split("/", 1)[0]):
            p["rejected_names"].add(test)
            return
        if "/" in test:
            p["subtests"].add(test)
            return
        if action not in TEST_ACTIONS:
            return
        t = p["tests"].setdefault(test, {"events": [], "result": "incomplete",
                                         "elapsed": None, "overflow": 0})
        if len(t["events"]) < MAX_EVENTS:
            offset = None if p["start"] is None else round((at - p["start"]).total_seconds(), 3)
            t["events"].append([action, offset])
        else:
            t["overflow"] += 1
        if action in DONE:
            t["result"] = action
            t["elapsed"] = elapsed

    def finish(self):
        for name in list(self.packages):
            self.flush(name)
        for key in list(self.buffers):
            self.write("".join(self.buffers.pop(key)))

    def summary(self, meta):
        packages = {}
        for name, p in sorted(self.packages.items()):
            entry = {
                "result": p["result"],
                "elapsed": p["elapsed"],
                "cached": p["cached"],
                # Only a finished, passing, uncached run is a time sample.
                "timing_sample": p["result"] == "pass" and not p["cached"] and p["elapsed"] is not None,
            }
            if name == self.tests_for:
                entry["tests"] = dict(sorted(p["tests"].items()))
                entry["subtests"] = len(p["subtests"])
                entry["rejected_names"] = len(p["rejected_names"])
            packages[name] = entry
        required = {f"{name}.{test}": {"result": r["result"], "subtests": required_counts(r)}
                    for (name, test), r in sorted(self.required.items())}
        return dict(meta, packages=packages, rejected_packages=len(self.rejected_packages),
                    required=required)


def required_counts(r):
    """How many of a required test's subtests ended each way; no names."""
    counts = {}
    for result in r["subtests"].values():
        counts[result] = counts.get(result, 0) + 1
    return counts


def required_test(value):
    """PACKAGE.TEST: a package path, then a top-level test's name."""
    name, _, test = value.rpartition(".")
    if not PACKAGE.match(name) or not TEST_NAME.match(test):
        raise argparse.ArgumentTypeError(f"not PACKAGE.TEST: {value!r}")
    return name, test


def parse_event(raw):
    def constant(name):
        raise Malformed(name)  # NaN and Infinity are not JSON
    try:
        return json.loads(raw, parse_constant=constant)
    except ValueError:
        raise Malformed("JSON") from None


def meta_from(env, run):
    def valid(key, pattern):
        value = env.get(key, "")
        return value if pattern.match(value) else None
    os_name = env.get("RUNNER_OS")
    return {
        "schema": SCHEMA,
        "sha": valid("GITHUB_SHA", SHA),
        "run_id": valid("GITHUB_RUN_ID", DIGITS),
        "attempt": valid("GITHUB_RUN_ATTEMPT", DIGITS),
        "os": os_name if os_name in OSES else None,
        "run": run,
    }


def main(argv=None, stdin=None, stdout=None, env=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--run", required=True, choices=("all", "cmd", "rest"))
    parser.add_argument("--out", required=True)
    parser.add_argument("--tests-for", default="github.com/yousan/hataori/cmd/hataori")
    parser.add_argument("--require", action="append", default=[], type=required_test,
                        metavar="PACKAGE.TEST", help="a top-level test that must run and pass")
    args = parser.parse_args(argv)
    stdin = stdin or sys.stdin.buffer
    stdout = stdout or sys.stdout
    env = os.environ if env is None else env

    def write(text):
        if text:
            stdout.write(text if text.endswith("\n") else text + "\n")
            stdout.flush()

    collector = Collector(args.tests_for, write, args.require)
    failure = None
    for raw in stdin:
        text = raw.decode("utf-8", "replace") if isinstance(raw, bytes) else raw
        if failure is not None:
            show_raw(text, write)
            continue
        try:
            collector.line(text)
        except Exception as e:  # keep reading: the tests must not be stopped
            failure = e
            # From here on, show everything: held output included.
            collector.finish()
            show_raw(text, write)
    if failure is None:
        try:
            collector.finish()
            body = json.dumps(collector.summary(meta_from(env, args.run)), indent=1, sort_keys=True,
                              allow_nan=False)
            tmp = args.out + ".tmp"
            with open(tmp, "w", encoding="utf-8") as f:
                f.write(body + "\n")
            os.replace(tmp, args.out)
        except Exception as e:
            failure = e
    if failure is None:
        unmet = collector.unmet()
        for test, why in unmet:
            sys.stderr.write(f"test_timing: required test {test} did not pass: {why}\n")
        return UNMET if unmet else 0
    # Only the kind of failure: its message could carry test output.
    sys.stderr.write(f"test_timing: no summary written: {type(failure).__name__}\n")
    return 2


def show_raw(text, write):
    try:
        output = json.loads(text).get("Output")
        if isinstance(output, str):
            write(output)
            return
    except Exception:
        pass
    write(text)


if __name__ == "__main__":
    sys.exit(main())
