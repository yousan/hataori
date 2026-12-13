#!/usr/bin/env python3
"""Bounded, opt-in layout capture; see layout-capture.md. Standard library only."""

import argparse
import math
import os
import sys
import threading
import time

from capture import Gateway, Raw, rest

GUILD_FIELDS = ("id", "unavailable", "channels", "threads")
EVENTS = {"GUILD_CREATE", "CHANNEL_CREATE", "CHANNEL_UPDATE", "CHANNEL_DELETE",
          "THREAD_DELETE", "THREAD_LIST_SYNC", "GUILD_DELETE"}
STEPS = {
    "guild-create": "Connect with visible channels and active threads prepared.",
    "guild-obfuscated": "Before connecting, deny the bot VIEW_CHANNEL on a test channel.",
    "channel-create": "Create a disposable channel in the test guild.",
    "channel-rename": "Rename that channel after its create event arrives.",
    "channel-move": "Move it into another category after its previous event arrives.",
    "channel-position": "Change its position after its previous event arrives.",
    "channel-obfuscated": "Deny VIEW_CHANNEL on a previously visible test channel.",
    "thread-delete": "Delete a disposable active thread in the test guild.",
    "thread-list-sync": "Grant access to a prepared channel with active threads.",
    "channel-delete": "Delete the disposable channel.",
    "guild-unavailable": "Observe a genuine unavailable GUILD_DELETE, if one occurs; do not simulate it.",
}
OBFUSCATED = 1 << 17


def validate(guild, channel, seconds):
    if not all(isinstance(v, str) and v.isascii() and v.isdecimal() and int(v) > 0
               for v in (guild, channel)):
        raise ValueError("test guild and channel must be positive decimal ids")
    if not math.isfinite(seconds) or not 0 < seconds <= 3600:
        raise ValueError("duration must be greater than zero and at most 3600 seconds")


class Collector:
    def __init__(self, save, guild, deadline, clock=time.monotonic):
        self.save, self.guild, self.deadline, self.clock = save, guild, deadline, clock
        self.lock = threading.Lock()
        self.stopped = False
        self.channels = {}
        self.observed = {step: [] for step in STEPS}
        self.n = 0

    def dispatch(self, ev):
        with self.lock:
            if self.stopped or self.clock() >= self.deadline:
                return
            kind, data = ev.get("t"), ev.get("d")
            if ev.get("op") != 0 or kind not in EVENTS or not isinstance(data, dict):
                return
            guild = data.get("id") if kind in ("GUILD_CREATE", "GUILD_DELETE") else data.get("guild_id")
            if guild != self.guild:
                return  # Unknown attribution is not evidence of the selected guild.
            steps = []
            kept = {"source": "gateway", **{k: ev[k] for k in ("op", "t", "s") if k in ev}}
            if kind == "GUILD_CREATE":
                data = {k: data[k] for k in GUILD_FIELDS if k in data}
                kept["trimmed"] = True
                if (data.get("unavailable") is not True
                        and isinstance(data.get("channels"), list)
                        and isinstance(data.get("threads"), list)):
                    steps.append("guild-create")
                self.channels = {c["id"]: dict(c) for c in data.get("channels", [])}
                if any(c.get("flags", 0) & OBFUSCATED for c in self.channels.values()):
                    steps.append("guild-obfuscated")
            elif kind == "CHANNEL_CREATE":
                self.channels[data["id"]] = dict(data)
                steps.append("channel-create")
            elif kind == "CHANNEL_UPDATE":
                previous = self.channels.get(data["id"])
                known = previous is not None
                previous = previous or {}
                for field, step in (("name", "channel-rename"), ("parent_id", "channel-move"),
                                    ("position", "channel-position")):
                    if field == "name" and (previous.get("flags", 0) | data.get("flags", 0)) & OBFUSCATED:
                        continue  # Masking/revealing a name is not a rename observation.
                    if field in previous and field in data and previous[field] != data[field]:
                        steps.append(step)
                if (data.get("flags", 0) & OBFUSCATED and known
                        and not previous.get("flags", 0) & OBFUSCATED):
                    steps.append("channel-obfuscated")
                self.channels[data["id"]] = dict(data)
            elif kind == "CHANNEL_DELETE":
                self.channels.pop(data["id"], None)
                steps.append("channel-delete")
            elif kind == "THREAD_DELETE":
                steps.append("thread-delete")
            elif kind == "THREAD_LIST_SYNC":
                if isinstance(data.get("threads"), list) and data["threads"]:
                    steps.append("thread-list-sync")
            elif kind == "GUILD_DELETE" and data.get("unavailable") is True:
                steps.append("guild-unavailable")
            kept["d"] = data
            self.n += 1
            name = f"gw-{self.n:03d}-{kind}"
        # Never hold the state lock across recording: a stuck disk must not
        # prevent the deadline thread from freezing the checklist.
        self.save(name, kept)
        with self.lock:
            if not self.stopped:
                for step in steps:
                    self.observed[step].append(name + ".json")

    def finish(self, reason):
        with self.lock:
            self.stopped = True
            report = {"kind": "layout-capture-checklist", "end": reason,
                      "steps": {step: {"status": "observed" if files else "missing", "files": files}
                                for step, files in self.observed.items()}}
            return report


