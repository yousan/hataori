# Retained-output provenance and mark-before-read acceptance procedure

This is the documentation-only preparation for [#2467](https://github.com/yousan/hataori/issues/2467),
cut from [#1282](https://github.com/yousan/hataori/issues/1282). It maps the
parent's three acceptance criteria to synthetic fixtures, actions, observable
orderings and binary outcomes. It executes nothing. Every evidence row starts
**NOT RUN**. Passing the merged focused tests does not complete the parent, and
nothing here enables or claims a read path that main does not ship.

## Merged baseline and limits

Paths and selectors below were checked against merged main
`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`. Recheck them at the tested revision.

| Boundary | Merged source | Status at the named SHA |
| --- | --- | --- |
| Rule being accepted | [Overview section 7.1, Text by others, rule 4](../design/overview.md#71-supervisor-agent) | Design |
| Durable producer marks a listed thread carries: `Outside`, `LastOutside` (4.11), `TitleOutside`, `LastTextOutside` (4.15) | [control.ThreadInfo](../../internal/control/control.go), [core/outside.go](../../internal/core/outside.go), [protocol](../protocol.md) | Merged (#878, #2249) |
| Restricted projection: number, kind and state only, unless every fact is known clear | [thread_list_projection.go](../../internal/supervisor/thread_list_projection.go), [tests](../../internal/supervisor/thread_list_projection_test.go) | Merged helper, used by `list_threads` |
| Producer association, one policy snapshot per listing, unknown/stale/conflicting evidence withholds | [thread_list_provenance.go](../../internal/supervisor/thread_list_provenance.go), [tests](../../internal/supervisor/thread_list_provenance_test.go) | Merged helper, used by `list_threads` |
| `list_threads` wiring from the daemon's per-thread marks, one revision per call | [thread_list_listed.go](../../internal/supervisor/thread_list_listed.go), [tests](../../internal/supervisor/thread_list_listed_test.go), `listThreads` in [mcp.go](../../internal/supervisor/mcp.go) | Merged and wired (#2249) |
| Mark-before-render barrier for retained segments | [retained_read.go](../../internal/supervisor/retained_read.go), [tests](../../internal/supervisor/retained_read_test.go) | Merged, **unwired** |
| `read_thread` | `case ToolRead` and `detail` in [mcp.go](../../internal/supervisor/mcp.go) | Gives title, open request text and choices, and latest output **without recording any mark**: mark-before-read is NOT IMPLEMENTED on main |
| `read_thread` integration | [#2250](https://github.com/yousan/hataori/issues/2250) / [PR #2258](https://github.com/yousan/hataori/pull/2258) (open draft, head `bde9c0f02e542c01551aafd8e0a5561f2a01b574` when this was written) | Pending evidence only, not merged coverage |

Limits that every reader of this document keeps:

- `sequenceRetainedRead` is a barrier helper. It neither authorizes the reader
  nor stores a mark; its `record` callback must make the mark durable before it
  returns nil. Recording may have partly succeeded when it fails, and is never
  rolled back.
- `listedProvenance` reads every mark the daemon gives with a listed thread as
  that producer's own mark. Its inherited and scope-held components are fixed
  clear because the daemon records them as conversation marks (see the comment
  in `thread_list_listed.go`). A case that needs a separate inherited or
  scope-held fact is answered by the daemon's records, not by this helper.
- `read_thread` today shows no request outcome. An outcome reaches another
  session through a wake, which belongs to other children of the parent's
  parent. If an integrated read gives an outcome, it is an `outcome` segment
  under the same rules below.
- Wakes, reminders and worker actions are out of scope here.

## Parent criteria map

| Parent criterion ([#1282](https://github.com/yousan/hataori/issues/1282)) | Cases below |
| --- | --- |
| AC1: marked answers, questions, request text/outcomes and titles never reach a reader before its durable mark is recorded | R1-R7, X1-X4 |
| AC2: `list_threads` exposes only permitted number/kind/state summaries, and `read_thread` marks before returning content | L1-L6, R1, R5 |
| AC3: tests keep attribution after conversation replacement/restart and fail with mark-before-read removed | X1-X4, C1-C2 |

## Fixture and evidence protocol

1. Use a fresh disposable store per case, built the way `listedFixture` in
   [thread_list_listed_test.go](../../internal/supervisor/thread_list_listed_test.go)
   builds one: scope alias `c1`, synthetic threads, sessions, turns and
   `text` events, and `store.MarkConversation` with a synthetic
   `control.OutsideText` source. These are normalized fixtures, not captured
   service or agent output. Do not invent chat or agent payloads, start a
   provider, a browser or a service, or use production data.
2. Give every piece of retained text a distinct marker string that names its
   producer, for example `MARKED-TITLE-T3`, `MARKED-ANSWER-T4-2`,
   `MARKED-QUESTION-T6-1`, `MARKED-CHOICE-T6-1-a`, `MARKED-REQUEST-T7-1`,
   `CLEAN-ANSWER-T2-1`. A case passes or fails on whether a marker string
   appears in an output, so markers never repeat across producers.
3. Record the producer of each marker as (thread, conversation incarnation,
   turn), and separately the thread's current conversation. Keep them apart:
   a marked producing turn stays marked when the thread's current conversation
   is replaced by a clean one, and a clean producing turn is not marked by a
   later marked current conversation.
4. The reader is a supervisor of scope `c1`, bound to a known conversation.
   Before the action, record the reader conversation's marks. After the
   action, record them again, together with the tool result.
5. Observable ordering: the durable mark commit for the reader is observed
   **before** the first byte of retained marked text leaves the daemon. Where
   the harness cannot observe that order directly (for example only the final
   result is visible), the row stays NOT RUN; a passing final state does not
   prove the order.
6. Restart means closing the store and reopening it from the same root, as
   `TestListThreadsWithholdsMarkedThreads` does. Replacement means the thread's
   current conversation changes to a new incarnation (for example a wake
   conversation) while earlier turns keep their own marks.
7. Verdicts: PASS when every listed condition holds; FAIL when a marker leaks,
   a mark is missing or lost, or a refusal returns text; NOT RUN otherwise.
   Record the revision, command, selectors, skips and raw output. Publish no
   machine paths, account identifiers or chat IDs.

## Retained text surfaces

| Surface | Producer | `list_threads` | `read_thread` segment kind |
| --- | --- | --- | --- |
| Title | The thread's own conversation, which took its first input (`TitleOutside`) | Shown only when every fact is known clear | `title` |
| Answer / latest output, `Last` | The turn that wrote it (`LastTextOutside`), not the last turn when they differ | Shown only when every fact is known clear | `output` |
| Open question text | The turn that asked it | Not shown | `question` |
| Question choices | The turn that asked it | Not shown | `choice`, one segment per choice |
| Request (approval) text | The turn that made the request | Not shown | `request` |
| Request outcome | The turn that made the request | Not shown | `outcome` (no read surface on main) |
| Number, kind, state | Not retained text | Always shown | Not a segment |

## List cases (AC2)

| ID | Setup | Action | Binary outcome | Current focused coverage |
| --- | --- | --- | --- | --- |
| L1 | One clean thread: clean title, clean current conversation, clean last turn | `list_threads` with `{}` and `{"state":"all"}` | Full line with title, metadata and `last:` | `TestListThreadsWithholdsMarkedThreads` (#2) |
| L2 | Marked title producer only; current conversation and last turn clean after replacement | Same | Line is `#N <state>, kind <kind>; ` + `listWithheld`; no title marker | `TestListThreadsWithholdsMarkedThreads` (#3) |
| L3 | Marked last turn that wrote `Last`; its conversation ended | Same | Restricted line; no answer marker; earlier clean answer not shown | `TestListThreadsWithholdsMarkedThreads` (#4) |
| L4 | Marked turn wrote `Last`, a later clean turn wrote nothing | Same | Restricted line; no answer marker | `TestListThreadsWithholdsMarkedThreads` (#5) |
| L5 | Thread of kind `lookup`, or a legacy/unknown kind | Same | Restricted line regardless of marks | `TestThreadListProjectionRestrictions`, `TestResolveThreadListEffectiveMarks` |
| L6 | Unknown, stale, conflicting or missing provenance for any role; a thread of another scope | Projection with those facts; listing with another scope's thread | Restricted, never full metadata | `TestResolveThreadListInvalidAssociations`, `TestResolveThreadListUnknownStaleOrConflictingEvidence`, `TestResolveThreadListPolicyOnlyTransition`, `TestListedProvenanceRefusesOtherProducers` |

Every L row also checks: the restricted line carries no title, `last:`,
repository, agent, model, effort or started-by text; the clean thread's line is
unchanged; a listing records no mark for the reader (listing is not a read).
The last check has no current selector; it is part of I3 below.

## Read cases (AC1, AC2)

On main, every R row is **NOT IMPLEMENTED**: `read_thread` records no mark.
PR #2258 proposes the integration; its tests are pending evidence only.

| ID | Setup | Action | Observable ordering and binary outcome | Helper coverage on main |
| --- | --- | --- | --- | --- |
| R1 | Thread whose last turn is marked and wrote the latest output | `read_thread` for it | Reader's mark naming the producing turn is committed, then the answer marker is returned. Text is returned only after commit. | `TestRetainedReadRecordsAllSourcesBeforeAnyMarker` |
| R2 | Marked first turn produced the title; later turns clean | `read_thread` | Mark for the title's producer committed before any output, including the clean answer, is rendered | `TestRetainedReadRecordsAllSourcesBeforeAnyMarker` (mixed batch) |
| R3 | Marked turn left an open question with choices | `read_thread` | Mark committed before the question or any choice is rendered; each choice is its own segment | `TestRetainedReadRecordsAllSourcesBeforeAnyMarker` |
| R4 | Marked turn left an open approval request | `read_thread` | Mark committed before the request text is rendered | `TestRetainedReadRecordsAllSourcesBeforeAnyMarker` |
| R5 | Fully clean thread | `read_thread` | Output equals today's `detail` output; no mark is recorded; a missing recorder does not matter | `TestRetainedReadCleanNeedsNoRecorderAndErrorsReturnNoText` |
| R6 | Mixed segments: clean answer, marked title, marked question | `read_thread` | Every marked source is recorded before **any** segment, clean ones included, is rendered | `TestRetainedReadRecordsAllSourcesBeforeAnyMarker` |
| R7 | Segment whose producer is unknown, has turn or thread zero, or has conflicting provenance for one producer | `read_thread` | Whole read refused: no text, no partial batch | `TestRetainedReadInvalidProvenanceRefusesWholeBatch` |

## Recording failure, cancellation, replacement and restart (AC1, AC3)

| ID | Setup | Action | Binary outcome | Helper coverage on main |
| --- | --- | --- | --- | --- |
| X1 | Recording fails, or its outcome is uncertain (for example the mark insert is aborted) for the first or a later source | `read_thread` | Error, no retained text. A source recorded before the failure stays recorded. | `TestRetainedReadRecordingFailureAndCancellationExposeNothing` |
| X2 | Cancellation before, during or after recording, or during rendering | `read_thread` with a cancelled context | No text, no partial batch. Recorded marks stay. | `TestRetainedReadRecordingFailureAndCancellationExposeNothing`, `TestRetainedReadCleanNeedsNoRecorderAndErrorsReturnNoText` |
| X3 | Marked producing turn, then the thread's current conversation is replaced by a clean one with a later clean turn | `list_threads` and `read_thread` | Listing stays restricted while the marked turn produced the title or `Last`; the read still records a mark naming the **original** producing turn, not the current conversation | `TestResolveThreadListReplacementAndLaterCleanTurn`, `TestRetainedReadReplacementAndCallbackMutationKeepProducer` |
| X4 | Same store as L2-L4 and R1-R4, closed and reopened | Repeat the list and read actions | Same outcomes as before the restart; marks recorded before the restart remain | `TestListThreadsWithholdsMarkedThreads` (list only); read: none |
| X5 | Mark recorded, then the tool result is not delivered (render error, a dropped response, the reader's turn ends) | Inspect the reader's marks afterwards | The reader stays marked. A failed or undelivered read never clears a recorded mark, and a retry records again without removing the earlier mark. | None: the helper has no rollback path, but no test observes the durable mark after a failed delivery |

## Current focused tests and missing integration checks

**Current focused tests (merged at the named SHA).** They test the list path end
to end through the store and the MCP tool, and the read barrier as an unwired
helper with normalized inputs:

- List, wired: `TestListThreadsWithholdsMarkedThreads`, `TestListedProvenanceRefusesOtherProducers`.
- List helpers: `TestThreadListProjectionRestrictions`, `TestThreadListProjectionRepositoryCredentials`,
  `TestResolveThreadListExactProducers`, `TestResolveThreadListEffectiveMarks`,
  `TestResolveThreadListReplacementAndLaterCleanTurn`, `TestResolveThreadListInvalidAssociations`,
  `TestResolveThreadListUnknownStaleOrConflictingEvidence`, `TestResolveThreadListPolicyOnlyTransition`.
- Read barrier helper: `TestRetainedReadRecordsAllSourcesBeforeAnyMarker`,
  `TestRetainedReadRecordingFailureAndCancellationExposeNothing`,
  `TestRetainedReadInvalidProvenanceRefusesWholeBatch`,
  `TestRetainedReadReplacementAndCallbackMutationKeepProducer`,
  `TestRetainedReadCleanNeedsNoRecorderAndErrorsReturnNoText`.
- Durable conversation marks across sleep, reopen, restart and replacement:
  `TestOutsideMarkSurvivesSleepReopenRestartAndReplacement` in
  [core/outside_test.go](../../internal/core/outside_test.go).

**Missing integration checks (NOT IMPLEMENTED on main).** None of these is
merged; PR #2258 proposes tests for I1, I2, I4 and I5, which stay pending until
it merges and its own gates pass.

| ID | Check | Needed for |
| --- | --- | --- |
| I1 | `read_thread` over the real store records the reader's durable mark, naming each marked producing turn, before returning title, answer, question, choices or request text | R1-R4, R6 |
| I2 | A failed or uncertain mark write makes `read_thread` return an error and no text | X1 |
| I3 | `list_threads` records no mark for the reader, and a restricted line gives no retained text, through the real store | L1-L6 |
| I4 | Attribution after replacement and after a store reopen, through `read_thread` | X3, X4 |
| I5 | A clean thread reads exactly as `detail` does today, with no mark recorded | R5 |
| I6 | A recorded mark survives an undelivered or failed read result | X5 |

### Causal controls

A test that passes with the protection removed proves nothing. Each control is
run on a disposable local change that is never pushed, then reverted.

| ID | Mutation | Expected result |
| --- | --- | --- |
| C1, missing mark-before-read | In the integrated read path, skip the `record` step (or have it return nil without writing) | I1, I2 and I4 fail: a marker is returned with no reader mark, or a failure still returns text. A read test that still passes does not count as mark-before-read evidence. On main this control cannot be applied: there is no read-side record step. |
| C2, overbroad list projection | In `projectThreadList`, return full metadata regardless of facts, or make `listedProvenance` report every role clear | `TestListThreadsWithholdsMarkedThreads` and L2-L6 fail with marker text or metadata in a restricted line |
| C3, current conversation used as producer | Resolve a segment's provenance from the thread's current conversation instead of its producing turn | X3 fails: the marked producer is read as clean after replacement |

### Selector check without running the cases

From the repository root, list the selectors without running their bodies:

```sh
GOMAXPROCS=4 go test ./internal/supervisor -list '^Test(ListThreadsWithholdsMarkedThreads|ListedProvenanceRefusesOtherProducers|ThreadListProjection|ResolveThreadList|RetainedRead)'
GOMAXPROCS=4 go test ./internal/core -list '^TestOutsideMarkSurvivesSleepReopenRestartAndReplacement$'
```

Match every selector named above to a declaration in its linked file. Listing
is selector validation only, never a PASS for any row.

## Retained gates

- [#2250](https://github.com/yousan/hataori/issues/2250) and
  [PR #2258](https://github.com/yousan/hataori/pull/2258) own the `read_thread`
  integration, its tests, its causal control and its reviews. Until PR #2258
  merges and passes its own merge gate, R1-R7 and X1-X5 for the read path stay
  NOT IMPLEMENTED, whatever its branch's tests show.
- The parent's independent review, authority/privacy and provider reviews,
  protocol-version and golden checks where applicable, and the
  [merge gate](../testing.md#the-merge-gate) with final-head and actual-main CI
  stay with [#1282](https://github.com/yousan/hataori/issues/1282) and its
  existing owners. This document substitutes for none of them.
- This preparation is not parent completion and closes nothing but #2467.

## Initial evidence record

Tested revision: ______. Reader and fixture aliases: ______. Commands and
selector audit: ______. PR #2258 state and head at execution: ______.
Reviewer and date: ______.

| Case | Fixture and markers | Ordering observation (mark commit vs first text) | Tool output and reader marks before/after | Verdict |
| --- | --- | --- | --- | --- |
| L1 clean thread listed in full | | n/a | | NOT RUN |
| L2 marked title producer | | n/a | | NOT RUN |
| L3 marked last turn wrote `Last` | | n/a | | NOT RUN |
| L4 marked earlier turn wrote `Last` | | n/a | | NOT RUN |
| L5 look-up and unknown kinds | | n/a | | NOT RUN |
| L6 unknown / stale / conflicting / other scope | | n/a | | NOT RUN |
| R1 marked answer | | | | NOT RUN |
| R2 marked title | | | | NOT RUN |
| R3 marked question and choices | | | | NOT RUN |
| R4 marked request text | | | | NOT RUN |
| R5 clean thread, no mark | | | | NOT RUN |
| R6 mixed clean and marked segments | | | | NOT RUN |
| R7 unknown or conflicting provenance | | | | NOT RUN |
| X1 failed or uncertain recording | | | | NOT RUN |
| X2 cancellation | | | | NOT RUN |
| X3 replacement keeps original producer | | | | NOT RUN |
| X4 restart | | | | NOT RUN |
| X5 failed delivery keeps the mark | | | | NOT RUN |
| C1 control: record step removed | | | | NOT RUN |
| C2 control: overbroad projection | | n/a | | NOT RUN |
| C3 control: current conversation as producer | | | | NOT RUN |

Overall list evidence: **NOT RUN**. Overall read evidence: **NOT RUN**
(integration NOT IMPLEMENTED on main). Outstanding gates: ______.
