#!/usr/bin/env python3
"""Validate a capture_layout.py bundle, then scrub it with scrub.py.

usage: scrub_layout.py OUT_DIR RAW_DIR

RAW_DIR is one directory written by capture_layout.py: gw-NNN-TYPE.json layout
events numbered from 001 without gaps, and its layout-report.json checklist.
Anything else, or anything outside the collector's documented shape, is refused
before any output is written. See layout-scrub.md. Standard library only.

OUT_DIR must not exist and must not be inside RAW_DIR. The scrubbed events are
written to OUT_DIR/layout/ by the unchanged scrub.py. The checklist is a local
collection report, not a service capture: it is checked but never copied.
RAW_DIR is only read.
"""

import json
import os
import re
import subprocess
import sys
import tempfile

from capture_layout import EVENTS, GUILD_FIELDS, STEPS

HERE = os.path.dirname(os.path.abspath(__file__))
REPORT = "layout-report.json"
EVENT_FILE = re.compile(r"gw-([0-9]{3,})-([A-Z_]+)\.json")
ENVELOPE = {"source", "op", "t", "s", "d"}
ENDS = {"deadline", "interrupted", "channel-mismatch", "transport-error", "gateway-closed"}
STEP_EVENTS = {
    "guild-create": "GUILD_CREATE", "guild-obfuscated": "GUILD_CREATE",
    "channel-create": "CHANNEL_CREATE", "channel-rename": "CHANNEL_UPDATE",
    "channel-move": "CHANNEL_UPDATE", "channel-position": "CHANNEL_UPDATE",
    "channel-obfuscated": "CHANNEL_UPDATE", "thread-delete": "THREAD_DELETE",
    "thread-list-sync": "THREAD_LIST_SYNC", "channel-delete": "CHANNEL_DELETE",
    "guild-unavailable": "GUILD_DELETE",
}
assert set(STEP_EVENTS) == set(STEPS)


class Refused(ValueError):
    pass


def _load(path, name):
    try:
        with open(path, encoding="utf-8") as f:
            return json.load(f)
    except (OSError, UnicodeDecodeError, ValueError) as e:
        raise Refused(f"{name}: not readable JSON ({type(e).__name__})") from None


def _snowflake(v):
    return isinstance(v, str) and v.isascii() and v.isdecimal() and int(v) > 0


def check_event(name, kind, ev):
    """Refuse anything but one recorded layout dispatch. Returns its guild id."""
    if not isinstance(ev, dict):
        raise Refused(f"{name}: not an object")
    if kind not in EVENTS:
        raise Refused(f"{name}: {kind} is not a layout event")
    allowed = ENVELOPE | ({"trimmed"} if kind == "GUILD_CREATE" else set())
    extra = set(ev) - allowed
    if extra:
        raise Refused(f"{name}: unexpected envelope fields {sorted(extra)}")
    if ev.get("source") != "gateway" or ev.get("op") != 0 or ev.get("t") != kind:
        raise Refused(f"{name}: not a gateway {kind} dispatch")
    if "s" in ev and (not isinstance(ev["s"], int) or isinstance(ev["s"], bool)):
        raise Refused(f"{name}: sequence is not an integer")
    d = ev.get("d")
    if not isinstance(d, dict):
        raise Refused(f"{name}: data is not an object")
    if kind == "GUILD_CREATE":
        # The marker records that the collector trimmed the guild; it does not
        # by itself make a guild publishable. Only the four kept fields may remain.
        if ev.get("trimmed") is not True:
            raise Refused(f"{name}: GUILD_CREATE is not trimmed")
        extra = set(d) - set(GUILD_FIELDS)
        if extra:
            raise Refused(f"{name}: GUILD_CREATE holds untrimmed fields {sorted(extra)}")
        for field in ("channels", "threads"):
            if field in d and not (isinstance(d[field], list)
                                   and all(isinstance(x, dict) for x in d[field])):
                raise Refused(f"{name}: GUILD_CREATE {field} is not a list of objects")
        if "unavailable" in d and not isinstance(d["unavailable"], bool):
            raise Refused(f"{name}: GUILD_CREATE unavailable is not a boolean")
    guild = d.get("id") if kind in ("GUILD_CREATE", "GUILD_DELETE") else d.get("guild_id")
    if not _snowflake(guild):
        raise Refused(f"{name}: no guild attribution")
    return guild


