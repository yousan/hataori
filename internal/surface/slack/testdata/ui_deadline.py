#!/usr/bin/env python3
"""One generated button, one real click, five-second ACKs. Operator use only.

--help and --clock-only never read configuration or contact Slack. All other
invocations are live: inspect source/reviews and coordinate with the operator
before running. Private recordings are not UI evidence or deadline proof.
"""

import argparse
import contextlib
from decimal import Decimal, InvalidOperation
import heapq
import io
import json
import os
import signal
import sys
import time
import uuid

import capture


class TrialFailure(Exception):
    """Only fixed reason codes, never payloads, URLs or credentials."""


def clock_sample():
    before = time.monotonic_ns()
    utc = time.time_ns()
    after = time.monotonic_ns()
    return {"monotonic_ns": (before+after)//2, "unix_ns": utc,
            "read_span_ns": after-before, "utc_accuracy_error_ns": None,
            "browser_offset_error_ns": None}


def timestamp(value):
    try:
        result = Decimal(value) if isinstance(value, str) else Decimal("NaN")
        if not result.is_finite() or result <= 0:
            raise ValueError()
        return result
    except (InvalidOperation, ValueError):
        raise TrialFailure("invalid_timestamp") from None


def envelope_id(value):
    try:
        if not isinstance(value, str):
            raise ValueError()
        uuid.UUID(value)
        return value
    except ValueError:
        raise TrialFailure("invalid_envelope_id") from None


