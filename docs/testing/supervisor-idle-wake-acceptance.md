# Supervisor idle-hour and wake-folding acceptance

This is the offline preparation for [#2357](https://github.com/yousan/hataori/issues/2357).
The real-agent evidence remains on [#1310](https://github.com/yousan/hataori/issues/1310).
**No live step has run; every live result is NOT RUN.** Writing, reviewing or
merging this document does not complete the parent, release its external hold,
authorize provider usage or change its review and acceptance gates. Budget
exhaustion and loop-guard acceptance belong to the separate preparation cut.

## Checked source baseline

All command forms, configuration keys, test selectors and source links below
were checked against merged main
**`7d3c6d3eec99400bb205796278e7541ad8cfd4d2`**. Relative links identify files at
that baseline; before executing against a newer build, recheck and record them
at the tested commit. No unmerged issue or PR is a prerequisite for this text.

| Contract | Checked source |
| --- | --- |
| Idle silence and folding criteria | [Overview section 7.1](../design/overview.md#71-supervisor-agent), [Appendix E Supervisor](../design/overview.md#supervisor) |
| Fixture configuration and defaults | [Configuration](../configuration.md#scopessupervisor), [parser and defaults](../../internal/instance/config.go) |
| Quiet starts at the first event; durable wake keys and sends | [Waker](../../internal/supervisor/wake.go), [accepted input and SentTo](../../internal/core/core.go) |
| Launch, resume, input delivery and agent observation | [Runner](../../internal/runner/runner.go), [Claude adapter](../../internal/agent/claudecode/adapter.go) |
| Observable input and turn fields | [Input](../protocol.md#event-input), [turn start](../protocol.md#event-turn_started), [turn end](../protocol.md#event-turn_ended), [post delivery limits](../protocol.md#event-post_sent) |
| CLI forms and event snapshots | [CLI](../../cmd/hataori/main.go) |
| Same two workers; simulated idle/single/burst coverage | [Acceptance test](../../cmd/hataori/e2e_supervisor_acceptance_test.go), [wake helpers and tests](../../cmd/hataori/e2e_supervisor_wake_test.go) |
| Live-test boundaries, CI filters and landing gates | [Testing](../testing.md), [CI workflow](../../.github/workflows/ci.yml), [path filters](../../.github/filters.yml) |

## Operator prerequisites and fixture settings

Do not execute this procedure as part of the documentation PR. The parent
requires an operator-authorized isolated bot/server and a real agent using
included usage. The operator must provide a disposable instance root, separate
configuration and credentials, a permitted real Claude Code supervisor, two
ordinary fixture workers A and B in the same scope, and a disposable repository
with a predetermined acknowledgement-only task. No worker makes a code change,
starts a background task, opens a PR or starts another worker for this exercise.
Use the existing supported confined launch for the supervisor. Supply a model
and effort supported by the installed adapter and record the actual CLI version;
this procedure does not authorize login, upgrades or account/provider changes.

The fixture owner supplies its complete configuration using the configuration
reference above. This table describes settings in that new fixture only; it is
not an instruction to edit an existing deployment.
Leave `cleanup.remove_closed_after` unset (its default is off) so closed fixture
workspaces remain available for evidence and retained-work review.

| Setting | Required fixture value or observation |
| --- | --- |
| `owner`, `people`, `scopes[].key`, `client`, `enabled`, `people` | Operator's disposable surface and identities; supervisor person has `supervisor:<scope-key>` in `ids` and is allowed in this scope |
| `scopes[].supervisor.agent`, `model`, `effort` | Authorized `claude-code`, verified model and effort; record resolved values |
| `scopes[].supervisor.autonomy` | `watch`, so the supervisor cannot send/start/interrupt workers |
| `scopes[].supervisor.quiet` | Positive duration Q, recorded before start; select enough time for ten real acknowledgement turns, rather than assuming fake-agent timing |
| `scopes[].supervisor.wake_every` | JSON string `"0"`, avoiding routine-end throttling |
| `scopes[].supervisor.threads_max`, `output_max` | Keep defaults 20 and 1024; require both A/B and each complete short result marker to fit in the digest |
| `scopes[].supervisor.report`, `mention` | `every`, `never`; do not hide unsolicited reports with `needed` or `digest` |
| `scopes[].supervisor.instructions` | Read-only observation; create no reminders or lookups; return exactly `(quiet)` on automatic wakes without an actionable result |
| `idle` and supervisor budgets/loop guard | Record actual values and available headroom; retain finite protections and allow ordinary sleep/resume; any hold must be reported |

Only the same A and B participate throughout. Their accepted operator chat
messages leave no supervisor conversation as a worker home; require their ends
to route to the scope's own supervisor thread S. Confirm S's `kind: supervisor`
in `thread_created.data.kind` from `hataori events` (the formatted `thread` and
`threads` CLI outputs omit kind), and record both worker aliases and session
identities. Do not substitute a conversation
thread or replace a worker midway. Drain initialization turns and their wakes
before establishing any baseline. No open requests, background tasks, pending
inputs, reminders, lookups, deferred instructions, unconsumed wakes or other
workers may remain in this scope.

The operator also supplies private evidence storage, a capture method covering
launch/input/turn and provider request boundaries, a clock with elapsed-time
measurement, a cleanup owner, and a bounded settling deadline. Record the
deadline before the run, allowing Q plus the operator's measured waker event-read,
real launch and turn latency. Reserve a separate post-completion observation
window of at least Q after that deadline. Do not silently extend a deadline
after a failure. Missing prerequisites
leave the affected assertions NOT RUN, with the exact gap recorded.

## Evidence boundary: silence is not absence of requests

Count the following separately over each interval, with a continuous capture
and event-position boundaries. Map private identities to consistent aliases;
keep timestamps, ordering, keys and correlations needed to audit the counts.

| Observation | What it establishes and its limit |
| --- | --- |
| Surface capture of S's chat thread | Number of actual posts. `(quiet)` suppresses a post after a real turn; zero posts does not establish zero model requests. `post_sent` is conditional on a plugin grant, so its absence alone is insufficient. |
| Accepted wake identity | The waker uses a `hataori-wake-` key and the core retains accepted keys in its inbox (`SentTo`); the fake helper `taken` counts those independently of delivery. There is no dedicated accepted-wake listing CLI here. Correlate each wake's `turn_started.key` with its input and digest; if independent acceptance cannot be captured with an already-authorized fixture observer, mark that count as inferred from the turn or as an evidence gap, never as a direct inbox measurement. |
| S's `input`, `turn_started`, `turn_ended` events | Match thread, session, turn, key where present, timestamp and event position. Count all turns, including `by: agent` or `terminal`, not just wake-key turns. Input delivery can lag acceptance; a core turn start does not prove the real agent received a prompt or called the model. |
| Real supervisor launch/resume and input observations | Reconcile the runner's launch/resume path and codec delivery with the authorized fixture's agent/host lifecycle and real prompt/turn observations. Include new sessions and resumed ones, queued input and agent-initiated activity; a process remaining alive or sleeping alone proves no request count. Do not attach a terminal or send a probe during a measured interval. |
| Complete real CLI/provider request evidence | Required for the parent's literal “no model request” assertion, including requests within an existing turn and background activity. Hataori's public events are not a provider-request audit log. Document the observer's coverage and source/version semantics; a usage total, absence of chat output, zero core turns or a quiet transcript alone cannot certify zero requests. |

For idle, require zero accepted wakes, zero S inputs, zero new S turns and no
unexplained supervisor launch/input/agent activity. These establish the bounded
application observations only. Mark **no model request: NOT RUN (evidence gap)**
unless an authorized observer covers that actual boundary for the whole hour.
If that observer sees a request, the assertion is FAIL even if chat stayed
silent. Never invent an instrumentation command, enable network interception,
read credentials or export private provider transcripts to fill a gap. Record
the missing boundary for the parent operator. Worker requests in single/burst
stages must be distinguished from S's; one supervisor turn may make multiple
model requests, so the positive-stage criterion counts turns, not API calls.

## Later live sequence

1. **Start only the authorized fixtures.** Record the tested commit, clean or
   modified build, OS, CLI versions, model/effort, sanitized configuration and
   observer coverage. The checked CLI forms are:

   ```sh
   hataori version
   claude --version
   hataori run --root "$acceptance_root"
   ```

   The operator supplies `acceptance_root` for the new disposable fixture only.
   Run its daemon in a foreground terminal with private logs. In a second
   terminal use only that root and its verified thread numbers:

   ```sh
   hataori threads --root "$acceptance_root"
   hataori thread --root "$acceptance_root" "$supervisor_number"
   hataori events --root "$acceptance_root"
   ```

   Create A and B through normal authorized chat orders in the fixture channel,
   asking each only to acknowledge its unique marker and wait. Wait for both
   turns and all initialization wakes to finish. Record cumulative baselines
   W0 (accepted wakes), I0 (S inputs), T0 (S turns), and event position P0;
   record evidence gaps independently. Verify zero background tasks and open
   requests in all three threads. Require worker `turn_ended` events to report
   `outcome: completion` and `background: 0` at setup and in the measured stages.
   Baseline turns do not count in the increments.

2. **Observe a real idle hour.** Record UTC start t0, elapsed-clock start and
   event position; continuously observe the unchanged A, B and S for at least
   3,600 real elapsed seconds. No synthetic clock, host suspend, daemon restart,
   disconnect, lost observer coverage or pending activity is allowed. At t1,
   record elapsed duration and end position before sending any single input.
   Expected deltas from t0 to t1: **W=0, I=0, T=0** and no model request under
   the evidence rule above. Ordinary idle sleep is recorded, not disabled or
   confused with a model request. Any unrelated reminder or traffic invalidates
   the claimed idle interval; retain it as invalid and start a new full hour
   only after draining activity and recording a fresh baseline.

3. **One end, one turn.** After t1, send A one operator message: acknowledge
   unique marker `single` once, perform no tools/background work and wait.
   Observe one real A `turn_ended`, recording thread/session/turn and event
   position e1 with its timestamp. S must receive no wake before e1+Q. The waker
   arms its timer when it processes that first event, which may be later than
   the event timestamp. Event-time+Q is a conservative lower bound, not an
   observation of the actual timer's start or expiry. By the
   predeclared settling deadline require exactly one accepted wake, one matched
   digest input and one completed S turn: **W=1, I=1, T=1** relative to this
   stage's baseline. Confirm B has not run. Require the digest to identify A
   and its single result. Record no post separately from a silent `(quiet)`
   result. A hold, failed delivery or blocked turn does not count as success.

4. **Ten ends, one turn, same workers.** After S's single wake has fully ended
   and all three threads are idle, take a new baseline. Send acknowledgement-only
   messages with unique markers `burst-0` through `burst-9`, alternating A/B;
   wait for each target's turn end before sending its next message. Record all
   ten distinct thread/session/turn/position tuples. The tenth end must occur
   strictly before the first end's timestamp plus Q. This is a conservative cutoff
   for worker event timestamps: the waker starts Q when it processes the
   **first** event, and later ends do not extend it. Record event-time bounds
   separately from any directly observed reader/timer bounds; do not infer the
   latter from timestamps. If real CLI latency cannot fit,
   mark this attempt invalid; select a larger supported Q in a fresh fixture
   run, record it and reestablish the sequence rather than changing Q mid-run.
   Require no accepted wake or S turn before that first-end+Q boundary. By the
   settling deadline require exactly one additional wake/input/completed turn:
   **W=1, I=1, T=1** for this stage, **T=2** since the idle baseline. The digest
   names A and B once each with their latest results (`burst-8`, `burst-9`);
   folding need not reproduce all ten results. Ten worker ends do not mean ten
   digest entries or ten supervisor turns.

5. **Settle and preserve evidence.** Continue through at least one further Q
   after the burst wake finishes, within the declared observation window;
   require no additional wake/input/S turn from those ten ends. Preserve all
   captures and final counts. Other reminders, human messages to S, worker
   activity, approvals or traffic during the burst or settling period invalidate
   that interval; never subtract them to obtain the expected count. Record an
   observed invariant violation as FAIL, an unexecuted/unobservable assertion as
   NOT RUN, and contamination as an explicit invalid attempt, not PASS.

For private event snapshots, the operator chooses a new filename each time:

```sh
(
  set -C
  hataori events --root "$acceptance_root" > "$new_event_capture"
)
```

This retains JSON events and positions; it does not add missing provider or
acceptance telemetry. Scrub and review excerpts before publication; publish no
tokens, raw service/user IDs, absolute host paths, credentials or private text.

## Blank timeline and evidence record

Leave the fields empty until the authorized run. Status values are
PASS / FAIL / NOT RUN; invalid attempts include their contamination reason.
No row below asserts a live result.

| Run metadata | Operator record |
| --- | --- |
| Tested commit; binary version; modified state | |
| OS/platform; hataori and agent CLI versions; adapter/model/effort | |
| Disposable scope, S, A, B and session aliases | |
| Quiet Q; wake_every; idle; budgets/loop guard headroom | |
| Included-usage/environment authorization; cleanup owner (sanitized) | |
| Observer coverage and gaps: acceptance, launch, input, turn, provider | |
| UTC and elapsed clock source; settling deadline | |
| Private raw capture custody; sanitized evidence locations | |

Add ten separate burst-end rows; do not collapse their identities into a total.
Each turn identity is thread/session/turn plus event position. Record W/I/T as
cumulative values and stage deltas so bootstrap activity cannot disappear.

| Stage/action | UTC / elapsed; start/end positions | Worker end identity / marker | Accepted wake key / evidence quality | S session/turn; W/I/T | Expected | Actual; status; sanitized evidence / gap |
| --- | --- | --- | --- | --- | --- | --- |
| Settled baseline; Q/config recorded | | | | | No pending activity | |
| Idle start t0 | | | | | Start real hour | |
| Idle end t1 | | | | | Elapsed >=3600s; delta 0/0/0; no request | |
| Single end e1 | | | | | One A end | |
| Single event-time+Q lower bound; wake and completion | | | | | Delta 1/1/1 after Q | |
| Burst baseline and first end | | | | | First end starts Q | |
| Burst ends 2–9 (expand individually) | | | | | Same A/B; unique identities | |
| Burst tenth end | | | | | Before first end+Q | |
| Burst event-time+Q lower bound; wake and completion | | | | | Delta 1/1/1; digest A/B latest | |
| Post-burst settling end | | | | | No extra W/I/T | |
| Unrelated activity / invalidation | | | | | Retain invalid interval; no subtraction | |
| Stop / cleanup | | | | | Fixture processes stopped; evidence retained | |

Record independent conclusions, each with action, expected/actual, status and
sanitized evidence location: idle no chat post; idle no accepted wake/input/turn;
idle no model request; single wake; burst folding; post-burst settling;
observability gaps; fixture cleanup. A passing chat-silence row cannot promote
the model-request row to PASS. Missing request coverage leaves the parent's
idle criterion open even when application counters match.

## Stop and cleanup (fixture only)

After final evidence collection, the operator may stop a running fixture turn
with the checked command below, using only the verified disposable number:

```sh
hataori stop --root "$acceptance_root" "$fixture_thread_number"
```

Record the interruption outside the measured intervals. Drain any resulting
wake and wait until the fixture threads are eligible to close: no running turn,
open request or protected background task. Close S first, then A and B, repeating
the checked command below for each verified disposable thread number:

```sh
hataori close --root "$acceptance_root" "$fixture_thread_number"
```

Confirm each close succeeds and the thread is closed. A refusal is a cleanup
hold to record and resolve through the fixture owner, never permission to remove
its files. Only then end the foreground daemon started for this fixture with
Ctrl-C and confirm its own child/agent processes have ended through the
operator's existing fixture process inventory. Stopping the daemon alone leaves
agent sessions running; `stop` only interrupts a turn. If a process remains,
record it for the fixture owner; never use broad process kills, system services
or another instance's root. Preserve configuration,
workspaces and captures for review. Do not run removal/reset commands or delete
directories; disposal is the fixture owner's separately authorized work after
checking retained work and evidence. No production data/configuration,
deployment, restart of an existing service or device operation belongs here.

## Offline checks and handoff

The existing selectors below identify fake-agent regression coverage only:

```sh
GOMAXPROCS=4 go test ./cmd/hataori -run '^(TestSupervisorTwoWorkersIdleThenSingleAndBurst|TestWakeOncePerTurnEndAndPerBurst|TestWakeNotByItsOwnThreadOtherScopesOrAnIdleHour)$' -count=1
```

Their `wakeClock` advances an hour in short steps; it is never the live idle
hour. This documentation-only change touches no Go package and requires no
local runtime/tmux test. Check Markdown structure, all link targets/anchors and
the command/configuration/selector inventory against the named baseline, plus
`gofmt -l .`, `go vet ./...` and the applicable hosted documentation filters.
Record skipped Linux/macOS jobs as skipped, not executed test passes. The
landing owner still applies the existing merge gate and required independent
reviews; this child supplies a procedure, not live acceptance or a merge.
