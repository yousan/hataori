"""Offline checks for scrub_layout.py.

Bundles are written by the real collector path (capture_layout.Collector saving
through capture.Raw) from committed v10 captures. No layout event other than
the guild's GUILD_CREATE has been captured yet; the THREAD_LIST_SYNC envelope
below wraps a real thread object and is an orchestration control, not a new
service capture. Every "sentinel" value is a deliberate negative test mutation.
"""

import copy
import json
import os
import re
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

import capture
import capture_layout as layout
import scrub_layout

ROOT = Path(__file__).parent
PLACEHOLDER = range(1000000000000000001, 1000000000000001000)


def real(name):
    return json.loads((ROOT / "v10" / name).read_text())


def snapshot(directory):
    return {p.name: p.read_bytes() for p in sorted(Path(directory).iterdir())}


class ScrubLayoutTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.dir = Path(self.tmp.name)
        self.raw = self.dir / "raw"
        self.out = self.dir / "scrubbed"
        self.guild = real("calls/gw-guild.json")
        self.guild_id = self.guild["d"]["id"]
        os.mkdir(self.raw, mode=0o700)
        store = capture.Raw(str(self.raw))
        collector = layout.Collector(store.save, self.guild_id, 10, clock=lambda: 0)
        collector.dispatch(copy.deepcopy(self.guild))
        sync = {"op": 0, "t": "THREAD_LIST_SYNC", "s": 7,  # Control envelope, see above.
                "d": {"guild_id": self.guild_id, "threads": [real("bot/gw-05-THREAD_CREATE.json")["d"]]}}
        collector.dispatch(sync)
        store.save("layout-report", collector.finish("deadline"))

    def tearDown(self):
        self.tmp.cleanup()

    def edit(self, name, change):
        path = self.raw / name
        doc = json.loads(path.read_text())
        change(doc)
        path.write_text(json.dumps(doc))

    def assertRefused(self, fragment):
        before = snapshot(self.raw)
        with self.assertRaises(scrub_layout.Refused) as caught:
            scrub_layout.scrub(str(self.out), str(self.raw))
        self.assertIn(fragment, str(caught.exception))
        self.assertFalse(os.path.lexists(self.out), "refused input must not leave output")
        self.assertEqual(snapshot(self.raw), before)

    def test_collector_bundle_is_scrubbed_by_the_existing_rules(self):
        before = snapshot(self.raw)
        self.assertEqual(set(before), {"gw-001-GUILD_CREATE.json", "gw-002-THREAD_LIST_SYNC.json",
                                       "layout-report.json"})
        written = scrub_layout.scrub(str(self.out), str(self.raw))
        self.assertEqual(snapshot(self.raw), before)
        self.assertEqual(written, ["gw-001-GUILD_CREATE.json", "gw-002-THREAD_LIST_SYNC.json"])
        self.assertEqual(sorted(p.name for p in self.out.iterdir()), ["layout"])
        guild = json.loads((self.out / "layout/gw-001-GUILD_CREATE.json").read_text())
        self.assertIs(guild["trimmed"], True)
        self.assertEqual(set(guild["d"]), {"id", "channels", "threads"})
        self.assertRegex(guild["d"]["channels"][0]["name"], r"^name-[0-9]+$")
        text = "".join(p.read_text() for p in (self.out / "layout").iterdir())
        self.assertNotIn("layout-capture-checklist", text)
        for found in re.findall(r"(?<![0-9])[0-9]{17,20}(?![0-9])", text):
            self.assertIn(int(found), PLACEHOLDER)
        # The same output as scrub.py run directly on the events alone.
        direct, events = self.dir / "direct", self.dir / "events" / "layout"
        events.mkdir(parents=True)
        for name in written:
            (events / name).write_bytes(before[name])
        subprocess.run([sys.executable, "-B", str(ROOT / "scrub.py"), str(direct), str(events)],
                       check=True, capture_output=True)
        self.assertEqual(snapshot(self.out / "layout"), snapshot(direct / "layout"))

    def test_command_line(self):
        cli = [sys.executable, "-B", str(ROOT / "scrub_layout.py"), str(self.out), str(self.raw)]
        done = subprocess.run(cli, capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertTrue((self.out / "layout/gw-001-GUILD_CREATE.json").is_file())
        again = subprocess.run(cli, capture_output=True, text=True)
        self.assertEqual(again.returncode, 1)
        self.assertIn("exists", again.stderr)

    def test_existing_or_nested_destination_is_refused(self):
        self.out.mkdir()
        (self.out / "keep.txt").write_text("someone's file")
        with self.assertRaisesRegex(scrub_layout.Refused, "exists"):
            scrub_layout.scrub(str(self.out), str(self.raw))
        self.assertEqual(snapshot(self.out), {"keep.txt": b"someone's file"})
        before = snapshot(self.raw)
        with self.assertRaisesRegex(scrub_layout.Refused, "inside"):
            scrub_layout.scrub(str(self.raw / "scrubbed"), str(self.raw))
        self.assertEqual(snapshot(self.raw), before)

    def test_trimmed_marker_alone_does_not_admit_guild_data(self):
        # The committed real guild observation carries the marker and roles.
        (self.raw / "gw-001-GUILD_CREATE.json").write_text(json.dumps(self.guild))
        self.assertRefused("untrimmed fields ['roles']")

    def test_member_and_presence_sentinels_are_refused(self):
        # Negative test mutation: privacy sentinels added after collection.
        self.edit("gw-001-GUILD_CREATE.json", lambda d: d["d"].update(
            members=[{"user": {"username": "member sentinel"}}],
            presences=[{"status": "presence sentinel"}]))
        self.assertRefused("['members', 'presences']")

    def test_untrimmed_guild_is_refused(self):
        self.edit("gw-001-GUILD_CREATE.json", lambda d: d.pop("trimmed"))
        self.assertRefused("not trimmed")

    def test_events_outside_the_layout_allowlist_are_refused(self):
        for name in ("bot/gw-01-READY.json", "bot/gw-03-MESSAGE_CREATE.json",
                     "bot/gw-06-THREAD_MEMBER_UPDATE.json"):
            with self.subTest(name=name):
                event = real(name)
                target = self.raw / f"gw-003-{event['t']}.json"
                target.write_text(json.dumps(event))
                self.assertRefused("not a layout event")
                target.unlink()
        relabelled = real("bot/gw-03-MESSAGE_CREATE.json")
        target = self.raw / "gw-003-CHANNEL_CREATE.json"
        target.write_text(json.dumps(relabelled))
        self.assertRefused("not a gateway CHANNEL_CREATE dispatch")

    def test_malformed_bundles_are_refused(self):
        guild = "gw-001-GUILD_CREATE.json"
        cases = [
            ("readable JSON", lambda: (self.raw / guild).write_text('{"op": 0, "t": "GUILD_')),
            ("not a gateway", lambda: self.edit(guild, lambda d: d.update(op=1))),
            ("not a gateway", lambda: self.edit(guild, lambda d: d.update(source="rest"))),
            ("envelope fields", lambda: self.edit(guild, lambda d: d.update(note="x"))),
            ("envelope fields", lambda: self.edit("gw-002-THREAD_LIST_SYNC.json",
                                                  lambda d: d.update(trimmed=True))),
            ("sequence", lambda: self.edit(guild, lambda d: d.update(s="4"))),
            ("list of objects", lambda: self.edit(guild, lambda d: d["d"].update(channels={}))),
            ("more than one guild", lambda: self.edit(
                "gw-002-THREAD_LIST_SYNC.json",
                lambda d: d["d"].update(guild_id=str(int(self.guild_id) + 1)))),
            ("no guild attribution", lambda: self.edit(
                "gw-002-THREAD_LIST_SYNC.json", lambda d: d["d"].pop("guild_id"))),
            ("gaps", lambda: (self.raw / "gw-002-THREAD_LIST_SYNC.json").rename(
                self.raw / "gw-003-THREAD_LIST_SYNC.json")),
            ("not a file the layout collector writes", lambda: (self.raw / "created.json").write_text("{}")),
            ("not a file the layout collector writes",
             lambda: (self.raw / "rest-get-channel.json").write_text(json.dumps(real("third/rest-get-channel.json")))),
            ("is missing", lambda: (self.raw / "layout-report.json").unlink()),
            ("not a layout checklist", lambda: self.edit("layout-report.json", lambda d: d.update(end="report-incomplete"))),
            ("names gw-009", lambda: self.edit("layout-report.json", lambda d: d["steps"]["channel-create"].update(
                status="observed", files=["gw-009-CHANNEL_CREATE.json"]))),
            ("names gw-001", lambda: self.edit("layout-report.json", lambda d: d["steps"]["channel-delete"].update(
                status="observed", files=["gw-001-GUILD_CREATE.json"]))),
            ("does not match", lambda: self.edit("layout-report.json",
                                                 lambda d: d["steps"]["guild-create"].update(status="missing"))),
        ]
        pristine = snapshot(self.raw)
        for fragment, damage in cases:
            with self.subTest(fragment=fragment):
                damage()
                self.assertRefused(fragment)
                for p in self.raw.iterdir():
                    p.unlink()
                for name, data in pristine.items():
                    (self.raw / name).write_bytes(data)

    def test_symlinked_event_is_refused(self):
        target = self.dir / "elsewhere.json"
        (self.raw / "gw-002-THREAD_LIST_SYNC.json").rename(target)
        (self.raw / "gw-002-THREAD_LIST_SYNC.json").symlink_to(target)
        self.assertRefused("not a regular file")


if __name__ == "__main__":
    unittest.main()
