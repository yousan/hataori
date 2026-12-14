# Archive resumed-reply timeout diagnosis

This is the evidence procedure for [#2426](https://github.com/yousan/hataori/issues/2426),
under [#1706](https://github.com/yousan/hataori/issues/1706). The diagnostic child
[#1806](https://github.com/yousan/hataori/issues/1806) was implemented by merged
[PR #1811](https://github.com/yousan/hataori/pull/1811) at
`51274537256b7d05a22165b57b52a302c53630ac`. Source references below were checked
against main `58cce2ae59af5a8be9c5120fdd1cde8f4218ea30`.
See also [design section 4.5](../design/overview.md#45-sleep-wake-restart).
This document supplies no recurrence, cause, repair or parent completion.

Do not change the archive or posting tests, add retries, increase deadlines, or conflate #1705's terminal-readiness failure with this resumed-output failure.

## Fixture and observation boundary

In [`TestArchiveFailureIsLoggedOnce`](../../cmd/hataori/e2e_archive_test.go#L301),
`archiveRoot` enables `archive_when_asleep` with a one-second idle period and a
fake terminal agent. The test injects `reply a`, observes its post, and deliberately
fails one `OpSetThread` call. Keep all existing assertions: the archive-failure
log `msg="chat outbox: archive of a chat thread failed"` appears exactly once;
after six seconds (past the retry period), the fake is not archived and
`chatRoot.setThreads` is empty; the thread is `control.Asleep`; injecting
`reply b` must produce a post whose text is exactly `b`.
The single injected archive failure would allow a second call to succeed;
do not add an archive retry or other mutation. The existing no-mutation checks
remain required, not a proposed repair.

Immediately before the final injection,
[`archiveReplyCheckpoint`](../../cmd/hataori/e2e_archive_diagnosis_test.go#L64) resolves the
thread through `links` and saves global high-water marks for `events.pos` and
`chat_outbox.id`; `archiveReplySurface.watch` resets counters for this conversation.
The checkpoint has a shared one-second read budget and calls `t.Fatal` if it
cannot be read. That is a pre-injection checkpoint failure, not a resumed-post
timeout. A defer registered after the checkpoint logs `resumed reply timeout: `
plus `archiveReplyEvidence.diagnose` only if the final wait fails.
[`chatRoot.posted` / `postedOr`](../../cmd/hataori/e2e_test.go#L133) retains its
`within(15*time.Second)` wait and exact text predicate; `within` may shorten it
to an existing root deadline. No wait is extended here.

The diagnostic's label says `after reply b injection`, but its window starts
just **before** injection, at the high-water marks / watch reset. This is not
an input-ID correlation. Reads share 500 ms and run sequentially without one
snapshot; Post counters are copied later under a mutex. A transition can occur
between reads. Do not turn a mixed or incomplete receipt into a causal claim.

## Facts the existing diagnostic supports

The implementation of all printed fields is
[`archiveReplyEvidence.diagnose`](../../cmd/hataori/e2e_archive_diagnosis_test.go#L81).
`unknown` means a database read failed (including budget exhaustion), not false
or zero. The formatter does not print the read error. Missing output is
UNOBSERVED; it is not the literal diagnostic value `unknown`.

| Printed fact | Actual source and supported values | Limit |
|---|---|---|
| `thread state=` | `diagnose`: `threads.state` for the checkpoint's thread; `unknown` on read failure. [`control.State`](../../internal/control/control.go#L806) defines `creating`, `idle`, `running`, `waiting`, `asleep`, `closed`, `removed`, `failed`. | Current stored state, not wake history. `asleep` could follow a resumed turn; it does not alone prove no wake. The query prints the stored string without enum validation. |
| `turn started=` | `diagnose`: count of this thread's `turn_started` events with `pos > checkpoint.event`; `false (0)`, `true (N)` for positive N, or `unknown`. | No recorded start in this window is not proof that input was never received. |
| `turn ended=` | Same query counts starts having a later same-thread `turn_ended` with the same JSON `turn`; `false (0)`, `true (N)`, or `unknown`. | Counts matched starts, not all end events. Old unmatched ends cannot count. Does not inspect outcome, background tasks or input identity; `true` alone is not successful completion, nor does one matched end mean every new turn ended. |
| `outbox=` | `diagnose`: rows for `fakeSurface` and this conversation with `id > checkpoint.outbox`, grouped as `state=count`, sorted by state, at most eight groups; `none` for a successful empty query, `unknown` on read failure. | Counts all operations, not just replies or text `b`; no row-to-turn correlation, operation, payload, row ID or error is printed. Existing rows before the checkpoint are excluded even if updated later. |
| Outbox state strings | [`Outbox.send`, `sent`, `refused`, `hooked`](../../internal/chat/outbox.go) and [`Outbox.archive`](../../internal/chat/archive.go): `pending`, `sent`, `dropped`, `cancelled`. The summary prints stored state strings, not an enum check. | `pending` is retained work; `sent` is a recorded operation result, not proof of a `b` post; `dropped` / `cancelled` are not successful delivery. There is no printed `failed` outbox state. |
| `surface post attempted=`, `failed=`, `in flight=` | [`archiveReplySurface.watch` / `Post`](../../cmd/hataori/e2e_archive_diagnosis_test.go#L30): attempted is `false (0)` or `true (N)`; failed is the nonnegative count of returned errors; in flight is attempted minus completed. | Counts watched-conversation calls to the wrapper, including failures, without bodies or error reasons. No counter `unknown` value exists. Zero failures can coexist with in-flight calls. |
| A matching post of `b` | `postedOr` scans [`Driver.Calls`](../../internal/surface/fake/fake.go#L525) for `OpPost` with `Message.Text == "b"`. [`Driver.Post`](../../internal/surface/fake/fake.go#L600) records calls after passing its pre-effect failure checks. | Calls are not an attempt log: pre-effect failures are absent. `FailAfter` can record an effect then return an error; a failed attempt alone does not prove no surface effect. |

## Decision table for a later authorized receipt

Use the first applicable missing boundary, preserving all other facts. The four
named controls come from
[`TestArchiveReplyDiagnosis`](../../cmd/hataori/e2e_archive_diagnosis_test.go#L115).
They seed a test-owned store/fake; their expected strings are not captures of
the intermittent failure. Every observation proposed below is **UNOBSERVED**
until separately authorized and recorded by the parent owner.

| Available facts | What this establishes | Next missing bounded observation |
|---|---|---|
| No diagnostic, or a checkpoint read failure before injection | No usable resumed-reply transition receipt. | Establish the actual failing phase and whether injection/checkpoint occurred; do not invent false counters. |
| Any DB field is `unknown` | That read supplied no fact. Independently available fields still stand. | A bounded successful read of that same field, with its timing and window; no retry is authorized by this document. |
| Control `no turn started`: state `asleep`, started `false (0)`, ended `false (0)`, outbox `none`, no attempted Post | No new start, row or Post attempt was observed in the checkpoint window. | Locate input acceptance and wake/dispatch between `Driver.Inject` / `InjectWith` and the first recorded start; receipt versus wake versus execution is still unresolved. |
| Started positive, ended `false (0)` | A new start exists without a matching later end at read time. This branch follows the query, but is not a separate existing control case. | The matching turn's execution/end status and output; a late end or hung turn is not established by this snapshot. |
| Control `turn ended with no outbox entry`: started/ended `true (1)`, outbox `none`, no attempted Post | A matched end exists with no new conversation outbox row at read time. If normal completion is independently confirmed, this is the completed-turn/no-row boundary. | End outcome/background and expected reply output, then whether/when the front end consumed it and queued a row. End alone does not prove a reply was emitted. |
| Control `outbox entry not delivered`: started/ended `true (1)`, `pending=1`, no attempted Post | A new row is retained pending without a watched Post attempt. | Identify that row's operation and association with resumed output, then its delivery scheduling boundary; it may be a non-Post operation. |
| Control `post call failed`: `pending=1`, attempted `true (1)`, `failed=1`, `in flight=0` | A watched Post returned an error and a row remains pending. | Error class and call/row/reply association, including whether an effect occurred before the error; these are not in the summary. |
| Attempted positive, in flight positive, possibly `failed=0` | Some watched calls had not returned at the counter read. | Return/effect of the same call within an owner-approved bound; zero failures is not success while calls remain in flight. |
| `sent` rows and/or completed calls without errors, but the `b` wait fails; or `dropped` / `cancelled` rows | Aggregate row/call progress does not satisfy the exact `b` predicate. | Correlate operation, turn and final text/effect. Inspect existing `Calls` semantics; a sent archive/edit/status operation is not a reply. Explain inconsistent timing before selecting a product cause. |

The no-start boundary is anchored in
[`Driver.Inject` / `InjectWith`](../../internal/surface/fake/fake.go#L383), which
retain inbound messages and call the sink when connected; it is not an
assertion that the sink accepted or executed the input. All other rows derive
from the fields and limits above. No row proves a product race or a repair.

## Retained records, kept separate

| Record | Supported evidence | Still missing |
|---|---|---|
| Original failure, main `0427bdf155108b6881dbb3a022086744e114f9da` | [CI 47563331192, attempt 1, Linux job 145810224071](https://github.com/yousan/hataori/actions/runs/47563331192/job/145810224071): #1706 records `TestArchiveFailureIsLoggedOnce` failing after 23.19 s at historical `e2e_archive_test.go:320`, `timed out waiting for a post of b`; package 536.624 s, step exit 1, no observed panic/suite timeout. | Diagnostic fields UNOBSERVED: this predates #1811. The line number is historical, not the current injection line. Original result remains FAIL. |
| Later non-reproduction on that same main | [Parent recovery receipt](https://github.com/yousan/hataori/issues/1706#issuecomment-7445515784): [attempt 2](https://github.com/yousan/hataori/actions/runs/47563331192/attempts/2) succeeded; fresh Linux job 145821260869, carried original successful macOS execution (latest row 145821262037), not a fresh Mac rerun. | No missing-transition receipt or causal finding. A green rerun does not erase attempt 1, prove a common cause with #1705, or establish permanent elimination. |
| Diagnostic implementation validation, different commit | [#1811 review](https://github.com/yousan/hataori/pull/1811#issuecomment-7469655465) records deterministic controls and forced-timeout observations at `dd040dd1ce3d6ff9972ad00cbcdcd1fc5bdf1847`; [head validation](https://github.com/yousan/hataori/pull/1811#issuecomment-7477942233) records its later exact-head CI success. | These validate the diagnostic, not a recurrence of the original intermittent failure. No observation was executed to prepare this document. |

## Receipt template

Copy one receipt per physical execution, linking earlier records instead of
overwriting them. Keep public records free of deployment paths, identities,
tokens and raw message bodies. All future values start as UNOBSERVED:

```text
Record kind: UNOBSERVED (original failure / later rerun / deterministic control / new recurrence)
Commit SHA and source version of the diagnostic: UNOBSERVED
Platform / architecture: UNOBSERVED
Workflow / event / run URL / run ID / attempt: UNOBSERVED
Job URL / ID / physical execution attempt / carried or freshly executed: UNOBSERVED
Exact package.test and subtest selector (or no subtest): UNOBSERVED
Failing phase / exact message / duration / step exit / result: UNOBSERVED
Earlier original-failure receipt, if this is a rerun: UNOBSERVED
Checkpoint established / watch reset / injection reached: UNOBSERVED
Once-only archive-failure log / no archived flag or SetThread mutation: UNOBSERVED
Asleep assertion / resumed exact-b assertion: UNOBSERVED
Verbatim diagnostic line (or reason absent): UNOBSERVED
Thread state / turn-start count / matched-end count: UNOBSERVED
Outbox state counts / Post attempts / failures / in-flight count: UNOBSERVED
Available facts and their exact source symbols: UNOBSERVED
Missing facts / read unknowns / correlation or timing limits: UNOBSERVED
Applicable decision row / what it proves: UNOBSERVED
Proposed next bounded observation / owner authorization still needed: UNOBSERVED
Product cause / repair: UNOBSERVED
```

Source-checked selectors in package `./cmd/hataori` are
`^TestArchiveFailureIsLoggedOnce$` (no subtest) and
`^TestArchiveReplyDiagnosis$`, with subtests `no_turn_started`,
`turn_ended_with_no_outbox_entry`, `outbox_entry_not_delivered`,
`post_call_failed` (Go replaces spaces in the source names with underscores).
These are instructions for a later authorized investigation, not executed
evidence or permission to run them now. Completing this child requires source,
link, label and selector review only: no suite, reproduction, browser, native
tool, service or capture. Parent ownership, retry limits, independent review,
exact-head CI and actual-main gates remain with #1706 and its recorded owners.