class Trial:
    """Synchronous state machine; transport and clocks are injectable offline."""

    def __init__(self, wire, action_id, wait_click=60, now=time.monotonic,
                 stamp=clock_sample, finish_by=None):
        self.wire, self.cfg, self.action_id = wire, wire.cfg, action_id
        self.now, self.stamp = now, stamp
        self.wait_click = wait_click
        self.finish_by = finish_by if finish_by is not None else now()+89
        self.message_ts = None
        self.block_id = None
        self.click = None
        self.first = None
        self.pending = []
        self.deliveries = 0
        self.acks = 0
        self.event_envelopes = set()

    def request(self):
        return {"channel": self.cfg["SLACK_TEST_CHANNEL_ID"],
                "text": capture.PREFIX+"UI deadline; click the sole button once",
                "unfurl_links": False, "unfurl_media": False,
                "blocks": [{"type": "actions", "elements": [{"type": "button",
                    "action_id": self.action_id, "value": self.action_id,
                    "text": {"type": "plain_text", "text": "ACK after five seconds"}}]}]}

    def bind(self, body):
        msg = body.get("message", {})
        if (not body.get("ok") or body.get("channel") != self.cfg["SLACK_TEST_CHANNEL_ID"]
                or msg.get("ts") != body.get("ts")
                or msg.get("user") != self.cfg["SLACK_BOT_USER_ID"]
                or msg.get("app_id") != self.cfg["SLACK_APP_ID"]):
            raise TrialFailure("post_identity_mismatch")
        timestamp(body.get("ts"))
        blocks = msg.get("blocks", [])
        if len(blocks) != 1 or blocks[0].get("type") != "actions":
            raise TrialFailure("post_buttons_mismatch")
        elements = blocks[0].get("elements", [])
        if (len(elements) != 1 or elements[0].get("type") != "button"
                or elements[0].get("action_id") != self.action_id
                or elements[0].get("value") != self.action_id):
            raise TrialFailure("post_buttons_mismatch")
        self.message_ts = body["ts"]
        self.block_id = blocks[0].get("block_id")
        if not isinstance(self.block_id, str) or not self.block_id:
            raise TrialFailure("missing_block_id")
        self.wire.save("ui-binding", {"source": "ui-binding", "channel": body["channel"],
                       "message_ts": self.message_ts, "action_id": self.action_id,
                       "clock": self.stamp(), "click_baseline": "operator DOM click; not tool request"})

    def receive(self, envelope, received, stamp):
        kind = envelope.get("type")
        if kind == "disconnect":
            raise TrialFailure("socket_disconnect")
        if kind == "events_api":
            # Only the new bot message's event may be stored or acknowledged.
            p = envelope.get("payload", {})
            e = p.get("event", {})
            if (p.get("team_id") == self.cfg["SLACK_TEAM_ID"]
                    and e.get("type") == "message" and "subtype" not in e
                    and e.get("channel") == self.cfg["SLACK_TEST_CHANNEL_ID"]
                    and e.get("ts") == self.message_ts
                    and e.get("user") == self.cfg["SLACK_BOT_USER_ID"]
                    and e.get("app_id") == self.cfg["SLACK_APP_ID"]):
                eid = envelope_id(envelope.get("envelope_id"))
                if self.click is not None and eid == self.click[0]:
                    raise TrialFailure("reused_envelope_id")
                self.event_envelopes.add(eid)
                self.wire.save("ui-own-message", {"source": "socket-receive", "body": envelope,
                                                  "clock": stamp})
                self.wire.send_ack(eid)
            # Off-target traffic is discarded without logging its data or IDs.
            return
        if kind != "interactive" or self.message_ts is None:
            raise TrialFailure("unexpected_envelope")
        p = envelope.get("payload", {})
        msg, container = p.get("message", {}), p.get("container", {})
        if (p.get("type") != "block_actions" or p.get("team", {}).get("id") != self.cfg["SLACK_TEAM_ID"]
                or p.get("api_app_id") != self.cfg["SLACK_APP_ID"]
                or p.get("user", {}).get("id") != self.cfg["SLACK_OPERATOR_USER_ID"]
                or p.get("channel", {}).get("id") != self.cfg["SLACK_TEST_CHANNEL_ID"]
                or container.get("type") != "message"
                or container.get("channel_id") != self.cfg["SLACK_TEST_CHANNEL_ID"]
                or container.get("message_ts") != self.message_ts
                or msg.get("ts") != self.message_ts
                or msg.get("user") != self.cfg["SLACK_BOT_USER_ID"]
                or msg.get("app_id") != self.cfg["SLACK_APP_ID"]):
            raise TrialFailure("interaction_outside_binding")
        actions = p.get("actions", [])
        if (len(actions) != 1 or actions[0].get("type") != "button"
                or actions[0].get("action_id") != self.action_id
                or actions[0].get("block_id") != self.block_id
                or actions[0].get("value") != self.action_id):
            raise TrialFailure("unexpected_action")
        eid, action_ts = envelope_id(envelope.get("envelope_id")), actions[0].get("action_ts")
        if eid in self.event_envelopes:
            raise TrialFailure("reused_envelope_id")
        if timestamp(action_ts) < timestamp(self.message_ts):
            raise TrialFailure("preexisting_click")
        click = (eid, action_ts)
        if self.click is not None and self.click != click:
            raise TrialFailure("extra_or_ambiguous_click")
        if self.first is None:
            self.first, self.click = received, click
        self.deliveries += 1
        if self.deliveries > 8:
            raise TrialFailure("too_many_deliveries")
        self.wire.save("ui-delivery", {"source": "socket-receive", "body": envelope,
                       "delivery": self.deliveries, "clock": stamp,
                       "received_monotonic_seconds": received,
                       "since_first_seconds": received-self.first, "ack_policy": "late"})
        heapq.heappush(self.pending, (received+5, self.deliveries, eid))

    def run(self):
        status, body = self.wire.api("ui-post", "chat.postMessage", **self.request())
        if status != 200:
            raise TrialFailure("post_failed")
        self.bind(body)
        ready = self.now()
        self.wire.save("ui-ready", {"source": "ui-ready", "clock": self.stamp(),
                                   "wait_click_seconds": self.wait_click, "observe_seconds": 12})
        print("READY: observe before clicking the sole generated button once", flush=True)
        while True:
            now = self.now()
            if now >= self.finish_by:
                raise TrialFailure("hard_timeout")
            if self.first is None and now >= ready+self.wait_click:
                raise TrialFailure("click_timeout")
            if self.first is not None and now >= self.first+12:
                if self.pending:
                    raise TrialFailure("ack_outside_observation_window")
                break
            for_due = []
            while self.pending and self.pending[0][0] <= now:
                for_due.append(heapq.heappop(self.pending))
            for due, delivery, eid in for_due:
                send_start = self.now()
                if send_start-due > 0.25:
                    raise TrialFailure("ack_schedule_late")
                before_send = self.stamp()
                self.wire.send_ack(eid)
                send_end = self.now()
                self.acks += 1
                self.wire.save("ui-ack", {"source": "socket-send", "envelope_id": eid,
                               "delivery": delivery, "clock": self.stamp(),
                               "send_start_clock": before_send,
                               "send_started_monotonic_seconds": send_start,
                               "send_finished_monotonic_seconds": send_end,
                               "since_first_seconds": send_end-self.first,
                               "schedule_lateness_upper_seconds": send_end-due})
                if send_end-due > 0.25:
                    raise TrialFailure("ack_schedule_late")
            deadline = min(self.finish_by, ready+self.wait_click if self.first is None else self.first+12)
            if self.pending:
                deadline = min(deadline, self.pending[0][0])
            envelope = self.wire.recv(max(0.001, min(0.05, deadline-self.now())))
            if envelope is not None:
                received = self.now()
                if received >= self.finish_by:
                    raise TrialFailure("hard_timeout")
                if self.first is None and received >= ready+self.wait_click:
                    raise TrialFailure("click_timeout")
                if self.first is not None and received >= self.first+12:
                    raise TrialFailure("delivery_after_window")
                self.receive(envelope, received, self.stamp())
        self.wire.save("ui-complete", {"source": "ui-complete", "deliveries": self.deliveries,
                       "acks": self.acks, "clock": self.stamp(),
                       "ui_evidence": "operator supplied separately; no deadline conclusion"})