def check_report(report, events):
    if not isinstance(report, dict) or set(report) != {"kind", "end", "steps"}:
        raise Refused(f"{REPORT}: not a layout checklist")
    if report["kind"] != "layout-capture-checklist" or report["end"] not in ENDS:
        raise Refused(f"{REPORT}: not a layout checklist")
    steps = report["steps"]
    if not isinstance(steps, dict) or set(steps) != set(STEPS):
        raise Refused(f"{REPORT}: steps differ from the collector's checklist")
    for step, result in steps.items():
        if not isinstance(result, dict) or set(result) != {"status", "files"}:
            raise Refused(f"{REPORT}: {step} is malformed")
        files = result["files"]
        if not isinstance(files, list) or not all(isinstance(f, str) for f in files):
            raise Refused(f"{REPORT}: {step} files are malformed")
        if result["status"] != ("observed" if files else "missing"):
            raise Refused(f"{REPORT}: {step} status does not match its files")
        for f in files:
            if events.get(f) != STEP_EVENTS[step]:
                raise Refused(f"{REPORT}: {step} names {f}, not a {STEP_EVENTS[step]} in the bundle")


def validate(raw):
    """Read and check the whole bundle. Returns {file name: event} to scrub."""
    if not os.path.isdir(raw) or os.path.islink(raw):
        raise Refused(f"{raw}: not a directory")
    numbers, kinds, docs, report, guilds = {}, {}, {}, None, set()
    for name in sorted(os.listdir(raw)):
        path = os.path.join(raw, name)
        if os.path.islink(path) or not os.path.isfile(path):
            raise Refused(f"{name}: not a regular file")
        if name == REPORT:
            report = _load(path, name)
            continue
        m = EVENT_FILE.fullmatch(name)
        if not m:
            raise Refused(f"{name}: not a file the layout collector writes")
        n = int(m.group(1))
        if n in numbers:
            raise Refused(f"{name}: duplicates event number {n}")
        numbers[n] = name
        ev = _load(path, name)
        guilds.add(check_event(name, m.group(2), ev))
        kinds[name], docs[name] = m.group(2), ev
    if not docs:
        raise Refused("no layout events to scrub")
    if sorted(numbers) != list(range(1, len(numbers) + 1)):
        raise Refused("event numbers have gaps: an incomplete run")
    if len(guilds) != 1:
        raise Refused("events are attributed to more than one guild")
    if report is None:
        raise Refused(f"{REPORT} is missing: an incomplete run")
    check_report(report, kinds)
    return docs


def _inside(path, parent):
    path, parent = os.path.realpath(path), os.path.realpath(parent)
    return os.path.commonpath([path, parent]) == parent


def scrub(out, raw):
    """Validate RAW, then write scrubbed events to OUT/layout. Raises Refused."""
    if os.path.lexists(out):
        raise Refused(f"{out} exists")
    if os.path.isdir(raw) and _inside(out, raw):
        raise Refused(f"{out} is inside the raw bundle")
    docs = validate(raw)
    # Hand scrub.py exactly what was validated, never re-read RAW, and keep
    # the checklist out of the input so it cannot become a capture file.
    with tempfile.TemporaryDirectory() as stage:
        layout = os.path.join(stage, "layout")
        os.mkdir(layout, mode=0o700)
        for name, ev in docs.items():
            with open(os.path.join(layout, name), "w", encoding="utf-8") as f:
                json.dump(ev, f)
        done = subprocess.run([sys.executable, "-B", os.path.join(HERE, "scrub.py"), out, layout],
                              stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
    if done.returncode != 0:
        raise Refused(f"scrub.py failed: {done.stderr.strip()}")
    written = sorted(os.listdir(os.path.join(out, "layout")))
    if written != sorted(docs):
        raise Refused(f"scrub.py wrote {written}, expected {sorted(docs)}")
    return written


def main(argv):
    if len(argv) != 3:
        print(__doc__.strip().splitlines()[2], file=sys.stderr)
        return 2
    try:
        written = scrub(argv[1], argv[2])
    except Refused as e:
        print(f"refused: {e}", file=sys.stderr)
        return 1
    print(f"{len(written)} layout events scrubbed into {os.path.join(argv[1], 'layout')}; "
          f"{REPORT} was checked and not copied", file=sys.stderr)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
