"""Offline orchestration only; returned payloads come from unchanged captures.

Outgoing description specifications are application-owned normalized inputs.
No Japanese service payload is fabricated here.
"""

import contextlib
import copy
import io
import json
from pathlib import Path
import signal
import socket
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import capture
import capture_command_localizations as collector


HERE = Path(__file__).resolve().parent


def fixture(name):
    return json.loads((HERE / "v10" / "commands" / (name + ".json")).read_text())


APPLICATION = fixture("rest-application")["body"]["id"]
# Placeholder selection, not a claim that the global-command fixtures were
# captured on this guild route. Only their unmodified response bodies are used.
GUILD = "1000000000000000001"
PATH = f"/applications/{APPLICATION}/guilds/{GUILD}/commands"
READ = PATH + "?with_localizations=true"


class Replay:
    def __init__(self, fail_request=None, fail_record=None):
        self.events = []
        self.records = {}
        self.fail_request = fail_request
        self.fail_record = fail_record
        self.saved = fixture("rest-commands-set")["body"]

    def record(self, name, value):
        self.events.append(("record", name, copy.deepcopy(value)))
        if name == self.fail_record:
            raise OSError("injected recording failure")
        self.records[name] = copy.deepcopy(value)

    def request(self, name, method, path, body):
        self.events.append((method, name, path, copy.deepcopy(body)))
        if name == self.fail_request:
            raise OSError("injected lost response")
        if name == "application":
            data = fixture("rest-application")
        elif name in ("commands-after", "commands-repeat"):
            data = fixture("rest-commands-after")
        else:
            data = fixture("rest-commands-set")
        return data["status"], data["body"]

    def run(self, **kwargs):
        return collector.collect(APPLICATION, GUILD, self.request, self.record, **kwargs)

    def requests(self):
        return [event for event in self.events if event[0] != "record"]


class OfflineTest(unittest.TestCase):
    def setUp(self):
        self.enterContext(patch.object(capture, "token", side_effect=AssertionError("token read")))
        self.enterContext(patch.object(capture.urllib.request, "urlopen", side_effect=AssertionError("HTTP")))
        self.enterContext(patch.object(socket, "socket", side_effect=AssertionError("socket")))


