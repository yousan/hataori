# Failed root turns and background children

Issue #1407 reports a failed root turn with `background: 0`, followed by
continued child tool events. The codec's `turnCompleted` called `endTools`,
which marked every child finished without observing its completion. The root
end event omitted the background count and child identities.

The adapter now closes only the root's tools at root completion and reports
all still-open child identities. A child's own terminal notification closes
its tools and emits one child end. A later completion activity is bookkeeping,
not evidence that the root started another turn. Root failure/interruption
outcomes remain unchanged; interruption retains its existing terminal cleanup.
No child completion submits input, retries a failure or requests a root wake.
An observed new native turn reactivates a completed child. Repeated/older native
turns do not reactivate it, and an older completion cannot end its newer turn.
After reactivation, the uncorrelated parent activity notification cannot prove
termination; the matching native child completion is required.

## Evidence boundary

The issue's selected events establish the observed failure ordering. The
checked-in `0.163.0/subagent` capture establishes child activity and terminal
notification shapes, but its child completes before its root. Tests explicitly
reorder those genuine messages. The `command` capture is relocated to a child
thread for tool ownership controls, as in the existing parent test.

There is **no failed-root `turn/completed` wire capture** in the checked-in
Codex fixtures. Failure/interruption cases call the existing decoded transition
with the documented terminal status; they are state-transition tests, not
captured failure decoding or an exact live reproduction. No new runtime
capture, unsafe input, provider invocation or classifier retry was performed.
Child reactivation is also decoded-transition coverage, not a captured second
child turn.

## Passive consumer integration

`remainingBackground` reads the existing selected latest turn's end event and
subsequent same-session child events. It subtracts only identified terminal
children; unknown children and unidentified background tasks cannot reduce the
count. Duplicate ends are idempotent and a subsequent start restores the count.
Missing legacy evidence preserves the original count; inconsistent evidence or
database errors cannot authorize idle cleanup. Historical outcomes and counts
remain immutable, and reopening the database uses the same committed evidence.

The helper is called only after `Runner.background`'s query succeeds and its
unchanged no-row return, before its unchanged failure-timeout block. The
[source-owner release](https://github.com/yousan/hataori/issues/1407#issuecomment-7348336626)
authorizes only that insertion. Its retained function preimage hash was verified;
main lacks #975's process predicate, so its existing query remains unchanged.
Later #975 integration must preserve both the predicate and this reduction.
No query fields, ordering, stopped result, launch boundary or migration changed.
The original error remains an error without invoking the helper. Database-only
production-path controls cover reduction, duplicates, stopped status, query
failure, no rows and the existing timeout override.

## Ownership and remaining gates

The changes avoid #1111's async-question/request handling, #1040's native
attribution and machine completion guard, and #1366's steer/recovery persistence.
No owner branch is imported. The runner call preserves the released seam and
timeout policy. Final validation requires independent Codex
implementation review, actual Claude review and a separate authority review,
all existing explicit gates, applicable full final-head CI, current-main own
diff/composition checks, an ordinary authorized merge and exact actual-main CI
plus issue closure. Draft skips and other heads' results do not satisfy these.