class Wire(capture.Recorder):
    """Reuse credential-file checks/save redaction; no receiver thread or retries."""

    def __init__(self, cfg, out):
        cfg = {k: v for k, v in cfg.items() if not k.endswith("_FILE")
               or k in {"SLACK_BOT_TOKEN_FILE", "SLACK_APP_TOKEN_FILE"}}
        super().__init__(cfg, out)
        self.posted = False

    def api(self, label, method, **body):
        if method not in {"auth.test", "apps.connections.open", "chat.postMessage"}:
            raise TrialFailure("api_outside_trial")
        if method == "chat.postMessage":
            if self.posted or body.get("channel") != self.channel or "thread_ts" in body:
                raise TrialFailure("second_or_off_scope_post")
            self.posted = True  # A lost HTTP response must never cause a repeat.
        # Base save() masks credentials. Suppress its unmasked HTTP diagnostics
        # too; this synchronous helper emits only fixed status/reason messages.
        with contextlib.redirect_stdout(io.StringIO()):
            return super().api(label, method, **body)

    def connect(self):
        if capture.websocket is None:
            raise TrialFailure("missing_websocket_dependency")
        _, auth = self.api("ui-auth", "auth.test")
        if (not auth.get("ok") or auth.get("team_id") != self.cfg["SLACK_TEAM_ID"]
                or auth.get("user_id") != self.cfg["SLACK_BOT_USER_ID"]):
            raise TrialFailure("auth_identity_mismatch")
        _, response = self.api("ui-open-socket", "apps.connections.open")
        if not response.get("ok"):
            raise TrialFailure("socket_open_failed")
        target = capture.urllib.parse.urlsplit(response["url"])
        if target.scheme != "wss" or not (target.hostname or "").endswith(".slack.com"):
            raise TrialFailure("unexpected_socket_host")
        self.ws = capture.websocket.create_connection(response["url"], timeout=1)
        hello = self.recv(1)
        if (not hello or hello.get("type") != "hello"
                or hello.get("connection_info", {}).get("app_id") != self.cfg["SLACK_APP_ID"]):
            raise TrialFailure("missing_or_wrong_hello")
        self.save("ui-hello", {"source": "socket-receive", "body": hello, "clock": clock_sample()})

    def recv(self, timeout):
        self.ws.settimeout(timeout)
        try:
            value = self.ws.recv()
        except capture.websocket.WebSocketTimeoutException:
            return None
        if not value:
            raise TrialFailure("socket_closed")
        envelope = json.loads(value)
        if not isinstance(envelope, dict):
            raise TrialFailure("invalid_envelope")
        return envelope

    def send_ack(self, eid):
        self.ws.settimeout(0.25)
        self.ws.send(json.dumps({"envelope_id": eid}))

    def close(self):
        # shutdown closes only this socket, without awaiting a peer handshake.
        if self.ws:
            self.ws.shutdown()


def arguments(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--clock-only", action="store_true")
    parser.add_argument("--env-file")
    parser.add_argument("--out")
    parser.add_argument("--one-button", action="store_true")
    parser.add_argument("--one-click", action="store_true")
    parser.add_argument("--wait-click", type=float, default=60)
    parser.add_argument("--observe", type=float, choices=[12], default=12)
    parser.add_argument("--ack-delay", type=float, choices=[5], default=5)
    parser.add_argument("--hard-timeout", type=float, choices=[90], default=90)
    args = parser.parse_args(argv)
    if not args.clock_only and (not args.env_file or not args.out or not args.one_button or not args.one_click):
        parser.error("live mode requires --env-file, --out, --one-button and --one-click")
    if not 0 < args.wait_click <= 60:
        parser.error("--wait-click must be in (0,60]")
    return args


def main(argv=None):
    args = arguments(argv)
    if args.clock_only:
        print(json.dumps(clock_sample()))
        return 0
    os.umask(0o077)
    if not hasattr(signal, "setitimer"):
        print("Unsupported platform: bounded signal shutdown required", file=sys.stderr)
        return 1
    wire = None
    start = time.monotonic()
    def abort(signum, frame):
        raise TrialFailure("stopped_or_hard_timeout")
    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGALRM):
        signal.signal(sig, abort)
    # Reserve one second of the 90-second total for final local socket shutdown.
    signal.setitimer(signal.ITIMER_REAL, args.hard_timeout-1)
    code, reason = 1, "incomplete"
    try:
        wire = Wire(capture.config(args.env_file), args.out)
        wire.connect()
        trial = Trial(wire, "ui_deadline_"+uuid.uuid4().hex, args.wait_click,
                      finish_by=start+args.hard_timeout-1)
        trial.run()
        code, reason = 0, "wire_window_complete_ui_pending"
    except Exception as error:
        reason = str(error) if isinstance(error, TrialFailure) else type(error).__name__
        print("Trial stopped: "+reason, file=sys.stderr)
    finally:
        # Do not let a stuck shutdown or disk write extend this process's bound.
        signal.signal(signal.SIGALRM, lambda *_: os._exit(124))
        signal.setitimer(signal.ITIMER_REAL, max(0.001, min(1, start+90-time.monotonic())))
        if wire:
            try:
                wire.close()
                wire.save("ui-end", {"source": "ui-end", "result": reason, "exit_code": code,
                                     "clock": clock_sample()})
            except Exception as error:
                code = 1
                print("Shutdown failed: "+type(error).__name__, file=sys.stderr)
        signal.setitimer(signal.ITIMER_REAL, 0)
    return code


if __name__ == "__main__":
    sys.exit(main())
