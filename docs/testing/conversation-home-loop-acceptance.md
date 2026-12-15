# Conversation-home loop reset acceptance

This offline preparation for [#2464](https://github.com/yousan/hataori/issues/2464)
maps the remaining home-reset criterion of
[#879](https://github.com/yousan/hataori/issues/879). **Runtime home-reset
integration is NOT IMPLEMENTED at the inspected baseline; acceptance is NOT
RUN.** This document adds no runtime behavior, tests, captures or policy and
claims no live execution or parent completion.

## Inspected baseline and ownership

Inspected merged main: **`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`**.
Relative source links and selectors below resolve at that commit. Recheck the
actual candidate, issue decisions and open PR file lists before integration
or execution; record the tested SHA separately from this inspection baseline.

[#877](https://github.com/yousan/hataori/issues/877) and
[#878](https://github.com/yousan/hataori/issues/878) are closed. The recorded
runtime integration order remains **#877 -> #878 -> #879**. The remaining
#879 work wires the merged reducer into `LoopGuard`, after overlapping
[PR #1855](https://github.com/yousan/hataori/pull/1855)
([#1852](https://github.com/yousan/hataori/issues/1852)). At inspection that
PR is open and owns changes to `LoopGuard.supervisorReset`. Its held-person
input fix is neither assumed merged nor reproduced here. This preparation
has no open prerequisite; the runtime integration keeps its existing owners,
independent/provider/authority reviews, merge-result and actual-main gates.

| Contract or coverage | Inspected source and limit |
| --- | --- |
| Remaining criterion: a worker and its conversation stop at `loop_cycles`; a person in another conversation does not revive them; a person in their home does | [#879](https://github.com/yousan/hataori/issues/879), [Overview 7.1, “The answer comes back where it was asked”](../design/overview.md#71-supervisor-agent) |
| Merged pure person-reset reduction, from [#1630](https://github.com/yousan/hataori/issues/1630) | [conversation_loop_reset.go](../../internal/supervisor/conversation_loop_reset.go): `reduceConversationLoopReset`, `applyConversationLoopReset`; explicitly unwired, accepts authoritative normalized event-time facts only |
| Pure reducer regressions | [conversation_loop_reset_test.go](../../internal/supervisor/conversation_loop_reset_test.go); normalized policy facts, not captured service output or an integrated daemon |
| Current runtime gap | [loop.go](../../internal/supervisor/loop.go): `supervisorReset` reads own-thread events into one `svReset`; `count` combines it with a direct-worker reset. It does not call the reducer or implement per-home person resets |
| Existing routing and lifecycle | [home.go](../../internal/supervisor/home.go): `homeOf`, `destination`, `readerKey`, `needsReader`; [configuration](../configuration.md#scopessupervisor) describes accepted-input ownership and fallback |
| Existing automatic cycle coverage | [home_limits_test.go](../../internal/supervisor/home_limits_test.go): `TestConversationWakeLoopCoverageStaysWithItsReader`, `TestConversationWakeLoopAcceptedCoverageIsHomeSpecific`; immutable reader coverage, including fallback, is distinct from person resets |
| Completed budget cuts | [#2237](https://github.com/yousan/hataori/issues/2237), [#2253](https://github.com/yousan/hataori/issues/2253); [budget_conversations_test.go](../../internal/supervisor/budget_conversations_test.go), [budget.go](../../internal/supervisor/budget.go), [configuration](../configuration.md#scopessupervisor) |
| Separate real-service own-thread procedure | [Supervisor budget and loop-guard acceptance](supervisor-budget-loop-acceptance.md); reuse its event/acceptance correlation and bounded own-thread relay procedure, without treating it as conversation-home evidence |

The completed budget coverage pins pooled sends/starts/reminders, cancellation
without spending a send, and twenty person-started conversation turns excluded
from `Used.Turns` while their usage counts in `Used.Tokens`. Its exact selectors
are `TestBudgetPoolsSendsOfConversations`,
`TestBudgetAdmitsWakePastPersonConversationTurns` and
`TestBudgetPoolsRemindersOfConversations`. The automatic-turn selector is
`TestBudgetCountsOnlyAutomaticConversationWakeTurns` in `home_limits_test.go`.
None proves the remaining runtime reset criterion. Existing own-thread loop
e2e coverage in [e2e_supervisor_loop_test.go](../../cmd/hataori/e2e_supervisor_loop_test.go)
also does not establish conversation-home person resets.

## Fixture, actions and observers

The later integration owner supplies one isolated fake-surface/fake-agent
fixture, scope S, two distinct conversation homes A and B, and the own thread
O. Workers WA, WB and WO have effective homes A, B and O respectively. Add WU
with an unknown home for the explicit no-widening case. All names here are
aliases, not deployment IDs. Use `loop_cycles = 3`, an explicit fake clock,
completed foreground turns and nonbinding budget limits. No provider, browser,
real chat service or production state is needed for this proposed check.
An integrated fixture/selector for this matrix is **NOT IMPLEMENTED**.

Before each independent reset row, establish the relevant workers at the loop
limit using three supervisor-origin worker turns, each completed and covered
by an accepted wake from its immutable reader. Probe a further completion and
verify that the guard excludes it. The third covering wake is allowed; the
next completion is the stopped probe. A worker turn or send can still happen
while its completion is excluded: “stopped” means no wake covering that
worker, not a ban on its execution or an absence of every turn in the home.

Record event positions, scope, worker/home aliases, session/turn identity,
accepted input origin, wake key and actual digest membership. An event key's
high position or the absence of a chat reply alone is insufficient. Use the
existing `LoopGuard.Count`/`Admit` results plus the fake agent's accepted wake
input and subsequent start as the binary runtime observer. Reuse the separate
procedure's acceptance-before-start distinction; an accepted queued wake must
not be mistaken for a dropped completion. Advance the fake clock through the
configured quiet period and drain the fixture's event processing before
asserting absence. Missing coverage or an interfering budget/provider hold
leaves the assertion NOT RUN.

The reducer observer is the exact `Resets` map (worker -> reset event position),
including unchanged entries. Its caller must establish the complete candidate
worker set, confirmed person/wake/startup provenance and effective homes at
that event position, serialize updates, and retain all normalized identities
across reload. Current-home lookup at replay time is insufficient. Runtime
normalization, durable retention and admission wiring are **NOT IMPLEMENTED**;
JSON reload of the reducer state is not a daemon restart test.

## Reset matrix

Unless a row says otherwise, begin from the stopped fixture above and change
only the named fact. For pure assertions use the existing test's positions;
for the proposed runtime fixture record the actual corresponding positions.
Every runtime observation below is **NOT RUN** and its integrated check is
**NOT IMPLEMENTED** at the baseline.

| Setup and action | Whose reset may advance / whose stop must remain | Binary outcome and observer | Existing evidence or unresolved boundary |
| --- | --- | --- | --- |
| WA at A, WB at B, WO at O; confirmed person input in A | WA only; WB, WO and unknown-home WU remain stopped | Pure reset map changes only WA; runtime: a new WA completion may be admitted to A, while probes of WB/WO remain excluded | `TestConversationLoopResetHomesAndTransfer`, first fact: `{1:10}`. Runtime mapping is missing |
| Same homes; confirmed person answer in B | WB only; WA, WO and WU remain stopped | Only WB's reset advances; runtime: WB's next qualifying completion is admitted to B; unrelated probes stay excluded | Same test, second fact: `{1:10, 2:20}`; distinguishes input and answer |
| Confirmed person input in O | WO only; WA, WB and WU remain stopped | Only WO's reset advances; runtime probes must not show the current scope-wide reset of WA/WB | Same test, own fact: `{1:10, 2:20, 3:30}`. Baseline `svReset` is not this implementation |
| Move WA from A to B by accepted confined input between reset positions; for runtime admission, first establish three B-reader cycles for WA and verify it is stopped there, without person input; then a person writes in old home A, then B | A must not advance WA's reset; B may reset both WA and WB. WO/WU stay stopped | Reducer map unchanged at position 40, then `{1:50, 2:50, 3:30}` at 50; runtime: record the reset position returned by `LoopGuard.Count` before/after transfer and each input; require no WA reset and continued exclusion after A input, then admission after B input | Same test reloads before old-home input. `homeOf` and `readerKey` preserve event-time routing. A-reader cycles do not stop WA at B: rebuild the B stop before probing, and keep old pending-end coverage distinct from these new cycles |
| Person input/answer directly in WA, or directly in unknown-home WU | Only the addressed worker resets; home discovery is unnecessary for this direct action | Exact map `{target:10}` from empty state; runtime: only that worker's new qualifying completion is admitted | `TestConversationLoopResetDirectPersonAndSynthetic`, `input/person` and `answer/person` |
| Automatic wake or startup input/answer at A or O, or synthetic direct-worker input | Nobody resets; every stopped worker stays stopped | Pure map stays empty; runtime: an unrelated accepted wake must not make any stopped-worker probe admissible | Same test, `input/wake`, `answer/wake`, `input/startup`, `answer/startup`; confirmed source, not message text, determines attribution |
| A closes, fails or is missing while its earlier pending work drains; later worker ends fall back to O | Fallback delivery is automatic and resets nobody. A later person message may reset only workers authoritatively attributed to that effective home; it must never reset unrelated WB | Observer must distinguish original reader from destination; unknown `Home=0` never matches O. No blanket “fallback makes every worker own-home” assertion | `homeOf` uses 0 for own-reader fallback, while the reducer's `Home=0` means unknown. The parent must supply an explicit effective O identity when authoritative; this adapter/lifecycle mapping is NOT IMPLEMENTED. Do not infer a reset policy from routing alone |
| Unrelated own-thread identity or unknown/mismatched scope/home/provenance | No widening: unrelated workers stay stopped; an unknown-home worker can reset only through confirmed direct person input | Unrelated own-thread fact leaves map unchanged; invalid fact returns error with unchanged input/output state | `TestConversationLoopResetHomesAndTransfer` (thread 200), `TestConversationLoopResetRejectsUnverifiedFacts`; nonnegative unknown home is accepted but never a home match |
| Replay an exact old fact after transfer and normalized-state reload; replay a wake with changed attribution | No new reset, no lowering of reset positions; conflicting identity refuses | Exact replay returns identical state; source/home/identity conflict returns error; all previous stopped probes retain their status in a future daemon restart check | `TestConversationLoopResetIdentityAfterReplayAndReload`, `TestConversationLoopResetReloadValidationAndInputOwnership`. Runtime restart at the event/home boundary and after reset persistence is NOT IMPLEMENTED |

Do not extend the reducer's input/answer boundary to terminal actions,
approval/proposal decisions or held provider-stop messages by analogy. The
existing terminal/decision behavior stays with the parent; #1852/#1855 owns
held-person semantics. Closure/reopen and restart checks must state which
normalized event-time home was established and how it was retained. If the
integrator cannot establish that mapping, leave that row blocked with its
exact missing fact; do not choose a new fallback reset rule in this document.

## Smallest causal negative controls

Run controls only later in a disposable checkout, one mutation at a time,
restoring the implementation before the positive rerun. No mutation or
acceptance execution is claimed here. These existing pure selectors resolve:

```sh
GOMAXPROCS=4 go test ./internal/supervisor -count=1 \
  -run '^TestConversationLoopResetHomesAndTransfer$'
GOMAXPROCS=4 go test ./internal/supervisor -count=1 \
  -run '^TestConversationLoopResetDirectPersonAndSynthetic$/^input$/^wake$'
```

1. **Reset all homes.** In `applyConversationLoopReset`, change only
   `if direct || home` to
   `if direct || home || fact.Kind == control.KindConversation`. This keeps
   both local variables used and compiles, but lets every candidate get a
   confirmed conversation person's position regardless of home. The first assertion in
   `TestConversationLoopResetHomesAndTransfer` must fail:
   `wantLoopResets(..., map[control.ThreadID]uint64{1: 10})` must reject the
   widened map `{1:10, 2:10, 3:10, 4:10}`. Resetting WB, WO or WU is a failure
   even if WA resumes successfully. Keep the validity/provenance checks intact
   so the failure isolates home applicability.
2. **Treat wake as person.** Remove only the early source check in
   `applyConversationLoopReset`. In
   `TestConversationLoopResetDirectPersonAndSynthetic/input/wake`, the first
   direct-worker case must fail `wantLoopResets(..., empty map)` because it
   produces `{1:10}`. That fatal assertion stops the subtest; if reached
   individually, the later conversation A case would likewise reject `{1:10}`
   and the own-thread case would reject `{3:10}`. A wake recorded without reset must
   retain that identity after reload, never become a person at replay.

The positive selector must pass, its relevant mutation must fail at the named
assertion, and the restored selector must pass. A selector matching no test
or a failure from compilation/setup is not a causal result. The equivalent
integrated controls are **NOT IMPLEMENTED**: reset all homes must fail the A
row's assertion that WB/WO probes stay excluded; misclassifying an unrelated
wake as person must fail the synthetic row's assertion that stopped probes
stay excluded. Pure failures cannot stand in for those runtime observations.

## Blank evidence record

All observations and evidence locations below intentionally remain blank.
NOT IMPLEMENTED describes missing integration; NOT RUN describes execution.
A document review, merged helper or completed budget test cannot fill a runtime
or parent-acceptance row. Preserve failures as well as positive evidence and
publish only sanitized aliases and repository references.

| Run metadata | Value |
| --- | --- |
| Observer and date/time | |
| Inspected baseline / tested candidate SHA | |
| Integration PR/head and #1855 disposition | |
| Fixture scope, home and worker aliases | |
| Event-time home/provenance source and retained identity | |
| Cycle limit, quiet clock, budget isolation | |
| Restart/replay boundary and durable observer | |
| Required reviews / merge-result / actual-main evidence | |

| Assertion | Status | Actual observation | Sanitized evidence location / observer |
| --- | --- | --- | --- |
| A person resets A workers only | NOT RUN | | |
| B person answer resets B workers only | NOT RUN | | |
| Own-thread person resets own-home workers only | NOT RUN | | |
| Transfer: old home excluded, new home applicable | NOT RUN | | |
| Direct person input with known/unknown home | NOT RUN | | |
| Wake/startup never resets | NOT RUN | | |
| Closed/missing home and fallback attribution boundary | NOT RUN | | |
| Unknown/conflicting facts cannot widen reset | NOT RUN | | |
| Exact replay and daemon restart retain reset identity | NOT RUN | | |
| All-homes mutation: named assertion fails, restore passes | NOT RUN | | |
| Wake-as-person mutation: named assertion fails, restore passes | NOT RUN | | |
| Integrated negative controls | NOT RUN | | |
| Remaining #879 runtime criterion / parent acceptance | NOT RUN | | |
