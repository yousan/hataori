"""Privacy boundaries checked against real, already-scrubbed wire recordings."""

import copy
from decimal import Decimal
import json
import math
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock

import capture
import scrub

ROOT = Path(__file__).parent


def recordings(scenario):
    return [json.loads(p.read_text()) for p in sorted((ROOT/"captures"/scenario).glob("*.json"))]


class CaptureTests(unittest.TestCase):
    def test_fixture_time_bases_and_deleted_reply_sentinel(self):
        for run in sorted((ROOT/"captures").iterdir()):
            docs = recordings(run.name)
            times = [Decimal(t) for d in docs for t in scrub.TIMESTAMP.findall(json.dumps(d)) if Decimal(t)]
            self.assertTrue(times, run.name)
            self.assertEqual(int(min(times)), 1000000000, run.name)
        previous = recordings("person-2026-11-28")[20]["body"]["payload"]["event"]["previous_message"]
        self.assertEqual(previous["latest_reply"], "0000000000.000000")
        self.assertEqual(previous["reply_count"], 0)
        self.assertEqual(previous["reply_users"], [])

    def test_zero_sentinel_does_not_select_or_receive_the_time_shift(self):
        docs = recordings("person-2026-11-28")
        # Reproduce the captured deleted-thread sentinel shape using public data.
        previous = docs[20]["body"]["payload"]["event"]["previous_message"]
        self.assertEqual(previous["reply_count"], 0)
        previous["latest_reply"] = "0000000000.000000"
        before = json.dumps(docs)
        nonzero = [Decimal(t) for t in scrub.TIMESTAMP.findall(before) if Decimal(t)]
        with tempfile.TemporaryDirectory() as tmp:
            source, out = Path(tmp)/"source", Path(tmp)/"out"
            source.mkdir()
            for i, doc in enumerate(docs):
                (source/f"{i:03d}.json").write_text(json.dumps(doc))
            scrub.scrub(source, out)
            cleaned = [json.loads(p.read_text()) for p in sorted(out.glob("*.json"))]
            sentinel = cleaned[20]["body"]["payload"]["event"]["previous_message"]["latest_reply"]
            self.assertTrue(sentinel == "0000000000.000000", "zero sentinel was altered")
            after = [Decimal(t) for t in scrub.TIMESTAMP.findall(json.dumps(cleaned)) if Decimal(t)]
            self.assertEqual(int(min(after)), 1000000000)
            self.assertEqual([t-min(nonzero) for t in nonzero], [t-min(after) for t in after])
            self.assertEqual(before, json.dumps(docs))

    def test_bot_profile_update_is_redaction_not_a_cross_run_clock_anchor(self):
        docs = recordings("ui-deadline-2026-12-02")
        def profiles(v):
            if isinstance(v, dict):
                for k, x in v.items():
                    if k == "bot_profile":
                        yield x
                    yield from profiles(x)
            elif isinstance(v, list):
                for x in v:
                    yield from profiles(x)
        self.assertTrue(list(profiles(docs)))
        outputs = []
        for shift in (0, 100):
            candidate = copy.deepcopy(docs)
            # Same stable metadata across runs, independently shifted messages.
            for profile in profiles(candidate):
                profile["updated"] = 1700000000
            if shift:
                candidate = json.loads(scrub.TIMESTAMP.sub(
                    lambda m: f"{Decimal(m.group())+shift:.6f}", json.dumps(candidate)))
            with tempfile.TemporaryDirectory() as tmp:
                source, out = Path(tmp)/"source", Path(tmp)/"out"
                source.mkdir()
                for i, d in enumerate(candidate):
                    (source/f"{i:03d}.json").write_text(json.dumps(d))
                scrub.scrub(source, out)
                cleaned = [json.loads(p.read_text()) for p in sorted(out.glob("*.json"))]
                values = [p["updated"] for p in profiles(cleaned)]
                self.assertTrue(all(v == 0 for v in values), "stable profile clock was retained")
                outputs.append(values)
        self.assertEqual(outputs[0], outputs[1])

    def test_ui_deadline_observed_wire_and_click_binding(self):
        docs = recordings("ui-deadline-2026-12-02")
        wire = docs[:12]
        self.assertEqual([d["sequence"] for d in wire], list(range(1, 13)))
        calls = [d for d in wire if d.get("source") == "http"]
        self.assertEqual([d["request"]["method"] for d in calls],
                         ["auth.test", "apps.connections.open", "chat.postMessage"])
        posted = calls[-1]["body"]
        binding = next(d for d in wire if d.get("source") == "ui-binding")
        deliveries = [d for d in wire if d.get("body", {}).get("type") == "interactive"]
        self.assertEqual(len(deliveries), 1)  # No redelivery in this window only.
        delivery = deliveries[0]
        p = delivery["body"]["payload"]
        self.assertEqual(p["container"]["message_ts"], posted["ts"])
        self.assertEqual(p["channel"]["id"], posted["channel"])
        self.assertEqual(p["actions"][0]["action_id"], binding["action_id"])
        self.assertEqual(p["message"]["ts"], binding["message_ts"])
        acks = [d for d in wire if d.get("source") == "socket-send"]
        self.assertEqual(len(acks), 1)
        ack = acks[0]
        self.assertEqual(ack["envelope_id"], delivery["body"]["envelope_id"])
        self.assertAlmostEqual(ack["since_first_seconds"], 5.002214887, places=8)
        self.assertAlmostEqual(ack["schedule_lateness_upper_seconds"], 0.002214887, places=8)
        self.assertAlmostEqual(ack["send_finished_monotonic_seconds"]-
                               delivery["received_monotonic_seconds"], ack["since_first_seconds"], places=8)
        complete = next(d for d in wire if d.get("source") == "ui-complete")
        self.assertGreaterEqual((complete["clock"]["monotonic_ns"]-delivery["clock"]["monotonic_ns"])/1e9, 12)
        self.assertEqual(wire[-1]["result"], "wire_window_complete_ui_pending")
        self.assertEqual(wire[-1]["exit_code"], 0)
        ui = next(d for d in docs if d.get("source") == "operator-browser-observer")
        self.assertEqual(ui["button_lookup"]["n"], 1)
        self.assertEqual(ui["button_lookup"]["buttons"], 1)
        observer = ui["observer"]
        clicks = observer["clicks"]
        self.assertEqual([c["type"] for c in clicks], ["pointerdown", "mousedown", "pointerup", "mouseup", "click"])
        for c in clicks:
            self.assertTrue(c["isTrusted"] and c["inButton"] and c["targetMatches"])
            self.assertEqual(c["msgTs"], binding["message_ts"])
        baseline = clicks[0]["eventTimeStamp"]  # Press baseline, not tool/handler time.
        self.assertAlmostEqual(clicks[-1]["eventTimeStamp"]-baseline, 149.2, places=3)
        changes = [s for s in observer["states"] if s["state"].get("disabled") is True]
        self.assertEqual(len(changes), 1)
        self.assertAlmostEqual(changes[0]["perf"]-baseline, 211.3, places=3)
        self.assertAlmostEqual(observer["states"][-1]["perf"]-baseline, 1288.4, places=3)
        self.assertAlmostEqual(observer["maxGap"], 221.4, places=3)
        self.assertGreater(baseline-observer["firstSample"], 3100)
        self.assertGreater(observer["lastSample"]-baseline, 15800)
        self.assertEqual(observer["samples"], 916)
        self.assertEqual(observer["visibility"], [])
        texts = {r["text"] for n in observer["notices"] for r in n["regions"]}
        self.assertEqual(texts, {"", "loading\u2026"})  # Sampled selectors, not a universal absence claim.

    def test_ui_clock_mapping_bounds_and_press_baseline(self):
        docs = recordings("ui-deadline-2026-12-02")
        D = Decimal
        for doc in (d for d in docs if d.get("label") in {"pre", "post"}):
            intervals = []
            for r in doc["rows"]:
                if r["kind"] == "inprocess":
                    b = D(str(r["browser"]["origin"]))+D(str(r["browser"]["perf"]))
                    lo, hi = r["host_before"], r["host_after"]
                    intervals.append((b-D(hi["unix_ns"])/10**6-D(hi["read_span_ns"])/2/10**6,
                                      b-D(lo["unix_ns"])/10**6+D(lo["read_span_ns"])/2/10**6))
                else:
                    a, b = r["browser_before"], r["browser_after"]
                    width = D(str(b["perf"]))-D(str(a["perf"]))
                    self.assertGreater(width, 120)
                    self.assertLess(width, 320)
                    self.assertIsNone(r["host_probe"]["utc_accuracy_error_ns"])
            self.assertEqual(len(intervals), 8)
            lower, upper = max(i[0] for i in intervals), min(i[1] for i in intervals)
            self.assertLessEqual(lower, upper)
            self.assertGreater(lower, D("-0.9"))
            self.assertLess(upper, D("0.8"))
        ui = next(d["observer"] for d in docs if d.get("source") == "operator-browser-observer")
        baseline = D(str(ui["installed"]["origin"]))+D(str(ui["clicks"][0]["eventTimeStamp"]))
        delivery = next(d for d in docs if "received_monotonic_seconds" in d)
        ack = next(d for d in docs if "send_finished_monotonic_seconds" in d)
        self.assertAlmostEqual(float(D(delivery["clock"]["unix_ns"])/10**6-baseline), 601.159424, places=5)
        self.assertAlmostEqual(float(D(ack["clock"]["unix_ns"])/10**6-baseline), 5603.371025, places=5)
        self.assertIsNone(delivery["clock"]["utc_accuracy_error_ns"])

    def test_scrub_ui_clocks_nonce_and_rendered_time(self):
        docs = recordings("ui-deadline-2026-12-02")
        # Scalar substitutions in the real operator wire/DOM shapes.
        nonce = "ui_deadline_"+"a"*32
        for d in docs:
            if d.get("source") == "ui-binding":
                d["action_id"] = nonce
            if "x-slack-req-id" in d.get("headers", {}):
                d["headers"]["x-slack-req-id"] = "b"*32
        ui = next(d for d in docs if d.get("source") == "operator-browser-observer")
        ui["observer"]["states"][1]["state"]["messageText"] = "name-3 APP 4:14 PM"
        def shift(v):
            if isinstance(v, dict):
                for k, x in v.items():
                    if isinstance(x, (int, float)):
                        if k == "unix_ns":
                            v[k] += 700000000*10**9
                        elif k in {"date", "origin", "stoppedDate"}:
                            v[k] += 700000000*1000
                    shift(x)
            elif isinstance(v, list):
                for x in v:
                    shift(x)
        shift(docs)
        def values(doc, key):
            if isinstance(doc, dict):
                for k, v in doc.items():
                    if k == key and isinstance(v, (int, float)):
                        yield v
                    yield from values(v, key)
            elif isinstance(doc, list):
                for v in doc:
                    yield from values(v, key)
        with tempfile.TemporaryDirectory() as tmp:
            source, out = Path(tmp)/"source", Path(tmp)/"out"
            source.mkdir()
            for i, d in enumerate(docs):
                (source/f"{i:03d}.json").write_text(json.dumps(d))
            before = [p.read_bytes() for p in sorted(source.glob("*.json"))]
            scrub.scrub(source, out)
            cleaned = [json.loads(p.read_text()) for p in sorted(out.glob("*.json"))]
            self.assertEqual(before, [p.read_bytes() for p in sorted(source.glob("*.json"))])
            self.assertFalse(nonce in json.dumps(cleaned), "action nonce was retained")
            self.assertFalse("4:14 PM" in json.dumps(cleaned), "rendered time was retained")
            for d in cleaned:
                request_id = d.get("headers", {}).get("x-slack-req-id")
                if request_id:
                    self.assertRegex(request_id, r"^opaque-[0-9]+$")
            old = list(values(docs, "unix_ns"))
            new = list(values(cleaned, "unix_ns"))
            self.assertLess(max(new), 1100000000*10**9)
            self.assertEqual([x-old[0] for x in old], [x-new[0] for x in new])
            offset_ns = old[0]-new[0]
            for key in ("date", "origin", "stoppedDate"):
                for a, b in zip(values(docs, key), values(cleaned, key)):
                    self.assertAlmostEqual(a-b, offset_ns/10**6, delta=0.001)
            for key in ("monotonic_ns", "perf", "eventTimeStamp", "msgTs", "ts", "action_ts"):
                self.assertEqual(list(values(docs, key)), list(values(cleaned, key)))
            self.assertEqual(scrub.TIMESTAMP.findall(json.dumps(docs)),
                             scrub.TIMESTAMP.findall(json.dumps(cleaned)))

    def test_person_steps_and_message_shapes(self):
        docs = recordings("person-2026-11-28")
        self.assertEqual([d["sequence"] for d in docs], list(range(1, 67)))
        steps = [d for d in docs if d.get("source") == "operator-step"]
        self.assertEqual(len(steps), 14)
        self.assertIsNone(docs[-1]["socket_failure"])
        envelopes = {d["body"]["envelope_id"]: d["body"] for d in docs
                     if d.get("source") == "socket-receive" and d["body"].get("envelope_id")}
        matched = [envelopes[d["envelope_id"]] for d in steps]
        first = matched[0]["payload"]["event"]
        self.assertNotIn("subtype", first)
        for key in ("bot_id", "app_id"):
            self.assertNotIn(key, first)
        self.assertIn("<@"+first["user"]+">", first["text"])
        self.assertIn("<https://example.invalid/redacted-url-", first["text"])
        self.assertIn("&amp; &lt; &gt;", first["text"])
        self.assertIn("```code```", first["text"])
        reply, edit, deleted, broadcast, dm = [e["payload"]["event"] for e in matched[1:6]]
        self.assertEqual(edit["message"]["ts"], reply["ts"])
        self.assertEqual(edit["previous_message"]["text"], reply["text"])
        self.assertEqual(deleted["deleted_ts"], reply["ts"])
        self.assertEqual(deleted["previous_message"]["text"], edit["message"]["text"])
        self.assertEqual(broadcast["subtype"], "thread_broadcast")
        self.assertEqual(broadcast["thread_ts"], reply["thread_ts"])
        self.assertEqual(broadcast["root"]["ts"], reply["thread_ts"])
        self.assertEqual(dm["channel_type"], "im")
        self.assertEqual(dm["user"], first["user"])
        bot = next(d["body"] for d in docs if d.get("request", {}).get("method") == "auth.test")
        root = next(d["body"] for d in docs if d.get("request", {}).get("method") == "chat.postMessage")
        r = capture.Recorder.__new__(capture.Recorder)
        r.channel, r.dm, r.operator = root["channel"], dm["channel"], first["user"]
        r.start = float(root["ts"])-1
        r.cfg = {"SLACK_TEAM_ID": bot["team_id"], "SLACK_BOT_USER_ID": bot["user_id"],
                 "SLACK_APP_ID": root["message"]["app_id"], "SLACK_OTHER_APP_ID": "A0000000999"}
        r.expected_webhooks = {"[hataori test] "+s for s in ("other-channel", "other-thread", "own-channel")}
        for d in docs:
            if d.get("source") == "socket-receive":
                self.assertTrue(r.allowed(d["body"]), d["sequence"])
        clicks = [e["payload"]["actions"][0] for e in matched[6:9]]
        self.assertEqual([a["action_id"] for a in clicks], ["capture_twice", "capture_twice", "capture_late"])
        self.assertNotEqual(clicks[0]["action_ts"], clicks[1]["action_ts"])
        self.assertGreaterEqual(Decimal(reply["ts"]), Decimal(reply["thread_ts"]))
        # Each 90-second event observation window finishes before advancing/end.
        for step, end in [(steps[-2], steps[-1]), (steps[-1], docs[-1])]:
            self.assertGreaterEqual(end["elapsed_seconds"]-step["elapsed_seconds"], 90)

    def test_delayed_interaction_redelivery(self):
        docs = recordings("person-2026-11-28")
        late = [d for d in docs if d.get("source") == "socket-receive"
                and d["body"].get("type") == "interactive"
                and d["body"]["payload"]["actions"][0]["action_id"] == "capture_late"]
        self.assertEqual(len(late), 2)
        first, second = late
        self.assertEqual(first["body"]["envelope_id"], second["body"]["envelope_id"])
        self.assertEqual(first["body"]["payload"]["actions"][0]["action_ts"],
                         second["body"]["payload"]["actions"][0]["action_ts"])
        acks = [d for d in docs if d.get("source") == "socket-send"
                and d["envelope_id"] == first["body"]["envelope_id"]]
        start = first["received_seconds"]
        self.assertAlmostEqual(second["received_seconds"]-start, 2.963419, places=5)
        self.assertEqual(len(acks), 2)
        for ack, expected in zip(acks, (5.001512, 7.964642)):
            self.assertAlmostEqual(ack["elapsed_seconds"]-start, expected, places=5)

    def test_scrub_interactive_workspace_domain(self):
        envelope = copy.deepcopy(next(d for d in recordings("person-2026-11-28")
                                     if d.get("source") == "socket-receive"
                                     and d["body"].get("type") == "interactive"))
        # Test-only scalar substitution in a captured interactive payload.
        envelope["body"]["payload"]["team"]["domain"] = "test-workspace-domain"
        with tempfile.TemporaryDirectory() as tmp:
            source, out = Path(tmp)/"source", Path(tmp)/"out"
            source.mkdir()
            (source/"event.json").write_text(json.dumps(envelope))
            scrub.scrub(source, out)
            result = json.loads((out/"event.json").read_text())
            self.assertRegex(result["body"]["payload"]["team"]["domain"], r"^name-[0-9]+$")
            self.assertNotIn("test-workspace-domain", json.dumps(result))

    def test_event_boundary(self):
        docs = recordings("bot-2026-11-28")
        envelope = next(d["body"] for d in docs if d.get("source") == "socket-receive"
                        and d["body"].get("type") == "events_api")
        event = envelope["payload"]["event"]
        r = capture.Recorder.__new__(capture.Recorder)
        r.channel, r.dm = event["channel"], "D0000000999"
        r.start = float(event["ts"])-1
        r.operator = "U0000000998"
        r.cfg = {"SLACK_TEAM_ID": envelope["payload"]["team_id"],
                 "SLACK_BOT_USER_ID": event["user"], "SLACK_APP_ID": event["app_id"],
                 "SLACK_OTHER_APP_ID": "A0000000999"}
        r.expected_webhooks = set()
        self.assertTrue(r.allowed(envelope))
        for field, replacement in [("channel", "C0000000999"), ("event_ts", "1.000000"), ("ts", "1.000000")]:
            changed = copy.deepcopy(envelope)
            changed["payload"]["event"][field] = replacement
            self.assertFalse(r.allowed(changed))
        changed = copy.deepcopy(envelope)
        changed["payload"]["team_id"] = "T0000000999"
        self.assertFalse(r.allowed(changed))

    def test_webhook_without_app_or_user(self):
        docs = recordings("webhooks-2026-11-28")
        envelope = next(d["body"] for d in docs if d.get("source") == "socket-receive"
                        and d["body"].get("payload", {}).get("event", {}).get("subtype") == "bot_message")
        event = envelope["payload"]["event"]
        r = capture.Recorder.__new__(capture.Recorder)
        r.channel, r.dm = event["channel"], None
        r.start = float(event["ts"])-1
        r.operator = "U0000000998"
        r.cfg = {"SLACK_TEAM_ID": envelope["payload"]["team_id"],
                 "SLACK_BOT_USER_ID": "U0000000999", "SLACK_APP_ID": "A0000000998",
                 "SLACK_OTHER_APP_ID": "A0000000999"}
        r.expected_webhooks = set()
        self.assertFalse(r.allowed(envelope))
        r.expected_webhooks.add(event["text"])
        self.assertTrue(r.allowed(envelope))
        changed = copy.deepcopy(envelope)
        changed["payload"]["event"]["channel"] = "C0000000999"
        self.assertFalse(r.allowed(changed))

    def test_preexisting_embedded_edit(self):
        docs = recordings("bot-2026-11-28")
        envelope = copy.deepcopy(next(d["body"] for d in docs if d.get("source") == "socket-receive"
                             and d["body"].get("payload", {}).get("event", {}).get("subtype") == "message_changed"))
        e = envelope["payload"]["event"]
        r = capture.Recorder.__new__(capture.Recorder)
        r.channel, r.dm = e["channel"], "D0000000999"
        r.start = float(e["message"]["ts"])-1
        r.operator = e["message"]["user"]
        r.cfg = {"SLACK_TEAM_ID": envelope["payload"]["team_id"],
                 "SLACK_BOT_USER_ID": "U0000000999", "SLACK_APP_ID": e["message"]["app_id"],
                 "SLACK_OTHER_APP_ID": "A0000000999"}
        r.expected_webhooks = set()
        self.assertTrue(r.allowed(envelope))
        e["previous_message"]["ts"] = "1.000000"
        self.assertFalse(r.allowed(envelope))
        e["previous_message"]["ts"] = e["message"]["ts"]
        e["message"]["ts"] = "1.000000"
        self.assertFalse(r.allowed(envelope))

    def test_edit_cannot_collect_a_non_test_original(self):
        envelope = copy.deepcopy(recordings("person-2026-11-28")[14]["body"])
        event = envelope["payload"]["event"]
        self.assertEqual(event["subtype"], "message_changed")
        r = capture.Recorder.__new__(capture.Recorder)
        r.channel, r.dm = event["channel"], None
        r.start = 1000000000
        r.operator = event["message"]["user"]
        r.cfg = {"SLACK_TEAM_ID": envelope["payload"]["team_id"],
                 "SLACK_BOT_USER_ID": "U0000000999", "SLACK_APP_ID": "A0000000998",
                 "SLACK_OTHER_APP_ID": "A0000000999"}
        r.expected_webhooks = set()
        self.assertTrue(r.allowed(envelope))
        original = event["previous_message"]["text"]
        for text in (original.removeprefix(capture.PREFIX), ""):
            with self.subTest(text=text):
                event["previous_message"]["text"] = text
                self.assertFalse(r.allowed(envelope))

    def test_history_cutoff_does_not_round_before_start(self):
        docs = recordings("bot-2026-11-28")
        responses = {method: next(d for d in docs
                     if d.get("request", {}).get("method") == method
                     and not d["body"].get("response_metadata", {}).get("next_cursor"))
                     for method in ("conversations.history", "conversations.replies",
                                    "chat.update", "reactions.add", "reactions.remove")}
        root = next(d["body"] for d in docs
                    if d.get("request", {}).get("method") == "chat.postMessage")
        for start in (1800000000.1234562, 1800000000.1234567, 1800000000.0,
                      math.nextafter(1800000000.0, math.inf)):
            with self.subTest(start=start):
                r = capture.Recorder.__new__(capture.Recorder)
                r.start, r.channel = start, root["channel"]
                r.no_bot, r.dm = "C0000000999", None
                r.created = {(r.channel, root["ts"])}
                r.secrets = {"SLACK_BOT_TOKEN_FILE": "offline-test"}
                calls = []

                def http(label, url, data, headers, request):
                    calls.append((label, request))
                    response = responses[request["method"]]
                    return response["status"], response["body"]

                r.http = http
                capture.pages(r, "conversations.history", "history")
                capture.pages(r, "conversations.replies", "replies", ts=root["ts"])

                class QueriesComplete(Exception):
                    pass

                def post(label, *args, **kwargs):
                    if label == "post-delete-target":
                        raise QueriesComplete
                    return root["ts"]

                r.post = post
                with self.assertRaises(QueriesComplete):
                    capture.bot(r)
                queries = [(label, req["body"]) for label, req in calls
                           if req["method"].startswith("conversations.")]
                self.assertEqual({label for label, _ in queries},
                                 {"history-1", "replies-1", "missing-thread", "no-bot-history"})
                for _, body in queries:
                    cutoff = Decimal(body["oldest"])
                    self.assertGreaterEqual(cutoff, Decimal.from_float(start))
                    self.assertLess(cutoff - Decimal.from_float(start), Decimal("0.000001"))
                # The privacy guard must still reject an explicitly earlier cutoff.
                r.http = Mock(side_effect=AssertionError("unexpected network boundary"))
                with self.assertRaisesRegex(ValueError, "preexisting messages"):
                    r.api("old", "conversations.history", channel=r.channel,
                          oldest=str(Decimal.from_float(start) - 1))
                r.http.assert_not_called()

    def test_api_boundary_before_network(self):
        docs = recordings("bot-2026-11-28")
        request = next(d["request"] for d in docs if d.get("source") == "http"
                       and d["request"]["method"] == "chat.delete")
        r = capture.Recorder.__new__(capture.Recorder)
        r.channel = request["body"]["channel"]
        r.no_bot, r.dm, r.operator = "C0000000999", None, "U0000000999"
        r.created = set()
        r.start = 1000000000
        with self.assertRaises(ValueError):
            r.api("refused", request["method"], **request["body"])
        with self.assertRaises(ValueError):
            r.api("refused", "users.list")
        with self.assertRaises(ValueError):
            r.api("refused", "conversations.history", channel=r.channel, oldest="0")
        with self.assertRaises(ValueError):
            r.api("refused", "conversations.open", users="U0000000998")

    def test_scrub_preserves_order_and_input(self):
        # Real recordings are the parser input, with an artificial time shift
        # and identity substitution to exercise the scrubber's transformation.
        docs = recordings("bot-2026-11-28")[:15]
        before = json.dumps(docs)
        shifted = scrub.TIMESTAMP.sub(
            lambda m: f"{scrub.decimal.Decimal(m.group())+700000000:.6f}", before)
        docs = json.loads(shifted)
        original_user = next(d["body"]["user_id"] for d in docs
                             if d.get("request", {}).get("method") == "auth.test")
        with tempfile.TemporaryDirectory() as tmp:
            raw, out = Path(tmp)/"raw", Path(tmp)/"scrubbed"
            raw.mkdir()
            for i, doc in enumerate(docs):
                (raw/f"{i:03d}.json").write_text(json.dumps(doc).replace(original_user, "UABC1234567"))
            raw_before = [p.read_bytes() for p in sorted(raw.glob("*"))]
            scrub.scrub(raw, out)
            cleaned = [json.loads(p.read_text()) for p in sorted(out.glob("*"))]
            self.assertEqual(raw_before, [p.read_bytes() for p in sorted(raw.glob("*"))])
            self.assertNotIn("UABC1234567", json.dumps(cleaned))
            old_ts = sorted(set(scrub.TIMESTAMP.findall(shifted)))
            new_ts = sorted(set(scrub.TIMESTAMP.findall(json.dumps(cleaned))))
            self.assertTrue(new_ts[0].startswith("1000000000."))
            self.assertEqual(len(old_ts), len(new_ts))
            self.assertEqual([scrub.decimal.Decimal(t)-scrub.decimal.Decimal(old_ts[0]) for t in old_ts],
                             [scrub.decimal.Decimal(t)-scrub.decimal.Decimal(new_ts[0]) for t in new_ts])
            with self.assertRaises(FileExistsError):
                scrub.scrub(raw, out)

    def test_cursor_round_trip(self):
        docs = recordings("bot-2026-11-28")
        page1 = next(d for d in docs if d.get("source") == "http" and d["sequence"] == 30)
        page2 = next(d for d in docs if d.get("source") == "http" and d["sequence"] == 31)
        self.assertEqual(page1["body"]["response_metadata"]["next_cursor"], page2["request"]["body"]["cursor"])
        with tempfile.TemporaryDirectory() as tmp:
            raw, out = Path(tmp)/"raw", Path(tmp)/"out"
            raw.mkdir()
            for i, page in enumerate((page1, page2)):
                # Substitute a test-only encoded cursor into real payloads.
                cursor = page1["body"]["response_metadata"]["next_cursor"]
                (raw/f"{i}.json").write_text(json.dumps(page).replace(cursor, "test-encoded-cursor"))
            scrub.scrub(raw, out)
            first, second = [json.loads(p.read_text()) for p in sorted(out.glob("*"))]
            cursor = first["body"]["response_metadata"]["next_cursor"]
            self.assertEqual(cursor, second["request"]["body"]["cursor"])
            self.assertNotEqual(cursor, "test-encoded-cursor")


if __name__ == "__main__":
    unittest.main()
