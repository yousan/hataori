# Nested bare repository in-use diagnosis

This is the evidence-preparation deliverable for [#2425][child], part of
[#1659][parent]. The diagnostic from [#1807][diagnostic] merged in
[PR #1809][implementation] (`368d7b4808ea98be308e398e1f09a8e67c909a4f`).
It supplies facts after a refusal, not a cause or repair. The parent's ownership,
review, CI and eventual repair gates remain; this document does not close it.
The removal contract is [design section 4.6][design].

## Source map and observation times

Reviewed against main `58cce2ae59af5a8be9c5120fdd1cde8f4218ea30`.
The source links below pin that revision; recheck the symbols on current main
before a later authorized investigation. No new observation is recorded here.

| Fact | Actual source symbol | Supported values and limits |
| --- | --- | --- |
| Exact fixture and failure boundary | [`TestRefuseRepositoryInAGitDirectory`][fixture] | The `in="cache/link"`, `bare=true` case is named `TestRefuseRepositoryInAGitDirectory/cache/link_bare=true` by Go's subtest name formatting. It clones a bare repository at fixture-relative `cache/link/n`, then a work clone outside the workspace, before the `clean and pushed` check. The setup links `cache/link/objects`. A later commit and `HEAD:wip` push must still produce `UnpushedRef`; the non-bare cases additionally check `Untracked`. |
| Check and refusal observed before identity lookup | [`(*removal).check`][check], [`(*checker).processes`][proof], [`openFile.use`][use], [`Reason` constants][reasons] | `check` calls `Remover.Check`. `InUse` is `process using the directory`; `UnknownUse` is `cannot tell whether a process uses the directory`. The process proof compares lsof observations with workspace paths/file identities; a Linux `(*checker).descriptorAgain` reread can also return `InUse`. A refusal does not establish that the file remained open until the check returned. `openFile.use` supplies `process <pid> [thread clause] uses <name>`. This is use evidence, not executable, ownership or lifetime evidence. |
| Which refusals gain diagnostics | [`checkNestedRepository`][wrapper], [`nestedRepositoryUse.Error` / `Unwrap`][wrapper] | Only an error unwrapping to `*Refusal` with `Reason == InUse` is wrapped. Other errors, including `UnknownUse`, return unchanged. `Error` prints the reason and bounded identity fields; `Unwrap` retains the original refusal, whose detail can contain private paths. |
| `process` | [`checkNestedRepository`][wrapper], [`nestedProcessIdentity`][identity] | Parses the first number after `process ` in `Refusal.Detail`, trimming a trailing comma. A positive PID is printed numerically. Missing input, a malformed decimal or a nonpositive parsed result yields `process=unknown` and all three facts unknown. The conversion error is discarded, so an out-of-range positive token can be printed numerically without identifying a process. A number alone is no proof of ownership or stable process identity. |
| `executable` (later lookup) | [`nestedProcessIdentity`][identity] | Linux: basename of the `/proc/<pid>/exe` link. macOS: basename of the selected PID's `ps comm` field. A readable basename is quoted; failed lookup gives `executable="unknown"` for a positive PID (the invalid-PID early return uses unquoted `unknown`). No executable path, argv or environment is printed by this formatter. The literal basename `unknown` cannot be distinguished from lookup failure by this field alone. |
| `descendant` (later lookup) | [`nestedProcessIdentity`][identity] | `true`: parent traversal reaches the test process from a different PID. `false`: traversal reaches PID 1, or the queried PID is the test process itself. `unknown`: no conclusion, including unreadable/invalid parent data, a cycle or the 64-entry bound. It is ancestry observed during lookup, not an ownership grant or proof of ancestry at refusal. |
| `alive` (last lookup) | [`nestedProcessIdentity`][identity] | `true`: readable `ps stat` does not begin with `Z`; this includes stopped/sleeping processes and does not mean executing on a CPU. `false`: state begins with `Z`, or failed state lookup followed by the existing signal-zero existence probe returns `ESRCH`. Otherwise `unknown`; an absent ps record alone is not false. This documents existing helper behavior, not permission to probe or signal a process. |
| Lookup bounds and timing | [`nestedProcessIdentity`][identity] | A shared two-second context bounds its ps calls; ancestry follows at most 64 entries. Executable, ancestry and final liveness are separate reads after the refusal. No start-time/generation token ties them to each other or to the refusal's PID. Exit, reparenting and PID reuse can intervene, even when all fields are known. |
| Existing focused diagnostic check | [`TestNestedRepositoryInUseIdentity` / `TestNestedRepositoryIdentityChild`][focused] | A test-binary child opens a fixture file and announces readiness; the check asserts its PID, executable basename, `descendant=true`, `alive=true`, redaction and preserved refusal. Removing ps access must leave descendant/alive unknown, executable unknown on non-Linux platforms, and the refusal intact. This controlled helper is not a recurrence of the historical nested-bare failure. |
| Git command lifecycle and configuration | [`(*repoFixture).git`][git] | Uses `CombinedOutput` for each command and already passes `-c maintenance.auto=false -c gc.auto=0`. Command completion alone does not identify any separately surviving descendant. Disabling maintenance/GC again is not a new repair. Shared [`newRemoval` / `newRemovalIn`][constructors] are not released for modification. |

## Retained evidence, kept separate

| Record | Available facts | Missing facts and meaning |
| --- | --- | --- |
| Historical failure: [#1659 original report][parent] | macOS 26/arm64, Go 1.27.4; full test merge based on `02ad6fdbd2bb2db402a02210e0c28e31bb05e1dd`; exact subtest above; `clean and pushed` refused with `InUse`, a PID and fixture-relative `cache/link/n/description`. Workspace source was unchanged from that base. | Executable, test ancestry and lifetime were not retained. Workflow/run/attempt/job and exact tested merge SHA are not supplied by the public report. Do not fabricate them. The PID/path signature is not a causal identity. |
| Single later focused pass: [#1659 original report][parent] | One focused invocation on the identical tree passed. | Separate non-reproduction; it does not reproduce the original suite workload/order or establish a harmless flake, cause, fix or gate pass. |
| Bounded later campaign: [100-pass record][hundred] | On `d27bc14e912b6235038aea1919c30ddace669d7d`, real macOS 26.6.2/arm64, Go 1.27.4, Apple Git 2.50.1: five sequential invocations of the exact subtest, each `-count=20 -json`, recorded 100 executions, 100 passes, zero failures/skips on 2026-12-06. | No original-signature refusal occurred, so no missing process identity/lifecycle was recovered. Parent setup ran; siblings and original full-suite ordering did not. This was not an identical full source tree to the failure, despite unchanged relevant fixture/proof source as qualified in the record. These are 100 non-reproductions, not a harmless-flake finding. |
| Next refusal with the merged diagnostic | **UNOBSERVED** | All future process facts, workflow receipts and causal results remain **UNOBSERVED** until an authorized observation supplies them. The merged helper and its assertions are not such a receipt. |

## Decision table for a future receipt

First preserve three distinct stages: the process-use observation, the check's
refusal return, and the later identity lookup interval. In
[`(*checker).processes`][proof], lsof `before`, workspace contents and lsof
`after` are collected before the two snapshots are examined in order. Either
snapshot can cause `InUse`, even if its file closed before the check returned;
on Linux, [`(*checker).descriptorAgain`][reread] can instead supply a later
procfs reread. The existing message does not identify which snapshot/reread
supplied the refusal. Record that boundary as unknown when unavailable; no
row requires the file to remain open at refusal return.
If the error is `UnknownUse` or lacks this wrapper's fields, record the facts as
unknown and return to the parent to choose a bounded observation; do not infer
negative answers. The rows below are conditional readings of the existing
[fixture][fixture] and [`nestedProcessIdentity`][identity], not captured outcomes.
`yes/no/unknown` map exactly to the diagnostic's `true/false/unknown`.

For every row, first resolve any unknown executable with a privacy-safe basename
observation tied to the refusing process's lifetime. A known basename, including
`git`, proves neither who launched it nor why it held the file. Every row also
needs continuity from the process-use observation through refusal and lookup;
the current diagnostic has no process-generation proof. The next observation must be bounded and approved
under the parent, with fixture ownership established independently.

| Test descendant | Still running (`alive`) | What the lookup supports | Smallest missing lifecycle observation before choosing a repair |
| --- | --- | --- | --- |
| yes | yes | Later ancestry reaches the test and a non-zombie state was read. | Tie the same process lifetime and held-file observation in the refusing scan/reread to its specific fixture launch and expected close/exit/wait boundary. Determine whether a boundary was incomplete during that observation; the file may already be closed at refusal return. |
| yes | no | Later ancestry was found, then zombie/absence evidence was read. | Tie the scan/reread to that child's lifetime and the ordering of file close, exit and wait relative to the check; later exit alone cannot justify waiting/retrying. |
| yes | unknown | Ancestry was found; liveness was not established. | Resolve that child's bounded close/exit observation across the scan/reread, refusal return and lookup first; do not convert unreadability into exit. |
| no | yes | Later traversal reached PID 1, or the PID was the test itself; a non-zombie state was read. | Distinguish self from an independent or reparented process using the same lifetime's launch/parent history and file-use interval during the scan/reread. A later non-descendant does not prove it was never a child. |
| no | no | Later non-descendant classification and zombie/absence evidence. | Recover launch/parent continuity and close/exit order for the refusing lifetime; it may have exited or been reparented before lookup. No test lifecycle repair follows from this pair alone. |
| no | unknown | Later non-descendant classification; no liveness conclusion. | Resolve lifetime and bounded file-close/exit evidence, then whether the refusing process was self, independent or reparented. Do not assume the fixture owns it. |
| unknown | yes | A non-zombie state was read, but ancestry was not resolved. | Obtain launch/parent continuity for the same lifetime during the scan/reread and tie its held-file interval to that check before assigning a lifecycle owner. |
| unknown | no | Zombie/absence evidence does not recover ancestry. | Recover a launch/parent observation tied to the scan/reread and its close/exit ordering; a now-absent process cannot retrospectively prove ownership. |
| unknown | unknown | Neither ancestry nor liveness is established. | Obtain one bounded identity/parent/lifecycle observation tied to the scan/reread for the same process lifetime; preserve every unavailable field as unknown and select no repair yet. |

Even a fully known row only selects the next evidence question. No row permits
a retry, skip, longer wait, cleanup change or claim of a common cause. If the
smallest observation needs new instrumentation or another owner's hunk, record
that exact missing observation on the parent before implementation.

Never weaken removal's in-use/unknown-process refusal, assume PID ownership, signal a process, publish argv/environment/private paths, or change shared removal fixtures. Keep #1180/#1323 separate.

The separate issues are [#1180][linux] (Linux unreadable/disappearing process
records) and [#1323][confinement] (fixture confinement). This document reserves
none of their code or fixtures and authorizes no process action or execution.

## Receipt template

Copy a separate receipt for each actual failure or later rerun. Do not combine
the historical failure, non-reproductions and future observations into a single
success record. Replace a field only with sourced evidence; use `unknown` for
an attempted but unavailable fact, and `UNOBSERVED` for a future observation.
Use fixture-relative names and bounded formatter output only; do not paste raw
refusal details, command output or logs containing private paths.

```text
Record kind: UNOBSERVED (original failure | later rerun; link the original)
Source receipt/link: UNOBSERVED
Exact tested commit / base / diagnostic revision: UNOBSERVED
Platform / architecture / OS / Go / Git: UNOBSERVED
Workflow / event / run ID / attempt / job ID: UNOBSERVED
  (For a local receipt, explicitly mark workflow fields not applicable.)
Exact package: ./internal/workspace
Exact test/subtest: TestRefuseRepositoryInAGitDirectory/cache/link_bare=true
Selector / count / workload and ordering differences: UNOBSERVED
Result / actual executions / passes / failures / skips: UNOBSERVED
Process-use scan/reread interval and source (before/after/reread/unknown): UNOBSERVED
  Reason; fixture-relative file; process number if retained safely
Check refusal return timestamp/order: UNOBSERVED
Later diagnostic lookup interval/order: UNOBSERVED
  process=UNOBSERVED executable=UNOBSERVED
  descendant=UNOBSERVED alive=UNOBSERVED
Available facts with source symbol and receipt location: UNOBSERVED
Missing facts / attempted-but-unknown fields and why: UNOBSERVED
Lifetime continuity / PID-reuse / reparenting limits: UNOBSERVED
Decision-table row (including executable uncertainty): UNOBSERVED
Proposed next bounded observation / stop condition / owner approval: UNOBSERVED
Causal conclusion / repair: UNOBSERVED
```

For a later authorized investigation only, the selector below matches the
current fixture's exact subtest. It is an instruction, not executed evidence or
authorization to run it. Use the parent's current platform/helper and ownership
rules; do not substitute a full suite or execute it to complete this child.

```sh
GOMAXPROCS=4 go test ./internal/workspace \
  -run '^TestRefuseRepositoryInAGitDirectory$/^cache$/^link_bare=true$' \
  -count=1 -json
```

Document acceptance is a source review: verify these symbols, labels, links,
selector and every conditional row against current main, and retain exact-head
review/CI receipts for the document PR. No suite, reproduction, browser, native
tool, service or capture is needed or authorized by this procedure's delivery.

[child]: https://github.com/yousan/hataori/issues/2425
[parent]: https://github.com/yousan/hataori/issues/1659
[diagnostic]: https://github.com/yousan/hataori/issues/1807
[implementation]: https://github.com/yousan/hataori/pull/1809
[hundred]: https://github.com/yousan/hataori/issues/1659#issuecomment-7451822900
[linux]: https://github.com/yousan/hataori/issues/1180
[confinement]: https://github.com/yousan/hataori/issues/1323
[design]: ../design/overview.md#46-cleanup-without-losing-work
[fixture]: https://github.com/yousan/hataori/blob/58cce2ae59af5a8be9c5120fdd1cde8f4218ea30/internal/workspace/remove_test.go#L2084-L2144
[constructors]: https://github.com/yousan/hataori/blob/58cce2ae59af5a8be9c5120fdd1cde8f4218ea30/internal/workspace/remove_test.go#L39-L69
[check]: https://github.com/yousan/hataori/blob/58cce2ae59af5a8be9c5120fdd1cde8f4218ea30/internal/workspace/remove_test.go#L71-L73
[reasons]: https://github.com/yousan/hataori/blob/58cce2ae59af5a8be9c5120fdd1cde8f4218ea30/internal/workspace/remove.go#L76-L77
[proof]: https://github.com/yousan/hataori/blob/58cce2ae59af5a8be9c5120fdd1cde8f4218ea30/internal/workspace/remove.go#L2741-L2860
[reread]: https://github.com/yousan/hataori/blob/58cce2ae59af5a8be9c5120fdd1cde8f4218ea30/internal/workspace/remove.go#L3008-L3054
[use]: https://github.com/yousan/hataori/blob/58cce2ae59af5a8be9c5120fdd1cde8f4218ea30/internal/workspace/remove.go#L3057-L3063
[wrapper]: https://github.com/yousan/hataori/blob/58cce2ae59af5a8be9c5120fdd1cde8f4218ea30/internal/workspace/remove_identity_test.go#L19-L46
[identity]: https://github.com/yousan/hataori/blob/58cce2ae59af5a8be9c5120fdd1cde8f4218ea30/internal/workspace/remove_identity_test.go#L48-L94
[focused]: https://github.com/yousan/hataori/blob/58cce2ae59af5a8be9c5120fdd1cde8f4218ea30/internal/workspace/remove_identity_test.go#L96-L173
[git]: https://github.com/yousan/hataori/blob/58cce2ae59af5a8be9c5120fdd1cde8f4218ea30/internal/workspace/state_test.go#L33-L46
