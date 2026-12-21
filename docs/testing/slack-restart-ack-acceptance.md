# Real Slack restart and interaction ACK acceptance

This prepares [#1304](https://github.com/yousan/hataori/issues/1304), the restart
and ACK slice of [#337 Last](https://github.com/yousan/hataori/issues/337), via
[#2381](https://github.com/yousan/hataori/issues/2381). **No live run was
performed. All live results are NOT RUN.** A merged procedure is neither
recovery evidence nor completion of either parent.

## Baseline, established contracts and execution gates

Repository references were reviewed against merged main
`58cce2ae59af5a8be9c5120fdd1cde8f4218ea30`. Recheck these references, ownership
and the tested implementation before a future run.

| Reference | Established contract or limitation at this baseline |
| --- | --- |
| [Overview 4.3](../design/overview.md#43-the-session-host-and-terminal-holders) | Session hosts are detached from the daemon; restart reconnects to their sockets and resumes reading the stored offset. This is the recovery design to exercise, not live Slack proof. |
| [Overview 6](../design/overview.md#6-storage-and-layout) | Durable events, outbox identities and per-conversation catch-up positions support recovery; thread workspace paths are stored, not reconstructed from Slack IDs. |
| [Appendix E Slack](../design/overview.md#slack) | Restart/catch-up and ACK acceptance; three seconds is the desired test bound. The same deadline for Socket Mode is explicitly unverified. |
| [Fake-surface restart tests](../../cmd/hataori/e2e_restart_test.go) | `TestDaemonKilledDuringATurnFinishesIt` and `TestThreePostsWhileTheDaemonIsDownRunOnceEachInOrder` demonstrate separate test conventions for turn completion and ordered inputs, not real Slack delivery. |
| [Normalized ACK helper](../../internal/surface/slack/ack_dispatch.go), [its tests](../../internal/surface/slack/ack_dispatch_test.go) | ACK finishes before admission; a blocked dispatch need not block another ACK. Injected callbacks are not Socket Mode captures; the helper implements no deadline, connection or retry policy. |
| [Driver registration](../../cmd/hataori/main.go) | Slack is not registered as a runnable driver here. Offline helpers do not establish a working Slack instance. |
| [Events and identities](../protocol.md), [merge gate](../testing.md#the-merge-gate) | Use the tested revision's documented observations and retain existing protocol, review and CI obligations. |

Writing and reviewing this document needs no open prerequisite. **Execution**
waits for [#1303](https://github.com/yousan/hataori/issues/1303) first-use
acceptance and [#346](https://github.com/yousan/hataori/issues/346) driver/e2e
integration, including their dependencies, plus an operator-authorized isolated
Slack workspace/app/channel and real Claude Code included-usage environment.
Recheck the current issue gates; this document grants no service, account,
provider, spending or production authorization. Missing capabilities or
authorization leave dependent cases NOT RUN, with the exact reason.

The future operator must supply a reviewed way to correlate actual received
envelopes with completed ACK writes, observe blocked chat work, inspect complete
Slack thread history and identify real-agent input/turn boundaries. If merged
main lacks these observation seams, record the gap on #1304 and stop that case.
Do not invent flags, payloads, captures or instrumentation commands to fill it.
No driver, registration, retry, timeout, shared configuration or design changes
belong in this document. Simulated, callback, fake-agent and CI results remain
supporting evidence only. Preserve the parent's independent/provider and
authority/privacy reviews, any required Claude review, merge gate, final-head
and actual-main acceptance.

## Disposable fixtures, identity and bounded observation

The following steps are a future operator procedure, not commands executed by
this PR. Use a dedicated test user or VM, a harmless disposable repository,
isolated instance state/configuration and existing authorized test credentials.
Never copy or link a production configuration, credential or workspace.

1. Privately label the fixture set `F`, daemon `D`, detached session host `H`,
   real agent `A`, Slack thread `T`, session `S`, interrupted turn `R`, downtime
   replies `Q1`, `Q2`, `Q3` and ACK interaction `I`. Store the alias mapping and
   raw evidence privately outside disposable state. Record the tested commit,
   binary identity, OS/architecture, agent version/model/effort, Slack SDK and
   Socket Mode transport versions, app configuration revision, observer versions
   and authorization reference. Do not publish actual private identifiers.
2. Record a fixed run budget before starting: at most 30 minutes total, with
   the last 5 reserved for cleanup. Bound each process/history inspection to
   10 seconds. The turn must remain active through the kill and downtime;
   arrange a harmless bounded wait with the real agent in the isolated repo.
   Budget expiry stops observations; do not extend runtime/service timeouts or
   retry uncertain actions to obtain a pass.
3. Start only the disposable daemon using the operator's reviewed launch method
   for the tested revision. Record its exact executable/build, invocation role,
   private fixture root/cwd, PID, OS start identity and owning launcher. Separately
   inventory `H` and `A` and unrelated instances with their start identities,
   roles and ownership. A host may be detached/reparented: parent PID alone,
   a process name, PID file or successful signal-zero probe proves no ownership.
4. Before **any signal**, bind the target to a stable OS process handle acquired
   before validation, or an equivalently safe operator facility that prevents
   PID reuse between verification and signalling. Verify that handle still
   identifies `D`, the test-owned daemon for `F`, not `H`, `A`, an unrelated
   instance or a process group. If ownership or this identity binding cannot
   be proved, stop without signalling; retain all state and evidence. This is
   also the rule for cleanup. No broad name-based kill, group kill, service
   restart or signal to an inferred descendant is permitted.
5. Baseline the complete thread history, thread/session/workspace mapping,
   current event-log position, conversation catch-up position and delivery
   identities using read-only observations available at the tested revision.
   Preserve positions before advancing the observer. Do not edit the database
   or reset cursors. Event observations alone cannot prove Slack delivery;
   a screenshot alone cannot prove complete history or real-agent input order.

## Recovery cases

Perform R1–R3 as one sequence. Missing prerequisites are NOT RUN; an attempted
case that contradicts its expectation is FAIL. Retain partial observations and
never call an incomplete capture PASS.

| Case and parent criterion | Action | Expected observation | Required evidence |
| --- | --- | --- | --- |
| R0: fixture ownership (#1304 disposable daemon) | Complete the fixture/identity checks above before preparing the kill. | `D` is independently distinguished from `H`, `A` and unrelated instances, with a race-safe signal target. | Private launch record, executable/start identities, stable-handle ownership validation, aliased role inventory and observation times. |
| R1: kill during a real turn (#1304 restart; overview 4.3) | In `T`, ask the real agent to perform the bounded harmless wait and finish with a unique run-labelled marker. Observe `R` running and its work unfinished. Revalidate `D` and send SIGKILL to that daemon only. Confirm its exit while `H`/`A` survive. | The kill occurs inside `R`, before its terminal result; detached host/agent identities survive. | Input and `turn_started`/work observations bound to `T/S/R`, kill and exit times, surviving `H/A` identity snapshots, and independent host/real-agent evidence that R remained unfinished after D exited, or a correlated R completion time conclusively later than the kill. A last pre-kill running observation alone is insufficient. If R ended before the kill, this case fails; if ordering cannot be resolved within clock uncertainty, leave the criterion NOT RUN, never PASS. |
| R2: three downtime replies (#1304 catch-up; overview 6) | With `D` confirmed down, post three separate replies to `T`: `Q1: report marker one`, then `Q2: report marker two`, then `Q3: report marker three`, each with the run label. Record Slack acceptance and order for each; confirm `D` remains down through `Q3`. Restart only `D` against the same isolated state/configuration/build. | Exactly three distinct accepted posts exist during downtime. Restart reconnects to the same `T`, hataori thread, workspace and `S`; `H/A` remain the original processes. No replacement session/thread or extra trigger occurs. | Complete Slack history with message aliases and service timestamps, down interval bracketing all three posts, before/after mappings, host/agent identities, restart identity and persisted recovery positions. |
| R3: once, in order, and one final (#1304 recovery; Appendix E) | Follow recovery for up to 10 minutes after restart within the global budget; then observe a further 60 seconds for duplicates. Reinspect the complete thread and event tail. | Real-agent input consumption shows `Q1`, `Q2`, `Q3` exactly once in that order. Every recovered bot reply has one delivery identity and appears once, in order. `R` has exactly one terminal completion and exactly one final-response delivery containing its unique marker in `T`. | Correlated real-agent input/turn observations, durable event positions and delivery identities, full Slack history before/after, expected versus actual input/delivery counts and order, plus the duplicate-observation interval. |

The one final response in R3 belongs to the interrupted turn `R`. The three
downtime inputs may produce subsequent turns/final responses; correlate each
to its own input and turn rather than treating them as duplicate finals of `R`.
If input batching occurs, prove each labelled input's one-time consumption and
ordering separately; text echoed in a final answer is insufficient. Record the
actual turn grouping. Prompt repetition, progress/status posts, edits and quoted
markers are not final-response deliveries. A missing completion, duplicate,
reordering, replaced session, lost input or surviving-process mismatch is FAIL.
The bounded duplicate window supplies no guarantee about all future time.

## Interaction ACK cases and timing limitations

Use a fresh labelled interaction in the isolated Slack fixture after recovery;
do not submit real permissions, destructive actions or account changes.
The action must be one already supported by the tested, merged driver.

1. A1 (unblocked baseline): press a harmless real button and correlate the
   received Socket Mode interaction envelope and its exact `envelope_id` with
   the ACK written on that connection. Record these timing points:
   - `t_ui`: observed user press time (UTC and observer uncertainty).
   - `t_recv`: first observation of the complete envelope at the driver ingress.
   - `t_ack_start`: start of the ACK write for that envelope.
   - `t_ack_done`: successful completion of the ACK write, not queue admission
     or a callback returning before transport completion.
   - `t_work_start` and `t_work_done`: downstream chat work entry and completion.
   Use one monotonic clock for the transport/work points. Retain UTC anchors,
   resolution, instrumentation overhead and any clock-domain offsets separately.
2. A2 (blocked work, #346/Appendix E): use an already reviewed, fixture-scoped
   observation/control seam to hold downstream chat work while leaving Socket
   Mode ingress and transport runnable. Obtain positive evidence that work is
   blocked; a slow model response alone does not prove this. During that block,
   press another harmless labelled button. Correlate and time its envelope and
   ACK as above. Keep the block until after `t_ack_done` and for at least 5
   seconds, bounded to 10 seconds, then release it and observe work continuing.
   Abort the case if the seam is missing or would change production/runtime
   policy. Record NOT RUN rather than substituting a fake sink result.
3. For both cases, require a successful ACK for the exact received envelope,
   before that envelope's work starts, with measured
   `t_ack_done - t_recv <= 3 seconds`. For A2, also require ACK completion
   **inside the independently observed blocked interval**, followed by work
   continuing after release. Inventory and correlate all other fixture envelopes
   received during the observation interval, recording their ACKs and elapsed
   times too; do not select only the fastest button sample. Record sample count,
   failures, missing observations, reconnects, redeliveries and user-visible
   success/error indicators. Missing ACKs or an observed bound violation fail
   the case. An uncertainty interval crossing three seconds is not a pass.

The three-second value is **this acceptance test's desired bound**, preserved
from Appendix E/#346. The overview records an HTTP interaction deadline but
marks the corresponding Socket Mode service deadline **unverified**. This
procedure does not assert that Slack imposes that same deadline. Even a measured
pass does not establish it. ACK ordering in a normalized helper is also not a
live service measurement.

Name the limitations in each record: local receive excludes Slack emission,
network transit and any earlier SDK buffering; write completion is not a
server-side ACK receipt/acceptance timestamp; UI timing includes network and
render delay; clocks, resolution and observer overhead limit precision; logging
can lose events; reconnect/redelivery can change the observed path; a finite
sample cannot prove a universal latency bound. Do not infer server timing from
a missing UI error. If only SDK queue time is observable, label it as such and
leave the transport-timing criterion NOT RUN. Do not adjust retries or deadlines,
fabricate wire output or intentionally exceed a supposed service deadline.

## Blank evidence record

Copy one record per future run. Every case uses PASS / FAIL / NOT RUN;
all initial live results below are NOT RUN. Fill every field or explain its
absence. Evidence locations are relative, scrubbed references, never private
absolute paths. Keep the raw-to-public alias map private.

| Case | Tested commit | Relevant versions/config revision | Disposable fixtures | Expected result | Actual result and limitations | Evidence location | Result |
| --- | --- | --- | --- | --- | --- | --- | --- |
| R0 ownership | — | — | F/D/H/A | Distinct owned identities; safe signal binding | — | — | NOT RUN |
| R1 interrupted real turn | — | — | F/D/H/A/T/S/R | Daemon killed during R; H/A survive | — | — | NOT RUN |
| R2 downtime and restart | — | — | F/D/H/A/T/S/Q1/Q2/Q3 | Three accepted downtime replies; same thread/session/state | — | — | NOT RUN |
| R3 recovered delivery | — | — | F/T/S/R/Q1/Q2/Q3 | Inputs/replies once in order; one final for R | — | — | NOT RUN |
| A1 ACK baseline | — | — | F/T/I-baseline | Exact envelope ACK before work, measured within 3 s | — | — | NOT RUN |
| A2 blocked-work ACK | — | — | F/T/I-blocked | ACK during proven block within 3 s; work resumes | — | — | NOT RUN |
| C stop, cleanup and scrubbing | — | — | F/D/H/A | Only owned fixtures stopped; data retained safely; public evidence scrubbed | — | — | NOT RUN |

For A1/A2 attach a timing ledger: envelope alias, connection alias, sample role,
all timing points, block start/release, elapsed duration, uncertainty, ACK
outcome, work outcome and evidence reference. For recovery attach input/turn/
delivery count and identity ledgers, UTC plus monotonic elapsed times, cursor
before/after, observation cutoff and any unobserved interval. Do not put raw
payloads or private IDs in these public tables.

## Stop, cleanup and publication

Stop on uncertain identity, unexpected scope/account access, provider/login
failure, missing observation capability, exhausted budget or a failed case.
Record the exact reason and leave dependent cases NOT RUN; do not retry a
possibly accepted input, press or post to conceal uncertainty. Release any
fixture-owned block through its reviewed control path. Retain state and raw
evidence for investigation before attempting cleanup.

For case C, stop only recorded fixture processes using the same identity/handle
checks as R0, including detached `H/A` separately. A daemon exit alone does not
stop them. Use the tested fixture's reviewed graceful stop facility first;
escalate only through the operator's owned-process handles. If identity cannot
be re-established, send no signal and retain data with cleanup marked incomplete.
Verify recorded fixture processes exited and unrelated instances were untouched.

Preserve workspaces, untracked files, commits, nested repositories and evidence.
Do not delete or reset a directory whose contents/ownership are uncertain.
Only an authorized operator may later remove proven disposable fixtures using
the repository's safe-removal policy after evidence retention. Never change
production state, service registration or shared configuration for this run.

Before publishing, scrub hostnames, local absolute paths, workspace/team/app/
channel/thread/user IDs, credentials, tokens, headers, private repository URLs,
raw process arguments and private prompts. Use stable aliases across captures
to preserve identity comparisons, message order, timestamps/durations and
expected/actual counts. Review screenshots and capture metadata as well as text;
retain originals privately. Publish only the scrubbed record and evidence links
under #1304, distinguishing actual real-service observations from supporting
tests. No captures are supplied or execution claimed by this preparation PR.