class CollectionTests(OfflineTest):
    def test_fixed_normalized_outgoing_specification(self):
        expected = fixture("rest-commands-set")["request"]["body"]
        actual = collector.command_spec()
        nodes = [actual[0]] + actual[0]["options"]
        for node, ja in zip(nodes, (
                "[hataori test] キャプチャー用コマンド",
                "[hataori test] 必須のテキスト",
                "[hataori test] 任意のテキスト")):
            self.assertEqual(node.pop("description_localizations"), {"ja": ja})
            self.assertTrue(1 <= len(ja) <= 100)
        self.assertEqual(actual, expected)
        self.assertEqual(capture.TEST_COMMANDS, expected)

    def test_snapshot_order_readbacks_and_exact_restoration(self):
        replay = Replay()
        outcome = replay.run()
        requests = replay.requests()
        self.assertEqual([(r[0], r[1], r[2]) for r in requests], [
            ("GET", "application", "/applications/@me"),
            ("GET", "commands-before", READ),
            ("PUT", "commands-set", PATH),
            ("GET", "commands-after", READ),
            ("GET", "commands-repeat", READ),
            ("PUT", "commands-restore", PATH),
            ("GET", "commands-restored", READ),
        ])
        events = [(event[0], event[1]) for event in replay.events]
        self.assertLess(events.index(("record", "previous-registration")),
                        events.index(("PUT", "commands-set")))
        self.assertLess(events.index(("record", "restore-request")),
                        events.index(("PUT", "commands-set")))
        self.assertEqual(replay.records["previous-registration"]["commands"], replay.saved)
        restore = replay.records["restore-request"]
        expected = copy.deepcopy(replay.saved)
        for command in expected:
            for key in ("application_id", "guild_id", "version"):
                command.pop(key, None)
        self.assertEqual(restore, {"method": "PUT", "path": PATH, "body": expected})
        self.assertEqual(requests[-2][3], expected)
        self.assertEqual(requests[2][3][0]["id"], expected[0]["id"])
        self.assertEqual(requests[2][3][0]["description_localizations"],
                         {"ja": "[hataori test] キャプチャー用コマンド"})
        self.assertEqual(outcome["restoration"], "matches saved writable definitions and IDs")
        self.assertEqual(outcome["runtime_equality"], "unverified")
        self.assertEqual(outcome["picker"], {"en": "unobserved", "ja": "unobserved"})

    def test_missing_real_localization_observations_stay_missing(self):
        replay = Replay()
        replay.run()
        for name in ("registration", "commands-after", "commands-repeat"):
            observations = replay.records[name + "-observations"]["observations"]
            localized = [o for o in observations if o["path"].endswith("description_localizations")]
            self.assertEqual(len(localized), 3)
            self.assertTrue(all(o["observation"] == "missing" for o in localized))
        self.assertIsNone(fixture("rest-commands-set")["body"][0]["description_localizations"])

    def test_lost_registration_readbacks_and_recording_restore(self):
        for where in ("commands-set", "commands-after", "commands-repeat"):
            with self.subTest(request=where):
                replay = Replay(fail_request=where)
                with self.assertRaisesRegex(OSError, "lost response"):
                    replay.run()
                self.assertEqual(replay.requests()[-2][1], "commands-restore")
                self.assertEqual(replay.requests()[-1][1], "commands-restored")
        for where in ("registration-observations", "commands-after-observations"):
            with self.subTest(record=where):
                replay = Replay(fail_record=where)
                with self.assertRaisesRegex(OSError, "recording failure"):
                    replay.run()
                self.assertEqual(replay.requests()[-2][1], "commands-restore")

    def test_snapshot_recording_failure_never_mutates(self):
        for name in ("previous-registration", "restore-request"):
            replay = Replay(fail_record=name)
            with self.assertRaises(OSError):
                replay.run()
            self.assertTrue(all(r[0] == "GET" for r in replay.requests()))

    def test_http_failures_restore_and_failed_restoration_is_visible(self):
        # Reuse a real captured refusal envelope, without inventing localized
        # responses or claiming that this error was captured on a command route.
        error = json.loads((HERE / "v10" / "second" / "rest-delete-thread-refused.json").read_text())
        for where in ("commands-before", "commands-set", "commands-after",
                      "commands-restore", "commands-restored"):
            with self.subTest(where=where):
                replay = Replay()
                original = replay.request

                def request(name, method, path, body):
                    result = original(name, method, path, body)
                    return (error["status"], error["body"]) if name == where else result

                with self.assertRaises((ValueError, RuntimeError)):
                    collector.collect(APPLICATION, GUILD, request, replay.record)
                names = [r[1] for r in replay.requests()]
                self.assertEqual("commands-restore" in names, where != "commands-before")
                if where.startswith("commands-restore"):
                    self.assertEqual(replay.records["outcome"]["restoration"], "unverified")

    def test_interrupt_and_picker_failure_restore(self):
        for error in (KeyboardInterrupt(), EOFError(), RuntimeError("injected picker failure")):
            with self.subTest(error=type(error).__name__):
                replay = Replay()

                def observe():
                    raise error

                with self.assertRaises(type(error)):
                    replay.run(observe_picker=observe)
                self.assertEqual(replay.requests()[-2][1], "commands-restore")

    def test_restore_network_failure_and_changed_readback_are_not_success(self):
        replay = Replay(fail_request="commands-restore")
        with self.assertRaises(OSError):
            replay.run()
        self.assertEqual(replay.records["outcome"]["restoration"], "unverified")
        replay = Replay()
        original = replay.request

        def request(name, method, path, body):
            result = original(name, method, path, body)
            if name == "commands-restored":
                # A different, unchanged real capture omits localization fields.
                data = fixture("rest-commands-after")
                return data["status"], data["body"]
            return result

        with self.assertRaisesRegex(RuntimeError, "readback differs"):
            collector.collect(APPLICATION, GUILD, request, replay.record)
        self.assertEqual(replay.records["outcome"]["restoration"], "unverified")

    def test_wrong_app_and_unknown_snapshot_refuse_before_mutation(self):
        replay = Replay()
        with self.assertRaisesRegex(ValueError, "does not match"):
            collector.collect(GUILD, GUILD, replay.request, replay.record)
        self.assertEqual(len(replay.requests()), 1)
        previous = copy.deepcopy(replay.saved)
        previous[0]["future_field"] = "normalized unknown-field input, not a capture"
        with self.assertRaisesRegex(ValueError, "unknown command fields"):
            collector.writable(previous)
        for malformed in (None, {}, [None], [{}]):
            with self.assertRaises(ValueError):
                collector.writable(malformed)

    def test_unrelated_commands_are_preserved_and_inputs_not_changed(self):
        # Normalized outgoing definition, not simulated service output.
        unrelated = {"id": "1000000000000000009", "type": 1, "name": "other",
                     "description": "other command", "options": [],
                     "description_localizations": {"ja": "別のコマンド"}}
        saved = copy.deepcopy(unrelated)
        registered = collector.registration([unrelated])
        self.assertEqual(registered[0], saved)
        self.assertEqual(registered[1:], collector.command_spec())
        self.assertEqual(unrelated, saved)