def run(save, guild, channel, seconds, *, gateway_factory=Gateway, request=rest):
    """Bound setup and collection together, even if the transport stalls.

    The worker and Gateway reader are daemon threads. Freeze collection at the
    deadline; allow at most one extra second for close/report writing. A stalled setup
    cannot keep this standalone CLI alive. Never reuse it as a long-lived service.
    """
    validate(guild, channel, seconds)
    deadline = time.monotonic() + seconds
    collector = Collector(save, guild, deadline)
    stop, done = threading.Event(), threading.Event()
    outcome = ["deadline"]

    def worker():
        gw = None
        try:
            status, here = request(None, None, "GET", f"/channels/{channel}")
            if status != 200 or here.get("id") != channel or here.get("guild_id") != guild:
                outcome[0] = "channel-mismatch"
                return
            if stop.is_set():
                return
            gw = gateway_factory(None, collector.dispatch, keep=False)
            gw.connect()
            while not stop.wait(0.01):
                if gw.closed.is_set():
                    outcome[0] = "gateway-closed"
                    return
        except Exception:
            # Do not copy arbitrary transport errors, URLs or credentials into reports.
            outcome[0] = "transport-error"
        finally:
            done.set()
            if gw is not None and hasattr(gw, "sock"):
                gw.close()

    thread = threading.Thread(target=worker, daemon=True)
    thread.start()
    try:
        done.wait(max(0, deadline - time.monotonic()))
    except KeyboardInterrupt:
        outcome[0] = "interrupted"
    finally:
        stop.set()
        report = collector.finish(outcome[0])
        # The report writer may also encounter a stalled disk. Both recording
        # and transport cleanup share one bounded grace period; daemon threads
        # cannot keep this standalone process alive after it returns.
        written = threading.Event()

        def write_report():
            try:
                save("layout-report", report)
                written.set()
            except Exception:
                pass

        writer = threading.Thread(target=write_report, daemon=True)
        writer.start()
        cleanup_end = time.monotonic() + 1
        thread.join(timeout=max(0, cleanup_end - time.monotonic()))
        writer.join(timeout=max(0, cleanup_end - time.monotonic()))
        if not written.is_set():
            report = {**report, "end": "report-incomplete"}
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("raw_dir", help="new private output directory (must not exist)")
    parser.add_argument("--guild", required=True, help="isolated test guild id")
    parser.add_argument("--channel", required=True, help="visible test channel id in that guild")
    parser.add_argument("--seconds", type=float, required=True, help="total setup/collection limit, at most 3600")
    args = parser.parse_args()
    validate(args.guild, args.channel, args.seconds)
    if not os.environ.get("HATAORI_DISCORD_TOKEN_FILE"):
        parser.error("set HATAORI_DISCORD_TOKEN_FILE explicitly for an authorized test bot")
    os.mkdir(args.raw_dir, mode=0o700)
    raw = Raw(args.raw_dir)
    for step, action in STEPS.items():
        print(f"[ ] {step}: {action}", file=sys.stderr)
    report = run(raw.save, args.guild, args.channel, args.seconds)
    print(f"end: {report['end']}", file=sys.stderr)
    for step, result in report["steps"].items():
        print(f"{step}: {result['status']}", file=sys.stderr)
    return 1 if report["end"] in ("channel-mismatch", "transport-error", "gateway-closed", "report-incomplete") else 0


if __name__ == "__main__":
    sys.exit(main())
