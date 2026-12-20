# Stable reason-code presentation acceptance

Preparation for [#2488](https://github.com/yousan/hataori/issues/2488),
mapping [#1735](https://github.com/yousan/hataori/issues/1735). Inspected main:
`535f996824f4b026c9b490c6e990d573cebbd3ac` (2026-12-14).
This is a source inventory and an unexecuted acceptance procedure. Every evidence
row below is **NOT RUN**. Existing tests are references, not results of this
procedure; a missing runtime path or integrated check is **NOT IMPLEMENTED**.

The boundaries are [overview §5.2](../design/overview.md#52-chat-front-end-and-surface-driver)
and the event formats of [`docs/protocol.md`](../protocol.md). Merged children
supplied codes and catalog rendering for single producers:
[#1919](https://github.com/yousan/hataori/issues/1919) (PR #1933),
[#1961](https://github.com/yousan/hataori/issues/1961) (PRs #1970, #1977, #2012),
[#1962](https://github.com/yousan/hataori/issues/1962) (PR #2276),
[#1963](https://github.com/yousan/hataori/issues/1963) (PR #1975),
[#2291](https://github.com/yousan/hataori/issues/2291) and
[#2292](https://github.com/yousan/hataori/issues/2292) (PRs #2297, #2300),
[#2333](https://github.com/yousan/hataori/issues/2333) (PR #2341).
They do not establish complete parent acceptance.

## Isolation and language fixtures

Use a new disposable store and state directory per case, fake chat driver, fake
agent, captured logger and synthetic principals. Feed events through the
front end's event reader (`rowsFor`) or the in-process control API, never
a live service. No real account, bot, platform access, credential, deployment,
runtime change, test change or fixture change is part of this document's
delivery.

Every line in scope is posted in a scope's conversation (a thread, or a
command reply such as R15's `/stop`, which is private to the command's user but
still answers in that scope), so it follows
[`ScopeLanguage`](../../internal/chat/language.go): the scope's own entry wins
over the per-scope map, which wins over the instance language; empty is English.
A person's private language must not change a shared reason line.

| Case | Instance language | Scope language | Expected shared text |
| --- | --- | --- | --- |
| G0 | unset | unset | Existing English bytes |
| G1 | `en` | unset | Existing English bytes |
| G2 | unset | `ja` | Japanese |
| G3 | `ja` | `en` | Existing English bytes |
| G4 | `en` | `ja` | Japanese |
| G5 | `ja` | unset | Japanese |

A paired observation runs the same event or refusal (same code, same
parameters, same opaque `reason`) once under an English case and once under a
Japanese case, in two scopes of one front end, and compares complete line bytes,
not a substring. English expectations come from an independent baseline: the
English `reason` bytes in the retained protocol goldens and `docs/protocol.md`
lists, and each catalog's source inventory, never from the catalog under test.
Japanese expectations come from the committed `examples.json` of that catalog.

Opaque values pass through byte for byte in both languages: plugin names,
hook points and plugin reasons, reopen `detail` (an error's text), thread
numbers, unknown thread states, an uncoded producer `reason`, and agent or user
output. A known thread state is catalog-owned: `commandState` renders it from
`command.state.*` (for example `idle` as `待機中`), and only a state it does not
know passes through literally.
Use adversarial values for each: non-ASCII, quotes, newlines, Markdown, mentions
and template-like `{{.x}}` text. A value must not be translated, evaluated,
escaped differently by language, or used to infer a code. Where a consumer
already transforms a value the same way in every language, the oracle is that
existing presentation, not the raw input: R14 passes `reason` through
`verbatim` and `detail` through `readableDetail` (trims, repairs invalid UTF-8,
drops terminal output or replaces control characters with U+FFFD in a dialog,
cuts at `maxDetail` with a note, and handles dialog `> ` quoting), as
[`startfail_test.go`](../../internal/chat/startfail_test.go) and
[`startreason_test.go`](../../internal/chat/startreason_test.go) require; R14c
quotes the effort with `strconv.Quote`, as
`TestUnknownEffortStartsNothingAndSaysWhatIsAllowed` expects. Such a
value must equal its G0 rendering byte for byte under every G case.

## Parent criterion map

| #1735 criterion | Isolated setup and action | Binary expected result | Observation point / cases |
| --- | --- | --- | --- |
| 1: same normalized reason English in one scope, Japanese in another; default English compatible | Run every implemented producer row below under G0–G5 with identical inputs; pair two scopes per front end | Japanese cases equal the recorded Japanese example; every English case equals the independent English baseline byte for byte | Fake driver posts / rendered rows; R1, R3, R4, R9 rows; O1–O6 |
| 2: no catalog or service/agent dispatch in core and runner; free-form output opaque | Source-boundary checks over core and runner; adversarial opaque values through each consumer | Core/runner import no catalog and hold no Japanese (S8, S11). Dispatch boundary, no existing test: on the executed head, `git grep -n -i -E 'discord|slack|msteams|"teams"|claude|codex' -- 'internal/core/*.go' 'internal/runner/*.go' ':!*_test.go'` prints nothing, and `go list -deps ./internal/core ./internal/runner` lists no `internal/chat`, `internal/surface/<service>` or `internal/agent/<agent>` package (both empty on the inspected main); any output is FAIL; opaque values equal their input, or their existing language-independent G0 rendering where the consumer already transforms them (R14, R14c's effort), in every language | S8, S11; O5 |
| 3: decisions and negative controls unchanged; unknown codes use bounded generic fallback | Inject per-producer codes outside each consumer's accepted set, missing/extra parameters and uncoded events; replay decision fixtures | Unknown nonempty code renders that producer's generic entry, never the stored English or a guessed entry; every decision fixture keeps its outcome, order and counts | O4, H1–H3, D1–D6, N1–N6 |
| 4: public format change has version, docs, goldens; old history kept | Compare retained golden directories, `SUMS` and protocol text against the version table below | Each change sits in its recorded version; earlier directories and their checksums are unchanged | S10; H1–H3 |

## Producer inventory

Status words: **implemented** (code reaches presentation on inspected main),
**opaque by contract** (the protocol says this producer gives no code),
**pending** (an open PR owns it), **NOT IMPLEMENTED** (no path on main).

| ID / producer | Code and parameters | Durable representation | Consumer | Existing selectors | Status |
| --- | --- | --- | --- | --- | --- |
| R1: failed approved proposal ([`proposalOutcome`](../../internal/core/proposal.go)) | `plugin_stopped` {`plugin`, `point`}; `not_allowed`, `channel_disabled`, `no_thread`, `unknown_agent`, `unknown_effort`, `input_copies`, `no_input` (4.12); `scope_machine_forbidden`, `machine_not_configured`, `machine_refused`, `supervisor_thread_open` (4.19) | `proposal_answered` event `reason`, `reason_code`, `reason_params` | [`proposalDone`](../../internal/chat/show.go) → [`proposalReason`](../../internal/chat/proposal_reason.go), catalog [`actionreason.json`](../../internal/chat/textcatalog/data/actionreason.json) | S1, S7, S8, S10 | Implemented: the reason, and the surrounding `Approved by …, but proposal N was not sent: …` wrapper (#3011) from `question.proposal.failed` and `question.result.*` in [`question.json`](../../internal/chat/textcatalog/data/question.json), in the scope's language, the English wrapper as the fallback |
| R2: failed deferred proposal ([`deferred_proposal.go`](../../internal/core/deferred_proposal.go)) | `deferred_changed` (4.24); no parameters; reason text `deferred authorization or target changed` | `proposal_answered` with `deferred`, `reason`, `reason_code` (4.24); one written before 4.24 has `reason` only | [`proposalDone`](../../internal/chat/show.go) deferred branch → [`proposalReason`](../../internal/chat/proposal_reason.go) when the event has a code; `d.Reason` verbatim when it has none | S1 (`TestProposalDoneRendersReasonCodes`, `TestProposalDoneDeferredReason`), S7, S10; producer: `TestDeferredProposalDecisionPreservesOutcomeAndDecider` | Implemented: the reason, and the surrounding `Deferred instruction N was not queued: …` wrapper (#3011) from `question.proposal.deferred_not_queued`, as R1's; the outcome word in it is opaque |
| R2b: undecodable deferred record ([`deferred.go`](../../internal/core/deferred.go) `transitionTx`, `undecodableDeferredReason`; `RevalidateTx` in `deferred_proposal.go`) | None; English `stored deferred instruction could not be decoded` | `deferred_sends.reason` only; an open proposal is set `cancelled` with no `proposal_answered` event | None in chat | None | Stored only, no presentation: out of the chat consumers; recorded so it is not mistaken for R2 |
| R3: reopen refusal ([`reopen.go`](../../internal/core/reopen.go), [`workspace_machine.go`](../../internal/core/workspace_machine.go)) | 18 codes in [`reopenReasonIDs`](../../internal/chat/reopen_reason.go); parameters `state`, `thread`, `detail` | None on the wire: `control.ReopenRefused` `Code`/`Params` stay in process; the reply is keyed once in `chat_notices` | [`reopenRefusedText`](../../internal/chat/reopen_reason.go) wrapped by `thread.reopen.refused` | S2, S7, S8 | Implemented. A press after restart asks the core again and gets a fresh code; no stored code is replayed |
| R4: held machine action refused on replay ([`heldRefusalReason`](../../internal/core/away.go)) | `unauthorized`, `not_open`, `changed`, `unsafe`; no parameters | `machine_action` event `reason_code` (4.16); `machine_held_actions.reason` keeps the English text only | [`heldRefusedNotice`](../../internal/chat/held_reason.go) | S3, S7, S8, S10 | Implemented |
| R5: uncoded refusals: withdrawn `initial input` (core `away.go`), `pending input` and queued answer (runner [`runner.go`](../../internal/runner/runner.go) `revalidatePending`, [`away.go`](../../internal/runner/away.go) `refusePendingAnswerTx`) | `answer_not_accepted`, `answer_withdrawn`, `pending_withdrawn`, `initial_withdrawn` (core `QueuedRefusalReason`, #2904) | `machine_action` `reason` and, since 4.23, `reason_code`; `refusePendingAnswerTx` also sets `machine_held_actions.state`/`reason` (English, no code) when the answer was held | `heldRefusedNotice` renders the code from `actionreason.held.*` in the scope language; an event without a code keeps `reason` unchanged | S3 (`TestQueuedRefusalNoticeFollowsScopeLanguage`, `runner refusal before codes` case) | Implemented (#2904) |
| R6: pending notice per thread/absence (core `away.go`) | None on main | `machine_action` `state: pending`, fixed English `reason` | `rowsFor` prints `d.Reason`; [`pendingReasonText`](../../internal/chat/pending_reason.go) has no caller | S5, S7 | Pending: PR #2432 proposes `reason_code: machine_unavailable` and chat wiring |
| R7: incoming attachment skip ([`attachments.go`](../../internal/attachments/attachments.go), core [`attachments.go`](../../internal/core/attachments.go)) | 17 `attachmentreason.skip.*` codes in [`control/attachments.go`](../../internal/control/attachments.go); no parameters | `input_attachments.reason_code` column; `input`/`answer` event `files[].reason_code` (4.18) | Agent input text from `control` (English, not presentation). [`attachmentReasonText`](../../internal/chat/attachment_reason.go) has no runtime caller | S4, S7, S9, S10 | Codes durable; chat presentation NOT IMPLEMENTED. See note A |
| R8: whole input refused for file copies (`errInputCopies`) | Proposal path: R1 `input_copies`; catalog `attachmentreason.refused.copies` | None beyond R1 | No caller of `attachmentreason.refused.copies` | S4, S7 | NOT IMPLEMENTED outside R1 |
| R9: plugin stop lines (`control.Stopped` error) | No code: structural (`Stopped`, `Failed`) selects `pluginstop.stopped`/`failed`/`unknown`; parameters `plugin`, `reason` | Live error; only the rendered outbox row persists | [`stoppedNotice`](../../internal/chat/pluginstop_text.go) at `refuseStopped` (wrapper `command.new.refused`), follow-up and conversation calls (`pluginstop.not_sent`) | S6, S7 | Implemented |
| R10a: own supervisor `unavailable` failure and recovery (`turn_ended`) | Reason word `unavailable`; parameter `detail` (provider words) | `turn_ended` event; deduplication and recovery read from the event log | `rowsFor` calls [`supervisorAvailability`](../../internal/chat/availability.go) before `failureLine`: `supervision.unavailable`, `supervision.unavailable_detail`, `supervision.available_again` in [`supervision.json`](../../internal/chat/textcatalog/data/supervision.json) | S13 | Implemented, scope language; `detail` verbatim |
| R10b: supervisor `limit` failure (`turn_ended`) | Reason word `limit` | `turn_ended` event; the supervisor's waker records the stop | `supervisorAvailability` returns handled with no line for the own/talk supervisor thread; the one notice is [`supervisor.LimitStopped`](../../internal/supervisor/limit.go) (`LimitPassed`, `LimitHeld`), English constants | None for language | Separate notice path; its localization is NOT IMPLEMENTED and stays with the parent |
| R10c: other turn failure and stop lines (`turn_ended` failure) | Agent outcome reason words (`unavailable` outside the own supervisor, `limit` outside a supervisor thread, `login`, `crashed`, empty, other) | `turn_ended` event; for `Stopped by <person>.`, reason `interrupted` or `stopped`, the event's `turn`, and `turns.stopped_by` of that turn (`stoppedBy`) | `failureLine` and `rowsFor` in [`show.go`](../../internal/chat/show.go): catalog `thread.failure.*` and `thread.stopped` in [`thread.json`](../../internal/chat/textcatalog/data/thread.json) in the scope's language, the English lines as the fallback; `failureDetail` puts `detail` below | S21 | Lines implemented (#3003); an unknown reason word, the person's name and `detail` are opaque, and remaining runner reasons stay with the parent |
| R11: accepted input not delivered ([`pending.go`](../../internal/session/pending.go) `KindInputFailed`) | None; `reason` is one of the fixed words `not delivered`, `the window took no input`, `interrupted` | `input_failed` event (since 3.42) with `reason`, optional `text` and caller fields; [`4.19.jsonl` (event-input_failed.json)](../../internal/wire/testdata/protocol/4.19.jsonl) | `rowsFor` in [`show.go`](../../internal/chat/show.go): catalog `delivery.input_failed`, `delivery.input_failed_text` in [`delivery.json`](../../internal/chat/textcatalog/data/delivery.json) in the scope's language, English `The input was not delivered: …` plus the input text as the fallback | S14 | Wrapper implemented (#3001); the fixed `reason` words are neither coded nor localized and stay with the parent |
| R12: terminal handoff waiting ([`step.go`](../../internal/session/step.go) `agent.InputWaiting`) | None; `reason` is the adapter's words for a person | `input_waiting` event (since 3.43) with `reason`; [`4.19.jsonl` (event-input_waiting.json)](../../internal/wire/testdata/protocol/4.19.jsonl) | `rowsFor`: catalog `delivery.input_waiting` in the scope's language, English `The message is waiting: …` as the fallback | S14 | `reason` opaque; wrapper implemented (#3001) |
| R13: refused Stop button press ([`stopbutton.go`](../../internal/chat/stopbutton.go) `pressStop`) | None; the core's `control.ErrNotInterrupted` error text as `reason` | Live error; the reply is keyed once in `chat_notices` (`<key>:<presser>:refused`) and posted through the outbox | [`stopRefusedText`](../../internal/chat/stopbutton.go): `thread.stop.refused` in the scope language, English `Nothing was stopped: <reason>.` on a language or catalog error | S15 | Implemented; `reason` opaque |
| R13b: accepted Stop button press ([`progress.go`](../../internal/chat/progress.go) `lineRows`, [`stopbutton.go`](../../internal/chat/stopbutton.go) `stoppingText`) | None: the line changes once the turn is recorded as stopped (`f.stopped`) | The stop recorded for the turn; the progress line's outbox edit row | English constant `Stopping the turn.`; catalog `thread.stop.stopping` in [`thread.json`](../../internal/chat/textcatalog/data/thread.json) has no chat caller | S18 (current English edit only) | NOT IMPLEMENTED |
| R14: thread start failure ([`frontend.go`](../../internal/chat/frontend.go) `startFailure`, `failedRow`, `failedText`) | None; `reason` (without `start: `) and `detail` are the workspace's or agent's words; `trust` names files | `state` event `creating` → `failed` with `reason`, `detail`, `trust`; a synchronous start error with no event persists only its outbox row | `rowsFor` `state` and the start reply: English `This thread could not start: ` + newline + `verbatim(reason)`, then the readable detail. Catalog `thread.start.failed` in [`thread.json`](../../internal/chat/textcatalog/data/thread.json) has no chat caller | S6, S17 (current English presentation only) | `reason`/`detail` opaque; wrapper NOT IMPLEMENTED |
| R14b: message refused in a failed thread ([`failedreply.go`](../../internal/chat/failedreply.go) `failedReply`, `failedReplyMessage`) | None; R14's recorded `reason`/`detail`/`trust` when the failure is recorded, nothing otherwise | A `chat_notices` row keyed by the message and an outbox reply row, written only while the thread is still `failed` | `failedLine` (`thread.start.nothing_sent`) and `newThreadLine` (`thread.start.new_thread`) in the thread's scope language, around R14's start-failure text | S19 | Wrappers implemented; R14's inner line as R14 |
| R14c: start refused before a thread exists ([`frontend.go`](../../internal/chat/frontend.go) `start`, `refuseEffort`) | None: a targeted machine start refused with `session.ErrRefused`/`surface.ErrRefused` posts `startErr.Error()` (opaque); an unknown effort posts the quoted effort and the allowed list. R9 covers the plugin-stopped refusal (`refuseStopped`) | No thread or event: one outbox row keyed by event 0 and the trigger's number | English `Nothing was started: ` + error text, or `Nothing was started: effort "<x>" is not one of <list>.`; no catalog entry | S20 (current English replies only) | NOT IMPLEMENTED |
| R15: `/stop` command replies ([`commands.go`](../../internal/chat/commands.go) `stopTurn`) | No reason code: the core's result selects `command.stop.not_thread`, `pending`, `not_interrupted`, `error`, `stopped`, `not_running`; parameters `thread` and, for `not_running`, `state` (via `commandState`). `ErrForbidden` posts nothing; `error` hides the error, which goes to the log | Live result; the command's execution marker `stop:<id>` stops it once but is deleted on the generic `error` outcome so a redelivery retries; its reply is a notice keyed by the command id, posted through the outbox | [`commandLine`](../../internal/chat/command_text.go) in the channel's scope language, English constant on a language or catalog error | S16 | Implemented |

Note A (resolved by [PR #2550](https://github.com/yousan/hataori/pull/2550),
fixing [#2549](https://github.com/yousan/hataori/issues/2549)): the
[protocol `input` text](../protocol.md#event-input) agrees with
`attachmentReasonText`: an uncoded skipped file's stored `reason` is shown
unchanged, never translated or classified into a code. An unknown non-empty
code uses the generic reason. The runtime consumer does not exist yet;
O2/H1 for R7 still require integration evidence and remain NOT RUN.

## Paired observations

| ID | Setup and action | Binary expected result |
| --- | --- | --- |
| O1: known code, both languages | For each code of R1, R3, R4 (and R6/R7 once wired), render under G1 and G4 in two scopes of one front end | Each complete line equals the bytes composed from separately recorded wrapper and reason bytes, both from one event/refusal. R1: the `question.proposal.failed` entry of `question/examples.json` in that language with `result` replaced once by the `question.result.not_sent` (or `.not_started`) entry and `reason` by the reason's `actionreason/examples.json` entry. R3: the `thread.reopen.refused` entry of `thread/examples.json` in that language with `reason` replaced once by the `reopenreason/examples.json` entry. R4: the `actionreason.held.refused_notice` entry in that language with `reason` replaced once by the held reason's entry. A reason example alone is never the expected line; the English composition also equals the independent baseline above |
| O2: default English compatibility | Same inputs under G0 and G3 | Bytes equal the pre-code English line, including R1's wrapper and trailing period, R4's `Queued machine action refused: ` prefix, R3's `Not reopened: ` prefix, R11/R12's `The input was not delivered: `/`The message is waiting: ` lines, R13's `Nothing was stopped: <reason>.`, R13b's `Stopping the turn.`, R14's `This thread could not start: ` line, R14b's reply, R14c's `Nothing was started: ` replies, R15's `/stop` replies |
| O3: parameters | R1 `plugin_stopped`, R3 `not_closed`/`other_supervisor`/`*_failed`/`unreadable`, R9 stopped/failed, R10a `detail`, R13 `reason`, R15 `thread` and an unknown `state` with adversarial values; a known R15 `state` renders its `command.state.*` entry (S16) | Each value appears once, literally, in both languages; nothing evaluated |
| O4: unknown nonempty code | Per producer, codes outside its own accepted set. R1 (short names in `proposalReasonIDs`): `no_such_code`, R4's `unsafe`, the catalog ID `actionreason.proposal.not_allowed`; `plugin_stopped` with a missing or an extra parameter. R3 (`reopenReasonIDs`): `no_such_code`, R1's `not_allowed`, `reopenreason.unknown`. R4 (`heldReasonIDs`): `no_such_code`, R1's `plugin_stopped`, `actionreason.held.unsafe`. R6 (`pendingReasonIDs`): `no_such_code`, R4's `not_open`. R7 (valid codes are the catalog IDs in `attachmentReasonCodes`, e.g. `attachmentreason.skip.unsupported_type`, which renders as itself): the short name `unsupported_type`, `attachmentreason.unknown`, R1's `not_allowed`. `attachmentreason.refused.copies` is in that set and renders its own entry, so it is not an unknown case | R1 `actionreason.proposal.unknown`, R3 `reopenreason.unknown` in `thread.reopen.refused`, R4 `actionreason.held.unknown`, R6 `pendingreason.unknown`, R7 `attachmentreason.unknown`; stored English never shown in its place. A code in the producer's own set renders its own entry (O1), not the generic one |
| O5: opaque text | Uncoded R4/R5 `reason`, uncoded (before 4.24) R2 deferred reason, R9 plugin reason, R10a provider `detail`, R11 input `text`, R12 `reason`, R13 core refusal `reason`, R14/R14b start `reason`/`detail`, R14c refusal error text and effort, agent/user output | Each value's bytes in the line equal its G0 rendering (the raw input, except R14's `verbatim`/`readableDetail` output and R14c's `strconv.Quote` of the effort) in G0–G5; Japanese case changes only catalog-owned words |
| O6: language errors | Invalid language in a disposable configuration | R1/R3/R4/R9/R13/R14b/R15 fall back to English; `attachmentReasonText`/`pendingReasonText` return an error without echoing the language. Record any integrated caller's behavior; none exists on main for the latter two |

## Replay, restart and protocol history

| Version | Change | Retained golden |
| --- | --- | --- |
| before 4.12 | `proposal_answered` `reason` only | [`4.11.jsonl` (event-proposal_answered.json)](../../internal/wire/testdata/protocol/4.11.jsonl) |
| 4.12 | `proposal_answered` `reason_code`, `reason_params` | [`4.12.jsonl` (event-proposal_answered.json)](../../internal/wire/testdata/protocol/4.12.jsonl) |
| before 4.16 | `machine_action` `reason` only | [`4.15.jsonl` (event-machine_action.json)](../../internal/wire/testdata/protocol/4.15.jsonl) |
| 4.16 | `machine_action` `reason_code` for refused held actions | [`4.16.jsonl` (event-machine_action.json)](../../internal/wire/testdata/protocol/4.16.jsonl) |
| before 4.18 | `files[].reason` only | [`4.17.jsonl` (event-input.json)](../../internal/wire/testdata/protocol/4.17.jsonl) |
| 4.18 | `input`/`answer` `files[].reason_code` | [`4.18.jsonl` (event-input.json)](../../internal/wire/testdata/protocol/4.18.jsonl), [`4.18.jsonl` (event-answer.json)](../../internal/wire/testdata/protocol/4.18.jsonl) |
| 4.19 | four new `proposal_answered` codes | [`4.19.jsonl` (event-proposal_answered.json)](../../internal/wire/testdata/protocol/4.19.jsonl) |
| pending | `machine_action` pending `reason_code` | PR #2432 at its head proposes 4.20; not merged. Its number is that PR's; recheck before execution and do not renumber |
| 4.23 | `machine_action` `reason_code` for withdrawn or unaccepted queued input and answers | [`4.23.jsonl` (event-machine_action-withdrawn.json)](../../internal/wire/testdata/protocol/4.23.jsonl) |
| 4.24 | `proposal_answered` `deferred_changed` for a failed deferred proposal | [`4.24.jsonl`](../../internal/wire/testdata/protocol/4.24.jsonl) |

All merged versions above are listed in
[`SUMS`](../../internal/wire/testdata/protocol/SUMS). Reopen codes (R3) have no wire
representation. A plugin stop (R9) crosses the wire only as the `stopped` error
(since 3.18; [`4.19.jsonl` (response-error-stopped.json)](../../internal/wire/testdata/protocol/4.19.jsonl))
with its message; decoding does not restore the structural `Stopped`/`Failed`
fields, so a remote caller cannot select `pluginstop.*` from it.

The retained goldens are never edited. Several of them take a different
consumer branch from the one a reason-code check needs: the 4.11, 4.12 and
4.19 `proposal_answered` goldens carry `"deferred":9`, so `proposalDone` takes
the deferred branch (R2): it prints the 4.11 golden's uncoded `reason`
verbatim, and since 4.24 renders the 4.12 and 4.19 goldens' coded reason
through `proposalReason` inside R2's wrapper, not R1's. Those two
goldens are synthetic encodings: no core before 4.24 wrote a code on a
deferred proposal, so this is no replay change of real history; the 4.15
`machine_action` golden is `"state":"pending"`, which `rowsFor` prints
verbatim (R6) and which never reaches `heldRefusedNotice`. H1–H3 therefore use
derived event data, built in the test fixture from a copy of the golden's
`event.data` with exactly the transformation listed, and also replay each
golden unchanged as its own branch check.

| Derived case | Source golden | Transformation of the copied `event.data` | Branch it reaches |
| --- | --- | --- | --- |
| P0 | 4.11 `event-proposal_answered.json` | none | R2 deferred branch: `reason` `not allowed` verbatim |
| P1 | 4.11 `event-proposal_answered.json` | delete `deferred` | R1 failed branch, no code |
| P2 | 4.12 and 4.19 `event-proposal_answered.json` | delete `deferred` | R1 failed branch, `plugin_stopped` with `plugin`, `point` |
| P3 | 4.19 `event-proposal_answered.json` | delete `deferred`; set `reason_code` to `no_such_code`, keep `reason_params` | R1 failed branch, unknown code |
| M0 | 4.15 `event-machine_action.json` | none | R6 pending: `reason` verbatim |
| M1 | 4.16 `event-machine_action.json` | delete `reason_code` | R4 refused, no code (pre-4.16 shape of a refusal) |
| M2 | 4.16 `event-machine_action.json` | none | R4 refused, `not_open` |
| M3 | 4.16 `event-machine_action.json` | set `reason_code` to `no_such_code` | R4 refused, unknown code |
| F1 | 4.17 `event-input.json` | none | R7 `archive.zip` with `reason` only (note A) |
| F2 | 4.18 `event-input.json`, `event-answer.json` | none | R7 `attachmentreason.skip.unsupported_type` |
| F3 | 4.18 `event-input.json` | set `files[1].reason_code` to `unsupported_type` | R7 unknown code |

| ID | Setup and action | Binary expected result / observation |
| --- | --- | --- |
| H1: historical uncoded replay | Append P0, P1, M0, M1, F1 to a fresh store; start the front end and let it catch up under G0 and G4 | P0 and M0 post their stored `reason` byte-identical in both cases. P1: R1 generic reason (`actionreason.proposal.unknown`) in the scope language. M1: the stored `reason` unchanged inside the localized held wrapper. F1: per note A once a consumer exists. No code is inferred from English |
| H2: coded replay and restart | Append P2, M2, F2; render; close and reopen store and front end; replay from the start cursor | Each line equals O1 for its code and language; same bytes before and after restart; one row per event; attachment codes survive store reopen (S9) |
| H3: unknown code on replay | Append P3, M3, F3; render; restart as H2 | O4 generic text for each producer, the same before and after restart; the stored `reason` never appears in its place |

## Decisions and negative controls

Presentation must not change any decision. Each D row is an existing behavioral
fixture to rerun unchanged alongside the language matrix; each passes when its
outcome, order and counts equal those on the inspected main.

| ID | Decision | Existing reference |
| --- | --- | --- |
| D1: authorization and target | Reopen is the owner's only; a held send binds its original target when accepted | S12 `TestReopenIsTheOwnersOnly`, `TestAwayHeldSendBindsOriginalTargetInsideAcceptance` |
| D2: approval and rejection | Approved proposals map errors to outcomes; machine restrictions keep the proposal. A person's rejection (`refuse` answer) writes exactly one `proposal_answered` with `outcome: refused` and that person as `principal`, creates no thread and sends nothing to the runner; chat renders `Refused by <principal>: proposal <n> …` with no reason segment | S8 `TestProposalOutcomeReasonCodes`, `TestApprovedStartMachineRefusalReasons`; S12 `TestProposedStartRetryKeepsProposalAfterMachineRestriction`, `TestApprovedProposalReachesNoConfinedThread`, `TestProposalRefusedAfterAnApprovalThatTookNothing` (rejection) |
| D3: input ordering | Held input, stop and restart order; unchecked refusals | S12 `TestAwayHeldInputStopRestartOrderAndUncheckedRefusals` |
| D4: attachment decisions | Remote skip before fetch, unresolved scope files refused, failed input fetches nothing, and the skip code at each branch an existing test drives (see N3 (c) for which) | S9; S12 `TestRemoteAttachmentsSkipBeforeFetchIncludingHeldRestart`, `TestUnresolvedScopeFilesRefusedBeforeSendOrHold`, `TestFailedInputDoesNotFetchAttachments` |
| D5: renderers only render | Helpers read no file and publish nothing; pending runtime unchanged on main | S4 `TestAttachmentReasonOnlyRenders`; S5 `TestPendingNoticeRuntimeUnchanged` |
| D6: no translation in core/runner | Source-boundary scans | S8 `TestCoreHoldsNoCatalogOrJapanese`; S11; S5 `TestPendingReasonNoCoreDependency` |

Negative controls are plans for the implementation owner, not edits authorized
by #2488. In a separate disposable checkout, apply one mutation at a time, run
its exact baseline selector, record the source head and diff, the intended
failing assertion, then restore and rerun. A zero-match selector, a compile
failure or an unrelated failure is not evidence. Never disable the observer.

| ID | Mutation | Required failure |
| --- | --- | --- |
| N1: wrong language source | Replace `ScopeLanguage` with the instance language in one consumer | That consumer's existing Japanese-scope assertion fails (scope `ja`, instance unset or English): S1 `TestProposalDoneFollowsScopeLanguage`, S2 `TestReopenRefusalFollowsTheScopeLanguage`, S3 `TestHeldRefusedNoticeFollowsScopeLanguage`, S6 `TestStoppedInputIsReportedInTheScopesLanguage`, S13 `TestSupervisorAvailabilityFollowsScopeLanguage`, S15 `TestARefusedStopFollowsItsScopesLanguage`. Explicit G3 (instance `ja`, scope `en`) and G4 cases not already in these tests are future evidence |
| N2: translate stored English | Make one consumer render `reason` (or classify it into a code) where it must not: R1 with an empty or unknown code; R4 and R7 with an unknown nonempty code only | S1 `TestProposalDoneUnknownReasonCode`, S3 `TestHeldRefusedNoticeUnknownOrMissingCode` (its unknown nonempty case) or, for an unknown nonempty attachment code, S4 `TestAttachmentReasonUnknownCode` fails. Passing an empty attachment code's stored `reason` through is current, intended behavior (note A), covered by `TestAttachmentReasonMissingCode`, and is not this mutation; likewise `heldReason` shows the stored `reason` for an empty held code (R5), which S3 requires |
| N3: drop a code at its producer | Remove one event `reason_code` assignment: (a) `d["reason_code"] = reason.code` in core [`away.go`](../../internal/core/away.go) (held refusal); (b) the `reason_code` assignment in `proposal.go`'s `proposal_answered` data; (c) `ReasonCode` on a skipped file in `internal/attachments`, for a branch an existing test drives | (a) S12 `TestAwayQueuedActionsRecheckAuthorityScopeAndOriginalTargets` (asserts the emitted code). (b) S8 `TestApprovedStartMachineRefusalReasons`, `TestApprovedStartOnLocallyForbiddenAgentIsNotNoInput` or S12 `TestApprovedProposalReachesNoConfinedThread`. (c) S9 `TestSkipReasonCodesAtTheirBranches2292` for `cannot_fetch`, `count_limit`, `file_limit`, `identity_missing`, `message_limit`, `not_fetched`, `session_limit`, `type_mismatch`, `unsupported_type`; S9 `TestSkipReasonCodesSurviveReopen2292` for `copy_expired`, `copy_changed`; S12 `TestRemoteAttachmentsSkipBeforeFetchIncludingHeldRestart` for `remote`. No existing test observes the emitted code of `confined`, `storage_unavailable`, `storage_prepare`, `create_failed` or `save_failed`: those mutations have no observer and are missing evidence; S12 `TestAttachmentEventsKeepPathsPrivate` uses a fake resolver, so it covers propagation into the event only and is not an observer for (c). The classifier tests `TestHeldRefusalReasonCodes` and `TestProposalOutcomeReasonCodes` call the classifier directly and are not observers for this mutation; S10 does not observe producers |
| N4: parameter evaluation | Evaluate or re-escape a parameter, or drop one, in a runtime consumer (`proposalReason`, `reopenRefusedText`, `stoppedNotice`, `supervisionText`, `stopRefusedText`) | Dropping a parameter: S1 `TestProposalDoneRendersReasonCodes` / S2 `TestReopenRefusedRendersEveryCode` fail, since the value no longer appears. Evaluating or re-escaping: in `stoppedNotice`, S6 `TestStoppedNoticeKeepsThePluginsWords` fails (template-like plugin values); in `supervisionText`, S13 `TestSupervisorAvailabilityDetailIsVerbatim` fails; in `stopRefusedText`, S15 `TestARefusedStopFollowsItsScopesLanguage` fails (templates, mentions, newlines). In `proposalReason` and `reopenRefusedText` there is no existing observer: S1/S2 pass benign values such as `guard`, and S7's adversarial checks render through test-local helpers. An O3 adversarial fixture for those two consumers is missing future evidence and must fail under this mutation |
| N5: golden history | Edit an earlier version's golden file | S10 `TestGolden` checksum check fails |
| N6: decision change | Let a localized reason path alter an outcome (e.g. map an unknown code to `refused`) | No existing observer: D1–D4 decide in core without rendering an event, and D5–D6 check helper boundaries. The integrated observer is missing future evidence: replay an unknown-code event (P3, M3, F3) through `rowsFor`, then assert the proposal outcome, `machine_held_actions` state and `input_attachments` rows equal those before rendering, and that the rendered line keeps the stored outcome's branch (for P3, an `action: send` proposal, `proposalDone`'s failed branch `Approved by alice, but proposal 3 was not sent: ` plus the generic reason, never `Refused by`); this mutation must fail the rendered-branch assertion |

Missing integration seams, each NOT IMPLEMENTED on the inspected main: R6's pending wiring
(PR #2432); R7's chat consumer; R8's `attachmentreason.refused.copies`
consumer; R10b's supervisor limit notice; R13b's stopping edit and the unused
`thread.stop.stopping` entry; R14's start-failure wrapper and the unused
`thread.start.failed` entry; R14c's `Nothing was started: ` replies, which have no catalog entry; the derived replay cases P1–P3, M1, M3, F1–F3
as fixtures; an O3 adversarial-parameter fixture through `proposalReason` and `reopenRefusedText` (N4); the integrated decision observer of N6; emitted-code observers for the `confined`, `storage_unavailable`, `storage_prepare`, `create_failed` and `save_failed` skip branches (N3); an end-to-end fixture that posts every row
through one fake driver under G0–G5 and restarts.

## Focused selectors

All commands below are future reference selectors, not an execution log.
Run from the repository root with `GOMAXPROCS=4 go test -p 1 -count=1 -v`, the
listed package and `-run` with the exact anchored expression; `-v` shows that
the intended tests matched. No live service, real chat or tmux test is
requested. This documentation-only change touches no package. Names were
checked with `go test -list` on the inspected main.

- S1 `./internal/chat` `^(TestProposalDoneRendersReasonCodes|TestProposalDoneUnknownReasonCode|TestProposalDoneFollowsScopeLanguage|TestProposalDoneLanguageByScope|TestProposalDoneScopeLanguageIsolation)$`: [proposal reasons](../../internal/chat/proposal_reason_test.go) and [proposal outcome lines](../../internal/chat/proposal_done_language_test.go).
- S2 `./internal/chat` `^(TestReopenRefusedRendersEveryCode|TestReopenRefusedWithoutAKnownCode|TestReopenRefusalFollowsTheScopeLanguage)$`: [reopen reasons](../../internal/chat/reopen_reason_test.go).
- S3 `./internal/chat` `^(TestHeldRefusedNoticeEnglishUnchanged|TestHeldRefusedNoticeFollowsScopeLanguage|TestHeldRefusedNoticeUnknownOrMissingCode)$`: [held reasons](../../internal/chat/held_reason_test.go).
- S4 `./internal/chat` `^(TestAttachmentReasonRendersEveryCode|TestAttachmentReasonUnknownCode|TestAttachmentReasonMissingCode|TestAttachmentReasonInvalidLanguage|TestAttachmentReasonOnlyRenders)$`: [attachment helper](../../internal/chat/attachment_reason_test.go), helper only.
- S5 `./internal/chat` `^(TestPendingReasonTextKnownCodes|TestPendingReasonTextMachineUnavailable|TestPendingReasonTextUnknownCode|TestPendingNoticeRuntimeUnchanged|TestPendingReasonNoCoreDependency)$`: [pending helper](../../internal/chat/pending_reason_test.go), helper only.
- S6 `./internal/chat` `^(TestStoppedNoticeAtEverySite|TestStoppedNoticeKeepsThePluginsWords|TestStoppedInputIsReportedInTheScopesLanguage|TestStoppedFollowUpAfterALatePrompt|TestFailedStartReasonsAreVerbatim)$`: [plugin stop lines](../../internal/chat/pluginstop_text_test.go), [verbatim start reasons](../../internal/chat/startreason_test.go).
- S7 `./internal/chat/textcatalog` `^(TestActionReasonCatalogData|TestActionReasonCatalogRejectsChanges|TestActionReasonCatalogDetectsNewSourceBranch|TestReopenReasonDataExamples|TestReopenReasonDataSourceInventory|TestReopenReasonDataDetectsDrift|TestReopenReasonDataRejectsBrokenCatalog|TestAttachmentReasonDataExamples|TestAttachmentReasonDataSubstitution|TestAttachmentReasonDataRejectsBrokenCatalog|TestAttachmentReasonDataSourceInventory|TestAttachmentReasonDataSourceCodes|TestPendingReasonCatalogData|TestPendingReasonCatalogRejectsChanges|TestPendingReasonCatalogDetectsSourceChanges|TestPluginStopData|TestPluginStopDataSourceInventory|TestPluginStopDataNegativeControls)$`: catalog data, source inventories and their negative controls.
- S8 `./internal/core` `^(TestProposalOutcomeReasonCodes|TestCoreHoldsNoCatalogOrJapanese|TestHeldRefusalReasonCodes|TestApprovedStartMachineRefusalReasons|TestSupervisorStartConflictReasonIsNotNoInput|TestReopenASupervisorThreadOnlyWhenNoOtherIsOpen|TestReopenMakesAConfinedDirectoryAgain|TestOneOwnThreadOpenBesideConversations|TestApprovedStartOnLocallyForbiddenAgentIsNotNoInput)$`: producer codes in core.
- S9 `./internal/attachments` `^(TestSkipReasonCodesAtTheirBranches2292|TestSkipReasonCodesSurviveReopen2292)$` and `./internal/control` `^TestInputFileReasonCodeRoundTrip$`: [skip codes](../../internal/attachments/reason_code_test.go) and their encoding.
- S10 `./internal/wire` `^(TestGolden|TestGoldenRoundTrip|TestProtocolDocMatchesTheCode)$`: retained goldens, `SUMS` and protocol text.
- S11 `./internal/runner` `^TestRunnerHasNoTranslations$`: runner source boundary.
- S12 `./internal/core` `^(TestReopenIsTheOwnersOnly|TestAwayHeldSendBindsOriginalTargetInsideAcceptance|TestAwayHeldInputStopRestartOrderAndUncheckedRefusals|TestProposedStartRetryKeepsProposalAfterMachineRestriction|TestApprovedProposalReachesNoConfinedThread|TestRemoteAttachmentsSkipBeforeFetchIncludingHeldRestart|TestUnresolvedScopeFilesRefusedBeforeSendOrHold|TestFailedInputDoesNotFetchAttachments|TestAwayQueuedActionsRecheckAuthorityScopeAndOriginalTargets|TestAttachmentEventsKeepPathsPrivate|TestProposalRefusedAfterAnApprovalThatTookNothing)$`: decision fixtures D1–D4 and the emitted-code observers of N3.
- S13 `./internal/chat` `^(TestSupervisorAvailabilityFollowsScopeLanguage|TestSupervisorAvailabilityDetailIsVerbatim|TestSupervisorOutageSurvivesReaderRestartAndReportsRecovery|TestOnlyOwnSupervisorDeduplicatesUnavailableFailures)$`: [supervisor availability language](../../internal/chat/availability_language_test.go) and [restart](../../internal/chat/availability_test.go) (R10a).
- S14 `./internal/chat` `^(TestHeldInputFailureLeavesTheRunningReplyAlone|TestAnOwedEnterIsShownInTheThreadOnce|TestDeliveryLinesWithoutALanguageAreUnchanged|TestDeliveryLinesFollowTheThreadsScope)$`, `./internal/chat/textcatalog` `^(TestDeliveryCatalogExamples|TestDeliveryOptionalBranches|TestDeliveryRejectsIncompleteData)$` and `./internal/runner` `^TestPendingFailureOwnsOnlyItsInput$`: the English delivery lines, [their scope language](../../internal/chat/delivery_text_test.go), the [delivery catalog](../../internal/chat/textcatalog/delivery_data_test.go) and the [pending failure producer](../../internal/runner/pending_failure_test.go) (R11, R12).
- S15 `./internal/chat` `^(TestARefusedStopButtonAnswersItsPresser|TestARefusedStopWithoutALanguageIsUnchanged|TestARefusedStopFollowsItsScopesLanguage|TestARefusedStopPressIsAnsweredInItsScopesLanguage)$`: [Stop refusal language](../../internal/chat/stop_refused_language_test.go) and [its reply](../../internal/chat/stop_refused_test.go) (R13).
- S16 `./internal/chat` `^(TestStopAndNewRepliesWithoutLanguageAreUnchanged|TestStopAndNewRepliesFollowTheChannelsLanguage|TestStopAndNewRepliesIgnoreAnotherScopesLanguage)$`: [`/stop` and `/new` replies](../../internal/chat/stop_new_language_test.go) (R15).
- S18 `./internal/chat` `^(TestAnOlderEditIsNotSentAfterANewerOne)$`: [the stopping edit](../../internal/chat/stopbutton_test.go) (R13b).
- S19 `./internal/chat` `^(TestMessageInAFailedThreadGetsOneReply|TestFailedReplyLinesWithoutALanguageAreUnchanged|TestFailedReplyFollowsTheThreadsScope|TestFailedReplyWithoutARecordedFailureFollowsTheScope|TestFailedReplyMessageUsesTheFailuresScope)$`: [failed-thread replies](../../internal/chat/failedreply_language_test.go) (R14b).
- S20 `./internal/chat` `^(TestMachineStartPlacementRefusalIsHandledOnce|TestMachineStartServiceRefusalIsHandledOnce|TestMachineStartOnLocallyForbiddenAgentIsAnswered|TestUnknownEffortStartsNothingAndSaysWhatIsAllowed)$`: [start refusals](../../internal/chat/machine_start_retry_test.go) (R14c).
- S21 `./internal/chat` `^(TestFailedTurnLinesFollowScopeLanguage|TestStoppedByLineFollowsScopeLanguage)$`: [failed and stopped turn lines](../../internal/chat/failedturn_language_test.go) (R10c).
- S17 `./internal/chat` `^(TestReadableDetail|TestAStartFailuresOutputIsShownVerbatim|TestAStartFailureWithTheDialogPostsItBelowTheReason|TestAStartFailureWithALongDialogIsCut|TestFailedStartReasonsAreVerbatim)$`: [start failure presentation](../../internal/chat/startfail_test.go) (R14).

Existing selectors are component references. S4 and S5 exercise helpers with no
runtime caller; S1–S3 and S6 render single events or errors, not the full
G0–G5 × restart matrix through one driver.

## Unmerged references and ownership

Checked 2026-12-14. These open PRs keep their hunks; this document does not
build on or import them. Recheck heads and files before execution.

- PR #2432 (head `dded2d4ca3affc2c120277f426f9e9bd34ad2b19`): pending
  machine-action code and notice, `internal/chat/show.go`, `internal/core/away.go`,
  protocol and goldens (R6).
- PR #1442 (head `5e458fc4df018b8f6be4f33264d4a65f3fa6aa6d`): status cards,
  `internal/chat/show.go` and `frontend.go` (R10c lines).
- PR #1196 (head `b3266dd3f8d6a51249506e9960790de40f6237bb`): conversation
  answer policy, `internal/chat/conversations.go`, `frontend.go`,
  `internal/core/away.go` (R4, R5, R9 sites).
- PR #1110 (head `1e9ebe05d1662d54e5daa357d3fb00639db244e9`): worker away
  reason in `internal/runner/away.go` (R5 file).
- PR #1387 (head `04c31057a87603dfe1940abafca0d5e04e491309`): rejected-steer
  recovery in `internal/runner/runner.go`, `away.go` and `internal/core/core.go`
  (R5 files).

## Parent gates

Preparing this document neither enables the feature nor proves acceptance,
and does not close #1735. Each parent gate below keeps its own record and is
checked, not assumed, before parent acceptance.

| ID | Gate and source | Binary pass/fail observation |
| --- | --- | --- |
| P1: original criteria | #1735 "Acceptance criteria" (four items) | The issue's four criteria are unchanged at execution time and each maps to a PASS row of this matrix through the parent criterion map |
| P2: dependency | #1735 "Depends on": #1643 (open on 2026-12-14); PR #1012 and PR #1049 (both merged on 2026-12-07) | #1643 is closed as done, or its owner records on #1735 that the dependency is met; both PRs remain in the executed head's history |
| P3: maintainer decisions and delivery cuts | #1735 "Delivery and estimate" and its board-refinement sections (children #1780, #1781, #1782, #1791, #1919, #1961, #1962, #1963, #2291) | No recorded decision is contradicted by the executed head; any open question (note A) has a decision recorded on #1735 or its child before its row passes |
| P4: independent, authority and provider reviews | #1735 "Delivery and estimate"; [merge gate step 4](../testing.md#the-merge-gate) | Every review the parent's PR body or issue requires is present for that PR's final head with no blocking finding |
| P5: merge-result checks | [merge gate](../testing.md#the-merge-gate) steps 1–3; [CI policy](../design/ci-policy.md) | The parent PR's head has a `local/linux` commit status of `success` for the merge result with the recorded base, plus `local/macos` `success` when the merge gate's macOS conditions apply to its diff (darwin-specific code, `internal/host`, terminal or pty code, dashboard browser tests, desktop app); its hosted checks are green |
| P6: containing-main verification | [merge gate](../testing.md#the-merge-gate) (merged train and newest main run) | The newest main CI and Desktop runs that contain the parent's merge succeed; otherwise FAIL |

## Blank acceptance evidence matrix

Expand each row per G case and per restart variant at run time. Record exact
head/base, OS, fixture and selector, expected and actual bytes or counts, safe
artifact link, reviewer and outcome. Leave evidence blank until executed; CI
skips and component references are not PASS.

| Requirement | Head/base; OS | Fixture / selector | Actual observation / safe artifact | Reviewer | Result |
| --- | --- | --- | --- | --- | --- |
| Producer inventory R1–R15 (with R2b, R10a–c, R13b, R14b, R14c) rechecked against head | | | | | NOT RUN |
| O1–O2 × G0–G5, each implemented producer | | | | | NOT RUN |
| O3, O5 opaque values, each consumer | | | | | NOT RUN |
| O4 unknown nonempty code, each consumer | | | | | NOT RUN |
| O6 language errors | | | | | NOT RUN |
| H1 historical uncoded replay (P0, P1, M0, M1, F1) | | | | | NOT RUN |
| H2 coded replay and restart (P2, M2, F2) | | | | | NOT RUN |
| H3 unknown code on replay (P3, M3, F3) | | | | | NOT RUN |
| Protocol history table, `SUMS` unchanged | | | | | NOT RUN |
| D1–D6 decisions unchanged | | | | | NOT RUN |
| N1–N6, baseline/mutation/restored | | | | | NOT RUN |
| Dispatch-boundary inspection (criterion 2) | | | | | NOT RUN |
| Missing seams (R5, R6, R7, R8, R10b, R11, R12, R13b, R14, R14c, derived replay fixtures) | | | | | NOT RUN |
| P1 original criteria unchanged and mapped | | | | | NOT RUN |
| P2 dependency #1643, PR #1012, PR #1049 | | | | | NOT RUN |
| P3 maintainer decisions and open questions | | | | | NOT RUN |
| P4 required reviews on final head | | | | | NOT RUN |
| P5 merge-result `local/linux`, `local/macos` where required, hosted checks | | | | | NOT RUN |
| P6 containing-main runs | | | | | NOT RUN |