class EntryTests(OfflineTest):
    def test_offline_plan_reads_no_token_and_opens_no_network(self):
        with patch.object(capture, "token", side_effect=AssertionError("token read")), \
                patch.object(capture.urllib.request, "urlopen", side_effect=AssertionError("HTTP")), \
                patch.object(socket, "socket", side_effect=AssertionError("socket")), \
                patch.object(collector.os, "environ", {}), \
                contextlib.redirect_stdout(io.StringIO()) as output:
            collector.main(["plan", "--application", APPLICATION, "--guild", GUILD])
        plan = json.loads(output.getvalue())
        self.assertEqual(plan["observations"]["readback"], "unverified")
        self.assertEqual(plan["requests"][2]["test_commands"], collector.command_spec())

    def test_collect_requires_isolation_and_new_directory_before_network(self):
        with tempfile.TemporaryDirectory() as parent, \
                patch.object(capture, "rest", side_effect=AssertionError("network")):
            existing = Path(parent) / "existing"
            existing.mkdir()
            with self.assertRaises(SystemExit), contextlib.redirect_stderr(io.StringIO()):
                collector.main(["collect", "--application", APPLICATION, "--guild", GUILD,
                                "--output", str(existing)])
            with self.assertRaises(FileExistsError):
                collector.main(["collect", "--application", APPLICATION, "--guild", GUILD,
                                "--output", str(existing), "--isolated-test-app-and-guild"])
            link = Path(parent) / "link"
            link.symlink_to(Path(parent) / "absent")
            with self.assertRaises(FileExistsError):
                collector.Evidence(link)
            self.assertEqual(list(existing.iterdir()), [])

    def test_evidence_never_overwrites_files_and_flushes_snapshots(self):
        with tempfile.TemporaryDirectory() as parent:
            directory = Path(parent) / "evidence"
            raw = collector.Evidence(directory)
            with patch.object(collector.os, "fsync", wraps=collector.os.fsync) as sync:
                raw.save("previous-registration", {"original": True})
                self.assertEqual(sync.call_count, 2)
            original = (directory / "previous-registration.json").read_bytes()
            with self.assertRaises(FileExistsError):
                raw.save("previous-registration", {"replacement": True})
            self.assertEqual((directory / "previous-registration.json").read_bytes(), original)
            self.assertEqual(directory.stat().st_mode & 0o777, 0o700)

    def test_parent_directory_is_durable_before_network(self):
        with tempfile.TemporaryDirectory() as parent:
            directory = Path(parent) / "new"
            with patch.object(collector, "sync_directory", wraps=collector.sync_directory) as sync:
                collector.Evidence(directory)
                sync.assert_called_once_with(Path(parent))
            with patch.object(collector.os, "fsync", side_effect=OSError("injected fsync failure")), \
                    patch.object(capture, "rest", side_effect=AssertionError("network")):
                with self.assertRaisesRegex(OSError, "fsync failure"):
                    collector.main(["collect", "--application", APPLICATION, "--guild", GUILD,
                                    "--output", str(Path(parent) / "unsynced"),
                                    "--isolated-test-app-and-guild"])

    def test_all_evidence_is_compatible_with_existing_scrubber(self):
        with tempfile.TemporaryDirectory() as parent:
            directory = Path(parent) / "raw"
            scrubbed = Path(parent) / "scrubbed"
            raw = collector.Evidence(directory)
            replay = Replay()
            collector.collect(APPLICATION, GUILD, replay.request, raw.save)
            # Reuse an unchanged real REST envelope beside the new metadata;
            # no replayed localization result is represented as a live capture.
            raw.save("rest-commands-set", fixture("rest-commands-set"))
            result = subprocess.run([sys.executable, str(HERE / "scrub.py"),
                                     str(scrubbed), str(directory)],
                                    capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(len(list((scrubbed / "raw").glob("*.json"))),
                             len(list(directory.glob("*.json"))))
            snapshot = json.loads((scrubbed / "raw" / "previous-registration.json").read_text())
            self.assertEqual(snapshot["commands"][0]["name"], "hataori-test")
            rest = json.loads((scrubbed / "raw" / "rest-commands-set.json").read_text())
            self.assertIsNone(rest["body"][0]["description_localizations"])

    def test_invalid_selections_refuse(self):
        for invalid in ("", "@me", "../commands", APPLICATION + "?query"):
            with self.assertRaises(ValueError):
                collector.plan(APPLICATION, invalid)

    def test_sigterm_attempts_restoration_and_restores_previous_handler(self):
        replay = Replay()
        previous_handler = signal.getsignal(signal.SIGTERM)

        def interrupted_picker():
            signal.raise_signal(signal.SIGTERM)

        with tempfile.TemporaryDirectory() as parent, \
                patch.object(capture, "rest", side_effect=lambda raw, *args: replay.request(*args)), \
                patch.object(collector, "picker_notes", side_effect=interrupted_picker):
            with self.assertRaises(KeyboardInterrupt):
                collector.main(["collect", "--application", APPLICATION, "--guild", GUILD,
                                "--output", str(Path(parent) / "new"),
                                "--isolated-test-app-and-guild"])
        self.assertEqual(signal.getsignal(signal.SIGTERM), previous_handler)
        self.assertEqual(replay.requests()[-2][1], "commands-restore")


if __name__ == "__main__":
    unittest.main()
