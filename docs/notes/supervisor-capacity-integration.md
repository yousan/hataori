# Supervisor capacity integration contract

Parent: #1255. Runtime integration: #1361. This is acceptance preparation,
not evidence that capacity wakes are enabled or that a prerequisite is released.

## Boundary

Use the scoped `Supervisor.Workers` value delivered by #1364. Zero disables
capacity-triggered wakes, but does not remove the activity line from other wakes.
The target supplies information to the supervisor; it neither starts workers nor
grants admission authority. Machine capacity and issue selection remain outside
this feature.

Consume #1352's `SnapshotCapacity` and #1353's `reduceCapacity` after their
accepted integration. Do not duplicate either helper. Observe only authorized
ordinary workers of the scope. Bind current session identity, state and current
turn consistently; process liveness, retained state and an old turn event are not
proof of a running turn. Unavailable, paused, pending-placement, closed, confined
and non-worker observations do not become idle workers. A newer unavailable
observation replaces an older known one. Counts need not partition all threads.
Unknown last-ended time stays unknown. Idle titles are authorized data, quoted
as data rather than instructions.

## Deterministic acceptance scenarios

Use the existing `wakeTest` daemon/fake-agent harness and `wakeClock`; drain the
event stream to its caught-up barrier before advancing the clock. Assert accepted
wake inputs and turn-start keys, not calls to `Gate.Admit` or timer creation.
Each row below is a required runtime assertion, not a claim of an implemented test.
Let Q be the configured quiet period and A an accepted capacity wake time.

| Case | Arrangement and action | Required observation |
|---|---|---|
| Quiet boundary | Target 3, one running worker; keep the deficit through Q minus one tick, then Q | No early capacity wake; exactly one at eligibility |
| No-event deficit | Start with an idle scope and target 3; no reminders or new turn ends | A timer eventually wakes after Q without polling or unrelated input |
| Disabled | Omitted target and explicit zero; advance beyond Q and an hour | No capacity-triggered wake; ordinary wakes still contain the count line |
| At target | Three and four running workers with target 3 | No capacity candidate delivered |
| Hour boundary | Deficit persists after A; advance to A + 1 hour minus one tick, then boundary | No repeat before boundary; exactly one newly keyed wake at eligibility |
| Reset | After A, accept a person's message or start an ordinary worker, separately | Hour suppression resets; required quiet still applies; replay of the same fact does not keep resetting time |
| Other wake | Deliver a reminder or worker-completion wake during the deficit | Quiet restarts from that wake; capacity does not immediately duplicate it |
| Recovered deficit | Reach target, then fall below again, including same-timestamp replay | Prior accepted-delivery watermark cannot charge the new deficit a second time |
| Authorized facts | Mix scopes, kinds, ready/unavailable workers and a replacement current session | Only valid current ordinary-worker facts count; no foreign ID or title appears |
| Unknown observation | Replace a known running observation with unavailable current state | No retained running/idle inference and no invented last-ended timestamp |
| Budget hold | Exhaust hourly or daily budget before capacity becomes eligible | Zero deliveries during hold; one eventual wake after release with refreshed facts |
| Hold restart | Restart after a gate holds a capacity-only wake, before storing a send | The candidate is reconstructed/re-armed without an unrelated event; no loss or duplicate |
| Busy refusal | Start a supervisor turn between preparation and Send | No acceptance timestamp on refusal; retry follows existing readiness and budget gates |
| Stored restart | Crash after storing a wake, before Send; restart | The same pending key is retried once through the existing recovery path |
| Accepted restart | Crash after accepted Send, before cursor/acceptance bookkeeping; restart | Core deduplication prevents another input; durable acceptance/hour state is reconciled |
| Quiet restart | Restart while a sustained deficit is waiting for quiet | Recovery cannot create an early wake or require a new worker event to make progress |
| Stopped supervisor | Compose with #1422 active stop and inactive-stop held-person recovery | Stop/reset and held inputs remain intact; capacity cannot bypass the stop or consume the person's input |
| Destination | Compose with #877 home readers and #892 unlisted policy | Counts accompany authorized wakes; a deficit does not multiply autonomous wakes across readers or resurrect a forbidden own thread |
| Next-wake adapter | Compose with #1462's next eligible confined launch | No running-turn replacement; pending key/context, budget and delivery state survive the adapter choice |
| Every wake | Exercise completion, reminder-only, decision-only, stale-background, held-person and recovered sends where enabled | Exactly one scoped running/idle line, plus target only when set; idle details accompany capacity wake |

Use real captured agent/service output when adding a parser or changing one.
New acceptance scenarios use the existing fake agent and actual persisted daemon
events; they are not fabricated captures. Capture final rendered inputs and update
the applicable wake and layer goldens only after integration fixes their format.

Negative controls must fail the behavioral assertion when independently removing
scope/current-turn filtering, quiet, hour suppression, accepted-delivery checking,
capacity-only budget admission, held-candidate recovery or send deduplication.
Do not count a fixture that still passes with the fix removed as regression proof.

## Concrete integration seams

