# Terminal write-error browser acceptance

Preparation for [#2454](https://github.com/yousan/hataori/issues/2454), part of
[#1258](https://github.com/yousan/hataori/issues/1258). **Every execution result
below is NOT RUN.** This document supplies a procedure, not browser evidence,
runtime integration or completion of the parent issue. No UI build, test,
capture, configuration or shared design change is part of this deliverable.

## Inspected revision and ownership

Merged source was inspected at **`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`**.
Relative file links and existing test names below refer to that revision.
Recheck them and record the actual tested revision before execution.

| Layer | Source and existing coverage | Limit of the evidence |
| --- | --- | --- |
| Requirements | [Overview §7.2](../design/overview.md#72-dashboard), [Appendix E dashboard typing](../design/overview.md#dashboard-giving-a-thread-input-from-its-tab), [parent #1258](https://github.com/yousan/hataori/issues/1258) | Original owner decisions and parent criteria remain unchanged. |
| Server | [attach.go](../../internal/dashboard/attach.go), `TerminalInput.Input`, `Server.attach` | A non-nil `term.Input` error sends `{"error":"the keys could not be written to the terminal"}` without retrying the batch or necessarily ending the attachment. The error does not establish whether a prefix was written. |
| Attachment client | [attach.ts](../../web/src/attach.ts), `Attachment.start`, `send`, `end`, `stop` | The error frame sets `AttachState.error` without changing phase from `on`; `end` clears that error. Neither receiving the frame nor storing it proves visible display. |
| Merged retention (#1775) | [terminal-write-notice.ts](../../web/src/terminal-write-notice.ts), [terminal-write-notice.test.ts](../../web/test/terminal-write-notice.test.ts) | Pure reducer coverage: exact opaque text, retention through error-free/ended snapshots, dismissal, other thread/new generation, stale snapshots/dismissals and mismatched snapshot thread. These are normalized presentation inputs, not captured server messages or browser tests. |
| Unmerged presentation (#2075 / PR #2093) | [Component](https://github.com/yousan/hataori/blob/3e51ae7211207a1a462e8a76a00da264ac278875/web/src/TerminalWriteNotice.tsx), [render test](https://github.com/yousan/hataori/blob/3e51ae7211207a1a462e8a76a00da264ac278875/web/test/terminal-write-notice-render.test.ts), [render fixture](https://github.com/yousan/hataori/blob/3e51ae7211207a1a462e8a76a00da264ac278875/web/test/terminal-write-notice-render.fixture.tsx), [catalog](https://github.com/yousan/hataori/blob/3e51ae7211207a1a462e8a76a00da264ac278875/web/src/catalog.ts), [CSS](https://github.com/yousan/hataori/blob/3e51ae7211207a1a462e8a76a00da264ac278875/web/src/terminalWriteNotice.css) | Inspected separately at PR head `3e51ae7211207a1a462e8a76a00da264ac278875`, still OPEN when inspected. Test name: `terminal write notice renders retained failures and only dismisses them`. Rendered markup/callback checks are not a browser attachment or layout test. No execution of that test is claimed here. |
| Missing integration | [App.tsx](../../web/src/App.tsx), [ThreadPane.tsx](../../web/src/ThreadPane.tsx) | Neither consumes the retained notice at the inspected main revision. App guards attachment callbacks by object identity; the web switch renders phase/end status, not this error. Loopback has no Type switch. Browser notice wiring and regressions remain with #1258 after its retained dependencies. |

[PR #1428](https://github.com/yousan/hataori/pull/1428) remains open and owns
ThreadPane/App integration hunks; [PR #2093](https://github.com/yousan/hataori/pull/2093)
owns presentation. This document does not stack on, edit or assume either PR
merged. The parent's lifecycle dependency (#968 / PR #1108), integration
order, authority/provider reviews, merge and actual-main gates are unchanged.
Preparing this document has no open prerequisite; executing it against a
feature-complete revision is separate parent work.

## Existing disposable harness and missing additions

Use the real committed dashboard page served by a temporary daemon with the
fake chat surface and terminal-capable fake agent. Use only fixture roots,
repositories, certificates, sign-in sessions and browser profiles created by
the tests. No real provider, chat account, production instance or host terminal
is needed. Retain only sanitized fixture evidence; exclude session tokens,
passkey material, private paths and authentication frames.

| Facility | Existing source / selector | Use and missing work |
| --- | --- | --- |
| Headless Chrome/CDP | [dashboard_page_test.go](../../cmd/hataori/dashboard_page_test.go): `newBrowser`, `chromePath`, `browser.call`, `eval`, `until` | Drives the committed page against the daemon. Chrome absence skips locally and fails in CI; a skip is NOT RUN for acceptance. `HATAORI_TEST_CHROME` can select an installed browser. |
| Loopback fixture | [dashboard_attach_test.go](../../cmd/hataori/dashboard_attach_test.go): `attachRoot`, `threadOf`; [dashboard_attach_page_test.go](../../cmd/hataori/dashboard_attach_page_test.go): `TestDashboardTerminalTakesKeys` | `attachRoot(t, "1h", "1h")`, fake surface connected, order `screen ready-for-keys` in a disposable repository, wait for terminal. Sign in with fixture `signinLink`, open with `openThreadTerminal`, use `focusTerminal`. A first harmless key starts attachment automatically. |
| Web fixture | [dashboard_passkeys_test.go](../../cmd/hataori/dashboard_passkeys_test.go): `newPasskeyDash`; [dashboard_attach_page_test.go](../../cmd/hataori/dashboard_attach_page_test.go): `TestDashboardTerminalOnTheWebHasASwitch` | Reuse its fake terminal adapter, fixture TLS/SPKI and host mapping, virtual WebAuthn authenticator, passkey registration and `signinLink(..., "--web")`. Turn on `.pane.active .attach [role=switch]` and wait for `data-attach="on"`. No real passkey or certificate is needed. |
| Existing lifecycle/control checks | [dashboard_attach_page_test.go](../../cmd/hataori/dashboard_attach_page_test.go): `TestDashboardTerminalAttachesAgainAfterIdle`, `TestDashboardTerminalOfAPersonWhoMayNotAct`; [dashboard_attach_test.go](../../cmd/hataori/dashboard_attach_test.go): `TestDashboardAttachTypesIntoTheSession`, `TestDashboardAttachEndsWhenIdle`, `TestDashboardAttachOnTheWebNeedsTheCheck` | Existing normal input, idle, authorization and switch coverage; none asserts this write-error notice. |
| Sent frames | [dashboard_operate_page_test.go](../../cmd/hataori/dashboard_operate_page_test.go): `browser.sentFrames`; [dashboard_attach_page_test.go](../../cmd/hataori/dashboard_attach_page_test.go): `browser.keysSent` | Enable `Network` before navigation. These helpers aggregate frames/keys and do not preserve socket identity or individual batch counts; extend observation in the future parent test, not here. |
| Error injection, identity and input counts | Proposed additions to the same browser harness; **missing on inspected main** | A pre-navigation WebSocket wrapper, per-socket/request-ID trace, a second fake thread and a fixture input-call/byte recorder are needed for the cases below. No helper or runnable test with these names is claimed to exist. |

There is no existing `TestReviewTerminalWriteErrorIsVisible` at the inspected
revision: #1258 records that historical local reproduction, not a committed
selector. A future regression selector must be recorded after its test exists;
do not use a zero-test `go test -run` result as evidence. This documentation
change runs no acceptance tests and builds no UI. When the parent adds tests,
use its exact selectors, `GOMAXPROCS=4` and only touched packages locally;
tmux tests stay in CI. Keep Linux/macOS evidence separate under the existing
[testing and merge gates](../testing.md#the-merge-gate).

## Fixture inputs and observation protocol

Run each case separately for **L** (HTTP loopback) and **W** (HTTPS web), in
both `en` and `ja` (`?lang=en` / `?lang=ja` on the fixture navigation). Use wide
layout (the existing test uses 1400×900) and a terminal thread owned by the
signed-in fixture person. Wait for readiness before starting the measured
interval. No unrelated chat input, automatic test typing or terminal queries
may contaminate counts.

For C2's real-idle repeat, create a fresh fixture with `host_input_idle: 1s`
before starting its daemon (`attachRoot(t, "1h", "1s")` on loopback; use the
same fixture-only config key on web). Other cases keep the long idle period.
Confirm E was delivered while still attached before waiting for real idle;
expiry before injection does not exercise the required sequence.
The existing web test waits for the English text `Passkey added`: for the
Japanese run use the tested catalog's Japanese success text or an equivalent
locale-independent registration-success observation, not that English wait.

Record these inputs for each run:

- Thread **A**, second disposable thread **B**, and two successive attachment
  generations **A1/A2**. Give each new socket a monotonically increasing test
  ordinal, correlated to its first `{session, thread}` message and CDP request
  ID. Strip the session before retaining the trace. Ordinals observe identity;
  they do not assign the application's reducer identity.
- One distinct benign readiness key, then batch **K**, for example
  `write-error-fixture-01` without Enter. Require and record **one observed
  nonempty `keys` frame** for K, with its actual xterm-encoded bytes. One
  `Input.insertText` is not inherently one frame: if it splits, the fixture
  precondition is unmet; repeat in a fresh fixture with a suitable input.
  Finish readiness input before taking the baseline. Never send K a second
  time to test a retry.
- Exact failure frame **E**:
  `{"error":"the keys could not be written to the terminal"}`.
  End frame **D**: `{"ended":"idle"}` (followed by close). For a distinct
  synthetic error use `{"error":"fixture second write failure"}`. Label it
  synthetic; it is not a captured production payload.
- A browser trace of socket creation, handshake thread, outgoing key frames,
  injection time, callback delivery and end/close events; an independent
  fixture recorder of `TerminalInput.Input` attempts, batch bytes and accepted
  prefix, when available. Validate the recorder with readiness input before
  the baseline. Echoed screen text, chat turns and daemon logs are not byte
  counts; production deliberately does not log typed bytes or their amount.

**Injected-frame mode (required browser regression):** install a test-only
WebSocket subclass using CDP `Page.addScriptToEvaluateOnNewDocument` before
navigation, following the existing idle-test wrapper pattern. Preserve normal
transport behavior. Keep references only for `/api/attach`; intercept `send`
to identify the thread, record the socket ordinal and observe individual
`keys` frames. After the real attachment handshake and K's outgoing frame,
invoke that socket's real `onmessage` callback with a `MessageEvent` whose
`data` is E. Wait for React to render before assertions. Do not manufacture
DOM, replace React state, or send E as a client-to-server message.

This injection reaches the production client handler but is **not** a server
network receive event and may follow successful real delivery of K. Record
the test injection/callback trace separately from CDP
`Network.webSocketFrameReceived`. Neither kind of receipt proves display or
an OS write failure. A retained callback/socket reference can also deliver D
and late E for the identity cases; record these as synthetic events.

**Server-path mode (additional, currently missing fixture):** a disposable
`TerminalInput` stub can record one call, optionally accept a prefix of K,
then return an error while `Wait` remains alive. Observe the real E emitted
by `Server.attach`. This exercises the server branch and partial-delivery
uncertainty but is still a simulated failure. An **actual OS write failure**
requires a separately controlled disposable terminal, the actual failed write
and any accepted prefix recorded by the fixture. Do not close a real agent's
terminal to induce it. No actual OS failure is required by this documentation
issue; do not describe either synthetic mode as that evidence.

Scope frame observations to `/api/attach` socket/request IDs, excluding stream
and operate connections. Poll CDP through an evaluation before reading events
(as `sentFrames` does). Record **every** outgoing key frame and `Input` attempt
with its payload across all fixture sockets, from baseline through the error,
a quiet five-second interval, end, dismissal and deliberate reattachment
without new typing. Do not search only for payloads equal to K: retrying just
its accepted prefix is also a duplicate. Five seconds is the fixture's
observation window, not a delivery or retention guarantee. To reattach
on loopback, one distinct new readiness key is deliberate input; record and
allow only that explicit action. Otherwise require zero new key frames after
E. Match final input counts to the authorized frames: K's original single
frame permits at most its original single input attempt, even if that attempt
is processed after browser injection. It permits no second attempt or prefix
retry. The deliberate readiness action is counted separately. Server-path mode
requires exactly one failed K attempt (possibly accepting a prefix). Record
all accepted bytes too. Inconclusive instrumentation is NOT RUN, not PASS.

## Cases and regression controls

All selectors in this paragraph exist on inspected main:
`.pane.active .terminal-view textarea`,
`.pane.active [data-terminal="<thread>"]`,
`.tab[data-tab="thread:<thread>"] .tab-main`,
`.pane.active .attach [role=switch]` (web only),
`[data-tab-attached="<thread>"]` and `[data-status-attached="<thread>"]`.
Replace `<thread>` with the fixture ID. The notice selectors
`.terminal-write-notice[role=alert]`, `.terminal-write-notice-details` and its
native `button` exist only in inspected PR #2093, **not merged main**.
Confirm them on the future integrated revision before execution.

For every visible assertion, scope the notice to A's actual active pane and
verify its terminal's `data-terminal` identity. Require nonzero rendered bounds,
visible computed styles, readable text within the viewport and a screenshot;
`textContent` or an alert in a hidden sibling pane is insufficient. Check the
accessible alert and native dismissal button. PR #2093's expected wording is
`The affected keys may not have reached the terminal.` /
`該当するキー入力が端末に届かなかった可能性があります。`;
error details must be literal text. Recheck the catalog at the tested revision;
an attachment's “on” status is not delivery success and cannot replace the
warning. No success assertion or automatic retry action may accompany it.

| Case (repeat on L/W, en/ja) | Required synthetic input / action | Expected DOM/network/input-count observation | Regression control on disposable source only |
| --- | --- | --- | --- |
| C1: error while attached | A1 live, readiness complete, send K once, inject E; do not end attachment | E reaches A1 handler and the readable uncertainty notice/details appear in A's pane while attachment remains on. No notice in B. No new key frame or duplicate input attempt follows injection; the original K attempt may still complete. | Remove notice rendering or hide its CSS: callback/receipt still occurs but visible assertion fails. |
| C2: error followed by end | Fresh A1, K/E, then D and close; also repeat with actual fixture idle expiry after E | After ended state/close, the same warning stays readable for five seconds and until deliberate dismissal or a different identity. Web `data-attach` becomes `ended`; loopback attached markers disappear. End reason alone is insufficient. No extra K. | Bypass retention/use only the current error cleared by `Attachment.end`: post-end warning assertion fails. |
| C3: thread isolation | Fresh A1/K/E, open B in its own tab/pane, deliver a late E to A1 | B has no A notice/details; returning to an unchanged live A1 preserves A's warning. If navigation ends/replaces A1, record that lifecycle and treat return as C4's new identity, not unchanged A1. No extra K on either thread. | Deliver A's snapshot to B's selected identity: isolation assertion must fail if stale/mismatched identities are accepted. |
| C4: new generation, same thread | Fresh A1/K/E; end it, deliberately create A2, deliver late E/D on A1; then deliver E on A2 | A1 warning clears when A2 is selected. Stale A1 callbacks cannot change A2. A2's own E displays even when text equals A1's. Trace proves same thread, different sockets. Only deliberate new readiness input is allowed; K is not replayed. | Carrying A1 pending state across selection fails the clear assertion. Late socket delivery tests the combined browser behavior: `Attachment.done` already ignores it, so removing only App/reducer identity guards need not make this stimulus fail. Check stale normalized snapshots separately in the merged reducer tests; do not claim browser sensitivity to each individual guard. |
| C5: dismissal | Fresh A1/K/E; activate notice button by keyboard; repeat E on A1; create A2/E. On a still-live web A1, also inject a distinct error after dismissal. | Native button focus/Enter or Space removes only A's warning without send/retry. Record attachment end caused by leaving terminal focus on loopback: late A1 messages are then ignored, and no new A1 error is expected to display. A still-live web A1 keeps identical errors dismissed and displays a distinct error. A2 can display E again on both listeners. Dismissal and render generate zero additional key frames/input attempts. | Disable dismissal: disappearance assertion fails. Clear its remembered text on every snapshot: the still-live web repeat assertion fails. Loopback's ended callback cannot prove reducer dismissal memory; use the separately identified merged reducer tests for that state transition. Omitting visibility fails the initial warning precondition. |
| C6: no automatic resend | Maintain all-socket key frame payloads and independent input attempts/bytes during C1–C5; require the single-frame K precondition and repeat with simulated partial prefix if server-path fixture exists | One original K frame/attempt only, plus explicitly recorded new readiness input. No other keys or input attempts after error, render, end, dismissal or reattachment; an in-flight original attempt is counted once. Prefix is not retried or described as full delivery. Absence of echo alone cannot pass. Missing server recorder leaves server/partial-write result NOT RUN even if browser frame counts pass. | Temporarily add a full K or prefix-only retry on E in the disposable client/server under test: the corresponding all-payload frame/input counter must fail. Restore source before the positive run. Visibility/retention mutations do not by themselves test this criterion. |

Negative controls belong to the later parent regression work; none was executed
for this document. Record each mutation's exact revision, failing assertion and
restored positive result. A test passing with visibility or retention removed
does not establish the matching parent requirement. Do not mutate another
owner's branch, committed build or production data for a control.

## Parent criteria and blank evidence matrix

| Parent #1258 criterion | Procedure / required evidence |
| --- | --- |
| 1. Visible failed-delivery notice on both listeners | C1 separately on L and W; pane identity, callback trace, rendered DOM/styles and screenshot. |
| 2. Affected keys may not have reached terminal; no success claim | C1/C2 in en/ja; visible catalog wording and literal details, including simulated prefix uncertainty when available. |
| 3. Readable after attachment ends | C2 ended/close/idle trace plus retained warning observation; C3–C5 guard identity and dismissal. |
| 4. Browser regression injects failure while attached and fails without fix | C1/C2 on both listeners with visibility/retention negative controls and restored positive runs; reducer/render tests alone are insufficient. |
| 5. No automatic resend of a partly written batch | C6 browser counts and independent input attempt/prefix trace; separate synthetic browser, server-path and actual OS evidence. |

For each row below create separate records for **en/ja** and each tested
OS/browser. Use the tested full SHA, not a branch name. Keep expected versus
observed results distinct. A supplied fixture contradicting an expectation is
FAIL; unavailable fixture, missing integration/test, skipped browser or absent
observation is NOT RUN with the reason. PASS requires every stated observation.
Document preparation and source inspection cannot change these verdicts.

| Case/listener | Tested revision | Fixture/platform/browser/language | Action | Expected result | Observed result | Evidence | PASS/FAIL/NOT RUN |
| --- | --- | --- | --- | --- | --- | --- | --- |
| C1 / L | — | — | K, E while on | Readable warning, A1 only; original K counts | — | — | NOT RUN |
| C1 / W | — | — | K, E while on | Same, with web switch on | — | — | NOT RUN |
| C2 / L | — | — | E, synthetic end/close; real idle repeat | Warning retained after end | — | — | NOT RUN |
| C2 / W | — | — | E, synthetic end/close; real idle repeat | Warning retained, web ended | — | — | NOT RUN |
| C3 / L | — | — | A1 error, B, late A1 error | Correct thread isolation | — | — | NOT RUN |
| C3 / W | — | — | A1 error, B, late A1 error | Correct thread isolation | — | — | NOT RUN |
| C4 / L | — | — | A1 → A2, stale A1, current A2 error | Clear old warning, reject stale, show new | — | — | NOT RUN |
| C4 / W | — | — | A1 → A2, stale A1, current A2 error | Clear old warning, reject stale, show new | — | — | NOT RUN |
| C5 / L | — | — | Dismiss, focus-loss end, late E ignored, A2 | Dismissal scoped to identity/error | — | — | NOT RUN |
| C5 / W | — | — | Dismiss, repeat/distinct error, A2 | Dismissal scoped to identity/error | — | — | NOT RUN |
| C6 / L | — | — | Error through reattachment; counter trace | Zero extra K frames/input attempts | — | — | NOT RUN |
| C6 / W | — | — | Error through reattachment; counter trace | Zero extra K frames/input attempts | — | — | NOT RUN |
| Server-path partial-prefix / L,W | — | Missing fixture | Stub Input accepts prefix, returns error | Real E, one attempt, no resend | — | — | NOT RUN |
| Actual OS write failure / L,W | — | Separate disposable fixture required | Record actual failed write/prefix | OS evidence distinct from injected error | — | — | NOT RUN |
| Visibility negative control / L,W | — | — | Suppress visible notice | C1 fails despite callback receipt | — | — | NOT RUN |
| Retention negative control / L,W | — | — | Suppress retained state | C2 fails after end | — | — | NOT RUN |
| Resend negative control / L,W | — | — | Introduce one duplicate K attempt | C6 counter assertion fails | — | — | NOT RUN |

Evidence should identify fixture aliases, thread and socket ordinals, timestamped
action/end observations, DOM/style/text snapshots, screenshots, sanitized frame
and input-count traces, exact existing or newly added test selectors, exit
status and skip reason. Publish no raw authentication/session trace. The PR
must record file-link, anchor and selector verification against the inspected
revisions separately from these unexecuted acceptance results.
