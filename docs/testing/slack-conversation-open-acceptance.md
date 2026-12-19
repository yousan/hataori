# Slack thread reuse and direct-conversation binding acceptance

This is the documentation-only preparation for [#2504](https://github.com/yousan/hataori/issues/2504),
part of [#1362](https://github.com/yousan/hataori/issues/1362) under
[#344](https://github.com/yousan/hataori/issues/344). **Every acceptance outcome
and negative control below is NOT RUN.** Existing tests and captures are source
material, not evidence that this procedure passed. No driver, network call,
fixture, configuration or runtime integration is added. History pagination is
[#2503](https://github.com/yousan/hataori/issues/2503)'s sibling slice.

## Recorded source boundary

Reviewed against merged main **`0be776cb782cccdd630c7e85f197beef98fc35ec`** on
2026-12-15. Repository paths, named tests, command selectors and capture
relationships below were inspected at that revision. Recheck them against the
revision actually tested; record both revisions in the ledger.

| Requirement or boundary | Existing source |
| --- | --- |
| Thread/open/direct/unsupported contracts | #344 and #1362; [overview section 5.2](../design/overview.md#52-chat-front-end-and-surface-driver), [section 8, Slack](../design/overview.md#after-phase-1); [surface.go](../../internal/surface/surface.go) |
| Exact trigger/root and stable operation identity (#1559) | [thread_open_plan.go](../../internal/surface/slack/thread_open_plan.go), [tests](../../internal/surface/slack/thread_open_plan_test.go) |
| Reuse or reconcile/post one parent (#1757) | [thread_open_executor.go](../../internal/surface/slack/thread_open_executor.go), [tests](../../internal/surface/slack/thread_open_executor_test.go) |
| Authenticated, complete, unambiguous reconciliation; uncertain writes | [delivery_identity.go](../../internal/surface/slack/delivery_identity.go), [tests](../../internal/surface/slack/delivery_identity_test.go); [delivery_executor.go](../../internal/surface/slack/delivery_executor.go), [tests](../../internal/surface/slack/delivery_executor_test.go) |
| Requested workspace/person confirmation (#1586) | [direct_open.go](../../internal/surface/slack/direct_open.go), [tests](../../internal/surface/slack/direct_open_test.go) |
| Normalized inbound address and Direct projection | [inbound_address.go](../../internal/surface/slack/inbound_address.go), [tests](../../internal/surface/slack/inbound_address_test.go) |
| Workspace/method/channel pacing | [pacer.go](../../internal/surface/slack/pacer.go), [tests](../../internal/surface/slack/pacer_test.go); [paced_call.go](../../internal/surface/slack/paced_call.go), [tests](../../internal/surface/slack/paced_call_test.go) |
| Capture provenance, privacy and remaining gaps | [testdata/README.md](../../internal/surface/slack/testdata/README.md), [captures_test.go](../../internal/surface/slack/captures_test.go), [test_capture.py](../../internal/surface/slack/testdata/test_capture.py) |
| Existing outbound recovery procedure | [slack-outbound-acceptance.md](slack-outbound-acceptance.md) |

**NOT IMPLEMENTED at the recorded revision:** a registered Slack driver exposing
OpenThread/OpenDirect/SetThread, wire-to-root/direct/inbound decoding, authoritative
wire history-to-delivery evidence, the local captured API replay server, and
pacing wired around those transport calls. Helpers take trusted normalized facts;
they neither authenticate service output nor decode JSON. A callback count is
not an HTTP request count. The future wire checks must count actual requests
and observe the actual returned conversation / Sink.Message separately.

**Merged after the recorded revision** (checked at main
`791ac1b0c44b5f1e97f232594e1b28af5b4dacf9`): capture-backed wire decoders, not
yet mapped into the cases below.
[direct_open_wire.go](../../internal/surface/slack/direct_open_wire.go)
([tests](../../internal/surface/slack/direct_open_wire_test.go)) encodes one
conversations.open request and decodes its correlated response to channel and
flags only, with no person, workspace or Direct evidence.
[message_address_wire.go](../../internal/surface/slack/message_address_wire.go)
([tests](../../internal/surface/slack/message_address_wire_test.go)) decodes a
message object's address facts; the caller supplies the workspace (and the
channel when the object has none), which the decoder does not authenticate.
[post_response_wire.go](../../internal/surface/slack/post_response_wire.go)
([tests](../../internal/surface/slack/post_response_wire_test.go)) and
[post_exchange.go](../../internal/surface/slack/post_exchange.go)
([tests](../../internal/surface/slack/post_exchange_test.go)) decode one
chat.postMessage acknowledgement and bind one injected exchange.
[thread_open_capture_test.go](../../internal/surface/slack/thread_open_capture_test.go)
joins the thread-open executor with captured parents and acknowledgements, using
labelled synthetic reconciliation facts. At that revision none of these has a
non-test caller and no Slack driver implements OpenThread/OpenDirect/SetThread,
so the gaps above stay NOT IMPLEMENTED as integration. The `^TestThreadOpen` and
`^TestDirectOpen` selectors now also select these capture/wire tests; record
which tests a run selected. Remapping T/D/N rows to them is follow-up work.

[#341](https://github.com/yousan/hataori/issues/341) and
[#342](https://github.com/yousan/hataori/issues/342) remain OPEN integration gates.
Capture PR [#1128](https://github.com/yousan/hataori/pull/1128) is merged, but its
ledger explicitly leaves #341 incomplete. #1559, #1757 and #1586 are closed and
present on this main revision. No open prerequisite is needed to prepare this
map; preparation clears none of the parents' dependencies, capability,
maintainer, real-service, independent/provider review, merge or actual-main gates.

## Available captured shapes

All filenames in the following table are relative to
[`internal/surface/slack/testdata/captures/`](../../internal/surface/slack/testdata/captures/).
`bot` means `bot-2026-11-28`; `person` means `person-2026-11-28`.
These are existing scrubbed HTTP/Socket Mode recordings, not Go SDK evidence.
IDs and timestamps are mapped independently per run: join only within a run.
No raw payload or account access is needed for this document.

| ID | Exact files | Available relationship / limit |
| --- | --- | --- |
| W1 | `person/00002-auth.json`, `person/00003-open-dm.json`, `person/00006-person-root.json`, `person/00028-envelope.json` | auth team `T0000000022`; request `users=U0000000023`; successful open returns `D0000000007`, `no_op=true`, `already_open=true`. DM payload team/context team matches the auth team; event user is that requested person, channel is that returned conversation, `channel_type=im`, with no `thread_ts`. Response does not echo the requested user or team: retain request/auth association. DM `api_app_id=A0000000001` matches the same-run root message app; authorization team is the auth team and bot user `U0000000024` matches auth.test. |
| W2 | `bot/00002-auth.json`, `bot/00003-open-dm.json` | auth team `T0000000058`; request `users=U0000000059`; successful open returns `D0000000006`, `no_op=false`, `already_open=false`. A different run from W1, not another binding for W1's person. |
| W3 | `person/00009-envelope.json` | Person channel message: channel `C0000000005`, `ts=1000000070.324339`, no `thread_ts`. Its own timestamp is the prospective root; no post is needed to select it. |
| W4 | `person/00006-person-root.json`, `person/00012-envelope.json`, `person/00023-envelope.json` | Posted root `1000000000.527729` in `C0000000005`; person reply `thread_ts` and broadcast `thread_ts`/embedded `root.ts` all name that root. Broadcast has its own message timestamp and `subtype=thread_broadcast`. Its embedded root has `ts == thread_ts`, identifying an existing threaded root, not a reply. |
| W5 | `bot/00006-post-text.json`, `bot/00015-post-thread-0.json`, `bot/00017-envelope.json` | Canonical channel post and later reply request/event. Root `1000000002.464549` is the reply's `thread_ts`; reply timestamp differs. This is a successful plain post, not a recorded control-start/outbox operation. |
| W6 | `bot/00012-post-metadata.json`, `bot/00014-envelope.json`, `bot/00030-replies-1.json`, `bot/00031-replies-2.json`, `bot/00032-history-1.json`, `bot/00033-history-2.json` | Test metadata and read shapes only: event type is `hataori_test`, not the helper's `hataori_outbox`. Replies are incomplete (root reports 3 replies, only 2 returned); no authoritative no-match or production recovery is established. The existing root in `00030-replies-1.json` and `00032-history-1.json` has `ts == thread_ts == 1000000002.464549`. |
| W7 | `bot/00151-rate-result.json` | Bounded update experiment reports `hit_rate_limit=false`; no captured 429/Retry-After evidence for opening or posting. |

**MISSING wire shapes:** wrong workspace/person/channel/root responses; conflicting
or changed direct bindings; failed/unconfirmed conversations.open, cancellation
at its confirmation boundary; ambiguous metadata matches; lost post response
followed by authoritative reconciliation; a complete before/after recovery
search; a driver control-start carrying its actual operation metadata; creator
ownership evidence; restart recovery; paced contention and 429 responses. SetThread
is an unsupported capability, not a missing invented Slack endpoint. Existing
normalized fixtures may exercise policy failures but must never be serialized
or edited into supposed API captures. Do not combine fields from W1/W2 or
unrelated records to fill a gap. Missing wire cases stay MISSING / NOT RUN until
separately authorized real evidence and integration exist.

## Thread-opening procedure and oracles

Future captured replay runs offline through the actual driver and local API
server once available. Here **POST means a Slack `chat.postMessage` call**,
not the HTTP verb: captured history/replies and conversations.open also use HTTP
POST. Count each Slack method separately. Record target channel, operation key,
ordering and counts without credentials; bind all evidence to the tested head.
Keep normalized history/post callback counts, wire attempts, confirmed
non-applied attempts and accepted parent count separate. A callback may wrap
`callPaced`; bounded retries of confirmed non-applied/rate-limited attempts are
not extra accepted parents. An uncertain write permits no further write until
authoritative reconciliation. The success-path one-post oracle below assumes
no such safe retry; record any retry case and its admission evidence separately.
In parallel, existing normalized selectors below can test helper policy.
For a failure, require an error and no usable conversation; a refusal must not
silently become a control start. None of these rows is executed by this document.

| ID | Case and inputs | Required observation | Existing normalized check |
| --- | --- | --- | --- |
| T1 | Channel trigger W3; exact authenticated trigger/root binding | Return `{Channel: C0000000005, Thread: 1000000070.324339}`; zero POSTs, no parent delivery history/post callbacks. Repeat selects the same root. | `TestThreadOpenReusesExactTriggerRoot`, `TestThreadOpenExecutorExactRootWithoutDelivery` |
| T1b | Existing threaded root: W4 broadcast embedded root, independently W6 replies/history root (`ts == thread_ts`) | Reuse that root timestamp, with zero POSTs. Normalize the authoritative root to canonical `{Channel, Thread: ""}` plus its message ID before the helper; raw presence of `thread_ts` alone does not make it a reply. W4 returns `{Channel: C0000000005, Thread: 1000000000.527729}`; W6 returns `{Channel: C0000000004, Thread: 1000000002.464549}` within its own run. | `TestThreadOpenReusesExactTriggerRoot` checks the normalized channel-root shape; this raw-root classification is NOT IMPLEMENTED. |
| T2 | Reply or broadcast W4; binding names exact trigger and canonical channel root | Return `{Channel: C0000000005, Thread: 1000000000.527729}`, never the reply/broadcast's own timestamp; zero POSTs and zero delivery callbacks on repeat. | Same two tests cover normalized replies; broadcast-specific wire-to-root projection remains NOT IMPLEMENTED. |
| T3 | Wrong workspace/channel/root, absent binding/trigger ID, root itself a reply (a different nonempty `thread_ts` from its own `ts`), missing/contradictory root, or supplied receipt with a trigger | Error, empty conversation and zero delivery callbacks/POSTs. A later request with trigger removed cannot turn that bound operation into a control start. | `TestThreadOpenRefusesMissingOrContradictoryRoots`, `TestThreadOpenRefusesForeignWorkspaceTrigger`, `TestThreadOpenExecutorRejectsInvalidBindingsBeforeCallbacks` |
| T4 | No trigger and no binding; stable workspace/channel/opaque operation; complete authoritative search finds one own-app canonical parent for that key | Reconcile once, reuse that parent as thread; zero new POSTs. Repeat reuses it without more reads/posts. This means one identified parent, not necessarily one post during this invocation. | `TestThreadOpenControlNeedsParentAndReusesReceipt`, `TestThreadOpenExecutorControlReconcilesOrPostsAndBindsIdentity` |
| T5 | Same control start; authoritative complete no-match covers all prior uncertain writes | One reconciliation callback then one post callback; on ordinary successful wire replay, one `chat.postMessage` accepts the canonical channel parent (title as required by #344), return its ID as thread. Repeat and concurrent same-key calls reuse it; no extra parent. W5 supplies only the successful post shape, not this integrated scenario. | `TestThreadOpenExecutorControlReconcilesOrPostsAndBindsIdentity`, `TestThreadOpenExecutorSharesDeliverySerialization` |
| T6 | Changed workspace/channel/operation or mutated references; mismatched receipt/key/channel, empty parent, reply as parent or conflicting parent | No successful conversation. Invalid trigger identity invokes no callback; malformed history permits no post. Invalid post result is not success and must not trigger automatic replay. | `TestThreadOpenBindsOperationAndSnapshotsReferences`, `TestThreadOpenConflictingAndUnconfirmedReceiptsRefuse`, `TestThreadOpenExecutorControlReconcilesOrPostsAndBindsIdentity`, `TestThreadOpenExecutorUncertainEvidenceAndExplicitRecovery` |
| T7 | Incomplete/failed/wrong-key history or uncertain/unaccepted post, including error plus plausible reference | Stop with no conversation. The normalized executor invokes at most one history callback and at most one post callback in that call. Count wire attempts separately: after an uncertain write, zero further `chat.postMessage` attempts before reconciliation; no blind retry. A later explicit call must reconcile again unless the same delivery executor retained positive acceptance. One matching canonical parent recovers with no new post; ambiguous/partial/lagging history refuses, never proves safe absence. | `TestThreadOpenExecutorUncertainEvidenceAndExplicitRecovery`, `TestDeliveryExecutorLostPostReplyReconcilesBeforeAnotherWrite`, `TestDeliveryExecutorRejectsUncertainHistory` |
| T8 | Cancel before admission, while queued or while post is outstanding; full/closed queue | Return no conversation and cancellation/refusal; queued cancelled work invokes no callbacks. Queue retains ownership of an already running callback. A late positively accepted post may be retained by that same delivery executor and reused by a later uncancelled call. Do not infer that cancellation means no post happened. | `TestThreadOpenExecutorCancellationRetainsLateAcceptance`, `TestThreadOpenExecutorQueuedCancellationAndRefusal` |

A malformed/conflicting receipt passed directly to the root planner poisons that
planner: even a later valid receipt refuses (T6). This differs from a failed or
unconfirmed delivery that never produces a planner receipt: its delivery state
can recover through a later explicit authoritative reconciliation (T7).

`threadOpenNeedsParent` is advice, not proof that a POST was issued, nor permission
to repeat it. The executor returns a conversation only; it does not implement the
public OpenThread creator boolean. Integration must separately prove that the
service identifies this driver as creator, including recovered opens; unknown
creator is false. Reused person roots do not become driver-owned simply because
they are used as threads. Preserve the overview's rule: rename/archive/close only
client-created conversations; do not acquire ownership from a matching public
metadata key. `deliveryCandidate` requires independently authenticated own-app
authorship. Neither helper establishes that from wire output.

**SetThread (S1):** #344 requires `Limits.SetThread=false` and an error explaining
that Slack thread title/archive changes are unsupported. Check the capability,
call the eventual driver's SetThread and assert that error, no mutation request,
and no pretend rename/archive success. There is no mandated sentinel error or
exact message in the current contract, and no Slack implementation/test yet;
S1 is NOT IMPLEMENTED / NOT RUN. A control-start title in the parent's text does
not imply a mutable Slack thread title.

## Direct opening and inbound identity

Keep requested workspace/person, authenticated configured app/workspace and
conversation identity together. `D`/`C` prefixes, display names, text mentioning
"DM", and the owner-looking sender are not proof of Direct or authorization.
The capture operator is not assumed to be the configured owner. Owner resolution
and login-code relay retain the core/front-end checks in overview section 5.2.

| ID | Case | Required observation | Existing normalized check |
| --- | --- | --- | --- |
| D1 | W1 and, independently, W2 request-associated successful open | Return the captured channel with empty Thread only for the exact requested workspace/person. W1's `already_open` and W2's newly opened shape both work; repeat in one opener reuses its confirmed binding without another callback. Response alone does not identify the recipient/workspace. | `TestDirectOpenConfirmedBinding` |
| D2 | Missing/wrong workspace or person, missing conversation, `Direct=false`, thread result, `Confirmed=false`, or error plus plausible channel | Error and empty conversation, no cached binding, no automatic retry. A subsequent explicit valid open can confirm; the failed result is never reused. | `TestDirectOpenRequiresIdentityAndConfirmation`, `TestDirectOpenCancellationAndValidation` |
| D3 | Concurrent same-person results agree or conflict; one conversation returned for different people; separate workspaces/persons | Agreeing confirmation may reuse; conflicting second result errors without replacing first binding; one conversation cannot bind two people in an opener. Separate configured openers keep independent identities. A sequential repeat returns the cached result without requerying: this helper does not detect later service-side changes. | `TestDirectOpenConflictingConcurrentResults`, `TestDirectOpenConversationCannotBeRebound`, `TestDirectOpenConcurrentIdentities` |
| D4 | Cancellation before callback, during callback/commit, or before cached reuse | Error with no reusable conversation; pre-cancel invokes no callback, cancelled confirmation adds no binding, next uncancelled open can call again. Concurrent callback context must be preserved. | `TestDirectOpenCancellationAndValidation` |
| D5 | W1 DM event via eventual inbound driver to Sink.Message | Exactly one observed message for its event identity, `Direct=true`, `Ref.Conv.Channel=D0000000007`, empty Thread, `Ref.ID=1000000206.369789`, classified person `U0000000023`; authenticated payload team/context, app and installation authorization match the configured identity (W1 records the app and auth-team/bot association). No channel/thread substitution or owner inference. | `TestInboundAddressProjection` copies normalized Direct/author/address facts; `TestCaptureTools` runs `CaptureTests.test_person_steps_and_message_shapes` for captured relationships. Neither test decodes this event into Sink.Message or provides integration deduplication. |
| D6 | Unclassified/missing author, foreign configured workspace/app/installation, person/channel pair contradicting an established direct association, inconsistent root/channel, mutation, ambiguous kind | Refuse unknown or contradictory identity/address facts, suppress edits/deletes; no fabricated person input or delivery of a foreign/misbound event as the requested person's DM. Authenticated workspace validation and direct-person association belong to integration, not merely projectInboundAddress (which checks root-relative workspace only). | `TestInboundAddressRefusesAuthorWithoutIdentity`, `TestInboundAddressRefusesIncompleteOrAmbiguousFacts`, `TestInboundAddressSuppressesMutations`; app/installation and direct-person/channel rejection remain NOT IMPLEMENTED in wire integration. |

For W1's request-associated DM acceptance, an event with another person or channel
cannot count as the requested person's captured counterpart; an `im` label alone
does not repair that conflict. This does not require every otherwise valid
inbound DM to have been opened or cached first. The opener is not an inbound
authentication registry. Missing negative wire shapes stay MISSING.

## Retained pacing, lifetime and review controls

Use one workspace pacer shared by open/read/post calls. Parent posts share the
channel key across all threads; direct opens and reads use their method key
without channel-post pacing. Each attempt, including a safe retry, must obtain
fresh admission; retain positive Retry-After method cooldown across channels,
including after the last allowed attempt. Uncertain writes stop and reconcile;
a transport error is not evidence of non-application. Limits remain bounded;
no retry loop or unbounded rate-limit experiment is introduced. Pacer admission
is not FIFO and does not replace delivery serialization.

Retain one `threadOpenExecutor`/root planner per stable opening operation. Do not
share that single-operation binding across unrelated starts, or replace it when
the same operation arrives with changed workspace/channel/trigger facts to evade
T3/T6. Share the workspace's `deliveryExecutor` (and its delivery queue/receipts)
and pacer across these wrappers.

The delivery executor must use its own delivery queue, separate from inbound
callbacks that synchronously await their replies. Share its receipts/lanes
across wrappers and reconnects; do not create another planner per call. Existing
checks: `TestDeliveryExecutorReplyFromOwnInboundCallback`,
`TestDeliveryExecutorOtherConversationFromInboundCallbacks`,
`TestPacerChannels`, `TestPacedCallEveryAttemptObtainsFreshAdmission`,
`TestPacedCallIndependentChannelsKeepPostSpacing`,
`TestPacedCallUncertainWritesNeverRetry`,
`TestPacedCallLastRateLimitStillDelaysOtherCalls`.
These are normalized scheduling/ownership checks, not captured transport proof.

**No durable restart guarantee:** thread planner, delivery executor/receipts and
direct bindings live in memory. Keeping them over reconnect differs from a
process restart. A new executor's empty state proves nothing about an earlier
post's application; do not claim exactly-once opening across restart. Durable
recovery, metadata consistency and actual-service acceptance stay with #1362,
#1274 and their existing gates.

Guard-removal controls are plans, all NOT RUN. In an isolated disposable test
copy, retain real captures byte-for-byte, remove one named guard, run its existing
focused test, require failure, then restore and require the original check to
pass. Record revision, exact mutation, selector and both outcomes. Do not count
a green test with the guard removed as regression protection.

| ID | Guard to bypass | Existing check expected to fail / coverage boundary |
| --- | --- | --- |
| N1 | Exact trigger workspace/root/channel binding in thread planner | `TestThreadOpenRefusesForeignWorkspaceTrigger`, `TestThreadOpenRefusesMissingOrContradictoryRoots` |
| N2 | Request identity snapshot or receipt confirmation/conflict checks | `TestThreadOpenBindsOperationAndSnapshotsReferences`, `TestThreadOpenConflictingAndUnconfirmedReceiptsRefuse` |
| N3 | Accepted-result validation or fresh reconciliation after uncertain post | `TestDeliveryExecutorUnconfirmedPostRequiresReconciliation`, `TestDeliveryExecutorLostPostReplyReconcilesBeforeAnotherWrite` |
| N4 | Direct Identity/Confirmed/Direct checks or byPerson/byConv conflict checks | `TestDirectOpenRequiresIdentityAndConfirmation`, `TestDirectOpenConflictingConcurrentResults`, `TestDirectOpenConversationCannotBeRebound` |
| N5 | Cancellation check at direct binding commit, or inbound author-ID check | `TestDirectOpenCancellationAndValidation`, `TestInboundAddressRefusesAuthorWithoutIdentity` |
| N6 | Fresh paced admission, uncertain-write stop, last-attempt cooldown, inbound/delivery queue separation | `TestPacedCallEveryAttemptObtainsFreshAdmission`, `TestPacedCallUncertainWritesNeverRetry`, `TestPacedCallLastRateLimitStillDelaysOtherCalls`, `TestDeliveryExecutorReplyFromOwnInboundCallback` |
| N7 | Future wire request association, Direct classification, POST counting, creator flag or unsupported SetThread behavior | No existing integrated regression. Add capture-backed checks in the owning integration work before claiming this control passed. |

## Existing offline commands and document audit

From the repository root, these commands select existing tests only. They do
not perform live acceptance, add a replay server or complete the parent. The
capture tool test invokes its existing offline Python unittest suite. Run one
Go test command at a time; `-race` is relevant when verifying concurrency changes.
All command outcomes below remain NOT RUN in the acceptance ledger.

```sh
GOMAXPROCS=4 go test ./internal/surface/slack -count=1 -run '^TestThreadOpen'
GOMAXPROCS=4 go test ./internal/surface/slack -count=1 -run '^TestDirectOpen'
GOMAXPROCS=4 go test ./internal/surface/slack -count=1 -run '^TestInboundAddress'
GOMAXPROCS=4 go test ./internal/surface/slack -count=1 -run '^TestDeliveryExecutor'
GOMAXPROCS=4 go test ./internal/surface/slack -count=1 -run '^Test(Pacer|PacedCall)'
GOMAXPROCS=4 go test ./internal/surface/slack -count=1 -run '^Test(CaptureTools|CapturesAreScrubbed)$'
```

The document review must check every linked repository path, every exact capture
filename (expanding only the two declared run aliases), every named Go/Python
test and all six selectors against the recorded merged-main SHA. Check selectors
with `go test -list` when appropriate: listing is not executing the tests. Inspect
W1–W7 fields/relationships from the committed JSON, verify each T/D/N assertion
against its actual helper and test body, and distinguish missing integration from
existing normalized coverage. Record this audit on the PR with the revision and
checks actually performed; do not prefill acceptance results from the audit.
There is no current live or integrated replay command to document. A future owner
must supply one rather than assuming the selectors exercise wire integration.

## Blank evidence ledger

Copy per tested head. Leave unavailable fields blank and outcomes NOT RUN; use
MISSING for unavailable capture evidence and NOT IMPLEMENTED for absent wiring.
Only an actual observed assertion can become PASS or FAIL. Keep normalized test,
wire replay and real-service observations in separate entries.

| Field | Value |
| --- | --- |
| Recorded source baseline | `0be776cb782cccdd630c7e85f197beef98fc35ec` |
| Tested head / merged-main revision / date / reviewer | |
| Case ID / evidence level (normalized, wire replay, real service) | |
| Exact command / selector / environment / duration / exit | |
| Capture paths and unchanged hashes / request-auth binding | |
| Expected conversation / person / workspace / creator / Direct | |
| Observed conversation / person / workspace / creator / Direct | |
| History/post callbacks / wire attempts by Slack method / non-applied attempts / accepted parents / ordering and pacing | |
| Cancellation boundary / retained acceptance / refusal and no-replay evidence | |
| Guard mutation / failing result / restored passing result | |
| Missing shape or wiring / parent gate owner / continuation evidence | |

| Cases | Normalized check | Wire replay | Real service | Artifact / missing prerequisite |
| --- | --- | --- | --- | --- |
| T1/T1b–T3 exact trigger reuse/refusal | NOT RUN | NOT RUN | NOT RUN | |
| T4–T5 reconciled/new control parent | NOT RUN | NOT RUN | NOT RUN | |
| T6–T8 changed/uncertain/cancelled opening | NOT RUN | NOT RUN | NOT RUN | |
| S1 unsupported capability and no mutation | NOT RUN | NOT RUN | NOT RUN | |
| D1–D4 direct confirmation/conflict/cancellation | NOT RUN | NOT RUN | NOT RUN | |
| D5–D6 direct inbound/address refusal | NOT RUN | NOT RUN | NOT RUN | |
| Pacing/queue ownership/reconnect versus restart boundary | NOT RUN | NOT RUN | NOT RUN | |
| N1–N7 negative controls (record separately per mutation) | NOT RUN | NOT RUN | NOT RUN | |

This ledger is not a parent-completion receipt. Keep the inherited independent
Codex and actual Claude reviews (no simulated substitution), full applicable
final-head Linux/macOS checks, merge-result and actual-main gates with the
landing owner. Docs-only CI skips never count as runtime passes. No collection,
provider/account operation, CI rerun, deployment or merge is authorized here.
