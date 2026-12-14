# Slack identity, early ACK and reconnect acceptance

This prepares the verification of
[#1272](https://github.com/yousan/hataori/issues/1272) (part of
[#342](https://github.com/yousan/hataori/issues/342) and
[#337](https://github.com/yousan/hataori/issues/337)), via
[#2483](https://github.com/yousan/hataori/issues/2483). It records what must be
observed before an authenticated Socket Mode driver can satisfy #1272. **No
check below was executed as acceptance. Every acceptance observation is NOT
RUN.** A merged procedure neither enables the Slack driver nor proves #1272.

## Baseline and gates

Sources were inspected at merged main
`215269334d8a4ceddb08d47ab16748641340004b`. Recheck every reference, selector,
owner and dependency against the revision a future run tests.

| Reference | What it establishes at this baseline |
| --- | --- |
| [Overview 5.2](../design/overview.md#52-chat-front-end-and-surface-driver) | The driver drops its own posts and delivers inbound work to the front end; no allow list in the front end. |
| [Overview 8, Slack](../design/overview.md#after-phase-1) | `slack-go/slack` v0.36.0 and its `socketmode` package are the designed client; the library was not run. Captured ACK retries and the **(unverified)** interactive deadline. |
| [Appendix D, surface driver](../design/overview.md#surface-driver) | `Reconnected.Connected` after connecting and after each reconnect; `Disconnected` before reconnecting (#598). |
| [Appendix E, Slack](../design/overview.md#slack) | Each envelope, button presses included, acknowledged within 3 seconds while work continues; the Socket Mode deadline is **(unverified)**. |
| [#342 Scope and criteria](https://github.com/yousan/hataori/issues/342) | `auth.test` at start refuses another workspace or bot; ACK on read, before the sink; a resent envelope whose event was delivered is not delivered twice; no token is logged. |
| [`config.go`](../../internal/surface/slack/config.go), [tests](../../internal/surface/slack/config_test.go) | Offline settings decoding only. Its comment says decoding "neither loads tokens nor verifies the configured service identity". |
| [`ack_dispatch.go`](../../internal/surface/slack/ack_dispatch.go), [tests](../../internal/surface/slack/ack_dispatch_test.go) | An injected ACK function finishes before a normalized callback is admitted. "No ACK deadline, connection management, event deduplication or retry is implemented here." |
| [`dispatch_queue.go`](../../internal/surface/slack/dispatch_queue.go), [tests](../../internal/surface/slack/dispatch_queue_test.go) | Per-conversation order; a blocked callback holds no lock; one queue across reconnects. |
| [`event_receipts.go`](../../internal/surface/slack/event_receipts.go), [tests](../../internal/surface/slack/event_receipts_test.go) | Once-only delivery per caller-supplied workspace and event identity for **one driver lifetime**; kept across connection generations; not persisted across restart. |
| [Capture ledger](../../internal/surface/slack/testdata/README.md), [captures](../../internal/surface/slack/testdata/captures/) | Six scrubbed runs (2026-11-28, 2026-12-02) by the Python recorder, not by `slack-go/slack`. Placeholder IDs and time bases are per run. |
| [`captures_test.go`](../../internal/surface/slack/captures_test.go) | Leak guard for committed captures and the Python recorder's offline tests. |
| [`cmd/hataori/main.go`](../../cmd/hataori/main.go), [`go.mod`](../../go.mod) | No Slack driver is registered and `slack-go/slack` is not a dependency. |

Writing this document needs no open prerequisite. **Execution** needs #1272's
implementation, which depends on [#341](https://github.com/yousan/hataori/issues/341)
(open) and [#1263](https://github.com/yousan/hataori/issues/1263) (closed).
The captures merged in PR #1128 do not close #341, and neither that PR nor this
document clears #1272's prerequisites. #341's recorded open questions stay with
the maintainer and operator: another app's ordinary bot post, acceptance of the
private-channel/existing-workspace adaptation, the Go SDK and
`UploadFileContext`, rate limits, and the historical-exposure decision in the
ledger's privacy correction. Nothing here authorizes a new capture, a live
connection, a real account, credentials or spending.

Related, not duplicated: [#2404](https://github.com/yousan/hataori/issues/2404)
prepares the local restart/catch-up/ACK matrix of #1277, and
[the real-service procedure](slack-restart-ack-acceptance.md) (#2381) covers
#1304's live interactive ACK. Process restart is theirs; this document stays
within one driver lifetime.

## Rules for every case

- Replay committed capture bodies byte for byte. The only permitted change is
  the local server serving its own WebSocket address where the captured
  `apps.connections.open` response holds `REDACTED-SOCKET-URL`; record that
  substitution with the case. Do not edit an ID, add a field or write a Slack
  response or envelope from documentation or memory.
- A case whose input has no capture is **MISSING** and stays NOT RUN. Vary only
  the test's own settings, never the captured payload.
- Use IDs from one run only. Per-run placeholder mappings mean that two runs'
  different IDs are not evidence of different workspaces or bots.
- The local server listens on loopback or in-process only; tests need no network.
  Every goroutine, listener and blocked sink is released and joined within the
  case's bound. A case past its bound fails; it is not retried.
- Token-shaped values never enter `testdata/`: `TestCapturesAreScrubbed` and
  `TestLeakShapes` reject them. A token marker is generated at test run time in
  a temporary configuration directory and removed with it.

## 1. Identity, refusal and token-free diagnostics

The successful identity evidence is the captured `auth.test` response
(`ok: true` with `team_id`, `user_id` and `bot_id`), the captured
`apps.connections.open` response and the captured `hello` envelope
(`num_connections`, `connection_info.app_id`). Each run has them:
`ack-2026-11-28/00002-auth.json`, `00004-open-socket.json`,
`00005-envelope.json`, and the same three records in `bot-`, `formats-`,
`person-` and `webhooks-2026-11-28`; `ui-deadline-2026-12-02` has
`00002-ui-auth.json`, `00003-ui-open-socket.json` and `00004-ui-hello.json`.

#342 names the settings `team_id` and `bot_id`. The capture recorder compares
`team_id` and `user_id` ([`capture.py`](../../internal/surface/slack/testdata/capture.py)
`Recorder`); that is the recorder's guard, not the driver's. The driver's PR
states which response fields it binds; if it binds more than `team_id` and
`bot_id` (for example `user_id` or the `hello` app ID), add one refusal row per
field, built the same way.

| Case | Source | Evidence | Pass observation (all must hold; otherwise FAIL) |
| --- | --- | --- | --- |
| I1 authenticated connection | #342 Config; #1272 AC1 | Captured: the three records above, one run | Settings name that run's `team_id` and `bot_id`. The driver requests `auth.test` before `apps.connections.open`, opens the socket, receives `hello` and calls `Connected` exactly once. No sink call precedes `Connected`. |
| I2 wrong workspace | #342 Config; #1272 AC1 | Captured success response unchanged; only the settings' `team_id` differs, using a placeholder absent from that run | Start fails before `apps.connections.open` is requested; no `Connected`, no sink call; exactly one error line naming `team_id`. |
| I3 wrong bot | #342 Config; #1272 AC1 | As I2, with the settings' `bot_id` differing | As I2, naming `bot_id`. |
| I4 service refuses `auth.test` (`ok: false`) | #342 Config | **MISSING**: no failed `auth.test` was captured. Collecting one is #341's, under its authorization | NOT RUN until a capture exists. Do not write an `invalid_auth` body. |
| I5 token-free diagnostics | #342 Config; #1272 AC1 | Run-time markers in the two token files, each starting with that token's real prefix | For I1–I3, the existing config refusals and a token file that is missing or unreadable, no log line, returned error, sink call or panic text contains either marker or its prefix. The marker reaches the local server only in the request's authorization header. |

Existing focused checks, which are **not** integration evidence: missing,
unknown and duplicate keys and their naming (`TestDecodeSettingsRequiredFields`,
`TestDecodeSettingsUnknownAndDuplicateFields`), absolute or escaping token
names (`TestDecodeSettingsHostileTokenNames`) and errors that echo no value
(`TestDecodeSettingsErrorsDoNotEchoValues`). Reading token files, calling
`auth.test` and comparing identity are **NOT IMPLEMENTED**.

## 2. ACK within one second while the sink is blocked

Three different claims; a result for one is not a result for another.

| Layer | What it shows | Status at baseline |
| --- | --- | --- |
| A1 helper ordering | An injected ACK function returns before a normalized callback is admitted; a blocked callback does not delay another ACK. Virtual time, no wire. | Existing: `TestACKFinishesBeforeDispatchAdmission`, `TestBlockedDispatchDoesNotBlockAnotherACK`, `TestACKDispatchFailureAndCancellation`, `TestACKDispatchCancellationWhileAdmissionWaits`, `TestACKDispatchCancellationDecisionHoldsQueueLock`, `TestACKDispatchRejectsInvalidInputBeforeACK`. |
| A2 wire ACK completion | The driver writes an ACK frame carrying the envelope's `envelope_id` to a local Socket Mode server within one second, before that envelope's sink call, while the sink is blocked. #1272's one-second internal target. | **NOT IMPLEMENTED**: no driver, local server or replay harness. Specified below. |
| A3 real-service deadline | Whether Slack enforces three seconds for interactive Socket Mode envelopes, and what a person sees. | **(unverified)** per Appendix E. Not measured here; see [the real-service procedure](slack-restart-ack-acceptance.md). |

The captures support prompt ACKs and nothing more. In `ack-2026-11-28`, whose
events are the driver's own posts, event
`Ev0000000006` acknowledged after five seconds came again with new envelope IDs
and `retry_attempt` 1 and 2 (`00007`, `00008`, `00011`); unacknowledged
`Ev0000000007` likewise (`00014`–`00016`). The delayed button in
`person-2026-11-28` came again with the same `envelope_id`
(`00037-envelope.json`, `00051-envelope.json`).

**A2 procedure.** Two cases, one per run, because the rule above allows one
run's identity per server. Each case serves its own run's I1 records (that
run's `auth.test`, `apps.connections.open` and `hello`), then sends that run's
captured frames below in capture order, each frame being the record's `body`:

- **A2a**, `ack-2026-11-28` (ACK timing only): events `00007`, `00008`, `00011`,
  `00014`, `00015`, `00016`. These are the driver's own posts: `user` and
  `bot_id` equal that run's `00002-auth.json` `user_id` and `bot_id`, and
  overview §5.2 has the driver drop its own posts. Expected sink calls: **zero**.
  A sink call for any of them is a FAIL.
- **A2b**, `person-2026-11-28` (ACK timing with a blocked sink): events `00009`
  (`Ev0000000020`) and `00012` (`Ev0000000014`), authored by `U0000000023`, not
  by that run's `user_id` `U0000000024`; then presses `00031`, `00034`, `00037`,
  `00051`. Expected sink calls: one each for `00009` and `00012`. A sink call for
  a press is unspecified (see section 3) and is neither required nor a FAIL.

The fake sink blocks every call for 10 seconds from its start, measured by the
test, then returns; teardown releases it earlier only on failure. In A2a no call
is expected, so the blocked sink is exercised only by A2b: the first sink call
(`00009`) starts, and the frames after it are sent while it is blocked. One
monotonic clock in the test process records, per frame:

- `t_send`: the server finished writing the frame;
- `t_ack_done`: on the driver's side, its write of the ACK frame for that
  `envelope_id` returned successfully, observed through a test-owned wrapper of
  the driver's socket connection (a missing seam, below);
- `t_ack`: the server read an ACK frame whose `envelope_id` equals the frame's;
- `t_sink`: the sink call for the frame started, if any.

The two ACK times answer different questions. Ordering is a driver-side fact:
the server may read an ACK after the driver has already called the sink, so
comparing `t_sink` with `t_ack` would fail correct implementations at random.
The deadline is a wire fact, measured where the ACK is received. Measuring from
`t_send` is stricter than from the driver's read; if the driver exposes its
read time, record it too. The check reads only the ACK's `envelope_id`; it
asserts no other ACK field.

PASS when, for every frame sent: an ACK with its `envelope_id` arrives;
`t_ack - t_send <= 1 s`; any `t_sink` is later than that frame's `t_ack_done`;
every ACK for a frame sent while a sink call was blocked arrives before that
call returns; and the sink-call counts above hold (A2b: `00009` reaches the
sink, otherwise the blocked-sink premise was never exercised). FAIL on a missing
ACK, a late ACK, an ACK naming an envelope ID that was not sent, a sink call
that starts before its ACK write returned, or a sink call for an A2a frame.
Without the driver-side seam the ordering clause is NOT RUN, not inferred from
`t_ack`. Bound: 30 seconds per case, then close the server, cancel `Run` and
join it.

**Negative controls** (#1272 AC3). Each is a temporary local change to the
implementation, reverted afterward and noted in the PR, never committed:
(a) acknowledge after the sink call returns: A2b must fail on lateness or order;
(b) remove the identity comparison: I2 and I3 must fail. A check that still
passes with either change proves nothing.

## 3. Connection drop and reconnect

No `disconnect` envelope was captured ([ledger](../../internal/surface/slack/testdata/README.md),
"Still missing"), so the drop is a transport close by the local server, not a
Slack message. Reconnecting serves the same captured `apps.connections.open`
record and `hello` again; reuse is not invention.

Three identities, each with its own observation:

| Case | Identity | Evidence | Pass observation (else FAIL) |
| --- | --- | --- | --- |
| C1 Connected once per connection | Connection: one `hello` per socket | I1's records, served for each connection | Over one initial connection and two drops, `Connected` is called exactly three times, once after each `hello`, never before it. A `Disconnected` sink sees exactly one call per drop, before the following `Connected`. |
| C2 envelope identity | `envelope_id` names a frame, not an event | `person-2026-11-28` `00063` and `00064` carry the same `envelope_id` and `retry_attempt` 1, 3.48 s apart; `00037` and `00051` repeat a press's `envelope_id` | Every received frame is acknowledged, including a repeated `envelope_id`, before and after a reconnect. ACK is never suppressed as a duplicate. This is a hataori decision (#342 "Acknowledge first"), not a Slack guarantee. |
| C3 event receipts | Workspace plus `event_id` | `person-2026-11-28` only, served with that run's I1 records: `00054` / `00056` / `00059` (`Ev0000000019`) and `00061` / `00063` / `00064` / `00065` (`Ev0000000013`), all authored by `U0000000023`, not by that run's `user_id` | Send the first copy, let its sink call complete, drop, reconnect, send the retries. Each retry is acknowledged and the sink is called once per `event_id` in total. In the in-flight variant, a retry arrives while the first call is blocked: still one call. |
| C3b own-post retries | The driver's own posts are dropped, not delivered | `ack-2026-11-28` `00007` / `00008` / `00011` and `00014` / `00015` / `00016`, served with that run's I1 records; `user` and `bot_id` equal that run's `00002-auth.json` | ACK-only: every frame is acknowledged, before and after a reconnect, and the sink is called **zero** times. A sink call is a FAIL. It is not a delivery-once case. |
| C4 restart durability | Receipts across a process restart | Out of scope: the ledger is in memory for one driver lifetime | Not tested here. A C3 pass says nothing about restart; that is #2404 / #1277 and #1304. |

Distinct presses stay distinct: `person-2026-11-28` `00031` and `00034` have
different `action_ts` and must both reach the sink. Interactive envelopes have
no `event_id`; which field the driver uses as a press's receipt identity is
#1272's (and #345's) to record in its PR. Until it is, a press-deduplication
row is **NOT IMPLEMENTED**, and no identity is assumed here.

Existing focused checks at the normalized level, not wire evidence:
`TestEventReceiptsRetryDuringCallbackAndReconnect`,
`TestEventReceiptsDuplicateThenAbandonKeepsOwnership`,
`TestEventReceiptsWorkspaceSeparationAndDistinctPresses`,
`TestEventReceiptsAtomicAdmission`, `TestEventReceiptsBeginAbandonRace`,
`TestEventReceiptsCompletionRetryRace` and
`TestDispatchQueueOrderingAndIndependentProgress`.

## 4. Seams: present and missing

Present, run with `go test ./internal/surface/slack/`:

| Selector | Covers | Does not cover |
| --- | --- | --- |
| `TestDecodeSettings*` (`config_test.go`) | Settings keys and token file names, offline | Token loading, `auth.test`, identity |
| `TestACK*`, `TestBlockedDispatchDoesNotBlockAnotherACK` (`ack_dispatch_test.go`) | ACK-before-admission order with injected functions | Wire ACK, timing, connection |
| `TestDispatchQueue*` (`dispatch_queue_test.go`) | Order, capacity, shutdown | Envelopes |
| `TestEventReceipts*` (`event_receipts_test.go`) | Once-only delivery per normalized identity across connection generations | Decoding, restart |
| `TestCapturesAreScrubbed`, `TestLeakShapes` (`captures_test.go`) | No token, real ID, URL or address in captures | Driver behavior |
| `TestCaptureTools` (`captures_test.go`) | The Python recorder's offline tests in `testdata/`, including `CaptureTests.test_delayed_interaction_redelivery` and `CaptureTests.test_event_boundary` | The Go driver |

Missing, each **NOT IMPLEMENTED** at the baseline:

1. The `slack-go/slack` dependency and its `socketmode` client.
2. Token file reading inside the configuration directory, the `auth.test` call
   and the identity comparison.
3. A driver `Run` that connects, acknowledges, reconnects and calls
   `Connected` / `Disconnected`, and its registration in `cmd/hataori/main.go`
   (#1272 allows registration only with explicit unsupported operations).
4. A local Socket Mode server for tests that serves captured HTTP responses and
   frames and records ACK frames with times. The Discord driver's fake gateway
   in `internal/surface/discord/driver_test.go` (`TestRunTellsSinkWhenConnected`,
   `TestReconnectKeepsOrder`) is a pattern, not a shared helper.
   The same harness must let a test wrap the driver's side of the socket to
   time each ACK write's return (`t_ack_done`).
5. A Go loader that reads capture records in sequence for replay.
6. Envelope decoding into normalized identity and conversation (#1273 is open).
7. A recorded receipt identity for interactive presses.

## 5. Evidence record

Copy this table for each run of the future integration. Results are PASS, FAIL
or NOT RUN; a missing input stays NOT RUN with its reason. Evidence is a
relative path, a test name with its output, or a PR comment link, never a
private path or a raw payload.

Tested revision: — (blank until a run)

| Row | Requirement | Source | Binary observation | Evidence field | Baseline status | Result |
| --- | --- | --- | --- | --- | --- | --- |
| I1 | Authenticated connection | #342 Config; #1272 AC1 | `auth.test` before `apps.connections.open`; one `Connected` after `hello` | — | NOT IMPLEMENTED | NOT RUN |
| I2 | Wrong workspace refused | #342 Config; #1272 AC1 | No socket, no `Connected`; one line naming `team_id` | — | NOT IMPLEMENTED | NOT RUN |
| I3 | Wrong bot refused | #342 Config; #1272 AC1 | No socket, no `Connected`; one line naming `bot_id` | — | NOT IMPLEMENTED | NOT RUN |
| I4 | Service refusal of `auth.test` | #342 Config | Start refused without a token in output | — | MISSING capture | NOT RUN |
| I5 | No token in diagnostics | #342 Config; #1272 AC1 | No marker or prefix in any line, error or panic text | — | NOT IMPLEMENTED | NOT RUN |
| A1 | ACK before admission (helper) | #1582; `ack_dispatch.go` | Listed selectors pass at the tested revision | — | Existing focused check | NOT RUN |
| A2a | Wire ACK within 1 s, own posts (`ack-2026-11-28`) | #1272 AC2; #342 criteria | Every frame's ACK read by the server within 1 s of `t_send`; zero sink calls | — | NOT IMPLEMENTED | NOT RUN |
| A2b | Wire ACK within 1 s, sink blocked 10 s (`person-2026-11-28`) | #1272 AC2; #342 criteria | Every frame's ACK read by the server within 1 s of `t_send`; `00009` and `00012` reach the sink, each call starting after the driver's ACK write returned (`t_ack_done`) | — | NOT IMPLEMENTED | NOT RUN |
| A3 | Real-service interactive deadline | Appendix E Slack | Not observed here | Link to #1304 record | (unverified) | NOT RUN |
| N1 | Negative control: late ACK | #1272 AC3 | A2b fails with ACK after the sink | — | NOT IMPLEMENTED | NOT RUN |
| N2 | Negative control: no identity guard | #1272 AC3 | I2 and I3 fail without the comparison | — | NOT IMPLEMENTED | NOT RUN |
| C1 | `Connected` once per connection | #1272 AC2; Appendix D | Three connections, three calls, each after `hello` | — | NOT IMPLEMENTED | NOT RUN |
| C2 | Every frame acknowledged, repeated `envelope_id` included | #342 Acknowledge first | No suppressed ACK across a reconnect | — | NOT IMPLEMENTED | NOT RUN |
| C3 | Delivered `event_id` delivered once (`person-2026-11-28`) | #1272 AC2; #342 criteria | One sink call per `event_id`, retries acknowledged | — | NOT IMPLEMENTED | NOT RUN |
| C3b | Own-post retries acknowledged, not delivered (`ack-2026-11-28`) | #1272 AC2; overview §5.2 | Every frame acknowledged; zero sink calls | — | NOT IMPLEMENTED | NOT RUN |
| C4 | Restart durability | #1277; #1304 | Not observed here | Link to #2404 / #1304 records | Out of scope | NOT RUN |

A passing record still leaves #1272's independent review, authority/privacy and
provider reviews, protocol-version/golden rules where they apply, the merge
gate and ready-head and actual-main CI. It does not close #341, #342 or #1272.
