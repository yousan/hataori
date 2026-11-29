"""Offline fake transport; every Slack object shape comes from committed captures.

Only routing scalars/button selection are changed for the one-button trial.
No configuration, credentials, private captures, real socket or API is used.
"""

import copy
import io
import json
from pathlib import Path
import types
import unittest
from unittest import mock

import capture
import ui_deadline as ui

ROOT = Path(__file__).parent / "captures" / "person-2026-11-28"


def body(name):
    return copy.deepcopy(json.loads((ROOT / name).read_text())["body"])


class Clock:
    def __init__(self):
        self.seconds = 0

    def now(self):
        return self.seconds

    def stamp(self):
        return {"monotonic_ns": int(self.seconds*1e9), "unix_ns": int((1000000000+self.seconds)*1e9),
                "read_span_ns": 0, "utc_accuracy_error_ns": None, "browser_offset_error_ns": None}


class FakeWire:
    def __init__(self, clock, events):
        self.clock, self.events = clock, list(events)
        click = body("00037-envelope.json")["payload"]
        self.cfg = {"SLACK_TEAM_ID": click["team"]["id"], "SLACK_APP_ID": click["api_app_id"],
                    "SLACK_OPERATOR_USER_ID": click["user"]["id"],
                    "SLACK_BOT_USER_ID": click["message"]["user"],
                    "SLACK_TEST_CHANNEL_ID": click["channel"]["id"]}
        self.records, self.acks, self.posts = [], [], []

    def api(self, label, method, **request):
        self.posts.append((method, request))
        result = body("00006-person-root.json")
        # Select one real captured button and bind its scalar fields to the request.
        result["message"]["text"] = request["text"]
        result["message"]["blocks"] = [result["message"]["blocks"][0]]
        result["message"]["blocks"][0]["elements"] = [copy.deepcopy(request["blocks"][0]["elements"][0])]
        return 200, result

    def save(self, name, record):
        self.records.append((name, record))

    def send_ack(self, eid):
        self.acks.append((self.clock.now(), eid))

    def recv(self, timeout):
        until = self.clock.now()+timeout
        if self.events and self.events[0][0] <= until:
            when, event = self.events.pop(0)
            self.clock.seconds = when
            if isinstance(event, Exception):
                raise event
            return event
        self.clock.seconds = until
        return None


def click():
    event = body("00037-envelope.json")
    p = event["payload"]
    p["actions"][0]["value"] = "capture_late"
    p["message"]["blocks"][0]["elements"] = [p["message"]["blocks"][0]["elements"][1]]
    p["message"]["blocks"][0]["elements"][0]["value"] = "capture_late"
    return event


