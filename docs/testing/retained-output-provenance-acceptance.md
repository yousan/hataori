# Retained-output provenance and mark-before-read acceptance

This reconciles the bounded list/read acceptance for
[#1282](https://github.com/yousan/hataori/issues/1282), following the preparation
in [#2467](https://github.com/yousan/hataori/issues/2467). The 2026-12-16
dependency release leaves no implementation prerequisite for this scope.
Unexecuted observations remain **NOT RUN**; absent surfaces remain
**NOT IMPLEMENTED**. This does not add a request-outcome read feature.

## Merged baseline and limits

Baseline: main `e35f94dcfb347876b2bf7a2031aa2c43814892d3`.
[#881](https://github.com/yousan/hataori/issues/881),
[#878](https://github.com/yousan/hataori/issues/878),
[#2249](https://github.com/yousan/hataori/issues/2249) and
[#2250](https://github.com/yousan/hataori/issues/2250) are closed.
[PR #2258](https://github.com/yousan/hataori/pull/2258) merged on 2026-12-16;
its read-side wiring is now baseline code, not pending integration.

| Boundary | Source | Status |
| --- | --- | --- |
| Rule being accepted | [Overview section 7.1, Text by others, rule 4](../design/overview.md#71-supervisor-agent) | Design |
| Durable listed marks: `Outside`, `LastOutside`, `TitleOutside`, `LastTextOutside` | [control.ThreadInfo](../../internal/control/control.go), [core/outside.go](../../internal/core/outside.go), [protocol](../protocol.md) | Merged |
| Restricted list projection and producer facts | [thread_list_projection.go](../../internal/supervisor/thread_list_projection.go), [thread_list_provenance.go](../../internal/supervisor/thread_list_provenance.go) | Wired by [thread_list_listed.go](../../internal/supervisor/thread_list_listed.go) |
| Mark-before-render barrier | [retained_read.go](../../internal/supervisor/retained_read.go) | Wired by `reading.gate` |
| Real-store `read_thread` integration | [thread_read.go](../../internal/supervisor/thread_read.go), [sessions.go](../../internal/supervisor/sessions.go), [mcp.go](../../internal/supervisor/mcp.go) | `reading.record` commits `store.MarkBound` before returning the detail to MCP for formatting |
| Durable mark transaction | [store/outside.go](../../internal/store/outside.go) | Marks the bound conversation and its open turn; preserves earlier sources |

The barrier is not authorization or a mark store. Its recording callback must
return success only after committing. Partial success is never rolled back
because a later step fails. List provenance uses the daemon's producer marks,
including inherited and scope-held sources recorded as conversation marks.

The shipped read gives the title, open request text and choices, and latest
output. It gives no request outcome or event history. Outcome sequencing has
helper coverage only; its read surface is **NOT IMPLEMENTED**. Wakes, reminders
and worker-order propagation stay in
[#1283](https://github.com/yousan/hataori/issues/1283). Separate ReadChat/MCP
chat-history work in [PR #1130](https://github.com/yousan/hataori/pull/1130)
does not supply evidence for this scope. These fixtures need no real provider
or chat service.

## Criteria and observation protocol

| Criterion | Cases |
| --- | --- |
| AC1: marked answers, questions, request text/outcomes and titles never reach a reader before its durable mark | R1-R7, X1-X5; outcomes have no shipped read surface |
| AC2: lists expose only permitted number/kind/state summaries; reads mark before returning text | L1-L6, I1-I3, I5 |
| AC3: attribution survives replacement/restart; removing mark-before-read fails the regression | X3-X5, I4, I6, C1-C3 |

Use isolated stores built by `listedFixture` or `readFixture`, distinct marker
strings, normalized threads/sessions/turns/events and `control.OutsideText`
sources. These fixtures are not service or agent payloads. Record producing
turns separately from current conversations. Replacement changes the current
conversation; restart closes and reopens the same store. Never use production
data or start a real provider for these cases.

Observe reader marks before and after each action. A listing leaves them
unchanged. Reading marked text records its original producing turn; a failed
mark returns no text. Observe ordering at the barrier's render callback:
every required record precedes every render, including clean segments in a
mixed batch. Integration tests assert durable state at tool return and after
reopen; they do not instrument socket delivery. Final state alone does not
prove wire ordering. Record commands, revision, selectors and skipped checks.
PASS means all stated observations hold; FAIL means leakage, missing/lost marks
or text on refusal; NOT RUN means the observation was not made. Publish no
machine paths, account identifiers or chat IDs.

## List and read cases

Selectors below are in [thread_list_listed_test.go](../../internal/supervisor/thread_list_listed_test.go),
[thread_list_projection_test.go](../../internal/supervisor/thread_list_projection_test.go),
[thread_list_provenance_test.go](../../internal/supervisor/thread_list_provenance_test.go),
[thread_read_test.go](../../internal/supervisor/thread_read_test.go) and
[retained_read_test.go](../../internal/supervisor/retained_read_test.go).

| Case | Fixture / action | Required result | Coverage |
| --- | --- | --- | --- |
| L1 | Clean thread; list with `{}` and `{"state":"all"}` | Existing full metadata and `last:` | `TestListThreadsWithholdsMarkedThreads` (#2) |
| L2 | Marked title conversation, then clean replacement and output | Number/kind/state and `listWithheld`; no title | Same (#3) |
| L3 | Marked last turn wrote output | Restricted; no answer | Same (#4) |
| L4 | Marked output producer, later clean turn wrote nothing | Restricted; no earlier output | Same (#5) |
| L5 | Lookup or unknown kind | Restricted regardless of other marks | `TestThreadListProjectionRestrictions`, `TestResolveThreadListEffectiveMarks` |
| L6 | Missing, unknown, stale or conflicting provenance; another scope | No retained metadata | `TestResolveThreadListInvalidAssociations`, `TestResolveThreadListUnknownStaleOrConflictingEvidence`, `TestResolveThreadListPolicyOnlyTransition`, `TestListedProvenanceRefusesOtherProducers` |
| R1 | Marked answer, later clean answer | Record original marked turn, then return output | `TestReadThreadMarksReaderBeforeGivingMarkedTurn` |
| R2 | Marked first-turn title, later clean turns | Record title producer before any render | `TestRetainedReadRecordsAllSourcesBeforeAnyMarker`; R1 fixture also traverses the title gate |
| R3 | Marked open question and choices | Record questioning turn before text or choices | `TestReadThreadMarksReaderForMarkedQuestion` |
| R4 | Open approval text with an event mark | Attribute to asking turn, not target running turn | `TestReadThreadOfApprovalThreadAttributesAskingTurn` |
| R5 | Fully clean thread | Existing `detail` output, no mark | `TestReadThreadWithoutMarkedTurnRecordsNothing` |
| R6 | Mixed marked and clean segments | All required records before any render | `TestRetainedReadRecordsAllSourcesBeforeAnyMarker` |
| R7 | Unknown/invalid/conflicting producer | Refuse unverifiable marked text; allow legacy unattributed text only while thread is unmarked | `TestRetainedReadInvalidProvenanceRefusesWholeBatch`, `TestReadThreadRefusesUnattributedOutputOfMarkedThread`, `TestReadThreadGivesUnattributedOutputOfUnmarkedThread` |

Every restricted list line excludes title, output, repository, agent, model,
effort and started-by metadata. `TestListThreadsDoesNotMarkReader` calls the
bound supervisor API through MCP for both list arguments, with initially clean
and already-marked readers. It checks the exact restricted worker line and
unchanged reader marks. A list is not a read.

| Case | Action | Required result | Coverage |
| --- | --- | --- | --- |
| X1 | Mark recording fails, including after a prior source succeeded | Error, no text; earlier records remain | `TestReadThreadGivesNothingWhenMarkingFails` (aborted insert), `TestRetainedReadRecordingFailureAndCancellationExposeNothing` (partial helper failure) |
| X2 | Cancel before/during/after recording or rendering | No partial result; recorded marks remain | `TestRetainedReadRecordingFailureAndCancellationExposeNothing`, `TestRetainedReadCleanNeedsNoRecorderAndErrorsReturnNoText` (helper only) |
| X3 | Replace marked producer conversation with clean one | Original producer remains authoritative | `TestReadThreadAttributesTurnAfterReplacementAndRestart`, `TestResolveThreadListReplacementAndLaterCleanTurn`, `TestRetainedReadReplacementAndCallbackMutationKeepProducer` |
| X4 | Close/reopen store, list/read again | Same restrictions and attribution | `TestListThreadsWithholdsMarkedThreads`, `TestReadThreadAttributesTurnAfterReplacementAndRestart` |
| X5 | Discard successful MCP result, reopen store, retry | Original producer and prior unrelated marks survive; retry removes neither | `TestReadThreadDiscardedResultKeepsMarkAfterRestart` |

X5 drops the result instead of delivering it to an agent and inspects durable
marks after reopening, before retrying. It does not simulate socket failure,
kill an agent or exercise provider delivery.

## Real-store integration evidence

I1-I6 now have wired coverage in `./internal/supervisor`; the additions for
this acceptance PR are I3 and I6. Existing attribution, failed-mark, clean-read
and replacement controls remain in place.

| ID | Observation | Selector |
| --- | --- | --- |
| I1 | Marked output, question/choices and approval text record original producing-turn mark before tool return | `TestReadThreadMarksReaderBeforeGivingMarkedTurn`, `TestReadThreadMarksReaderForMarkedQuestion`, `TestReadThreadOfApprovalThreadAttributesAskingTurn` |
| I2 | Aborted mark insert gives error and no text | `TestReadThreadGivesNothingWhenMarkingFails` |
| I3 | Restricted list text withheld; reader marks unchanged | `TestListThreadsDoesNotMarkReader` |
| I4 | Attribution after replacement and reopen | `TestReadThreadAttributesTurnAfterReplacementAndRestart` |
| I5 | Clean read equals existing detail, no mark | `TestReadThreadWithoutMarkedTurnRecordsNothing` |
| I6 | Mark survives discarded result, reopen and retry alongside earlier marks | `TestReadThreadDiscardedResultKeepsMarkAfterRestart` |

### Causal controls

Run each mutation separately with a disposable Go source overlay; the real
implementation remains unchanged. A test that passes with its protection removed proves nothing.

| ID | Mutation | Required failure |
| --- | --- | --- |
| C1 | Skip `reading.record` in the gate while reporting success | I1, I2, I4 and I6 fail on missing marks or text returned despite insert-refusal trigger |
| C2 | Bypass restricted facts in `projectThreadList` | `TestListThreadsWithholdsMarkedThreads` and `TestListThreadsDoesNotMarkReader` fail on metadata leakage |
| C3 | In `reading.turnMarked`, consult only current-conversation marks | `TestReadThreadAttributesTurnAfterReplacementAndRestart` and I6 fail after producer replacement |

## Execution record (2026-12-16)

Baseline: `e35f94dcfb347876b2bf7a2031aa2c43814892d3`; acceptance additions are
the tests in this PR. Executor: Codex thread for #1282.
PR #2258 was merged before execution. Fixtures use only disposable stores.

```sh
GOMAXPROCS=4 go test ./internal/supervisor -count=1
```

| Evidence | Result |
| --- | --- |
| L1-L6, R1-R7, X1-X4 selectors above | PASS within the coverage boundaries stated above |
| I1-I6, including list-without-mark and discarded-result/reopen | PASS |
| Barrier callback ordering, including title/outcome helper segments | PASS (helper observation, not socket delivery) |
| C1 skipped durable recording | PASS: all four selected read regressions fail (2.234s) |
| C2 unrestricted list projection | PASS: both selected list regressions fail (1.447s) |
| C3 current conversation substituted for producer | PASS: replacement and discarded-result regressions fail (1.096s) |
| Real socket delivery/cancellation/uncertain-commit simulation | NOT RUN |
| Request-outcome read surface | NOT IMPLEMENTED |

The unmodified package suite passed in 219.382s. The two new focused tests
also passed independently (0.934s). C1-C3 each ran with `GOMAXPROCS=4`,
`go test -overlay <mapping> ./internal/supervisor -run <selected tests> -count=1`;
the selected tests are the required failures in the control table. The
unmodified suite ran without an overlay. All 23 named selectors have declarations
and every relative document link resolves. `gofmt -l .`, `go vet ./...`
(with `GOMAXPROCS=4`) and `git diff --check` passed. These are local Linux
observations; final-head hosted OS results and independent reviews are recorded
on the PR, not inferred from this execution.

## Retained gates

This is bounded list/read acceptance, not a substitute for the parent's
independent, authority/privacy or provider reviews. Applicable protocol and
golden checks, final-head OS CI, the [merge gate](../testing.md#the-merge-gate)
and actual-main verification stay with existing owners. No runtime or protocol
code changes here. Where a Claude review is required, it waits on one. The
implementation worker does not merge; the landing thread owns the merge-result
and actual-main gates.
