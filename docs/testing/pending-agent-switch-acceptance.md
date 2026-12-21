# Pending agent switch: runner and restart acceptance

This prepares the acceptance of
[#2161](https://github.com/yousan/hataori/issues/2161), an agent switch asked
for during a running turn, via
[#2448](https://github.com/yousan/hataori/issues/2448). **Nothing was run.
The pending-switch runtime is NOT IMPLEMENTED at the inspected revision, and
every pending case below is NOT RUN.** This document enables no feature,
changes no switch semantics or persistence, and is no evidence that #2161 is
done. #2161's criteria, owner decisions, required reviews, merge gate and
actual-main gate stay where they are.

The chat command (`/agent <agent> [model] [effort]`) and its matrix belong to
[#2162](https://github.com/yousan/hataori/issues/2162); this document does not
repeat it. The cases here start a pending switch through whatever core or
control entry point #2161 adds, named below as `request` and `cancel`.

## Baseline

References were read at merged main
`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`. The pending store was read at the
head of open PR [#2185](https://github.com/yousan/hataori/pull/2185)
(`969ab529d72d11ad72c71e14004da2d454dd14d3`), only as a contract; it is not
merged and may change. Recheck every reference, and the open PRs that touch
these paths, before a run.

| Reference | What it establishes at the baseline |
| --- | --- |
| [`internal/core/switch.go`](../../internal/core/switch.go) | `SwitchAgent` switches an idle or asleep worker thread only. It refuses, changing nothing, an unknown agent, an agent the machine does not offer, a caller `Start` would refuse, a non-ordinary thread and the current agent. A running turn, open request, unreported input, deferred input on its way or a start waiting for a machine is `ErrBusy` (`switchIdle`). One transaction ends the old session, inserts the new one, accepts the inbox key `switch:<scope>\x00<key>` and appends one `session_replaced` event of reason `agent switched`. A repeated key switches nothing again and returns the same session. |
| [`internal/runner/stale.go`](../../internal/runner/stale.go) | The idle boundary that the stale-config sleep uses: the session's state is `idle` and its `first_input` is empty, checked when the agent reports and every `staleCheck` (one second). `settle` waits at most `settleTime` after `Reconnect` so that a later message does not start a turn first. The pending switch is to use the same kind of boundary (#2161 "Builds on"). |
| [`internal/handoff/handoff.go`](../../internal/handoff/handoff.go) | `Compose` builds the pointer handoff, the replacement session's first input. `control.API.SwitchAgent` composes it when it is called (`switch.go`). |
| [`cmd/hataori/e2e_agent_switch_test.go`](../../cmd/hataori/e2e_agent_switch_test.go) | The idle switch through a real daemon with two fake adapters, including a daemon restart and a repeated key. Its helpers count program starts, inputs per program and handoffs. |
| [`cmd/hataori/e2e_restart_test.go`](../../cmd/hataori/e2e_restart_test.go) | `procRoot.kill`, `procRoot.restart` and `TestDaemonKilledDuringATurnFinishesIt` show how a turn is held (`tool wait 4s`) and the daemon killed inside it. |
| [`internal/chat/agent_switch_text.go`](../../internal/chat/agent_switch_text.go), [catalog](../../internal/chat/textcatalog/data/agentswitch.json) | The merged lines of #2181: `agentswitch.pending` ("This thread will switch to {{.agent}} when the current turn ends."), `agentswitch.not_applied` with reason codes `agent_not_configured`, `agent_unavailable`, `not_allowed`, and `agentswitch.switched`. Delivery of the pending and not-applied lines is not wired at the baseline. |
| [`internal/store/pending_switch.go` in PR #2185](https://github.com/yousan/hataori/blob/969ab529d72d11ad72c71e14004da2d454dd14d3/internal/store/pending_switch.go) | Proposed, unmerged: table `pending_agent_switches`, one row per thread (primary key), `PutPendingSwitch` replaces, `CancelPendingSwitch` removes, `TakePendingSwitch` returns and removes in one transaction, also inside a caller's transaction. |
| [Overview 4.2](../design/overview.md#42-session-states), [4.4](../design/overview.md#44-running-a-turn), [4.5](../design/overview.md#45-sleep-wake-restart) | Every transition is one event written in the transaction that makes it; inbox keys make a call run once across reconnects; a daemon restart does nothing to sessions. |
| [Section 10, conversation continuity](../design/overview.md#conversation-continuity) | A new agent session never moves the conversation to another chat thread. |

This document assumes no transaction API that is not merged. Where a case
needs to know that a request or an application was committed, it names an
observation (a row, an event, a post) instead of a function.

## Fixture

Every case uses a daemon started by the test (`newProcRoot`, as in
`e2e_agent_switch_test.go`) or a core/runner fixture with fake adapters; no
real agent, chat service, account or credential is used.

- Two fake adapters: `A` (`fake.Name`, the thread's agent) and `B`
  (`secondAgent`), each recording into its own directories
  (`newSwitchAgentFake`), so starts, inputs per pid and handoffs are counted
  per agent.
- One worker thread `T` started on `A` with a bare repository, its workspace
  `W`, its session `S0` and its chat thread on the fake surface. Before the
  request, give `W` the work a switch must not touch, as the shipped e2e test
  does: branch `switch-fixture`, an unpushed commit and an untracked file.
- A long turn `R` on `S0`: an input of the form `tool wait <d>` followed by a
  unique reply marker, held until a `tool_started` event for `T` is seen, as in
  `TestDaemonKilledDuringATurnFinishesIt`. Pick `d` long enough for the
  trigger, and check `tool_ended` is absent before the trigger.
- Queued inputs `Q1`, `Q2` posted to `T` while `R` runs, each with a unique
  marker.

### Observables

Each count is taken for `T` only: before the first switch request (the
baseline), at the kill in a restart case, and after the end of the case. A
"+1" or "unchanged" is against the baseline unless the case says otherwise. The SQL is against the instance database, as the e2e tests read it.

| Name | Observation |
| --- | --- |
| `sessions(T)` | `SELECT count(*) FROM sessions WHERE thread_id = T`, and the agent of the newest. |
| `replaced(T)` | `session_replaced` events of `T` with reason `agent switched`, with their `agent` and `new_session`. |
| `turnEnds(R)` | `turn_ended` events for `R`; its result must not be interrupted or failed by the switch. |
| `starts(X)`, `handoffs(X)` | Program starts and handoff inputs recorded by adapter `X` (`switchAgentFake.starts`, `.handoffs`). |
| `inputs(B)` | The inputs the replacement program took, in order (`switchAgentFake.inputs`). |
| `pendingLines(T)`, `notAppliedLines(T)`, `switchedLines(T)` | Posts in `T`'s chat thread of the text of `agentswitch.pending`, `agentswitch.not_applied` and `agentswitch.switched`. |
| `pendingRows(T)` | Rows for `T` in the pending store. With PR #2185 as proposed: `SELECT count(*) FROM pending_agent_switches WHERE thread_id = T`. Recheck the table name against what merges. |
| `identity(T)` | `threads.id`, `threads.workspace`, the thread's chat links, `git -C W` branch, head commit, untracked files and status, and `count(*) FROM threads`. |

## #2161 criteria

| #2161 criterion | Cases |
| --- | --- |
| A switch requested during a running turn does not stop the turn; at its end the thread gets a new session on the requested agent. | P1, P2 |
| The thread posts exactly one line about the waiting switch. | P1, P3, M2 |
| A daemon restart between request and application applies the switch exactly once. | M1, M2, M3 |
| A replaced or cancelled request leaves only the latest or none. | P3, P4 |
| If the checks fail at application (for example the agent was removed from the config), nothing switches and the thread says why once. | P5, M4 |
| CI green on the final head. | Recorded with the merge gate, not here. |

## Pending cases (NOT IMPLEMENTED / NOT RUN)

Every case starts from the fixture with `R` running on `S0`. "Expected" is met
or not; every count must match exactly. Each must fail with the #2161 change
reverted.

| Case | Setup | Trigger | Expected | Counts after |
| --- | --- | --- | --- | --- |
| P1: request during a running turn | Fixture; `R` running. | The owner requests a switch of `T` to `B` with a key. | The request is accepted as pending, not refused with `ErrBusy`; `R` is not stopped and ends with its own result; only then does `T` get a new session on `B`, whose first input is one handoff. | `turnEnds(R)` = 1, not interrupted; `sessions(T)` +1, newest on `B`; `replaced(T)` = 1 naming `B`; `starts(B)` = 1; `handoffs(B)` = 1; `starts(A)` unchanged; `pendingLines(T)` = 1, posted before `R` ends; `switchedLines(T)` = 1; `pendingRows(T)` = 0. |
| P2: applied at idle before the next queued input | As P1, plus `Q1` then `Q2` posted after the request, while `R` runs. | `R` ends. | The switch is applied at the first idle boundary after `R`, before any turn takes `Q1`. `Q1` and `Q2` are kept, in order, and run on `B` after the handoff; none runs on `A`, none is lost or run twice. | `inputs(B)` = [handoff, `Q1`, `Q2`] (inputs may be grouped into one turn; then record the grouping and check each marker once, in order); `Q1`/`Q2` in `A`'s inputs = 0; `replaced(T)` = 1; `pendingRows(T)` = 0. |
| P3: replacement | As P1, plus a third fake adapter `C` recording into its own directories; after the request to `B`, a second request to `C`, before `R` ends. | `R` ends. | Only the latest request is applied; the request to `B` is not applied before, after or instead of it. Each accepted request posts its own waiting line once: one naming `B`, then one naming `C`; neither is posted again. | `replaced(T)` = 1 naming `C`; newest session on `C`; `starts(C)` = 1; `handoffs(C)` = 1; `starts(B)` = 0; `handoffs(B)` = 0; `pendingRows(T)` = 1 between the requests, 0 after; `pendingLines(T)` = 2 (one per agent named); `switchedLines(T)` = 1. If #2161 decides that a replacing request posts no new line, change this expected count to 1 before the run and record that decision. |
| P4: cancellation | As P1, then `cancel` for `T` before `R` ends. | `R` ends. | Nothing switches; `T` stays on `A` in `S0`; the next input runs on `A`. | `replaced(T)` = 0; `sessions(T)` unchanged; `starts(B)` = 0; `handoffs(B)` = 0; `pendingRows(T)` = 0 after cancel; `switchedLines(T)` = 0. |
| P5: target removed at application | As P1. Before `R` ends, make `B` unavailable to the application's checks: in a core/runner fixture, remove `B` from the core's agents; in a daemon test, see M4. | `R` ends. | The application repeats `SwitchAgent`'s checks, refuses, switches nothing, removes the request and says why once. The thread continues on `A`. | `replaced(T)` = 0; `sessions(T)` unchanged; `starts(B)` = 0; `pendingRows(T)` = 0; `notAppliedLines(T)` = 1, with reason `agent_not_configured` (the mapping from refusal to reason code is #2161's; record it); no second not-applied line after another idle boundary or a restart. |

A refusal at **request** time (unknown agent, same agent, non-worker thread,
caller without a start grant) records nothing and is already covered for the
idle switch by `TestSwitchAgentRefusals` and
`TestSwitchAgentOfANonWorkerThreadIsRefused`. Whether a running-turn request
is checked the same way before it is recorded is part of #2161; record the
observed behaviour, with `pendingRows(T)` = 0 and no pending line on refusal.

## Restart matrix (NOT IMPLEMENTED / NOT RUN)

Kill only the test's daemon (`procRoot.kill`) and start it again on the same
root and config (`procRoot.start`, or `procRoot.restart`), as the shipped
restart tests do. The fake agent processes outlive the daemon. "Retained
request" and "replacement" are judged only by the observables, not by the
daemon's log.

| Case | Kill point | How the point is observed | Expected after restart | Proves |
| --- | --- | --- | --- | --- |
| M1: before request commit | After the request is sent, before it is committed. | Seam **missing** at the baseline: a fault hook in #2161's request path that stops the daemon after the request was received and before its transaction commits. A kill before the request is sent does not exercise this window and does not count. `pendingRows(T)` = 0 and `pendingLines(T)` = 0 at the kill. | Pick `R`'s wait long enough that it still runs after the restart. Right after recovery, with `R` still running (`tool_ended` for `R` absent): `pendingRows(T)` = 0, `pendingLines(T)` = 0, `replaced(T)` = 0, `starts(B)` = 0. Then, still during `R`, send the same request with the same key; it is recorded once (`pendingRows(T)` = 1). After `R` ends, P1's counts hold against the baseline taken before the first request: one pending line, one replacement, `starts(B)` = 1, `handoffs(B)` = 1. If `R` ends before the retry, the attempt is void (a fixture timing problem, not a product result): record it and repeat with a longer wait; it never counts as PASS. | A request that was not committed leaves nothing half-done, and its retry is applied once. |
| M2: after commit, before application | While `R` runs, after the request was committed. | `pendingRows(T)` = 1 (or the pending line posted, if the store is not readable), and `tool_ended` for `R` absent. | `R` finishes once (`turnEnds(R)` = 1), then exactly one replacement: `replaced(T)` = 1, `starts(B)` = 1, `handoffs(B)` = 1, `pendingRows(T)` = 0. `pendingLines(T)` = 1 in total: the restart does not post it again. | One retained request survives the restart and is applied once. |
| M3: after application, before observation | After the application committed, before the chat thread or the replacement program shows it. | Seam **missing**: a fault hook that stops the daemon after the application's transaction commits and before the launch or the chat line. A kill timed by polling `replaced(T)` does not count. At the kill: `replaced(T)` = 1, `starts(B)` = 0, `switchedLines(T)` = 0. | Recovery launches the recorded new session once; nothing applies the switch a second time: `replaced(T)` = 1; `sessions(T)` = the count before the request + 1, and equal to the count at the kill; the newest session's id equals the `new_session` of the one `replaced(T)` event, unchanged across the restart; `starts(B)` = 1, `handoffs(B)` = 1, `pendingRows(T)` = 0, `switchedLines(T)` = 1. | The application is not repeated, and its effects are completed once. |
| M4: target removed across a restart | As M2, but the restart uses a config without adapter `B`. | As M2. | As P5: `replaced(T)` = 0, `starts(B)` = 0, `pendingRows(T)` = 0, `notAppliedLines(T)` = 1, `T` continues on `A`. | A retained request is checked again at application, not at load. |

For M1 and M3 a kill at a time only approximately before or after a commit
proves nothing: either the seam exists in the tested revision and the case
records it, or the case stays NOT RUN with "seam missing". Do not add a
seam, flag or capture in order to run this document.

## Identity that every case keeps

After every case, switching or not:

- `count(*) FROM threads` and `threads.id` of `T` are unchanged; the chat
  thread is the same one ([continuity](../design/overview.md#conversation-continuity)),
  and its links are unchanged.
- `threads.workspace` is `W`; branch `switch-fixture`, its unpushed commit
  and the untracked file are unchanged (`git -C W` before and after, as the
  shipped e2e test compares them).
- `handoffs(A)` does not change.

After each case that switches (P1, P2, P3, M1 retry, M2, M3), also:

- The replacement has exactly one handoff input, its first. A restart does not
  add a second handoff. Whether the handoff is composed at request or at
  application time is #2161's decision; record which, and check that it holds
  the thread's facts at that time (`handoff.Compose`).

After each case that does not switch (P4, P5, M1 without retry, M4), instead:

- `S0` stays the thread's newest session, and no replacement exists:
  `handoffs(B)` = 0 (and `handoffs(C)` = 0 where `C` is configured), every
  adapter's handoff count is unchanged, and `starts(B)` = 0.

## Shipped idle-switch tests (supporting only)

These exist at the baseline and run in CI. They cover the idle switch that
#2161 builds on, not a pending switch; they are no evidence for any case above.
In this record they are NOT RUN.

| Test | Covers |
| --- | --- |
| `go test ./internal/core -run 'TestSwitchAgent'` ([switch_test.go](../../internal/core/switch_test.go)) | Idle and asleep switch and back; busy refusals (running turn, open request, pending input); refusals; supersede refused for a newer session; waiting for the old agent to end; non-worker threads. |
| `go test ./cmd/hataori -run 'TestAgentSwitchThroughTheDaemonKeepsTheThreadAndItsWork'` ([e2e](../../cmd/hataori/e2e_agent_switch_test.go)) | Idle switch through the daemon, a restart, a repeated key, one handoff per replacement, thread and workspace kept. |
| `go test ./internal/chat -run 'TestAnAgentSwitchPostsOneLine|TestAgentSwitchText'` ([line](../../internal/chat/agent_switch_line_test.go), [text](../../internal/chat/agent_switch_text_test.go)) | The switched line posted once; the catalog lines of #2181. |
| `go test ./internal/handoff -run 'TestCompose'` ([handoff_test.go](../../internal/handoff/handoff_test.go)) | The handoff's facts and bound. |

Proposed, **missing** at the baseline, for #2161 to add or name: a runner-level
test for P1–P5 and a daemon-level test for M1–M4. The names are #2161's to
choose; record the selectors that exist in the tested revision.

## Blank evidence record

Leave observations blank until run. One row per case; every unexecuted row is
NOT RUN.

```text
Tested revision (commit, and whether #2185 and #2161's change are in it):
Fixture / platform (OS, architecture, Go version, fixture kind: core, runner or daemon):
Test selectors run (exact `go test` lines):
Seams available for M1 / M3 (name, or "missing"):
Handoff composed at (request / application, as implemented):
Reason code for a removed target (as implemented):

Case | Action | Expected result | Observed result | Evidence | PASS/FAIL/NOT RUN
P1  | Request to B during R | R ends once, then 1 replacement on B, 1 pending line | | | NOT RUN
P2  | Q1, Q2 during R; R ends | Switch before Q1; Q1, Q2 once each, in order, on B | | | NOT RUN
P3  | Second request, to C, during R | Only C applied; 1 replacement; 2 waiting lines | | | NOT RUN
P4  | Cancel during R | No replacement; T stays on A | | | NOT RUN
P5  | B removed before R ends | No replacement; 1 not-applied line with its reason | | | NOT RUN
M1  | Kill before request commit | Nothing pending; retry applies once | | | NOT RUN
M2  | Kill after commit, before application | 1 retained request, 1 replacement, 1 pending line | | | NOT RUN
M3  | Kill after application, before observation | 1 replacement, 1 start of B, 1 handoff | | | NOT RUN
M4  | Restart without B while pending | No replacement; 1 not-applied line | | | NOT RUN
ID  | Identity after each case | Thread, chat thread, workspace, work, handoff kept | | | NOT RUN
Idle (shipped) | Selectors above | Pass on the tested revision | | | NOT RUN

Counts before / after per case (sessions, replaced, starts, handoffs, lines, pendingRows):
Missing evidence / failure / next owner:
```

## Link and source verification

Done for this document at main `8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`:
every relative link resolves to a file in the tree; every overview anchor
matches a heading or the `conversation-continuity` anchor; every named Go
identifier and test function exists (`SwitchAgent`, `switchIdle`,
`ReasonAgentSwitched`, `checkStale`, `settle`, `staleCheck`, `settleTime`,
`Compose`, `newSwitchAgentFake`, `switchAgentFake.starts`/`inputs`/`handoffs`,
`secondAgent`, `newProcRoot`, `procRoot.kill`/`restart`/`start`,
`TestDaemonKilledDuringATurnFinishesIt`, the four `go test -run` selectors
above); the catalog ids and reason codes exist in `agentswitch.json`. The
PR #2185 link and its identifiers were checked at its head
`969ab529d72d11ad72c71e14004da2d454dd14d3`. Items marked proposed or missing
do not exist at the baseline.
