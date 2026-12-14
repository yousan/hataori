# Reminder, wake and worker-order provenance acceptance procedure

This is the documentation-only preparation for [#2468](https://github.com/yousan/hataori/issues/2468),
cut from [#1283](https://github.com/yousan/hataori/issues/1283). It maps each
of #1283's acceptance criteria to a synthetic fixture, a trigger, a binary
outcome and an observation point. It executes nothing. Every evidence row starts
**NOT RUN**, and an integration that merged source does not contain is marked
**NOT IMPLEMENTED**. Passing the merged helper tests does not complete #1283:
most helpers below are unwired, and helper completion does not prove that a
mark reaches a later wake, worker or reader.

The rules under test are [overview section 7.1](../design/overview.md#71-supervisor-agent),
*Text by others*, rule 4 ("What it leaves behind carries the mark") and the
paragraph *The answer comes back where it was asked*. This procedure adds no
propagation policy; where the design and this document differ, the design wins.

## Merged baseline and limits

Paths, wiring claims and selectors below were checked against merged main
`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`. Recheck all of them at the tested
revision: a later integration changes which rows are runtime evidence.

| Boundary | Merged source and tests | Wired at the baseline? |
| --- | --- | --- |
| Durable conversation marks, recorded before text is given | [store/outside.go](../../internal/store/outside.go) ([#881](https://github.com/yousan/hataori/issues/881), PR [#1012](https://github.com/yousan/hataori/pull/1012)) | Yes, for the paths #881 covers |
| Reminder creation records the setting turn's marks | `Reminders.remind` in [reminders.go](../../internal/supervisor/reminders.go) (`supervisor_reminders.outside`) | Yes |
| Open-reminder list: number and time only for a marked or unknown origin | [reminder_list_projection.go](../../internal/supervisor/reminder_list_projection.go), [tests](../../internal/supervisor/reminder_list_projection_test.go) ([#1478](https://github.com/yousan/hataori/issues/1478), PR [#1501](https://github.com/yousan/hataori/pull/1501)); `storedReminderOrigin`, `projectOpenReminders`, `OpenReminders` in [reminders.go](../../internal/supervisor/reminders.go), [tests](../../internal/supervisor/reminder_list_test.go) ([#2286](https://github.com/yousan/hataori/issues/2286), PR [#2294](https://github.com/yousan/hataori/pull/2294)) | Yes: every wake's open-reminder list |
| Due reminder text | `DueReminders` in [reminders.go](../../internal/supervisor/reminders.go) | Folds every due note into the wake being made, whatever its origin. A separate marked wake is **NOT IMPLEMENTED** |
| Partition by destination and clean/outside provenance | [wake_partition.go](../../internal/supervisor/wake_partition.go), [tests](../../internal/supervisor/wake_partition_test.go) ([#1454](https://github.com/yousan/hataori/issues/1454), PR [#1489](https://github.com/yousan/hataori/pull/1489)) | No; called only by the unwired materializer |
| Mark the destination before reading a group's text | [wake_materialize.go](../../internal/supervisor/wake_materialize.go), [tests](../../internal/supervisor/wake_materialize_test.go) ([#1587](https://github.com/yousan/hataori/issues/1587), PR [#1604](https://github.com/yousan/hataori/pull/1604)) | No |
| Proposal and interrupt outcomes keep the producing turn | [request_outcome_provenance.go](../../internal/supervisor/request_outcome_provenance.go), [tests](../../internal/supervisor/request_outcome_provenance_test.go) ([#1525](https://github.com/yousan/hataori/issues/1525), PR [#1546](https://github.com/yousan/hataori/pull/1546)) | No |
| Approved, confirmed worker orders retain outside origins monotonically | [worker_order_provenance.go](../../internal/supervisor/worker_order_provenance.go), [tests](../../internal/supervisor/worker_order_provenance_test.go) ([#1480](https://github.com/yousan/hataori/issues/1480), PR [#1502](https://github.com/yousan/hataori/pull/1502)) | No |
| Worker completion inherits retained order provenance | [worker_completion_provenance.go](../../internal/supervisor/worker_completion_provenance.go), [tests](../../internal/supervisor/worker_completion_provenance_test.go) ([#1588](https://github.com/yousan/hataori/issues/1588), PR [#1608](https://github.com/yousan/hataori/pull/1608)) | No |
| Routing to the conversation that set or made it, and to a worker's home | [conversation_reminders_test.go](../../internal/supervisor/conversation_reminders_test.go), [home_test.go](../../internal/supervisor/home_test.go) ([#878](https://github.com/yousan/hataori/issues/878)) | Yes, routing only; these tests carry no provenance |

### Retained gates

These holds stay with their owners. This document neither satisfies nor
replaces them.

- **#1525 completion hold.** PR #1546 merged, but the
  [reconciliation comment on #1525](https://github.com/yousan/hataori/issues/1525#issuecomment-7390647148)
  reopened it: the train receipt recorded failing full-suite tests, the
  exact merge-main CI run was cancelled, and the independent other-vendor or
  explicit Claude review and the Linux/macOS merge-result gates are missing.
  Rows that rely on `request_outcome_provenance.go` stay held until that issue
  is closed by its owner.
- **#1282 retained output and reads.** [#1282](https://github.com/yousan/hataori/issues/1282)
  is open. Its [delivery cuts](https://github.com/yousan/hataori/issues/1282#issuecomment-7624827400)
  leave its criteria to be checked when both #2249 and #2250 are merged.
  [#2250](https://github.com/yousan/hataori/issues/2250) is open and its
  PR [#2258](https://github.com/yousan/hataori/pull/2258) is an unmerged draft
  (head `bde9c0f02e542c01551aafd8e0a5561f2a01b574` when this was written). A
  reader that `read_thread`s a marked worker's turn is #1282's observation, not
  this one; the O rows below only record that it is held there.
- **#1283 itself.** Its dependencies #881/PR #1012 and #878 are merged or
  closed; #1282 is not. Independent, authority/privacy and provider reviews,
  protocol-version/golden checks, merge-result and actual-main gates stay with
  #1283 and the [merge gate](../testing.md#the-merge-gate).

## Fixture and evidence protocol

Use only disposable fixtures: a fresh state root and store per case, the fake
agent and fake chat surface of the package tests, and one synthetic scope
`S`. These are aliases, never production state, and no provider, browser,
chat service or real account is started. Outside text is a synthetic mark
record such as `{"kind":"message","id":"fixture-source"}` written through the
store's mark API. It is not a service capture: nothing here parses service
or agent output, so no capture is needed or may be invented.

Name the fixture threads by role, not by number:

- `OWN`, the supervisor's own thread; `CC`, a clean conversation; `CR`, the
  conversation that replaces `CM`'s session later in a case.
- `CM`, a conversation whose first turn is clean and whose later turn is
  marked by the synthetic outside text. Record the turn at which the mark was
  recorded: items `CM` produced before it are clean, items after it are
  marked.
- `W1`, a worker that `CM`'s marked turn orders; `W2`, a worker ordered only
  by `CC`; `W3`, a worker that `CM`'s clean first turn orders and that no
  marked turn ever orders; `W0`, an ordinary worker that no confined thread
  gave input. By *The answer comes back where it was asked*, `W1` and `W3`
  wake `CM`, `W2` wakes `CC` and `W0` wakes `OWN`; reminders and request
  outcomes wake the conversation that set or made them.
- Distinctive bytes per producer: `MARKED-NOTE` (reminder set by `CM`'s
  marked turn), `CM-CLEAN-NOTE` (set by `CM`'s clean first turn),
  `CLEAN-NOTE` (set by `CC`), `MARKED-OUT` (`W1`), `CLEAN-OUT` (`W2`, `W3`,
  `W0`). The presence of a byte string in a wake is a binary observation.
  Before each case, check from the event log that each trigger is routed to
  the destination the row names; a case whose routing differs is NOT RUN,
  not FAIL.

Bind every observation to its producer and its destination, never to "the
current conversation":

1. For each item that may reach a wake (a reminder, a turn end, a request
   outcome, a worker completion), record the producing thread, turn, session
   and conversation key, and the marks retained for that turn, at the time the
   item is created.
2. For each wake, record its key, its destination thread, the destination
   session's conversation key and generation, and the destination's marks
   before the wake is stored, after it is stored, and before its text is
   given. Save the exact wake text privately.
3. After a restart or a conversation replacement, record the same facts again.
   The producing turn's marks must be read from what was retained for that
   turn, not from the thread's session now.
4. Record PASS only when every row-specific condition holds. A missing
   observation or a skipped subcase stays NOT RUN with a hold; a wrong
   outcome is FAIL. Publish only aliases and digests, never wake text, notes,
   machine paths or account identifiers.

## Parent criteria map

| #1283 criterion | Helper rows | Integration rows | Control rows |
| --- | --- | --- | --- |
| C1. Marked reminders list number/time only until due; marked text is in its own wake, never folded with clean output. | H1, H2, H3 | I1, I2, I3 | K1, K2, K3, K4 |
| C2. An approved order from a marked conversation marks the worker and the recipients of its later completion. | H4, H5 | O1, O2, O3 | K5, K6 |
| C3. Restart/replacement tests prove an unrelated clean wake stays clean and removing attribution makes them fail. | H1, H2, H6 | R1, R2, R3, R4 | K1-K8 |

Request outcomes belong to rule 4 ("the text and the outcome of its
requests") and so to C1's "never folded" and C3. They are rows H6 and R3.

## Helper checks (merged source, not runtime integration)

These are binary oracles over normalized facts. They prove the helper's
contract, not that the daemon calls it. Selectors in a row live in its linked
test file.

| ID | Fixture and trigger | Existing selectors | Binary outcome |
| --- | --- | --- | --- |
| H1 | Stored reminder origins: clean (`[]`, `null`), marked, unknown, missing, malformed. List for the setting thread and for another reader. | `TestReminderListProjectionRestricted`, `TestReminderListProjectionClean`, `TestReminderListProjectionRetainsOriginFact`; `TestOpenReminderListStoredProvenance` | Only a known-clean origin listed to its own thread carries the note. Marked, unknown and other threads' entries have exactly `number` and `due` in JSON, and no source bytes in diagnostic output. |
| H2 | Marked reminders from `CM` and the own thread, then store close/reopen, conversation replacement, a later mark on the replacement, and closing the setting thread. | `TestOpenReminderListRetainsOriginAfterRestart` | Restricted entries stay number/time only after reopen and replacement; a later mark on the replacement does not hide the earlier clean note. This test also observes that one prepared due wake quotes both marked notes and the clean note: that is today's folding (I2, I3), not C1. |
| H3 | Clean and outside items for two targets, duplicates, conflicts, unknown provenance, replacement of the destination's conversation. | `TestWakePartitionSeparatesTargetAndProvenance`, `TestWakePartitionOriginSurvivesConversationReplacement`, `TestWakePartitionIdentityPartsAndDuplicates`, `TestWakePartitionRefusesConflictsAndUnknownFacts`, `TestWakePartitionEveryIdentityExactlyOnce`, `TestWakePartitionEmpty` (wake_partition_test.go); `TestMaterializeWakeGroupOrdering`, `TestMaterializeWakeGroupRefusesWithoutText` (wake_materialize_test.go) | No group mixes targets or clean and outside items; unknown never becomes clean; a conflicting identity refuses the whole batch. An outside group calls `Mark` before any `Read`; a clean group never calls `Mark`; any failure returns no text. |
| H4 | Approved and confirmed start/send facts from `CM` and `CC`, every arrival order, replay, reload, conflicting action reuse, unsorted or invalid history. | `TestWorkerOrderAdmission`, `TestWorkerOrderReplayConflicts`, `TestWorkerOrderMonotonicInterleavings`, `TestWorkerOrderIsolation`, `TestWorkerOrderInvalidHistory`, `TestWorkerOrderConflictingInterleavings`, `TestWorkerOrderUnsortedHistory` | Only approved, confirmed facts are retained. Every outside origin survives later clean orders, other conversations and reload; conflicts refuse without changing state; invalid history is unknown, never clean. |
| H5 | `W1` completion with retained outside orders, explicit clean/outside completions, mismatched scope/worker/turn/target. | `TestWorkerCompletionRetainsOrderProvenance`, `TestWorkerCompletionExplicitCleanAndOutside`, `TestWorkerCompletionRefusesUnknownOrMismatchedFacts` | A completion of a worker with any retained outside origin is outside, after reload too, and exposes no order origin. Mismatched or unknown facts refuse. |
| H6 | Proposal and interrupt requests from `CM` and `CC`, every terminal outcome, replacement, reload, replay, ID reuse, corrupt reload. Held by #1525. | `TestRequestOutcomeRetainsProducerAcrossReloadAndReplacement`, `TestRequestOutcomeCreationReplayAndIDConflicts`, `TestRequestOutcomeBindingAndTerminalReplay`, `TestRequestOutcomeUnknownProducerAndInvalidReloadRefuse`, `TestRequestOutcomeCorruptReloadBlocksOtherwiseValidOutcomeAndWake` | The outcome's wake item keeps the creating turn's provenance after replacement and reload. Replay is idempotent; ID reuse, outcome without creation and corruption refuse without changing state. |

## Integration checks (runtime)

Each row drives the daemon's supervisor path with the fixtures above. Only I1
runs over merged integration today; the rest wait for the integration that
#1283 owns, and have no selector until it exists.

| ID | Fixture and trigger | Binary outcome | Observation point | Status at baseline |
| --- | --- | --- | --- | --- |
| I1 | `CM` sets `CM-CLEAN-NOTE`, then `MARKED-NOTE`; `CC` sets `CLEAN-NOTE`. Before any is due, a clean turn end routed to each destination: `W3` to `CM`, `W2` to `CC`, `W0` to `OWN`. | `CM`'s wake lists `CM-CLEAN-NOTE` with its note and `MARKED-NOTE`'s reminder by number and time only. `CC`'s wake lists `CLEAN-NOTE` with its note and `CM`'s reminders by number and time only. `OWN`'s wake lists all three by number and time only. No wake text contains `MARKED-NOTE` before it is due. | Stored wake text and destination; `supervisor_reminders.outside` and owning thread of each row | Merged (H1, H2 cover the projection). Runtime wake text NOT RUN. |
| I2 | `MARKED-NOTE` comes due for `CM`. | It is given in a wake of its own whose items are all outside. The destination conversation's mark is recorded before the wake text is given. | Wake key and text; destination marks before/after the wake is stored and before it is given | NOT IMPLEMENTED: `DueReminders` folds due notes into the wake being made. |
| I3 | In one quiet period, all for the destination `CM`: a clean turn end of `W3` (`CLEAN-OUT`) and the due `MARKED-NOTE`. Repeat with `CM-CLEAN-NOTE` due at the same time. | Two wakes with distinct keys. The clean wake contains `CLEAN-OUT` (and `CM-CLEAN-NOTE`) and no `MARKED-NOTE`; the marked wake contains no clean item. Giving the clean wake records no new mark. | Per-wake text, key and destination; destination marks after each wake | NOT IMPLEMENTED |
| O1 | `CM` proposes a start of `W1`; a person approves; then `W1`'s turn ends with `MARKED-OUT`. | `W1` carries the mark from the approval on. Its completion wakes its home in a marked wake (I2's rule), and the home's conversation is marked before the text is given. | Approved order facts; `W1`'s retained provenance; completion wake key, text and destination marks | NOT IMPLEMENTED (H4, H5 unwired) |
| O2 | After O1, `CC` sends a clean, approved order to `W1`, so `CC` becomes `W1`'s home; `W1`'s next turn ends. | `CC`'s wake of that end is marked and `CC` is marked before its text is given: a later clean order removes no retained origin. | Same as W1, for `CC` | NOT IMPLEMENTED |
| O3 | A person reads `W1`'s marked turn from another conversation through `read_thread`. | Reader marked before the text is given. | Held by #1282 / #2250 / PR #2258 | NOT IMPLEMENTED here; observe under #1282 |

## Restart, replacement and clean controls

| ID | Fixture and trigger | Binary outcome | Observation point | Status at baseline |
| --- | --- | --- | --- | --- |
| R1 | Clean control: `W2`, ordered only by `CC`, ends; no marked item is pending for `CC`. Repeat after a daemon restart and after `CC`'s conversation is replaced. | The wake is one clean wake with `CLEAN-OUT`; `CC`'s marks are unchanged by it. The same holds when a marked item for another destination (`CM`) is pending at the same time. | Wake text; `CC`'s marks before and after | Today's clean path is merged; the "marked item pending elsewhere" variant is NOT IMPLEMENTED. NOT RUN. |
| R2 | Restart: stop the daemon after the marked wake of I2 or O1 is stored and before it is given; restart. Repeat with the stop after the mark is recorded and before the wake is stored. | The stored wake is given once under its key, still marked; the destination's mark exists before its text is given; no clean wake receives the marked item after restart. | Stored wake row, key, marks, accepted input count | NOT IMPLEMENTED |
| R3 | Request outcome: `CM` makes a proposal and an interrupt request; `CM`'s session is replaced by `CR` (clean); a person decides each. Repeat with `CC` as the maker. | Outcomes come back to the thread that made them. `CM`'s outcomes come in a marked wake and mark `CR` before their text is given; `CC`'s stay in a clean wake. | Decision events; wake text and key; `CR`'s marks | Routing merged (`TestDecisionsComeBackToTheirConversation`); provenance NOT IMPLEMENTED and held by #1525 |
| R4 | Conversation replacement: replace `CM`'s session after it set a reminder and made an order, before either comes back. Replace `W1`'s session before its turn ends. | The retained producing turn decides: `CM`'s reminder, outcome and order stay marked; `W1`'s completion stays outside. A newly marked replacement does not hide an earlier clean note (H2). | Retained provenance per producing turn; wake text and marks | Lists merged (H2); wakes NOT IMPLEMENTED |

## Causal controls

A control removes attribution or mixes clean and marked items in a disposable
copy of the source, reruns the named selector, and must see the named
assertion fail. Record the mutation, the selector and the failing message.
Revert the mutation; never commit it. A control that still passes means the
row's test proves nothing.

| ID | Mutation | Selector | Assertion that must fail |
| --- | --- | --- | --- |
| K1 | `storedReminderOrigin` returns `ReminderOriginClean` for every value. | `TestOpenReminderListStoredProvenance` | `structured list` mismatch in `checkOpenReminderList` for the marked, unknown and malformed subcases. |
| K2 | The list origin is read from the reader's current conversation marks instead of `supervisor_reminders.outside`. | `TestOpenReminderListRetainsOriginAfterRestart` | `check(older, conversation, self)` after the replacement and after the later mark on `replacement`. |
| K3 | `PartitionWakeItems` keys groups by target only (clean and outside mixed). | `TestWakePartitionSeparatesTargetAndProvenance` | `groups = ...; want ...` |
| K4 | `PartitionWakeItems` accepts `WakeProvenanceUnknown` as clean. | `TestWakePartitionRefusesConflictsAndUnknownFacts` | `incomplete attribution accepted` in subtest `missing unknown provenance`. |
| K5 | `projectWorkerCompletion` uses `event.Provenance` and ignores retained outside origins. | `TestWorkerCompletionRetainsOrderProvenance` | `lost inherited provenance` (and `lost origin %d`). |
| K6 | `reduceWorkerOrder` lets a later clean fact replace an earlier outside one, or `outsideOrigins` skips facts from another thread. | `TestWorkerOrderMonotonicInterleavings` | `origin lost or invented` |
| K7 | `outcomeWake` takes provenance from the replacement conversation instead of the creating producer. Held by #1525. | `TestRequestOutcomeRetainsProducerAcrossReloadAndReplacement` | `lost producer` for the outside-producer subtests. |
| K8 | `materializeWakeGroup` skips `Mark` for an outside group. | `TestMaterializeWakeGroupOrdering` | `read before durable mark` (outside subtest). |

I2, I3, O1, O2, R1's mixed variant, R2, R3 and R4's wake part have no
selector yet. Their integration must ship tests whose equivalent controls
fail: removing the producing-turn attribution must make a marked item reach a
clean wake, and mixing groups must make the I3 clean-wake check see
`MARKED-NOTE`. Record those selectors and controls when the integration
merges; until then these rows stay NOT IMPLEMENTED.

## Selector verification without running the checks

From the repository root, list the compiled tests without running their
bodies:

```sh
GOMAXPROCS=4 go test ./internal/supervisor -list \
  '^Test(ReminderListProjection|OpenReminderList|WakePartition|MaterializeWakeGroup|WorkerOrder|WorkerCompletion|RequestOutcome|DecisionsComeBackToTheirConversation)'
```

Match every selector above to an exact declaration in its linked file and in
the list. Check that every relative link resolves at the tested revision.
Listing is selector validation only, never a PASS for any row. A future
authorized helper run selects only those tests, for example:

```sh
GOMAXPROCS=4 go test -count=1 ./internal/supervisor \
  -run '^Test(ReminderListProjection|OpenReminderList|WakePartition|MaterializeWakeGroup|WorkerOrder|WorkerCompletion|RequestOutcome)' -v
```

Record command, subtests, skips, duration and raw output privately. These
commands replace none of the [merge gate](../testing.md#the-merge-gate)'s
checks or reviews.

## Initial evidence record

Tested revision: ______. OS / architecture: ______. Fixture aliases and
private evidence location: ______. Selector audit reference: ______.
Reviewer and date: ______.

| Row | Producer / destination facts | Wake keys, text digests and marks | Evidence / hold | Verdict |
| --- | --- | --- | --- | --- |
| H1 reminder list projection | | | | NOT RUN |
| H2 list after restart and replacement | | | | NOT RUN |
| H3 partition and mark-before-read | | | | NOT RUN |
| H4 worker order retention | | | | NOT RUN |
| H5 worker completion inheritance | | | | NOT RUN |
| H6 request outcome producer | | | #1525 completion hold | NOT RUN |
| I1 marked reminder listed by number/time | | | | NOT RUN |
| I2 due marked text in its own wake | | | Integration NOT IMPLEMENTED | NOT RUN |
| I3 no folding with clean output | | | Integration NOT IMPLEMENTED | NOT RUN |
| O1 approved marked order marks worker and home | | | Integration NOT IMPLEMENTED | NOT RUN |
| O2 later clean order keeps the mark | | | Integration NOT IMPLEMENTED | NOT RUN |
| O3 reader of a marked worker turn | | | #1282 / #2250 / PR #2258 | NOT RUN |
| R1 unrelated clean wake stays clean | | | Mixed variant NOT IMPLEMENTED | NOT RUN |
| R2 restart between mark, store and give | | | Integration NOT IMPLEMENTED | NOT RUN |
| R3 request outcomes after replacement | | | #1525; integration NOT IMPLEMENTED | NOT RUN |
| R4 producing turn decides after replacement | | | Wake part NOT IMPLEMENTED | NOT RUN |
| K1-K8 causal controls | | | | NOT RUN |

Overall helper evidence: **NOT RUN**. Overall runtime integration evidence:
**NOT RUN**. This preparation is not #1283's completion, and its criteria,
owners and gates are unchanged.
