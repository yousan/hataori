"""Pure, bounded extraction of fixed observer vocabulary; never retain raw logs."""
import re

MAX_RAW = 8 * 1024 * 1024
MAX_LINE = 4096
MAX_SUMMARY = 1024
UNKNOWN_MARKER = b"observer1180 match=unknown samples=none"
marker = rb"observer1180 match=permission-denied snapshots=non-atomic"
for index in (1, 2):
    prefix = rb" sample" + str(index).encode("ascii")
    marker += prefix + rb"\.stat=(ok|gone|denied|unknown)"
    marker += prefix + rb"\.status=(ok|gone|denied|unknown)"
    marker += prefix + rb"\.exe=(ok|gone|denied|unknown)"
    marker += prefix + rb"\.state=(running|sleeping|disk-sleep|zombie|stopped|tracing|dead|wakekill|waking|parked|idle|unknown)"
    marker += prefix + rb"\.parent=(self|init|other|unknown)"
    marker += prefix + rb"\.real-uid=(yes|no|unknown)"
    marker += prefix + rb"\.effective-uid=(yes|no|unknown)"
    marker += prefix + rb"\.executable=(git|lsof|tini|go|workspace-test|other|unknown)"
MARKER = re.compile(marker + rb" same-start=(yes|no|unknown)")
LOCATION = re.compile(rb"[ \t]+(?:refusal_observer_test|mirrorrefs_test)\.go:[0-9]{1,6}: (.*)")
TARGET_FAIL = re.compile(rb"--- FAIL: TestMirrorDefaultBranchBecomesDirectory \([0-9]+(?:\.[0-9]+)?s\)")
PACKAGE = re.compile(rb"(ok|FAIL)[ \t]+github\.com/yousan/hataori/internal/workspace[ \t]+([0-9]+(?:\.[0-9]+)?s|\(cached\))")
HEADER = re.compile(rb"diagnostic1180 capture=(complete|incomplete) suite=(passed|failed|unknown) workspace=(passed|failed|cached|unknown) target=(failed|not-reported) observation=(present|absent|unknown) conclusion=inconclusive")


def valid_marker(value):
    return len(value) <= 768 and (value == UNKNOWN_MARKER or MARKER.fullmatch(value) is not None)


def validate_summary(value):
    if type(value) is not bytes or len(value) > MAX_SUMMARY or not value.endswith(b"\n"):
        return False
    lines = value[:-1].split(b"\n")
    if len(lines) not in (1, 2):
        return False
    header = HEADER.fullmatch(lines[0])
    if header is None:
        return False
    capture, suite, workspace, target, observation = header.groups()
    if capture == b"complete" and (suite == b"unknown" or workspace == b"unknown"):
        return False
    if capture == b"complete" and (suite == b"passed" and (workspace == b"failed" or target == b"failed") or target == b"failed" and workspace != b"failed"):
        return False
    if capture == b"incomplete" and (len(lines) != 1 or observation != b"unknown"):
        return False
    if len(lines) == 2:
        return (capture == b"complete" and target == b"failed" and valid_marker(lines[1]) and
                observation == (b"unknown" if lines[1] == UNKNOWN_MARKER else b"present"))
    return observation != b"present"


class Collector:
    def __init__(self):
        self.total = 0
        self.buffer = bytearray()
        self.discard_line = False
        self.invalid = False
        self.in_target = False
        self.target_failures = 0
        self.workspace = b"unknown"
        self.package_results = 0
        self.observation = None

    def feed(self, chunk):
        self.total = min(MAX_RAW + 1, self.total + len(chunk))
        if self.total > MAX_RAW:
            self.invalid = True
            self.buffer.clear()
            return
        for byte in chunk:
            if byte == 10:
                if not self.discard_line:
                    self.line(bytes(self.buffer))
                self.buffer.clear()
                self.discard_line = False
            elif not self.discard_line:
                if len(self.buffer) < MAX_LINE:
                    self.buffer.append(byte)
                else:
                    self.invalid = True
                    self.buffer.clear()
                    self.discard_line = True

    def line(self, line):
        if TARGET_FAIL.fullmatch(line):
            self.target_failures += 1
            self.in_target = True
            if self.target_failures > 1:
                self.invalid = True
            return
        package = PACKAGE.fullmatch(line)
        if package:
            self.package_results += 1
            self.workspace = b"cached" if package[2] == b"(cached)" else (b"passed" if package[1] == b"ok" else b"failed")
            self.in_target = False
            if self.package_results != 1:
                self.invalid = True
            return
        location = LOCATION.fullmatch(line)
        if location and location[1].startswith(b"observer1180"):
            value = location[1]
            if not self.in_target or self.observation is not None or not valid_marker(value):
                self.invalid = True
            else:
                self.observation = value
            return
        if b"observer1180" in line and b"original error retained in memory" not in line:
            self.invalid = True
        if line and line[:1] not in (b" ", b"\t"):
            self.in_target = False

    def finish(self, code):
        if self.buffer or self.discard_line:
            self.invalid = True
        suite = b"passed" if code == 0 else b"failed" if code == 1 else b"unknown"
        if (self.package_results != 1 or suite == b"unknown" or
                suite == b"passed" and (self.workspace == b"failed" or self.target_failures) or
                self.target_failures and self.workspace != b"failed"):
            self.invalid = True
        capture = b"incomplete" if self.invalid else b"complete"
        target = b"failed" if self.target_failures else b"not-reported"
        observation = b"unknown" if self.invalid else b"absent" if self.observation is None else b"unknown" if self.observation == UNKNOWN_MARKER else b"present"
        value = b"diagnostic1180 capture=" + capture + b" suite=" + suite + b" workspace=" + self.workspace
        value += b" target=" + target + b" observation=" + observation + b" conclusion=inconclusive\n"
        if not self.invalid and self.observation is not None:
            value += self.observation + b"\n"
        if not validate_summary(value):
            value = b"diagnostic1180 capture=incomplete suite=unknown workspace=unknown target=not-reported observation=unknown conclusion=inconclusive\n"
        return value