The inspected main is `02ad6fdbd2bb2db402a02210e0c28e31bb05e1dd`.

- `cmd/hataori/daemon.go`: pass the parsed target into the scope's waker. No
  parser, adapter-choice or ordinary-worker admission change is needed here.
- `internal/supervisor/wake.go`: `run`/`event` need a deficit timer that survives
  replay; `empty` and `prepare` must recognize capacity-only work. Currently the
  gate loop exits when threads, decisions and reminders are all empty. Adding a
  timer alone would therefore bypass admission or drop the candidate.
- `prepare`/`attempt`: observe authorized current facts before constructing a new
  wake; preserve readiness rechecks, `Refuse`, pending context and stored-send
  replay. Define the observation point in the final documentation; a stored wake
  replay is not permission to rewrite an already accepted input.
- `WakeKey`/`keyFor` and durable storage: capacity-only hourly wakes may occur
  without a new worker-event position. Specify a distinct durable candidate
  identity while keeping retries identical and preserving existing reader,
  reminder and partial-wake suffix parsing. Review internal key consumers before
  choosing the representation; no public protocol change is assumed.
- `attempt`/`delivered`/recovery: candidate eligibility is not acceptance. Persist
  or reconstruct policy timestamps and the acceptance watermark from authoritative
  facts across crashes. Main also calls `next` after plugin suppression, so
  cursor advancement alone cannot prove accepted capacity delivery. Preserve the
  plugin's existing suppression semantics without marking a refused input accepted.
- Layer and configuration reference: describe known counts, zero, quiet/hour/reset,
  budget delay and information-only target. Preserve other owners' paragraphs.

`reduceCapacity` takes authoritative nondecreasing timestamps. Its inspected
contract makes accepted delivery win a same-timestamp reset and retains an
acceptance watermark across recovery to target. A worker start or human input
resets the hour; only a wake restarts quiet. The caller must not substitute
observation time for replayed fact time. An adapter switch is neither reset event.

## Owner and landing order

The following are checkpoints, not standing release grants. Re-read actual main
and the owners' exact receipts before integrating a shared hunk.

| Owner/change | Inspected checkpoint | Boundary before runtime integration |
|---|---|---|
| #1364 / #1382 | Merge `907c4dcf17bf57863874f590b6171baea04b35a3` is an ancestor of inspected main | Reuse Workers parser and tests; do not reimplement |
| #1352 / #1376 | Published `5640e483a259fec0c19584c2fb50b259bdccf647` | Existing owner completes required current-head Claude/authority and landing gates |
| #1353 / #1616 | Published `28408e344238bb2ad3b769a5e354c99bae40a8c7` | Existing owner completes required Claude and landing gates; retain caller timestamp contract |
| #877 / #1003 | Published `3c2afd3e4513a34b559f614cb5bf2ed32a24e022` | Current-main conflict unresolved in latest landing receipt; reader/destination, keys, prepare/attempt/delivered and storage remain owned |
| #876 / #1005 | Published `54ce039f0296404d1ee9d09a67a9b66d831c4c20`; owner-reported unpublished `7a4e6c51ca45ca577202436ae1685dfc34444f4a` | #1166 hold and current-main conflict; wake file context and acknowledgement remain owned |
| #892 / #1013 | Published `eb4779e3cc0090b374edcd9377b895d14c727e62` | #873 precedes it; `loadWaiting` and `attempt` unlisted suppression remain owned; protocol-only releases do not release them |
| #1422 / #1429 | Published `b1572f14a5f8d3ac25f0759b000cbdf024d94cb2`; inactive-stop recovery repair assigned | Reconcile owner repair of `CaughtUp`, stop timers, held-person preparation and acknowledgement before capacity recovery |
| #1462 | Fallback parent has a separate owner | Disjoint config/docs proceed; coordinate only actual next-wake/acceptance intersections; no running-turn replacement |

Independent acceptance preparation may proceed now. Runtime integration follows
the helper merges, existing parser verification, and actual #1003/#1005/#1013
merges plus their explicit waker release. Reconcile #1429 and #1462 intersections
on the resulting main. Path overlap alone does not reserve an entire file or stop
disjoint work. Do not import an unmerged donor branch or infer release from review.

## Completion evidence

Keep separate evidence for deterministic tests and negative controls, rendered
goldens/docs, independent final-head other-vendor review, explicit required Claude
review and separate authority review. Review authorization of observations and
titles, destination selection, candidate identity and durable recovery together.

The assigned lanes retain full-suite execution and merge coordination: applicable
cheap checks, genuine merge-result OS gates, own-only diff against current main,
authorized lane merge, exact actual-main hosted green and issue closure. Draft
skips and cross-builds are not runtime proof. Record pending exact heads/runs and
continue from their existing event route rather than polling unchanged runs.

Parent #1255 additionally requires actual-agent and operator acceptance. Record
the approved disposable environment, exact revision, provider/version, target,
observed counts/times, budget delay and restart/deduplication outcome, plus the
operator's acceptance. Fake-agent results cannot satisfy that gate. This document
does not authorize a real-account run, deployment or live configuration change.
