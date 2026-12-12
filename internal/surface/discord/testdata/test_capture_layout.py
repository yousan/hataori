"""Offline controls built from committed captures, never new service evidence."""

import copy
import json
from pathlib import Path
import tempfile
import threading
import time
import unittest
from unittest.mock import patch

import capture_layout as layout

ROOT = Path(__file__).parent


def capture(name):
    return json.loads((ROOT / "v10" / name).read_text())


class LayoutTests(unittest.TestCase):
    def setUp(self):
        self.guild = capture("calls/gw-guild.json")
        self.guild_id = self.guild["d"]["id"]
        self.saved = {}
        self.collector = layout.Collector(lambda n, d: self.saved.__setitem__(n, copy.deepcopy(d)),
                                          self.guild_id, 10, clock=lambda: 0)

    def test_real_guild_is_trimmed_before_recording(self):
        original = copy.deepcopy(self.guild)
        self.collector.dispatch(self.guild)
        kept = self.saved["gw-001-GUILD_CREATE"]
        self.assertEqual(kept["d"], {k: v for k, v in original["d"].items()
                                     if k in ("id", "unavailable", "channels", "threads")})
        self.assertNotIn("roles", kept["d"])
        self.assertIs(kept["trimmed"], True)
        self.assertEqual(self.guild, original)
        # Privacy sentinel additions to a real capture, not captured service fields.
        self.guild["d"].update(members=[{"private": "member sentinel"}],
                               presences=[{"private": "presence sentinel"}])
        self.collector.dispatch(self.guild)
        self.assertNotIn("sentinel", json.dumps(self.saved))
        self.assertEqual(set(self.saved["gw-002-GUILD_CREATE"]["d"]),
                         {"id", "channels", "threads"})

    def test_unavailable_or_incomplete_guild_does_not_claim_layout_evidence(self):
        # Remove fields from a real guild observation as a refusal control.
        # This is not a capture of the still-missing unavailable service event.
        unavailable = copy.deepcopy(self.guild)
        unavailable["d"] = {"id": self.guild_id, "unavailable": True}
        self.collector.dispatch(unavailable)
        self.assertEqual(self.saved["gw-001-GUILD_CREATE"]["d"], unavailable["d"])
        self.assertEqual(self.collector.observed["guild-create"], [])
        for field in ("channels", "threads"):
            incomplete = copy.deepcopy(self.guild)
            del incomplete["d"][field]
            self.collector.dispatch(incomplete)
            self.assertEqual(self.collector.observed["guild-create"], [])
        self.collector.dispatch(self.guild)
        self.assertEqual(len(self.collector.observed["guild-create"]), 1)

    def test_filter_rejects_real_unrelated_dispatches_and_foreign_or_unknown_guild(self):
        for name in ("bot/gw-01-READY.json", "bot/gw-03-MESSAGE_CREATE.json",
                     "bot/gw-05-THREAD_CREATE.json", "bot/gw-17-THREAD_UPDATE.json"):
            self.collector.dispatch(capture(name))
        self.assertEqual(self.saved, {})
        # Attribution refusal controls modify only ids/metadata of real objects.
        foreign = copy.deepcopy(self.guild)
        foreign["d"]["id"] = str(int(self.guild_id) + 1)
        self.collector.dispatch(foreign)
        unknown = copy.deepcopy(self.guild)
        del unknown["d"]["id"]
        self.collector.dispatch(unknown)
        for kind in layout.EVENTS - {"GUILD_CREATE", "GUILD_DELETE"}:
            for guild in (None, "another-test-guild"):
                event = copy.deepcopy(self.guild)
                event["t"] = kind  # Injected orchestration control, not a service capture.
                if guild is not None:
                    event["d"]["guild_id"] = guild
                self.collector.dispatch(event)
        self.assertEqual(self.saved, {})

    def test_composed_channel_controls_record_changes_only_with_prior_evidence(self):
        # Missing CHANNEL_* captures are why #613 remains open. Reuse the real
        # guild channel object for composed control events; do not store fixtures.
        self.collector.dispatch(self.guild)
        channel = copy.deepcopy(self.guild["d"]["channels"][0])
        event = {"op": 0, "t": "CHANNEL_UPDATE", "s": 5, "d": channel}
        self.collector.dispatch(event)
        self.assertEqual(self.collector.observed["channel-rename"], [])
        channel.update(name="[hataori test] renamed", position=1, parent_id="test-category")
        self.collector.dispatch(event)
        self.assertEqual(len(self.collector.observed["channel-rename"]), 1)
        self.assertEqual(len(self.collector.observed["channel-position"]), 1)
        self.assertEqual(self.collector.observed["channel-move"], [])
        channel = copy.deepcopy(channel)
        event["d"] = channel
        channel.update(parent_id="second-test-category", flags=1 << 17)
        self.collector.dispatch(event)
        self.assertEqual(len(self.collector.observed["channel-move"]), 1)
        self.assertEqual(len(self.collector.observed["channel-obfuscated"]), 1)
        self.assertEqual(self.collector.observed["guild-obfuscated"], [])

    def test_obfuscation_does_not_claim_a_rename_or_keep_a_stale_flag(self):
        # Composed channel controls derived from the real guild's channel object.
        self.collector.dispatch(self.guild)
        channel = copy.deepcopy(self.guild["d"]["channels"][0])
        channel.pop("flags")  # Optional field absence, not a new capture.
        event = {"op": 0, "t": "CHANNEL_UPDATE", "s": 5, "d": channel}
        self.collector.dispatch(event)
        hidden = {**channel, "flags": 1 << 17, "name": "masked-name"}
        self.collector.dispatch({**event, "d": hidden})
        self.assertEqual(len(self.collector.observed["channel-obfuscated"]), 1)
        self.assertEqual(self.collector.observed["channel-rename"], [])
        self.collector.dispatch(event)  # Reveal the real name; absent flags means no flags.
        self.assertEqual(self.collector.observed["channel-rename"], [])
        self.collector.dispatch({**event, "d": {**channel, "name": "[hataori test] renamed"}})
        self.assertEqual(len(self.collector.observed["channel-rename"]), 1)

    def test_empty_sync_is_saved_without_claiming_active_thread_evidence(self):
        # Injected orchestration envelopes reuse real guild/thread objects.
        event = copy.deepcopy(self.guild)
        event["t"] = "THREAD_LIST_SYNC"
        event["d"] = {"guild_id": self.guild_id, "threads": []}
        self.collector.dispatch(event)
        self.assertEqual(self.saved["gw-001-THREAD_LIST_SYNC"]["d"]["threads"], [])
        self.assertEqual(self.collector.observed["thread-list-sync"], [])
        thread = capture("bot/gw-05-THREAD_CREATE.json")["d"]
        event["d"]["threads"] = [thread]
        self.collector.dispatch(event)
        self.assertEqual(len(self.collector.observed["thread-list-sync"]), 1)

    def test_late_dispatch_and_finish_leave_missing_evidence_missing(self):
        self.collector.clock = lambda: 10
        self.collector.dispatch(self.guild)
        self.assertEqual(self.saved, {})
        report = self.collector.finish("deadline")
        self.collector.clock = lambda: 0
        self.collector.dispatch(self.guild)
        self.assertEqual(self.saved, {})
        self.assertTrue(all(r == {"status": "missing", "files": []}
                            for r in report["steps"].values()))

    def run_fake(self, *, stall_request=False, stall_connect=False, closed=False, mismatch=False):
        here = capture("third/rest-get-channel.json")
        guild, channel = here["body"]["guild_id"], here["body"]["id"]
        gate = threading.Event()
        calls, gateways = [], []
        saved = {}
        test = self

        def request(*args):
            calls.append(args)
            if stall_request:
                gate.wait(2)
            body = copy.deepcopy(here["body"])
            if mismatch:
                body.pop("guild_id")
            return here["status"], body

        class FakeGateway:
            def __init__(self, raw, dispatch, keep):
                test.assertIsNone(raw)
                test.assertIs(keep, False)
                self.dispatch = dispatch
                self.closed = threading.Event()
                self.sock = object()
                self.did_close = False
                gateways.append(self)

            def connect(self):
                if stall_connect:
                    gate.wait(2)
                event = copy.deepcopy(test.guild)
                event["d"]["id"] = guild  # Explicit cross-capture orchestration binding.
                self.dispatch(event)
                self.dispatch(capture("bot/gw-03-MESSAGE_CREATE.json"))
                if closed:
                    self.closed.set()

            def close(self):
                self.did_close = True

        started = time.monotonic()
        try:
            with patch("capture.token", side_effect=AssertionError("no token reads")), \
                    patch("socket.create_connection", side_effect=AssertionError("no network")):
                report = layout.run(lambda n, d: saved.__setitem__(n, copy.deepcopy(d)),
                                    guild, channel, 0.2 if closed else 0.03,
                                    gateway_factory=FakeGateway, request=request)
                self.assertLess(time.monotonic() - started, 1.5)
                self.assertEqual(calls, [(None, None, "GET", f"/channels/{channel}")])
                before = copy.deepcopy(saved)
                if gateways:
                    late = copy.deepcopy(self.guild)
                    late["d"]["id"] = guild
                    gateways[0].dispatch(late)
                self.assertEqual(saved, before)
        finally:
            gate.set()
        return report, gateways, saved

    def test_orchestration_scoped_recording_and_close(self):
        report, gateways, saved = self.run_fake()
        self.assertEqual(report["end"], "deadline")
        self.assertTrue(gateways[0].did_close)
        self.assertEqual(set(saved), {"gw-001-GUILD_CREATE", "layout-report"})
        self.assertEqual(report["steps"]["guild-create"]["status"], "observed")
        self.assertEqual(report["steps"]["guild-unavailable"]["status"], "missing")

    def test_stalled_setup_is_bounded(self):
        for option in ("stall_request", "stall_connect"):
            with self.subTest(option=option):
                report, _, _ = self.run_fake(**{option: True})
                self.assertEqual(report["end"], "deadline")
                self.assertTrue(all(s["status"] == "missing" for s in report["steps"].values()))

    def test_mismatch_never_connects(self):
        report, gateways, saved = self.run_fake(mismatch=True)
        self.assertEqual(report["end"], "channel-mismatch")
        self.assertEqual(gateways, [])
        self.assertEqual(set(saved), {"layout-report"})

    def test_early_transport_close(self):
        report, gateways, _ = self.run_fake(closed=True)
        self.assertEqual(report["end"], "gateway-closed")
        self.assertTrue(gateways[0].did_close)

    def test_stalled_recording_does_not_hold_the_deadline_lock(self):
        here = capture("third/rest-get-channel.json")["body"]
        gate, recording, released = threading.Event(), threading.Event(), threading.Event()
        saved = {}
        guild = copy.deepcopy(self.guild)
        guild["d"]["id"] = here["guild_id"]

        def save(name, data):
            if name != "layout-report":
                recording.set()
                gate.wait(3)
                released.set()
            saved[name] = copy.deepcopy(data)

        class Gateway:
            def __init__(self, raw, dispatch, keep):
                self.dispatch = dispatch
                self.closed = threading.Event()

            def connect(self):
                threading.Thread(target=self.dispatch, args=(guild,), daemon=True).start()
                recording.wait(1)

        started = time.monotonic()
        try:
            report = layout.run(save, here["guild_id"], here["id"], 0.2,
                                gateway_factory=Gateway, request=lambda *a: (200, here))
            self.assertLess(time.monotonic() - started, 1.5)
            self.assertTrue(recording.is_set())
            self.assertEqual(report["steps"]["guild-create"]["status"], "missing")
            self.assertEqual(set(saved), {"layout-report"})
        finally:
            gate.set()
            released.wait(1)

    def test_stalled_report_write_is_bounded_and_reported_incomplete(self):
        gate = threading.Event()
        here = capture("third/rest-get-channel.json")["body"]

        def save(name, data):
            gate.wait(3)

        started = time.monotonic()
        try:
            report = layout.run(save, here["guild_id"], here["id"], 0.03,
                                request=lambda *a: (403, {}))
            self.assertLess(time.monotonic() - started, 1.5)
            self.assertEqual(report["end"], "report-incomplete")
        finally:
            gate.set()

    def test_invalid_inputs_fail_before_transport(self):
        for seconds in (0, -1, float("nan"), float("inf"), 3601):
            with self.assertRaises(ValueError):
                layout.run(None, self.guild_id, "1", seconds)
        for value in ("", "0", "-1", "１"):
            with self.assertRaises(ValueError):
                layout.validate(value, "1", 1)

    def test_existing_scrubber_retains_trimmed_guild(self):
        self.collector.dispatch(self.guild)
        import subprocess
        import sys
        with tempfile.TemporaryDirectory() as directory:
            raw = Path(directory) / "layout"
            raw.mkdir()
            (raw / "gw-001-GUILD_CREATE.json").write_text(json.dumps(self.saved["gw-001-GUILD_CREATE"]))
            out = Path(directory) / "scrubbed"
            subprocess.run([sys.executable, str(ROOT / "scrub.py"), str(out), str(raw)],
                           check=True, capture_output=True)
            kept = json.loads((out / "layout/gw-001-GUILD_CREATE.json").read_text())
            self.assertIs(kept["trimmed"], True)
            self.assertEqual(set(kept["d"]), {"id", "channels", "threads"})


if __name__ == "__main__":
    unittest.main()
