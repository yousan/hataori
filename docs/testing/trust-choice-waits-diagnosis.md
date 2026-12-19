# Trust-choice wait diagnosis

This is the evidence-preparation child [#2430](https://github.com/yousan/hataori/issues/2430)
of [#2023](https://github.com/yousan/hataori/issues/2023), not a causal finding or
repair. The existing diagnostics are merged: [#2061](https://github.com/yousan/hataori/issues/2061)
via [PR #2064](https://github.com/yousan/hataori/pull/2064), and
[#2240](https://github.com/yousan/hataori/issues/2240) via
[PR #2246](https://github.com/yousan/hataori/pull/2246). Source checked against
main `58cce2ae59af5a8be9c5120fdd1cde8f4218ea30`.

Preserve all consent/caller/scope/unknown-dialog refusal checks and the existing deadlines. PR #1442 retains hasButton; this document changes no helper or test. No additional rerun is authorized by a different later signature.

The [design's section 3.5](../design/overview.md#35-what-hooks-do-not-cover-and-other-risks)
remains authoritative for consent and unknown-dialog refusal. Recurrence,
execution permission, causal repair, negative controls and applicable platform
validation remain with the parent and its recorded owner/CI gates. This document
neither makes the parent ready nor closes it. Do not run a suite, reproduction,
browser, native tool, service or capture to complete this child. The observations
proposed below are instructions for a later authorized investigation, not
executed evidence or permission to start one.

## Source and vocabulary

All paths below are relative to this document. Symbols, rather than historical
line numbers, identify the boundary; recheck them against the receipt's commit.

| Source | Symbols and role |
| --- | --- |
| [Trust fixture](../../cmd/hataori/e2e_trust_test.go) | `TestTheChoicesOfABlockedStart`, `chatRoot.blockedMessage`, `chatRoot.blockedFacts`, `chatRoot.hasButton`, `chatRoot.edited`, `chatRoot.trusted`, `chatRoot.hookRan` |
| [Post diagnostics](../../cmd/hataori/e2e_diagnosis_test.go) | `postFacts`, `cut`: database facts and bounded post previews |
| [Chat fixture](../../cmd/hataori/e2e_test.go) | `newChatRoot`, `fakeSurface`, `chatRoot.thread`, `chatRoot.postedOr`, `chatRoot.within`, `waitFor`, `numberOf`, `chatRoot.events` |
| [State reader](../../cmd/hataori/e2e_close_test.go) | `chatRoot.state`: calls `hataori thread` for the linked thread |
| [Fake driver](../../internal/surface/fake/fake.go) | `Driver.Calls`, `Call`, `OpPost`, `OpEdit`: ordered recorded calls per conversation, not a live rendering |
| [State vocabulary](../../internal/control/control.go) | `State`: `creating`, `idle`, `running`, `waiting`, `asleep`, `closed`, `removed`, `failed` |
| [Session output](../../internal/session/step.go) and [chat projection](../../internal/chat/show.go) | `Step`'s `end` closure emits `turn_ended` with `outcome` and optional reason/detail; `agentKinds`/`agentOut` emit the separate `text` event with `text` and boolean `final`; `FrontEnd.rowsFor` handles it for publication |
| [Outbox](../../internal/chat/outbox.go) | `Outbox.pendingRows`, `Outbox.send`, `Outbox.hooked`, `Outbox.sent`, `Outbox.change`, `Outbox.refused`: `pending`, `sent`, `cancelled`, `dropped` transitions; retain the actual stored string |

The exact selector is `^TestTheChoicesOfABlockedStart$` in `./cmd/hataori`.
It has no `t.Run` subtests. thA and thC are local variables, not selectable
subtests. `chatRoot.thread(t, n)` observes the nth `OpOpenThread` in c1; this
alone does not prove that the database link was committed.

| Diagnostic label / fact | Actual source and supported values | Limit of the observation |
| --- | --- | --- |
| `thread linked` | `postFacts`: lookup in `links` by client/channel/thread; `yes (#N)`, `no` on `sql.ErrNoRows`, otherwise `unknown` | A query error is not absence. The thC caller supplies `fakeSurface` and thC. |
| `session` | `postFacts`: count of `sessions` for the linked thread; `yes`, `no`, `unknown` | Unknown without a known link or on a query error; existence does not prove a successful start. |
| `turn_started`, `turn_ended` | `postFacts`: counts of `events` of each kind for that thread; `yes`, `no`, `unknown` | Thread-wide existence, not a matched session/turn or an outcome. Unknown follows the same rule as `session`. |
| `outbox row for the reply` | `postFacts`: `chat_outbox` rows for client/channel/thread with `json_extract(message, '$.text') = want`, ordered by id; `no`, `yes (<states>)`, `unknown` | thC's `want` is exactly `second answer`. Multiple states are comma-separated. Query/iteration/close errors leave unknown; individual scan failures are skipped, so the summary is not a complete error report. The query does not restrict operation; `sent` can describe an edit, and hooks can change delivered text. It is an outbox checkpoint, not this wait's success. |
| `posts in the conversation` | `postFacts`: `OpPost` calls only; `no` or `yes (<quoted texts>)`; `cut` limits each preview to 40 runes plus `…` | Any post counts, including the prompt echo. Not necessarily the wanted answer; no edits or choice counts are included. |
| `thread state` | thC's timeout closure and `blockedFacts`: `unknown (no thread linked)` if `numberOf` returns empty; otherwise `chatRoot.state` returns the CLI's `State` field | The guard is CLI-derived, not `postFacts`' SQL lookup. `numberOf` ignores CLI exit status and malformed lines; a failed lookup can look unlinked. `state` fails the test on a nonzero CLI exit and ignores JSON unmarshal errors (an empty state is not a valid known state). |
| `blocked-start choices` | thC's closure maps `hasButton(thC)` to `yes` or `no` | On inspected main, any recorded call with more than zero choices counts, regardless of operation/text. It is historical presence, not proof of three blocked-start choices or current button visibility. Preserve PR #1442's ownership; recheck its semantics after integration. |
| `posts and edits in the thread` | `blockedFacts`: `none` or every `OpPost`/`OpEdit` as `<op> <quoted full text> with <N> choices`, in recorded order | Includes zero choices; other operations are omitted. These are historical calls, not current message state. |
| Choices wait predicate | `blockedMessage`: an `OpPost` with exactly 3 choices in the requested conversation | An edit with 3 choices, a post with 1/2/4 choices, or matching text alone does not satisfy it. Text is checked by the caller after the wait succeeds. |

`postedOr` waits for an `OpPost` whose text equals `second answer`, for
`r.within(15*time.Second)`. `blockedMessage` waits for its predicate for
`r.within(20*time.Second)`. `within` can shorten a wait to the fixture deadline;
`waitFor` polls every 10 ms. Preserve these existing bounds and all other waits.

These diagnostics are several reads, not one transaction/snapshot. Calls can
arrive between the failed predicate and the diagnostic, or between individual
reads. Missing diagnostics are **unknown**, not `no`. Both state-reading paths
can terminate at `hataori thread: ...` before the combined diagnostic is emitted;
that known limitation is retained in the [#2064 review](https://github.com/yousan/hataori/pull/2064#issuecomment-7510370936)
and [#2246 review](https://github.com/yousan/hataori/pull/2246#issuecomment-7616172040),
and is independently visible in `chatRoot.state`. Do not silently fill absent
fields from a later successful run.

## Path C: original second-answer wait

Signature: `timed out waiting for a post of second answer` in
`TestTheChoicesOfABlockedStart`. At the historical failure commit, the thC call
was `r.posted(t, thC, "second answer")`, which internally delegated to
`postedOr` without a diagnostic callback. It predates #2064. Current main calls
`postedOr` directly for thC; a future occurrence there can add `postFacts`,
`thread state` and `blocked-start choices`.

Reaching this wait means all earlier fixture assertions returned: thA received
the three-choice blocked message and its required explanation; the permitted
start-without-settings press produced `first without` and removed buttons;
its hook stayed absent before sleep and after `after the wake`. thB then
received choices; a non-owner trust press left zero trusted files and state
`failed`; the owner's press produced `first answer`, the `Trusted by owner`
edit, exactly one trusted file, a hook that ran, and the dashboard trusts entry.
The same repository was used for thC and its third thread-open was observed.
This is fixture progress, not proof that thC started. thC's no-buttons assertion,
the CLI trusts/untrust checks and thD's guest/close refusal checks come **after**
this wait and have not been reached at this failure.

Read the rows top to bottom for the earliest missing boundary; retain all facts
and apply the independent choice/state rows too. Each row uses the source map
above; none identifies an agent-parser or trust-policy cause.

| thC signature / available facts | Supported interpretation | Next smallest test-owned observation, only if later authorized |
| --- | --- | --- |
| A `postFacts` database label is absent/`unknown` | That specific database boundary is unobserved; not false. A known link does not make later queries known. | For `thread linked`, observe only its `links` query; for `session`, its `sessions` count; for `turn_started` or `turn_ended`, that named event count. For `outbox row for the reply`, observe its exact-text query and scan/iteration/close results/errors. Keep the same fixture identities and preserve the original missing label/error. |
| State absent, `unknown (no thread linked)`, empty, or only a CLI error | The CLI-derived state is unobserved; SQL facts and CLI state may disagree. | Preserve the original error and observe only the `numberOf` lookup and, if linked, the `state` CLI result/exit status/output in the isolated fixture. |
| Post/choice labels missing | The supplied call history or its summary is unobserved, not proof of zero posts/choices. | Observe only `Driver.Calls(thC)` for the existing fixture, retaining op/text/choice count to distinguish the post summary from `hasButton`'s predicate. |
| `thread linked: no` | The SQL link was not found although `thread(t, 2)` saw an open-thread call. Session/turn facts remain unknown. | Correlate that `OpOpenThread.Opened` with the fixture's `links` lookup; stop before investigating launch. |
| Link yes, `session: no` | No session row was counted for this linked thread. | Observe the fixture's thread/session association at this boundary, not the terminal parser. |
| Session yes, `turn_started: no` | No start event was counted, even though a session exists. | Correlate the current session and its state/event detail using `chatRoot.events`/fixture database; distinguish start failure from a still-pending start. |
| Start yes, `turn_ended: no` | At least one start event exists; no end event was counted. | Observe the named session/turn's event sequence and current state; no inference that the agent stalled or that consent was missing. |
| End yes, `outbox row for the reply: no` | An end event exists, but no successfully scanned exact-text reply row was found. | Correlate that session/turn sequence's `turn_ended.outcome` with the separate `text` event's presence, `final` flag and body, then its fixture outbox text/identity. `turn_ended` has no answer body; an end alone does not promise this reply. |
| Reply row `yes (pending)` | A matching row exists and remains pending at that read. | Inspect only that row's delivery checkpoint/failure count and its corresponding fake-driver call. |
| Reply row `yes (sent)` but no exact post observed by the wait | The row's operation, delivered text, identity or observation time may differ from the exact-text `OpPost` predicate; not proof of a parser fault. | Correlate stored operation, hook/delivered text, ref and full fake-driver call in thC using `Outbox.send`/`change`/`hooked`. Keep the failed predicate and later reads separate. |
| Reply row `yes (cancelled)` / `yes (dropped)`, multiple or unexpected states | Row disposition needs its own evidence; the summary does not explain it. | Inspect only the matching rows' operation, disposition detail and event identity using the cited outbox source. |
| `posts in the conversation: no` or yes with other/shortened texts | No recorded posts in that supplied call slice, or posts exist but the summary does not establish the wanted reply. | Inspect full `r.driver.Calls(thC)` op/text for this fixture; do not treat prompt echo or truncated text as `second answer`. |
| `blocked-start choices: yes`, in any state | Some recorded call carried choices on inspected main. This is an independent unexpected-choice lead. | Read that call's op/text/count and match its session/failed-start detail; do not assume trust was forgotten. |
| Choices no, state `failed` / `creating` / `running` / `waiting` / `idle` / `asleep` / `closed` / `removed` | Current state refines where to look; choices no proves only the absence of recorded nonempty choices at that read. `failed` alone does not identify a blocked dialog; `idle`/`asleep` does not prove reply publication. | Correlate only the current session/state detail with the first missing event/outbox boundary above. Unexpected closed/removed states require their recorded transition, not a new start. |

## Path A: later initial choices wait

Signature: `timed out waiting for the choices` at the **first**
`r.blockedMessage(t, thA)`, not the thB/thD calls or other callers of the same
helper. Identify the call site at the receipt's commit, not by an old line
number. The fixture has connected the fake driver, injected the first order
against an untrusted repository, and observed its first open-thread call.
No blocked-message text assertion or consent press has run. No thA reply,
hook/sleep/wake assertion, thB trust/owner check or thC start has been reached.
This is not a recurrence of Path C's boundary.

| thA signature / `blockedFacts` | Supported interpretation | Next smallest test-owned observation, only if later authorized |
| --- | --- | --- |
| Diagnostic missing, empty state or `hataori thread: ...` only | State and/or call history are unknown; the helper may have exited while reading state. | Preserve the error and observe that one fixture state read plus its already-recorded calls; no assumption of zero choices. |
| State `unknown (no thread linked)`; calls `none` or any records | CLI link lookup returned no number; it does not establish a successful SQL absence query. | Add only the existing `postFacts` link/session/event lookup pattern for thA in the isolated fixture to distinguish failed lookup from absent association. Do not search for `second answer` in thA. |
| Known state, `posts and edits in the thread: none` | No post/edit was recorded in the inspected conversation slice. | Correlate that session's state/failed-start event with the corresponding fixture outbox row before looking at delivery. |
| State `creating` / `running` / `waiting` / `idle` / `asleep`, with no qualifying post | A blocked start has not been established by this diagnostic. | Observe current-session state detail/events and the fake's configured `Dialog`/`DialogTrust`; do not infer that a dialog was parsed incorrectly. |
| State `failed`, with no qualifying post | A failure state exists, but its reason, named files and message delivery are still missing. | Read only that session's failed-start event/detail, then its matching choices-message outbox row if one exists. |
| State `closed` / `removed`, with no qualifying post | An unexpected terminal state needs a recorded transition; no consent action in this test preceded the wait. | Correlate the fixture's session/state transition and any post/edit, without reopening or changing policy. |
| Only posts with 0/1/2/4/etc. choices, whatever their text | None satisfies `blockedMessage`'s post-with-3 predicate. A prompt echo with zero choices is insufficient. | Inspect those exact op/text/count records and, when present, the failed-start detail that produced them. |
| An edit with 3 choices, but no post with 3 | Edits do not satisfy the predicate, even if they look like the expected message. | Correlate only its `Call.Ref` and preceding post; record operation/identity, not a proposed helper change. |
| A post with exactly 3 choices appears in the timeout facts | The failed predicate and later call-history read can race; this is not proof that the wait ignored a qualifying call. | Correlate that post's ref/order with the failed wait boundary using a bounded test-owned checkpoint, without adding a sleep or extending the deadline. |

## Retained records, kept separate

These are attributed historical records, not executions performed for this
child. Run metadata can identify the commit/job but cannot fill missing test
facts. A later passing attempt does not explain an earlier failure.

| Record | Commit / platform / run | What it establishes; what is missing |
| --- | --- | --- |
| Original Path C failure, retained by #2023 | `3d69e46626c3fd47d8637a48c37263b1129c8973`; Linux; [CI 47957541782 attempt 2](https://github.com/yousan/hataori/actions/runs/47957541782/attempts/2), [job 147134161633](https://github.com/yousan/hataori/actions/runs/47957541782/job/147134161633) | `TestTheChoicesOfABlockedStart` failed after 20.39 s waiting for a post of `second answer`; cmd/hataori failed after 648.967 s. New diagnostic fields were unavailable. No causal culprit, suite timeout or source/build failure was established. This was the train's one permitted failed-job retry, after a different `TestDashboardStopWaitsForCurrentTurn` failure; no additional retry of that SHA is authorized. |
| Later Path A failure, retained by #2240 and the parent comment | `49be4a8b20e077ad88e4073dd67bad1f00085f9d`; main/Linux; [CI 48326497726 attempt 1](https://github.com/yousan/hataori/actions/runs/48326497726/attempts/1), [job 148384981985](https://github.com/yousan/hataori/actions/runs/48326497726/job/148384981985) | First `blockedMessage(t, thA)`, historical line 48: `timed out waiting for the choices`, 20.33 s. Before #2246's `blockedFacts` diagnostic; missing state and call facts stay unknown. This does not supply the Path C receipt. |
| Known non-reproduction, distinct from both failures | Same `49be4a8b...`; [CI 48326497726 attempt 2](https://github.com/yousan/hataori/actions/runs/48326497726/attempts/2); [Linux job 148429761160](https://github.com/yousan/hataori/actions/runs/48326497726/job/148429761160), [macOS job 148429761108](https://github.com/yousan/hataori/actions/runs/48326497726/job/148429761108) | Later attempt/jobs succeeded; #2240 records attempt 2 passed. No failure-time state, negative control or explanation follows from that pass. It grants no new rerun allowance. |
| Diagnostic development checks, not natural recurrences | [#2064 body](https://github.com/yousan/hataori/pull/2064) (`never comes`) and [#2246 body](https://github.com/yousan/hataori/pull/2246) (99-choice predicate), with their reported local passing checks | Temporary, uncommitted forced-timeout changes demonstrated diagnostic formatting. #2064's outbox still queried `second answer`, not `never comes`. These are neither original CI failures nor successful causal controls/repairs. |
| Future bounded observation | **UNOBSERVED** | No receipt with the missing facts has been collected for this child; no cause or successful repair is claimed. |

The #2246 connector review failed on its usage limit; that is not a clean
Codex review. Its later cited Claude source review found no blocking findings
and retained the state-reader limitation. Neither predecessor's review or green
checks supplies the parent's missing recurrence, independent repair review or
merge/actual-main evidence. Parent ownership and CI/retry restrictions remain
unchanged.

## Receipt template for a later authorized observation

Create one receipt per attempt/signature; never overwrite the original with a
rerun. Leave unavailable facts **UNOBSERVED**, adding the reason. Use `no` only
when the source helper actually reported no, and record `unknown` verbatim.
All fields below describe future observations and are currently **UNOBSERVED**.

```text
Receipt status: UNOBSERVED
Commit SHA / source base: UNOBSERVED
Platform / architecture: UNOBSERVED
Workflow name / workflow file / event: UNOBSERVED
Run URL / run id / attempt / job URL / job id: UNOBSERVED
Exact package / test / subtest (none if no t.Run): UNOBSERVED
Test selector / failing call site at this commit / thA or thC: UNOBSERVED
Record class (original failure / later rerun / forced diagnostic check): UNOBSERVED
Related original receipt (never replace it): UNOBSERVED
Execution authority / owner / remaining retry allowance: UNOBSERVED
Exact failure text / duration (bounded, scrubbed): UNOBSERVED
Earlier fixture transitions actually reached: UNOBSERVED
Available facts (verbatim labels and values, query/call source): UNOBSERVED
  thread linked / session / turn_started / turn_ended: UNOBSERVED
  exact-text outbox row / states / wanted text: UNOBSERVED
  posts in the conversation: UNOBSERVED
  thread state / CLI error if any: UNOBSERVED
  blocked-start choices (thC): UNOBSERVED
  posts and edits with op, full text, choice count (thA): UNOBSERVED
Missing facts / why missing / snapshot-order limitations: UNOBSERVED
Decision-table row(s) supported / interpretation limits: UNOBSERVED
Proposed next smallest bounded test-owned observation: UNOBSERVED
Separate authorization needed before that observation: UNOBSERVED
Causal hypothesis / disconfirming observation (not a finding): UNOBSERVED
Negative-control and repair/platform evidence, if later authorized: UNOBSERVED
Review / parent-owner decision / merge / actual-main gate references: UNOBSERVED
```

Keep evidence limited to the isolated fixture; scrub secrets and deployment
identities before publication. If a receipt cannot distinguish the two call
sites or lacks a fact needed by a row, stop at that missing observation. Do not
attribute an agent parser, trust-policy or scheduling cause to a timeout alone,
change refusal behavior, add automation or spend another retry to fill the form.
