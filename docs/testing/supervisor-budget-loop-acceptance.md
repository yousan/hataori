# Supervisor budget and loop-guard acceptance

This offline procedure prepares [#2358](https://github.com/yousan/hataori/issues/2358),
part of [#1310](https://github.com/yousan/hataori/issues/1310). It performs no
live service, provider or device operation. **All live observations are blank;
the live verdict is NOT RUN.** Merging this document or passing fake-agent
tests does not complete the parent's real Discord/Claude Code acceptance.

## Checked source and scope

Commands, config keys, test selectors and repository links were checked against
merged main **`7d3c6d3eec99400bb205796278e7541ad8cfd4d2`**. Relative links below
refer to paths at that baseline; a later operator must record the actual tested
commit and recheck the contracts there before executing.

| Contract | Checked source |
| --- | --- |
| Required behavior | [Overview 7.1](../design/overview.md#71-supervisor-agent), [Appendix E Supervisor](../design/overview.md#supervisor), [parent #267](https://github.com/yousan/hataori/issues/267) |
| Configuration and parsing | [Supervisor configuration](../configuration.md#scopessupervisor), [parser](../../internal/instance/config.go) |
| Application counters, admission, notice text/key | [budget.go](../../internal/supervisor/budget.go), [daemon wiring](../../cmd/hataori/daemon.go) |
| Worker cycles, own-thread resets, notice text/key | [loop.go](../../internal/supervisor/loop.go) |
| Gate order and accepted wake coverage | [wake.go](../../internal/supervisor/wake.go) |
| Separate account-window gate | [window_gate.go](../../internal/supervisor/window_gate.go), [window_pace.go](../../internal/supervisor/window_pace.go) |
| Fresh own-thread wake conversations and persistent notes | [Supervisor layer](../../internal/supervisor/layer.md) |
| CLI forms and event fields | [CLI](../../cmd/hataori/main.go), [turn starts](../protocol.md#event-turn_started), [turn ends](../protocol.md#event-turn_ended), [input](../protocol.md#event-input), [usage](../protocol.md#event-usage) |
| Fake/synthetic-clock coverage only | [Budget integration tests](../../cmd/hataori/e2e_supervisor_budget_test.go), [loop integration tests](../../cmd/hataori/e2e_supervisor_loop_test.go) |
| Review and landing | [Merge gate](../testing.md#the-merge-gate), [CI policy](../design/ci-policy.md) |

This is one new document against merged main. The pending conversation work in
[#879](https://github.com/yousan/hataori/issues/879) and held-input reset in
[PR #1855](https://github.com/yousan/hataori/pull/1855) are not prerequisites and
are not assumed shipped. Use the supervisor's **own thread**, with no
conversation homes or provider-stop held inputs. No sibling acceptance
procedure, runtime change or shared configuration/design edit is required.
The parent's authorization, independent/Claude and authority/privacy reviews,
applicable protocol/golden requirements, final-head/actual-main CI and landing
gates remain unchanged. This child supplies preparation, not external evidence.

## Disposable fixtures and bounds

The later operator supplies an isolated Discord bot/server/channel, new instance
roots and configuration, supported confined real Claude Code supervisor,
authorized workers and a disposable cloneable repository. Authorize included
usage and service/account access explicitly under #1310 before any live step.
Use separate new roots for budget fixture **B** and loop fixture **L**; never
copy/link production state, credentials or another running instance's config.
Keep tokens, service/user IDs, machine paths and raw transcripts private.
Record sanitized aliases for each root, scope, supervisor, worker and process.

The [approved-order configuration template](supervisor-order-acceptance.md#configuration-template)
shows the surrounding instance structure. Supply it privately with these
scenario-specific `scopes[].supervisor` values, verified by the parser above:

| Key | B: hourly-turn boundary | L: two-worker loop |
| --- | --- | --- |
| `agent`, `model`, `effort` | `claude-code`, operator-verified model, `high` | Same verified selection |
| `quiet`, `wake_every` | `5s`, `0` | `5s`, `0` |
| `turns_per_hour` | **3** | **30** |
| `sends_per_hour` | **20** | **20** |
| `tokens_per_day` | **2000000** | **2000000** |
| `loop_cycles` | **0** (isolates the budget) | **3** |
| `window_pace`, `conversations` | `false`, `false` | `false`, `false` |
| `reminders_max` | `0` | `0` |
| `autonomy` | `watch` | `act`, separately authorized only for the bounded fixture relay |
| `report`, `mention` | `every`, `never` | `every`, `never` |

Omit `fallback`, `quiet_hours` and `quiet_hours_share`. Keep the finite sends
and token limits as safety caps. Reaching an unintended cap is a confounded
run, not proof of the intended boundary. Do not increase caps during a run.
For B, `instructions` requires only acknowledging worker completions, no
starts/sends/reminders. For L, it defines the bounded relay below, identifies
only the fixture workers, and requires saving aliases, handled completion
markers and per-target send counts in `notes/index.md` and a named note.
Own-thread wakes start fresh conversations: a human setup exchange alone
cannot carry the relay plan across wakes. Verify the note with scoped
`read_file`/`write_file` tools; notes are supporting context, not cycle evidence.

Before starting, record daemon time zone/current hour, deadline, maximum turns,
and a cleanup owner. Each fixture has a **15-minute total deadline**, a
**2-minute maximum per expected turn/wake**, and a **60-second observation
window after the last relevant completion** (including the 5-second quiet
period and notice delivery). These are operator bounds, not runtime guarantees.
For B, require at least 15 minutes remaining in the same clock hour. Finish
before the hour changes; do not manipulate the real clock or wait overnight.
For L allow at most four supervisor sends per worker, eight total: let the
permitted fourth sends complete and observe them, but prohibit any fifth send.
At a time deadline, an exceeded send cap, unexpected approval/question, failed launch, provider stop, background
work or unrelated input, stop the fixture and retain the exact hold as NOT RUN
for assertions not established. An observed forbidden extra wake/cycle or
duplicate notice is FAIL even if the operator then stops it.

## Capture and observability

These commands are for the later authorized fixtures only. Every variable is
operator supplied; never point it at an existing deployment:

```sh
hataori version
claude --version
hataori run --root "$acceptance_root"
```

Keep that foreground daemon in its own terminal with private logs. In a second
terminal inspect that root only:

```sh
hataori threads --root "$acceptance_root"
hataori thread --root "$acceptance_root" "$supervisor_number"
hataori events --root "$acceptance_root"
```

Save a complete event snapshot after every stage, choosing a new private file
each time; preserve failures as well as successes:

```sh
(
  set -C
  hataori events --root "$acceptance_root" > "$new_event_capture"
)
```

Preserve positions and timestamps, scope/thread aliases, session/turn identity,
input provenance/key, completion outcome and background count. Count actual
`turn_started` events, not model claims or visible final reports. Match a
worker's supervisor-origin input (`from: supervisor:<scope>`) to its started
turn and `turn_ended`, then to the accepted wake's daemon-log receipt, input
and eventual start in the supervisor's own thread. The call key is on
`turn_started`, not `input`; correlate those events by session/turn identity.
Wake acceptance and its loop notice can precede that
wake's `turn_started` (for example when resuming an asleep session); correlate
the subsequent start without requiring it to exist at the notice timestamp.
Inspect the wake's actual digest coverage: a key's
high event position alone is insufficient when a wake names only selected
workers. Several worker ends covered by one wake count as one cycle for that
worker. Different workers keep separate counts even when they share a wake.

Pair event snapshots with actual Discord post captures and private daemon logs.
`supervisor woken` and `supervisor budget used up` logs aid correlation, but
repeated gate logs are not repeated chat notices. Count delivered notices in
chat; a stored notice or `post_sent` without its correlated text cannot prove
the exact message. There is no dedicated public budget/loop-count CLI or
per-dropped-end event. `hataori thread` is a summary, not the complete wake
input. Use the event input/digest and permitted tool activity when available;
if required text, usage or coverage is missing/truncated, leave that assertion
NOT RUN and state the observability gap. Absence of chat output alone never
proves absence of a turn. Do not export state databases or private provider
transcripts to fill gaps. Scrub and independently review captures before
publishing evidence locations.

## B: finite hourly budget, one notice

1. Start new fixture B. Wait for its bootstrap supervisor turn to finish with
   no background work; verify exactly **one** own-thread `turn_started` in
   this clock hour. Do not send human messages or type at that supervisor's
   terminal during this scenario. Bootstrap and human own-thread turns count
   toward the limit too; if the baseline is not one, stop and record the
   mismatch rather than silently changing the expected count.
2. As the authorized human, open an ordinary worker through the fixture chat
   trigger, using the operator's repository and a unique non-secret marker.
   Ask only for a short ACK, no writes, tools or background tasks. This worker
   is **human-started**, not `start_thread` for a person's delegated question.
   Its completion opens one wake; wait for the supervisor's second turn to
   start and finish. Send one further short ACK request to the same worker
   after everything is idle. Its completion must produce the third supervisor
   turn. Capture observed usage **3 of configured 3 turns this hour**, counting
   all starts in the hour. A `Budget used:` wake line is computed before
   admitting that turn; it can show 2 of 3 on the third turn's input.
3. Send the worker one more ACK request. After its real completion, the
   budget gate must hold the next automatic wake: **no fourth supervisor
   `turn_started` before the hour boundary**. Observe for 60 seconds. Require
   exactly one delivered notice in the supervisor thread containing
   `The supervisor's budget for this channel is used up: 3 of 3 turns this hour.`
   and the correct next-hour `until` time/zone. Its hourly exception text is
   expected; no `Its sends and starts are refused` suffix is expected here.
4. Within the same hour, send one last worker ACK request and capture its
   completion. Observe a further 60 seconds: still three supervisor turns and
   exactly one budget notice total. While the gate's hold timer is active,
   this unasked worker's later completion is folded into the pending work;
   it does not independently trigger another budget admission check. This
   extends the observation for extra turns/notices, but does not prove notice
   deduplication across repeated gate evaluations. Stop before the next hour;
   natural next-hour release and restart durability are not live claims of
   this bounded run.

FAIL: a fourth automatic supervisor turn in the same hour, wrong limit/usage
or hold boundary, no notice after an observed gate hold and completed delivery
window, or more than one delivered budget notice for this unchanged limit/end.
If the worker never completes or the chat/event connection fails, the missing
observation is NOT RUN, not a successful hold. No immediate cancellation of an
already running turn is expected: admission prevents a further automatic turn.

### Application budgets versus account/provider stops

`budget.go` holds when **used >= configured finite limit**. `turns_per_hour`
and `sends_per_hour` use the daemon's clock hour; `tokens_per_day` uses its
calendar day/time zone. Sends include starts, new reminders and proposals
(approval execution is not counted twice). The daily scope token count sums
per-turn increases in `input + output + cache_write + floor(cache_read / 10)`
across its confined threads. It is not the dashboard's unweighted token total.
An in-flight turn can exceed a token threshold; this is an admission budget,
not a per-request cancellation mechanism. Record real usage and the latest
end of all reached windows if later testing daily exhaustion. This procedure
does not spend tokens merely to exhaust the daily cap.

The budget holds wakes, not human direct inputs. Hourly limits also allow
the first completion of a worker the supervisor started for a person's
question, and qualifying failed starts; the daily token cap holds those too.
B deliberately avoids these paths. Reaching only the turn limit does not
itself refuse sends: the separate sends limit is checked at the API call.

Provider usage windows are account-wide percentages/reset times, including
usage outside hataori. With optional `window_pace: true`, being ahead of pace
can refuse new starts/sends while wakes continue; **strictly above**
`window_stop` (default 95) also holds automatic wakes. Its notice says
`provider window hard stop`, not application budget exhaustion. Provider CLI
quota failure (`reason: limit`), fallback and held inputs are separate paths.
They cannot substitute for B's configured counter boundary. B and L keep
`window_pace: false` and no fallback; an actual provider failure still stops
the experiment and leaves the intended unobserved assertion NOT RUN.

The budget notice key includes the UTC window end and reached limit kinds.
A newly reached second limit can legitimately produce a distinct notice;
that is why B isolates one reached limit. Do not generalize its one-notice
assertion to changing limits or later windows.

## L: two-worker relay at three accepted cycles

1. Start new fixture L. Its initial instructions must wait for the relay
   setup and ignore bootstrap ACKs. As the human create two ordinary workers
   **A** and **B** with short initial ACKs, identifying their unique fixture
   markers. Wait for those turns and any bootstrap wakes to finish. In one
   setup message in the supervisor's own thread, name both worker numbers,
   the bounded relay plan and seed markers. Have it persist the plan, then
   seed the relay with one accepted `send_to_thread` to each worker, numbered
   A1 and B1. The setup message's input is the last human reset; capture its
   position before the two seed sends. Finish any required approvals before
   this setup; a new approval during the relay invalidates the sequence.
   No worker turn that started before that reset contributes a counted cycle.
   Bootstrap completions/wakes are cycle **0**, not 1, and are never relayed.
2. After these seed sends, the supervisor relays each new completed output of A once to B and each
   of B once to A, with a fresh target-specific numbered marker. It uses
   `send_to_thread` (`number`, `text`) only for these workers. Workers ACK
   once and finish without background tasks or changes. Allow sends only
   when the target is idle; if busy is refused, retain that refusal, and do
   not count it as accepted input or a cycle. Stop for reconciliation rather
   than inventing a successful send. Use scoped notes on every fresh wake to
   prevent duplicate relays and enforce the four-send-per-target safety bound.
3. For **each worker separately**, number cycles **1, 2, 3** only when an
   accepted supervisor send starts its turn after the reset, that turn ends,
   and an accepted own-thread wake covers that completion. Preserve all three
   event positions and the wake's coverage. Initial human-started completions
   are bootstrap only and are not relayed or counted. Multiple worker completions folded
   into one wake do not justify assuming a particular total number of global
   wakes; count coverage per worker.
4. At the accepted wake completing cycle **3** for A, expect one notice for
   A; likewise for B. The **third wake is accepted**, not dropped. The exact
   notice format from `LoopNotice` is:

   > Thread #N went back and forth with the supervisor 3 times with no person's
   > message in between, so from now on it does not wake the supervisor. A
   > person's message in thread #N, or here, lets it wake the supervisor again.

   Here N is that worker's real fixture number, scrubbed to its stable alias
   for publication. A worker whose effective home is a conversation is told
   where that conversation is, not asked to reply in its own thread: the last
   sentence then reads `A person's message in thread #N lets it wake the
   supervisor again.`, with N the home conversation's thread. Require exactly
   **two delivered loop notices**, one per worker. Their timing is tied to acceptance of each third wake, even before
   its turn starts or another completion is dropped.
5. That final accepted wake may still send again: the guard drops later
   worker completions, it does not prohibit supervisor sends. Permit at most
   one fourth accepted send to each worker under the preauthorized relay.
   Capture both fourth completions. Over the subsequent 60 seconds require
   **no accepted cycle 4/wake covering either stopped worker**, and still
   exactly one notice per worker. Retain complete fixture daemon logs through
   this window: no new `turn_started` alone cannot establish non-acceptance.
   A `supervisor woken` receipt (scope/thread/covered position) must be matched
   to the eventual input/digest and start key to determine worker coverage.
   If receipt completeness, acceptance or coverage cannot be established,
   mark this assertion NOT RUN; do not count an unstarted accepted wake as
   successfully dropped. If the natural relay sends no fourth input,
   mark the dropped-completion probe NOT RUN; do not claim observed dropping
   from silence without a completed probe or add human inputs to force it.

During the counted sequence and final window, send no human worker/supervisor
messages, answers, proposal/interrupt decisions or terminal input. In merged
own-thread behavior a person's worker input resets that worker; a person's
input/answer/decision or terminal turn in the own thread resets scope counts.
An input delivered inside a worker's turn excludes that turn. If human action
is needed, stop and record the new reset; do not include reset behavior from
issue #879 or PR #1855, erase event history, or continue old cycle numbers.

FAIL: a notice before acceptance of that worker's third covering wake (not
merely before its `turn_started`), a missing/wrong
notice at cycle 3 after the delivery window, duplicate notice for the same
worker/reset, or an accepted fourth wake covering a stopped worker with no
intervening reset. More than four sends to either worker fails the experiment's
bound and requires immediate operator stop. A fourth worker **turn** alone
is allowed; a fourth counted **wake cycle** is the forbidden behavior. Missing
usage/coverage, an interfering budget or a required human reset leaves the
unproved stop assertion NOT RUN. The loop guard is before the budget, so
dropped ends should not spend an additional supervisor turn.

## Blank evidence record

Copy per live fixture/run. Actual observations and evidence locations stay
blank until recorded by an authorized observer. PASS needs captured facts;
FAIL needs the mismatch and evidence; unknown/unexecuted assertions stay NOT RUN.

| Run identity and authority | Value |
| --- | --- |
| Date/time, operator/observer and cleanup-owner aliases | |
| Source baseline / tested commit / modified build flag | |
| OS/platform version, hataori version, agent CLI versions | |
| Adapter/model/effort and included-usage/service authorization references | |
| Fixture root/config/scope/repository/process aliases | |
| Supervisor and worker aliases; last reset position | |
| Daemon time zone, hour/day boundaries, actual configured limits | |
| Start/deadline, turn/wake deadlines, final observation windows | |
| Observed turns/sends/weighted tokens; unexpected provider/budget holds | |
| Private/sanitized evidence locations and scrub-review reference | |
| Remaining parent, review, CI and external holds | |

| Action/assertion | Expected result | Actual result | PASS / FAIL / NOT RUN | Sanitized evidence location/time/positions |
| --- | --- | --- | --- | --- |
| B bootstrap and two completed wakes | Exactly 3 own-thread starts in one hour | | NOT RUN | |
| B first held worker completion | No turn 4; one correct budget notice | | NOT RUN | |
| B second held completion / final window | Still 3 turns, exactly 1 notice | | NOT RUN | |
| B attribution | Hourly application counter, not provider stop | | NOT RUN | |
| L accepted send/completion/wake cycles | A and B independently reach 1, 2, 3 | | NOT RUN | |
| L third-cycle notices | One per worker, correct count/reset | | NOT RUN | |
| L fourth completed probes / final window | No accepted cycle 4; still 2 notices | | NOT RUN | |
| Limits, missing observations and operator stop | Bounds honored; uncertainty retained | | NOT RUN | |
| Cleanup and retention | Only owned fixtures stopped, all work retained | | NOT RUN | |

Use one row per worker/cycle, including bootstrap 0 and fourth probe:

| Worker alias / cycle or probe | Send marker / accepted input position | Session/turn and start position | End position/outcome/background | Accepted wake input/key/start and coverage, or held observation window | Notice time/location | Verdict |
| --- | --- | --- | --- | --- | --- | --- |
| | | | | | | NOT RUN |

Overall live verdict: **NOT RUN**. Exact remaining hold: ______.
Evidence reviewer/date: ______. Parent acceptance status: ______.

## Stop, cleanup and offline validation

On a bound or mismatch, interrupt only this run's owned fixture turns:

```sh
hataori stop --root "$acceptance_root" "$worker_number"
hataori stop --root "$acceptance_root" "$supervisor_number"
```

Record these human actions as teardown, outside the counted windows. Once idle
and eligible, close both workers (for L) and the fixture supervisor:

```sh
hataori close --root "$acceptance_root" "$worker_number"
hataori close --root "$acceptance_root" "$supervisor_number"
```

Then stop only that fixture daemon with SIGINT/SIGTERM in its own foreground
terminal. Daemon exit alone leaves agent sessions running; account for every
owned process and report a refusal/remaining process to the fixture owner.
Retain roots, configuration, notes, workspaces and raw failure evidence for
private owner review. Never remove/reset workspaces, discard work/stashes,
kill unrelated processes, deploy/restart a service or alter provider login.
Any later credential/remote-fixture disposal belongs to its authorized owner.

For this documentation PR, run Markdown/link checks, `git diff --check`,
`gofmt -l .` (empty), and `GOMAXPROCS=4 go vet ./...`. No Go package is touched;
runtime tests stay with CI. If focused fake checks are later needed, these
selectors exist at the named baseline:

```sh
GOMAXPROCS=4 go test ./cmd/hataori -run '^(TestBudgetTurns|TestBudgetTokens|TestBudgetSends|TestLoopGuard|TestLoopGuardTellsAtTheLastCycle|TestLoopGuardResetInsideATurn)$' -count=1
```

Those tests use fake agents/services and synthetic time. Do not run their fake
`reply`, `usage` or `relay` scripts against real CLIs or put their outcomes in
the live record. tmux tests remain CI-only. Record docs checks and exact-head CI
separately; docs-only Linux/macOS job skips are skips, not executed runtime
PASS or real-agent acceptance. The landing owner retains the merge gate.
