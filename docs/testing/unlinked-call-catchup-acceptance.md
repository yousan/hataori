# Unlinked conversation catch-up acceptance

Preparation for [#2451](https://github.com/yousan/hataori/issues/2451), a
documentation-only cut of [#874](https://github.com/yousan/hataori/issues/874).
Every execution result below is **NOT RUN**. This document enables no feature
and provides no parent acceptance or live-service evidence.

## Inspected baseline and retained gates

Source inspection used merged main
`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`. Revalidate the references against
the tested revision before executing. The PR records file-link and selector
verification separately from execution. Relative file links below resolve on
this baseline; named tests are existing Go test functions, unless marked missing.

[#873](https://github.com/yousan/hataori/issues/873) /
[PR #1196](https://github.com/yousan/hataori/pull/1196) remains unmerged.
Its #1442-first integration hold and accepted-input consumer-handoff exclusion
remain unchanged. #874 runtime integration follows #873; merged helpers alone
do not satisfy that dependency. This bounded document has no open prerequisite.
Do not build or execute the parent on an open prerequisite branch to bypass
these holds. Original parent criteria, owner decisions, independent and Claude
reviews, authority/privacy/provider coverage, the
[merge gate](../testing.md#the-merge-gate) and actual-main gates remain.

The requirements come from overview
[4.4](../design/overview.md#44-running-a-turn),
[5.2](../design/overview.md#52-chat-front-end-and-surface-driver) and
[7.1, When it answers](../design/overview.md#71-supervisor-agent), plus #874.
Do not infer service ordering from opaque IDs or turn helper page cursors into
a new persisted cursor policy. No service payload, configuration field,
catch-up path or runtime test is introduced here.

## Existing checks versus missing runtime checks

These are source references, not results of running tests for this document.
The helpers reduce normalized pages; their tests are not live-service captures.

| Existing source and test file | Existing checks and their boundary |
| --- | --- |
| [Checkpoint](../../internal/store/call_scan.go), [tests](../../internal/store/call_scan_test.go) | `TestCallScanRestartAndIsolation`: close/reopen persistence and isolation by client/channel, with ordinary cursors unchanged. `TestCallScanCASAndRollback`: stale revisions, rollback and concurrent advances. `TestCallScanMetadataBounds`: metadata bounds. The cursor is opaque metadata, not text/author/credentials; revision zero means absent. No daemon integration is proved. |
| [Traversal](../../internal/chat/call_traversal.go), [tests](../../internal/chat/call_traversal_test.go) | `TestCallTraversalActiveArchivedLinkedAndDuplicates`, `TestCallTraversalEmptyPagesAndOpaqueContinuation`, `TestCallTraversalBudgets`: active/archive pages, linked-thread exclusion, duplicate references, independent thread/message budgets and empty-page accounting. `TestCallTraversalRejectsUnsafeThreads`, `TestCallTraversalRejectsUnsafeMessages`, `TestCallTraversalUnsafeObservationInvalidatesEarlierDeltas`: fail closed on unsafe observations. References are tentative, with no body retention or admission authority. |
| [Reader](../../internal/chat/call_scan_reader.go), [tests](../../internal/chat/call_scan_reader_test.go) | `TestCallScanReaderAuthorizesEveryPageAndKeepsOnlyReferences`, `TestCallScanReaderMessageContinuationRequiresCurrentAuthorization`, `TestCallScanReaderRefusalStopsAndDiscardsEarlierReferences`, `TestCallScanReaderReservesPageCapacity`, `TestCallScanReaderCancellationBarriers`: authorization per read, bounded callbacks, cancellation and reference discard. No input dispatch, checkpoint commit or log report is performed by this helper. |
| [Ordinary catch-up](../../internal/chat/catchup.go), [tests](../../internal/chat/catchup_test.go) | `TestTriggerWhileDownStartsItsThreadOnce`: channel trigger recovery. `TestThreeMessagesWhileDownRunOnceEachInOrder`, `TestMessageLiveAndCaughtUpIsOneInput`, `TestCursorStaysWhenAFailureComesBetween`: linked-thread recovery and deduplication; not discovery of a call first written while down in an unlinked thread. |
| [Conversation tests](../../internal/chat/conversations_test.go), [live-call retry tests](../../internal/chat/privacy_lookup_test.go) | `TestConversationIgnoresUncalledAndUnauthorizedMessages` and `TestPrivacyLookupFailureRetriesUnlinkedCallThroughCatchUp` cover existing admission and recovery of an already observed live call. They do not prove fresh downtime discovery. |

Missing runtime coverage at the baseline (no existing selector is claimed):
daemon wiring from served-channel discovery through authorized history reads,
call filtering/admission in source order, durable accepted-call/checkpoint
coordination, two successive restarts without duplicate acceptance, content
absence across events/logs/plugin inputs, archive preservation, one bounded
limit report, and ordinary traffic continuing after either limit. The procedures
below specify this missing evidence; they do not implement those checks.

## Fixture and observation setup

Future execution uses an authorized disposable instance only, with a fake
surface and fake agent for reproducible daemon checks. Real-service execution
is separate evidence, with its own authorization and captured service output.
Do not read, copy or alter a production instance. Stop/restart only the fixture
daemon owned by the executor; retain the same fixture state directory across
both restarts. Never delete/reset work to obtain a clean result.

Record tested commit and dirty state, platform, fixture type/versions, effective
configuration, executor, observation deadline and private evidence location.
Use two served listed channels C and D, with conversations enabled, public
threads and the default requirement for a call in pre-existing threads.
PERSON may act in C/D; GUEST may not. Establish a positive permitted call
control and a working observer before negative probes. Use no private/unlisted
thread, order trigger, attachment or real work in this fixture.

Create the following service-side fixtures before downtime; inventory daemon
threads/sessions/links and service archive flags to establish which are unlinked:

| Alias | Setup |
| --- | --- |
| U | Public active thread in C, with no hataori link; receives PERSON's successive calls A and A2 while down. |
| G, N | Separate public unlinked threads in C; receive GUEST's call and PERSON's non-call while down. |
| Z | Public archived unlinked thread in C containing only a non-call; remains archived. |
| L | Existing linked conversation in C, ready for ordinary recovery. |
| D/L | Existing linked conversation in D, proving channel isolation. |
| D/U | Public unlinked thread in D; receives PERSON's distinct downtime call DA during each limit run. |
| EXTRA | Additional unlinked public threads/messages in C, enough to exceed each tested limit separately. |

Give every input a distinct synthetic non-secret marker, especially NONCALL-N,
NONCALL-Z and GUEST-G. Keep the marker list in the external fixture oracle,
outside daemon events/logs/plugin input captures. Otherwise searching those
artifacts would find the observer's own copy. Keep service IDs, real paths and
raw private evidence out of public records; publish consistent aliases and
scrubbed counts/digests instead.

Take before/after snapshots of conversation/session/link inventories, accepted
input identities and ordered fake-agent deliveries, daemon events and logs,
all plugin input-hook payloads, and service archive/open/post operations. Use
an observational plugin that records what actually reaches it; do not add a
runtime hook or change permissions for this issue. Observe the fixture's stored
data as well, so discarded text cannot hide in an input/outbox row. Inspect
read-only snapshots using the eventual integration owner's supported fixture
instrumentation; do not mutate checkpoints. The existing
[store schema](../../internal/store/call_scan.go) permits observation of
`chat_call_scans` by `(client, channel)`, separately from ordinary
`chat_inbound` and event-reader `chat_cursors` (see checkpoint tests).

Record each channel's initial cursor/revision, ordinary positions, requested
thread/message page capacities, continuation/exhaustion indications, final
cursor/revision and accepted message identities. The helpers charge requested
capacity, including empty pages, duplicates and omitted service notices; a
thread budget covers active and archived listing together, and a message
budget is shared across candidates in that channel. No arbitrary numeric
default is prescribed here. Use the integrated implementation's supported
fixture controls and record its actual budgets. There is no public limit or
checkpoint inspection command promised by this document. Missing wiring,
controls, committed cursor policy or complete observers leaves the affected
case NOT RUN, with the exact missing capability recorded.

## Procedure and binary outcomes

For every case, wait through the recorded observation deadline and demonstrate
the fixture daemon and observers stayed healthy. Missing observation is NOT RUN;
an observed forbidden effect is FAIL. PASS requires every stated assertion.

1. **R1 — first restart (#874 criterion 1).** Start the fixture, establish
   persisted baseline positions and let it become idle. Stop its daemon. While
   it is down, write calls A then A2 in U, the guest call in G, and the non-calls in N/Z;
   ensure Z is archived before restart. Queue ordinary messages B1/B2 in L and
   D1 in D/L. Restart using the same fixture state. Require exactly one new
   conversation/session/link for U, exactly one accepted input and fake-agent
   delivery for each of A and A2, in their recorded service order, directed
   back to U. Check service posts against those inputs; do not use agent prose
   as proof of durable acceptance. Record the service/fixture observer's
   discovery of U/G/N/Z and returned message identities, including archived Z,
   proving all target inputs were actually inspected within the scan budgets.
   Missing observer coverage means NOT RUN, even if negative-effect counts are
   zero. A healthy, complete observer showing an eligible target was not
   discovered/read by the deadline is FAIL for discovery; its downstream
   filtering assertion remains NOT RUN because it was never exercised.
2. **R2 — second successive restart (criterion 1).** After R1 is settled and
   checkpoint evidence captured, stop and start that same daemon again without
   new calls. Require the same U conversation identity/link, total accepted
   count and total delivery count for each of A and A2 still one, and no
   duplicate answer.
   Record positions before/after both restarts. An explicit replay of the same
   service message identity, where the fixture supports it, must also leave
   the accepted/delivery counts unchanged.
3. **P1 — guest and non-call filtering (criterion 2).** Across R1/R2, G and N
   gain zero conversations, sessions, links, accepted inputs, agent deliveries
   or archive/open mutations. Search every event, all daemon logs (including
   both restart windows), stored input data and every plugin input for the
   full unique NONCALL-N/NONCALL-Z/GUEST-G text: zero matches. For N/Z there is
   no message-attributable event or log. For G, the sole permitted
   message-attributable artifact is the guest-refusal log line; correlate it
   using private identity metadata, never by storing the guest's text. That
   line must contain no GUEST-G text, and there is no guest-attributable event
   or plugin input. The refusal exception permits a refusal record, not body
   retention. Generic daemon startup logs do not count as message artifacts.
4. **A1 — archive preservation (criterion 3).** Across R1/R2, Z stays archived,
   unlinked and without a conversation/session/input. Require zero open or
   unarchive operations on Z and no reply there. Listing/reading an archived
   thread is distinct from changing its archive state. Require no archive
   mutation for G/N either; record U's initial/final flags without inventing
   an archive policy for accepted calls.
5. **T1/M1 — independent per-channel limits (criterion 4).** Use separate
   disposable runs with the same recipe: T1 exhausts C's thread budget while
   leaving message capacity available; M1 exhausts C's message budget while
   leaving thread capacity available. Put a permitted call inside the searched
   range and additional work beyond it. Require that call to create exactly
   one conversation/link, with exactly one accepted input and agent delivery
   before the second restart; both totals must remain one after that restart.
   An empty accepted-call result fails even if it contains no duplicates.
   Record actual page requests to prove
   their reserved capacities do not exceed the respective C budgets; do not
   count only returned messages. Require exactly one bounded limit log report
   per limited C scan, identifying the reason and what remained unsearched,
   with no message bodies. Repeated pages/restarts must not multiply reports
   for that same scan. A new independently limited scan is a separate report
   unit. Do not assume a log spelling that has not been implemented.
6. **C1 — progress and continued traffic (criteria 1 and 4).** In each T1/M1
   run, queue B1/B2, D1 and call DA in D/U while down, then send B3 to L after the limit is
   observed. Require B1, B2, B3 delivered exactly once in order, D1 exactly
   once, and exactly one accepted input/delivery of the searched-range call
   across both restarts. Require one conversation/link for D/U and one accepted
   input/delivery of DA, total still one after the second restart. Capture D's
   independent scan page requests, reserved capacities and checkpoint to prove
   C's limit did not consume D's budget; ordinary D1 alone cannot prove this.
   Observe C's committed
   checkpoint advancement for successfully covered work; it must survive
   reopen, not claim unsearched work was covered, and leave ordinary positions
   independent. On an unsuccessful admission/commit, require no advancement
   past that work. Compare against the eventual reviewed integration policy;
   this document chooses neither a cursor encoding nor a resume/skip policy
   for beyond-limit work. Without that policy/evidence, progress is NOT RUN.

## Blank evidence matrix

Copy this record for each tested revision/platform/fixture and each independent
limit run. Split rows further if assertions have different outcomes. Every
unexecuted case stays NOT RUN; fill all observation/evidence fields before PASS.
No helper result, CI badge or completed document can fill a runtime result.

| Case / parent criterion | Tested revision | Fixture / platform | Action | Expected result | Observed result | Evidence | PASS / FAIL / NOT RUN |
| --- | --- | --- | --- | --- | --- | --- | --- |
| R1 / 1 | — | — | Calls A/A2 in unlinked U while down; restart 1 | One conversation/link; A/A2 each accepted/delivered once in order | — | — | NOT RUN |
| R2 / 1 | — | — | Restart 2 on same state; replay same identity if supported | Same conversation; A/A2 totals each one; no duplicate answer | — | — | NOT RUN |
| P1-G / 2 | — | — | Guest call while down; both restarts | Proven inspected; no conversation/input/archive change; only refusal metadata log, no guest text | — | — | NOT RUN |
| P1-N / 2 | — | — | Non-call while down; both restarts | Proven inspected; no conversation/input/archive change or message artifact; no text in events/logs/plugins/store | — | — | NOT RUN |
| A1 / 3 | — | — | Scan archived Z containing no call | Proven inspected; still archived/unlinked; no conversation, open/unarchive or text retention | — | — | NOT RUN |
| T1 / 4 | — | — | Exhaust C thread budget only | One searched-range call accepted/delivered; capacities bounded; one content-free limit report | — | — | NOT RUN |
| M1 / 4 | — | — | Exhaust C message budget only | One searched-range call accepted/delivered; capacities bounded; one content-free limit report | — | — | NOT RUN |
| C1-progress / 1,4 | — | — | Observe commits/reopen after T1 and M1; unsuccessful work separately | Covered progress durable; no skipped failed/unsearched work; searched call total one after restart | — | — | NOT RUN |
| C1-traffic / 4 | — | — | Recover B1/B2, send B3 after either limit | L inputs once in order despite scan limit | — | — | NOT RUN |
| C1-isolation / 4 | — | — | Recover D1 and discover DA in unlinked D/U while C is limited | D1/DA each once; independent D scan requests/budget/checkpoint and ordinary cursors | — | — | NOT RUN |

Attach a run header with executor/date, tested commit/dirty state, configuration
digest, budgets, deadline, observer coverage, retained dependency/review gates,
and links to private raw and scrubbed public evidence. Record missing capability
or hold for each NOT RUN; for FAIL preserve evidence and stop that fixture's
sequence. Parent execution, review and landing remain with their existing owners.
