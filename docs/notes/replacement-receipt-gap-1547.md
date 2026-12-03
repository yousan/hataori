# Cannot-resume replacement attribution (#1561)

Parent: [#1547](https://github.com/yousan/hataori/issues/1547).
This bounded investigation does not repair runtime behavior or complete the
parent's root-cause and repeated Linux/macOS acceptance.

## Starting evidence

The parent's sanitized trace is from main `4c265090`, hosted run
[47162754073](https://github.com/yousan/hataori/actions/runs/47162754073),
first attempt. It records an exited fake agent (code 1), one cannot-resume
record, a still-running worker run, an old failed session and a new failed
session whose machine run has phase `new` and no workspace.
These are normalized facts from the retained trace, not a new wire capture.
The reported ten isolated macOS passes and one package pass do not reproduce
or explain the hosted failure.

## Evidence matrix

| Transition | Original trace proves | First missing observation |
| --- | --- | --- |
| Agent emits cannot-resume and exits | Event file and final status | Main codec ingestion order relative to final-status handling |
| Main commits failed old session and replacement | Both sessions exist and are failed | Ordered failure/replacement transaction and event attribution |
| Replacement reserves a machine run | New session has phase `new` | Exact old target selected for workspace inheritance |
| Old worker run ends and its receipt is accepted | Not proved; worker run remains `running` | Exact end-host request, bound receipt state and resulting old-run inventory |
| Workspace binds to replacement | Not proved; new workspace is empty | Successful old-end proof followed by bind receipt on the new target |
| Replacement turn starts and finishes | Not proved | Bound new start and turn events with unchanged workspace identity |

A running journal entry alone does not say whether end-host was never sent,
was refused, had an unknown result, or lost its response. Agent process exit
is not equivalent to confirmed host/run ending. The next discriminating
observation is the exact target/key and result at the old-end boundary,
alongside the committed replacement and reservation. Unknown outcomes must
remain unknown: no blind retry, timeout increase or inferred repair.

## Delivery and review boundary

Only the isolated runner test and this evidence note belong to this cut.
Existing diagnostics, runtime and steering files remain with their owners.
Tests use disposable fake worker/agent state, with normalized injected fault
facts explicitly distinguished from actual fixture output. No real service,
device, account, deployment or operational change is part of this evidence.
Parent owner decisions, ordering, independent implementation and separate
authority/data-protection reviews, explicit provider reviews, protocol rules,
applicable final-head/merge-result and actual-main gates remain required.
The landing lane owns merge and final integration verification.