class DeadlineTests(unittest.TestCase):
    def setUp(self):
        # If a test accidentally escapes the fake boundary, fail before any I/O.
        self.patches = [mock.patch("socket.create_connection", side_effect=AssertionError("network forbidden")),
                        mock.patch("urllib.request.OpenerDirector.open", side_effect=AssertionError("HTTP forbidden")),
                        mock.patch.object(capture, "config", side_effect=AssertionError("config forbidden"))]
        for p in self.patches:
            p.start()
            self.addCleanup(p.stop)

    def trial(self, events, wait=60, finish=89):
        clock = Clock()
        wire = FakeWire(clock, events)
        trial = ui.Trial(wire, "capture_late", wait, clock.now, clock.stamp, finish)
        return clock, wire, trial

    def run_trial(self, trial):
        with mock.patch("sys.stdout", new=io.StringIO()):
            trial.run()

    def test_one_post_click_and_redelivery_ack_each_five_seconds(self):
        first = click()
        clock, wire, trial = self.trial([(0.2, first), (3.163419, copy.deepcopy(first))])
        self.run_trial(trial)
        self.assertEqual(len(wire.posts), 1)
        self.assertEqual(wire.posts[0][0], "chat.postMessage")
        elements = wire.posts[0][1]["blocks"][0]["elements"]
        self.assertEqual(len(elements), 1)
        self.assertEqual(len(wire.acks), 2)
        for (actual, eid), expected in zip(wire.acks, (5.2, 8.163419)):
            self.assertAlmostEqual(actual, expected, places=5)
            self.assertEqual(eid, first["envelope_id"])
        self.assertAlmostEqual(clock.now(), 12.2, places=5)
        self.assertEqual(wire.records[-1][0], "ui-complete")

    def test_no_redelivery_is_an_observation_not_a_required_outcome(self):
        _, wire, trial = self.trial([(0.2, click())])
        self.run_trial(trial)
        self.assertEqual(len(wire.acks), 1)

    def test_slow_ack_send_cannot_claim_five_second_timing(self):
        clock, wire, trial = self.trial([(0.2, click())])
        send = wire.send_ack
        def slow_send(eid):
            send(eid)
            clock.seconds += 0.3
        wire.send_ack = slow_send
        with self.assertRaisesRegex(ui.TrialFailure, "ack_schedule_late"): self.run_trial(trial)
        self.assertFalse(any(n == "ui-complete" for n, _ in wire.records))

    def test_slow_recording_does_not_allow_a_second_late_ack(self):
        clock, wire, trial = self.trial([(0.2, click()), (0.2, click())])
        save = wire.save
        def slow_save(name, record):
            save(name, record)
            if name == "ui-ack": clock.seconds += 0.4
        wire.save = slow_save
        with self.assertRaisesRegex(ui.TrialFailure, "ack_schedule_late"): self.run_trial(trial)
        self.assertEqual(len(wire.acks), 1)
        self.assertFalse(any(n == "ui-complete" for n, _ in wire.records))

    def test_wrong_action_message_channel_actor_app_and_envelope_fail_closed(self):
        for field in ("action", "message", "container", "channel", "actor", "app", "envelope", "block"):
            with self.subTest(field=field):
                bad = click()
                p = bad["payload"]
                if field == "action": p["actions"][0]["action_id"] = "wrong-action"
                if field == "message": p["message"]["ts"] = "1000000001.000000"
                if field == "container": p["container"]["message_ts"] = "1000000001.000000"
                if field == "channel": p["channel"]["id"] = "C0000000999"
                if field == "actor": p["user"]["id"] = "U0000000999"
                if field == "app": p["api_app_id"] = "A0000000999"
                if field == "envelope": bad["envelope_id"] = "not-an-envelope-id"
                if field == "block": p["actions"][0]["block_id"] = "wrong-block"
                _, wire, trial = self.trial([(0.2, bad)])
                with self.assertRaises(ui.TrialFailure): self.run_trial(trial)
                self.assertFalse(wire.acks)
                self.assertFalse(any(n == "ui-delivery" for n, _ in wire.records))

    def test_extra_click_or_changed_redelivery_envelope_is_not_accepted(self):
        for extra_click in (True, False):
            bad = click()
            if extra_click:
                bad["payload"]["actions"][0]["action_ts"] = body("00034-envelope.json")["payload"]["actions"][0]["action_ts"]
            else:
                bad["envelope_id"] = body("00034-envelope.json")["envelope_id"]
            _, wire, trial = self.trial([(0.2, click()), (0.3, bad)])
            with self.assertRaisesRegex(ui.TrialFailure, "extra_or_ambiguous_click"): self.run_trial(trial)
            self.assertFalse(wire.acks)

    def test_click_cannot_reuse_an_own_message_envelope_id(self):
        own = body("00007-envelope.json")
        bad = click()
        bad["envelope_id"] = own["envelope_id"]
        _, wire, trial = self.trial([(0.1, own), (0.2, bad)])
        with self.assertRaisesRegex(ui.TrialFailure, "reused_envelope_id"): self.run_trial(trial)
        self.assertEqual(len(wire.acks), 1)  # Only the exact own-message event ACK.

    def test_timeout_disconnect_and_ack_after_window_fail(self):
        cases = [([], 1, 89, "click_timeout"),
                 ([], 60, 0.5, "hard_timeout"),
                 ([(0.2, ui.TrialFailure("socket_closed"))], 60, 89, "socket_closed"),
                 ([(0.2, click()), (10, click())], 60, 89, "ack_outside_observation_window")]
        for events, wait, finish, reason in cases:
            with self.subTest(reason=reason):
                _, wire, trial = self.trial(events, wait, finish)
                with self.assertRaisesRegex(ui.TrialFailure, reason): self.run_trial(trial)
                self.assertFalse(any(n == "ui-complete" for n, _ in wire.records))

    def test_off_scope_real_message_is_not_saved_or_acknowledged(self):
        other = body("00009-envelope.json")
        _, wire, trial = self.trial([(0.1, other), (0.2, click())])
        self.run_trial(trial)
        self.assertEqual(len(wire.acks), 1)
        self.assertFalse(any(n == "ui-own-message" for n, _ in wire.records))

    def test_fake_socket_uses_real_envelope_shapes_and_finite_shutdown(self):
        wire = ui.Wire.__new__(ui.Wire)
        ws = mock.Mock()
        ws.recv.return_value = json.dumps(body("00005-envelope.json"))
        wire.ws = ws
        self.assertEqual(wire.recv(0.05)["type"], "hello")
        ws.settimeout.assert_called_with(0.05)
        ws.recv.return_value = ""
        with self.assertRaisesRegex(ui.TrialFailure, "socket_closed"): wire.recv(0.05)
        wire.close()
        ws.shutdown.assert_called_once_with()
        ws.close.assert_not_called()

    def test_connect_checks_auth_and_hello_without_dm_history_or_retry(self):
        for failure in (None, "auth", "hello", "url"):
            with self.subTest(failure=failure):
                wire = ui.Wire.__new__(ui.Wire)
                wire.cfg = FakeWire(Clock(), []).cfg
                auth, opened, hello = body("00002-auth.json"), body("00004-open-socket.json"), body("00005-envelope.json")
                opened["url"] = "wss://socket.slack.com/test"
                if failure == "auth": auth["user_id"] = "U0000000999"
                if failure == "hello": hello["connection_info"]["app_id"] = "A0000000999"
                if failure == "url": opened["url"] = "wss://example.invalid/test"
                wire.api = mock.Mock(side_effect=[(200, auth), (200, opened)])
                wire.save = mock.Mock()
                ws = mock.Mock()
                ws.recv.return_value = json.dumps(hello)
                module = types.SimpleNamespace(create_connection=mock.Mock(return_value=ws),
                                               WebSocketTimeoutException=TimeoutError)
                with mock.patch.object(capture, "websocket", module):
                    if failure:
                        with self.assertRaises(ui.TrialFailure): wire.connect()
                    else:
                        wire.connect()
                methods = [c.args[1] for c in wire.api.call_args_list]
                self.assertEqual(methods, ["auth.test"] if failure == "auth" else ["auth.test", "apps.connections.open"])
                self.assertLessEqual(module.create_connection.call_count, 1)

    def test_wire_reads_only_bot_and_app_credentials(self):
        cfg = {"SLACK_BOT_TOKEN_FILE": "slack-test.bot", "SLACK_APP_TOKEN_FILE": "slack-test.app",
               "SLACK_OWN_WEBHOOK_URL_FILE": "slack-test.webhook", "SLACK_TEAM_ID": "T0000000022"}
        with mock.patch.object(capture.Recorder, "__init__", return_value=None) as init:
            ui.Wire(cfg, "unused-private-test-path")
        selected = init.call_args.args[0]
        self.assertEqual({k for k in selected if k.endswith("_FILE")},
                         {"SLACK_BOT_TOKEN_FILE", "SLACK_APP_TOKEN_FILE"})

    def test_api_boundary_and_no_post_retry(self):
        wire = ui.Wire.__new__(ui.Wire)
        wire.channel, wire.posted = "C0000000005", False
        with mock.patch.object(capture.Recorder, "api", return_value=(200, body("00006-person-root.json"))) as api:
            for method in ("conversations.history", "conversations.open", "users.list", "chat.delete"):
                with self.assertRaises(ui.TrialFailure): wire.api("bad", method)
            api.assert_not_called()
            wire.api("post", "chat.postMessage", channel=wire.channel)
            with self.assertRaises(ui.TrialFailure): wire.api("post-again", "chat.postMessage", channel=wire.channel)
            self.assertEqual(api.call_count, 1)

    def test_base_api_diagnostics_cannot_print_payload_or_credentials(self):
        wire = ui.Wire.__new__(ui.Wire)
        wire.channel, wire.posted = "C0000000005", False
        def noisy_api(*args, **kwargs):
            print("test-only-unmasked-diagnostic")
            return 200, body("00002-auth.json")
        output = io.StringIO()
        with mock.patch.object(capture.Recorder, "api", side_effect=noisy_api), mock.patch("sys.stdout", output):
            wire.api("auth", "auth.test")
        self.assertEqual(output.getvalue(), "")

    def test_flags_and_clock_only_are_offline(self):
        for flags in (["--one-button", "--one-click"], ["--wait-click", "61"], ["--observe", "13"], ["--ack-delay", "3"]):
            with mock.patch("sys.stderr", new=io.StringIO()), self.assertRaises(SystemExit): ui.arguments(flags)
        with mock.patch.object(ui, "Wire", side_effect=AssertionError("live forbidden")), mock.patch("sys.stdout", new=io.StringIO()):
            self.assertEqual(ui.main(["--clock-only"]), 0)

    def test_actual_entrypoint_cleanup_and_hard_bound_with_fake_api_socket(self):
        for failed in (False, True):
            with self.subTest(failed=failed):
                clock, wire, trial = self.trial([(0.2, click())] if not failed else [])
                wire.connect, wire.close = mock.Mock(), mock.Mock()
                flags = ["--env-file", "slack-test.fake", "--out", "unused-private-test-path",
                         "--one-button", "--one-click", "--wait-click", "1"]
                with mock.patch.object(capture, "config", return_value=wire.cfg), \
                        mock.patch.object(ui, "Wire", return_value=wire), \
                        mock.patch.object(ui, "Trial", return_value=trial), \
                        mock.patch.object(ui.signal, "signal") as handler, \
                        mock.patch.object(ui.signal, "setitimer") as alarm, \
                        mock.patch.object(ui.os, "umask") as mask, \
                        mock.patch("sys.stdout", new=io.StringIO()), mock.patch("sys.stderr", new=io.StringIO()):
                    self.assertEqual(ui.main(flags), 1 if failed else 0)
                    mask.assert_called_once_with(0o077)
                    wire.connect.assert_called_once_with()
                    wire.close.assert_called_once_with()
                    self.assertEqual(wire.records[-1][0], "ui-end")
                    self.assertEqual(wire.records[-1][1]["exit_code"], 1 if failed else 0)
                    self.assertEqual(alarm.call_args_list[0].args, (ui.signal.ITIMER_REAL, 89))
                    self.assertEqual(alarm.call_args_list[-1].args, (ui.signal.ITIMER_REAL, 0))
                    abort = handler.call_args_list[0].args[1]
                    with self.assertRaises(ui.TrialFailure): abort(ui.signal.SIGINT, None)


if __name__ == "__main__":
    unittest.main()
