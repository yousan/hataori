# Cannot-resume replacement attribution (#1561)

Parent: [#1547](https://github.com/yousan/hataori/issues/1547).
The harness below was the bounded investigation (#1561). The cause it pointed
at, the old-end boundary, is now identified and repaired; see the next section.

## Cause and repair (#1547)

The hosted job's log, after the retained snapshots, holds the replacement's
start error: `worker protocol: unavailable: owned host cannot be checked`.
Only the worker's `end` returns that message for `end_host`, and only before
it records an intent, which matches the trace: no `end_host` receipt for the
old run, which stays `running` in the worker journal. The replacement's start
(`inheritWorkspace`) passes the refusal up, so its run stays `new` with no
workspace and the session fails.

`end` first asks whether the host has ended (final status present and socket
gone), and otherwise connects to it. A host whose command ended on its own
closes and removes its socket, then writes `status.json`, and only then
releases its state-directory lock. An end request between those steps finds
neither: the agent here exits right after its cannot-resume report, and the
main asks to end it as soon as it reads that report, so the request can land
in that window. It is short, so the failure is rare and timing-dependent.

The repair: when the owned host cannot be reached, `end` waits, while that
host still holds its lock and for at most two seconds (inside the main's
five-second request timeout), for the recorded end. A host that holds no lock
and left no status still proves nothing and is still refused.
`TestEndWaitsForExitingHostStatus` (internal/worker) holds the real exited
host's status and lock to reproduce the window: without the repair the end
is refused with the exact CI message; with it the end completes and the
replacement inherits the workspace. Its `lost` case keeps the refusal.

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

## Isolated harness and observations

`TestReplacement1547CannotResumeStages` uses the existing `remoteFixture`,
real generated fake-agent output and the existing fake codec. Its wrapper
forwards actions and optional fake interfaces unchanged, pausing only after
Decode produces CannotResume. The runner's existing post-commit callback and
worker-reply callbacks provide the remaining barriers. No runtime hook is
added. The eight/ten-second waits are failure bounds, not ordering delays;
the original replacement wait remains ten seconds.

| Barrier | Normal fixture evidence | Controlled unknown-end evidence |
| --- | --- | --- |
| `ingested` | Original turn is complete; resumed session is creating; no replacement; worker journal remains running | Same |
| `committed` | Old session failed, exactly one creating replacement with launch 1; event sequence advances by one and read offset advances; prior turn is unchanged | Same |
| `old-end` | Replacement run reserved with phase new and empty workspace; exact old target/key has a complete worker receipt, ended journal state and exited/code-1 status | Actual worker evidence is the same, but the delivered bound receipt is explicitly changed to unknown and logged separately |
| `bound` | Replacement inherits the exact old target/workspace; new-target bind receipt is complete | Not reached; new run stays new/empty, no new-target bind/start receipt or turn, and the failed state reason matches the unknown-outcome error |
| `completed` | One replacement turn completes in session 2; original workspace handle/device/inode, directory identity and untracked sentinel bytes remain | No replacement turn; directory identity and sentinel bytes also remain |

The ordered checkpoint validator reports the first missing transition;
unknown receipt evidence reports `old-end` even though an end reply was
observed. These cases are distinguished by the separately logged delivered
receipt state and the worker's actual receipt. Missing and out-of-order
checkpoint controls exercise attribution independently of wall-clock timing.

This **is not a deterministic reproduction of the hosted failure**. In the
unknown control the old worker run is positively ended, whereas the original
trace shows it running. The fixture's original turn completes; the original
trace's session rows do not establish turn outcomes. The harness proves a
controlled receipt gap can be located and that the ordinary path preserves
work. It does not establish whether status handling raced event ingestion,
which old-end path ran in CI, or what caused the original failure. Starting
from the already-observed replacement reservation, the first unproved forward
progress is old-end confirmation; its target/key/result is the next useful
observation, together with event/sequence/final-status ordering upstream.

Snapshots run at each barrier and before fixture cleanup. Main reads have a
shared 500ms deadline and select at most four session rows, four machine-run
rows and eight turn rows, plus scalar event predicates. The journal read is
capped at 1 MiB; over eight worker runs, 32 receipts or four workspace records
is an explicit incomplete observation. Only fixed status files under validated
journal keys within the disposable worker root are inspected, at 8 KiB each.
Missing/unreadable status is represented as unknown, never as exited; old-end
requires positive exited/code-1 evidence. No worker query or effect is issued
by the observer. Reads are independent projections, not an atomic cross-store
snapshot. Gates stabilize the transition under inspection.

The new projected records contain only synthetic session/run/target/key/state, sequence/offset,
turn outcome, workspace handle/device/inode and read-error/known flags.
Request bodies, prompts, agent text, configuration, environment, raw errors
and paths are omitted from these records. Existing fixture failure logs and
sentinel-preservation errors are unchanged; these bounds apply to the new
projection, not the entire test process output. All fixture data is synthetic.
The final stopped snapshot precedes gate release;
cleanup then drains the disposable replacement launch before existing fixture
cleanup joins followers and ends its hosts. Preservation checks run before
fixture data is removed.

## Focused verification

- `GOMAXPROCS=2 go test -p 1 ./internal/runner -run
  '^Test(Replacement1547|RemoteRunnerCannotResumeTransfersWorkspace)'
  -count=1 -timeout 2m` passes on Linux.
- `GOMAXPROCS=2 go test -race -p 1 ./internal/runner -run
  '^TestReplacement1547' -count=1 -timeout 3m` passes (10.840s).
- Go overlays remove the committed checkpoint from the real fixture, remove
  the unknown-receipt predicate, and omit worker-receipt attribution. Each
  control failed its intended check (respectively `gap="committed"`,
  `gap="bound"` and missing actual old-end receipt proof); source files
  remained unchanged.
- Formatting, repository vet and whitespace checks remain required before
  each implementation push. No full repository suite, real device/service,
  tmux suite or macOS execution is claimed by these local checks.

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
