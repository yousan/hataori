# Worker identity fixture detach: evidence and decision table

This prepares the diagnosis part of
[#1756](https://github.com/yousan/hataori/issues/1756), via
[#2442](https://github.com/yousan/hataori/issues/2442). It interprets
evidence; it does not supply any. **Nothing was executed for this document.
Every new execution row is NOT RUN.** The merged bounded repairs
([#1795](https://github.com/yousan/hataori/issues/1795) by PR #1797,
[#2190](https://github.com/yousan/hataori/issues/2190) by PR #2192) keep the
cleanup bounded and honest; neither identifies why `hdiutil detach` reported
`Resource busy`. A successful retry or a green rerun does not either. #1756
stays open with its own criteria, reviews and gates.

## Baseline and references

Source references were read at merged main
`3dd045b651ceb1dd3a9c1e851181372ab471fbbc`. Line numbers below are at that
revision; recheck them before using this document for a later run.

| Reference | What it establishes here |
| --- | --- |
| [`case_insensitive_identity_test.go`](../../internal/worker/case_insensitive_identity_test.go) | The fixture, its Darwin image lifecycle, the detach decision and the identity cases. |
| [`identity_detach_test.go`](../../internal/worker/identity_detach_test.go) | Injected-result tests of the detach decision. They run on Linux and macOS and use no real `hdiutil`. |
| [`worker-identity-proof.yml`](../../.github/workflows/worker-identity-proof.yml) | The focused hosted macOS workflow: the named test with `-v`, each case standalone, and two mutants. |
| [`ci.yml`](../../.github/workflows/ci.yml) `test-macos` | The full macOS suite on main pushes, through `go test -json` and [`go-test-timing.sh`](../../.github/ci/go-test-timing.sh), whose artifact holds per-test timings only. |
| [Overview 4.6](../design/overview.md#46-cleanup-without-losing-work) | Removal must prove there is nothing to lose and refuse when it cannot tell. The same rule governs reading this fixture's state: unknown is not success. |
| [Merge gate](../testing.md#the-merge-gate), [no macOS runner](../testing.md#ci-when-no-macos-runner-is-available), [CI policy](../design/ci-policy.md) | A rerun is for runner availability; a failure after steps started needs investigation of its own and is never cleared by a retry. |

There is no captured `hdiutil` output under `internal/worker/testdata/`: the
package has no `testdata` directory. The only real `hdiutil` output available
is in the three hosted job logs below. The injected tests' strings are
fixtures of the decision, not captures.

## Trace of `TestWorkerCaseInsensitiveIdentity`

`identityFilesystem` and its `run` helper call `t.Helper()`, so the test log
attributes their lines to the caller. At this baseline a capability line is
reported at `case_insensitive_identity_test.go:277` and a cleanup failure at
`:66`. The historical logs below report `:141`/`:41` (main `516520ad`,
`3d69e466`) and `:263`/`:58` (branch head `978a3f82`) for the same two
places in their own source.

1. **Temporary parent.** `t.TempDir()`
   ([L26](../../internal/worker/case_insensitive_identity_test.go#L26)). Its
   removal is registered before the detach cleanup, so Go runs it after the
   detach cleanup.
2. **Canonical paths.** `identityDirectory`
   ([L28](../../internal/worker/case_insensitive_identity_test.go#L28),
   [L108-L119](../../internal/worker/case_insensitive_identity_test.go#L108-L119))
   resolves the parent, so the image path matches what `hdiutil info`
   prints. Image `<parent>/identity.sparseimage`, mount point
   `<parent>/volume` (created at
   [L34](../../internal/worker/case_insensitive_identity_test.go#L34)).
3. **Create and attach.** `hdiutil create -size 64m -type SPARSE -fs HFS+
   -volname identity-fixture <image>` and `hdiutil attach -nobrowse -owners on
   -mountpoint <mount> <image>`
   ([L37-L45](../../internal/worker/case_insensitive_identity_test.go#L37-L45)).
   A failure is fatal with the command's output. On success the output,
   including the `diskN` identifier, is discarded.
4. **Cleanup registration.** Before any fixture file is created
   ([L47-L68](../../internal/worker/case_insensitive_identity_test.go#L47-L68)),
   so the subtests' cleanups (resident, session hosts, open roots) run first.
5. **Capability probe.** `TMPDIR` and `GOTMPDIR` point at the mount
   ([L71-L72](../../internal/worker/case_insensitive_identity_test.go#L71-L72)).
   Files `Case` and `café` are written at the volume root and looked up as
   `case` and `café`; each logs `filesystem capability … aliases=…`
   ([L88](../../internal/worker/case_insensitive_identity_test.go#L88)). On
   Darwin a missing alias is fatal
   ([L89-L91](../../internal/worker/case_insensitive_identity_test.go#L89-L91)).
6. **Cases.** `OnVolume`
   ([L280](../../internal/worker/case_insensitive_identity_test.go#L280))
   builds the resident, workspace and Git fixtures and checks that each is on
   the probed volume's device
   ([L284-L311](../../internal/worker/case_insensitive_identity_test.go#L284-L311)),
   logging `resident, workspace and Git fixtures verified on the
   capability-probed volume`. `identityPreservation`
   ([L210-L274](../../internal/worker/case_insensitive_identity_test.go#L210-L274))
   guards an unregistered numeric workspace with unpushed and untracked work.
   `Machine`, `Session`, `FileHandle` and `Source` run, then the resident
   restarts ([L538](../../internal/worker/case_insensitive_identity_test.go#L538)).
7. **Deadlines.** `identityCleanupContexts`
   ([L123-L131](../../internal/worker/case_insensitive_identity_test.go#L123-L131)):
   55 seconds in all, detach attempts until 50 seconds, the last 5 seconds
   reserved for `hdiutil info`. Each command has `WaitDelay` of one second and
   an exit code of -1 when it did not start
   ([L50-L59](../../internal/worker/case_insensitive_identity_test.go#L50-L59)).
8. **Detach attempts.** `detachIdentityFilesystem`
   ([L135-L157](../../internal/worker/case_insensitive_identity_test.go#L135-L157))
   runs `hdiutil detach <mount>` (never `-force`) at most five times. Only
   exit 16 is retried, after waits of 1, 2, 4 and 8 seconds, while the detach
   deadline allows. Exit 0 before the deadline returns success at once, with
   no log, no `hdiutil info` and no mount check. Exit 0 after the deadline is
   a failure. Any other exit stops the attempts.
9. **Observation after a failure.** `hdiutil info` always runs under the
   reserved deadline
   ([L159](../../internal/worker/case_insensitive_identity_test.go#L159)).
   Only when the attempt list has two or more entries (so at least one busy
   attempt was retried) is the mount checked by `identityMountAbsent`
   ([L164-L170](../../internal/worker/case_insensitive_identity_test.go#L164-L170),
   [L177-L195](../../internal/worker/case_insensitive_identity_test.go#L177-L195)):
   absent when the mount path does not exist or has its parent's device;
   unknown on any other stat error or an unavailable device.
10. **Result.** Verified detached logs `hdiutil detach: volume was verified
    detached:` with every attempt and the raw `hdiutil info`, and passes.
    Anything else fails the test with `hdiutil detach failed (timeout: …;
    not mounted: …; mount check: …):`, every attempt, the `info` error and
    the raw `info` output
    ([L171-L172](../../internal/worker/case_insensitive_identity_test.go#L171-L172)).

## Decision table

Read every row with the attempt list, not with the message alone.

| Observation | Classification | Source | Focused test | What it does not show |
| --- | --- | --- | --- | --- |
| An attempt exits 16, `couldn't eject "diskN" - Resource busy` | **Busy at that moment.** Still attached then; state afterwards unknown until a later observation | [L150-L156](../../internal/worker/case_insensitive_identity_test.go#L150-L156) | `BoundedBusyRetries`, `TestIdentityDetachDeadline` | Who held the volume, or why |
| Busy, then a later attempt exits 0 within the deadline | **Detached by `hdiutil`'s own report.** Passes silently | [L147-L149](../../internal/worker/case_insensitive_identity_test.go#L147-L149) | `BusyThenSuccess` | That a busy attempt happened at all: nothing is logged |
| Busy, then a later attempt fails with another exit, as exit 1 `No such file or directory` | **Missing-target error: unknown by itself.** Verified only by the next row | [L150-L151](../../internal/worker/case_insensitive_identity_test.go#L150-L151) | `StillMounted`, `MissingButImageListed` | That the volume detached: the text is never proof |
| After busy and a later failure: mount absent or on its parent's device, `info` succeeded, image path not in `info` | **Verified detached.** Passes with the full log | [L164-L169](../../internal/worker/case_insensitive_identity_test.go#L164-L169) | `BusyThenMissing`, `BusyThenSameDevice`, `BusyExhaustedButDetached` | When or by what the volume detached, or why it was busy |
| Image path listed in `info`, or the mount on a device other than its parent's | **Still attached.** Fails | [L166](../../internal/worker/case_insensitive_identity_test.go#L166), [L194](../../internal/worker/case_insensitive_identity_test.go#L194) | `StillMounted`, `MissingButImageListed`, `SameDeviceButImageListed`, `BoundedBusyRetries` | Which process holds it |
| `info` failed, mount or parent stat failed, device unavailable, deadline expired, command could not start, a single busy attempt then the deadline, or a first failure that was not busy | **Unknown or unreadable.** Fails; reported `not mounted: false` is then not an observation | [L142-L157](../../internal/worker/case_insensitive_identity_test.go#L142-L157), [L182-L193](../../internal/worker/case_insensitive_identity_test.go#L182-L193) | `MissingButInfoFailed`, `MountCheckFailed`, `ParentCheckFailed`, `ParentMissing`, `UnknownDevice`, `NoBusyEvenIfMissing`, `NoBusyInfoFailed`, `CannotStart`, `CancelledBeforeLaterAttempt`, `TestIdentityDetachDeadlineInfo` | Anything about the volume |
| The test or package passes on a rerun | **Green rerun.** Recovery of that run only | — | — | Whether busy occurred (row 2 is silent), or any cause |

The mount check runs only when the attempt list has two or more entries. With
one entry, `not mounted: false; mount check: <nil>` in the error means "not
checked", not "still mounted".

## Existing observations

Results stay as reported. "MISSING" means the source of that run did not
produce the observation; it is not a negative result.

| Field | O1 original | O1 retry | O2 original | O2 retry | O3 original |
| --- | --- | --- | --- | --- | --- |
| Record | [#1756](https://github.com/yousan/hataori/issues/1756) | #1756 comment 2026-12-06 | #1756 comment 2026-12-08 | job log | #1756 comment 2026-12-10 |
| SHA | main `516520ad4ce7fc49b37fe61e3241229ceb721a6a` | same | main `3d69e46626c3fd47d8637a48c37263b1129c8973` | same | PR branch head `978a3f825176ea2f4d00fb08476ea2d9a913eb7b` |
| Run / attempt / job | [47634028371](https://github.com/yousan/hataori/actions/runs/47634028371/attempts/1) / 1 / 146033420595 | 47634028371 / 2 / 146049355313 | [47957541782](https://github.com/yousan/hataori/actions/runs/47957541782/job/147112457083) / 1 / 147112457083 | 47957541782 / 2 / 147134161098 | [48471482814](https://github.com/yousan/hataori/actions/runs/48471482814) / 1 / 148896524201 |
| Workflow, step | CI `test-macos`, full suite | same | same | same | Worker identity filesystem proof, "Each identity case runs independently", standalone `Machine` (the preceding full named-test step passed, 13.74s) |
| Cleanup source | one `hdiutil detach`, no retry | same | same | same | #1797 retry; no #2192 `info` or mount check |
| Test result | FAILED, 2.97s; package 61.611s | package `ok` 95.736s; job SUCCESS | FAILED, 5.08s; package 79.075s | package `ok` 73.145s; job FAILED on an unrelated `cmd/hataori` test | FAILED, 4.05s; package 4.082s |
| Capability probes | both `aliases=true` | not shown | both `aliases=true` | not shown | both `aliases=true` |
| Fixtures on volume | MISSING (not in non-verbose output) | MISSING | MISSING | MISSING | logged |
| Subtests | MISSING | MISSING | MISSING | MISSING | `OnVolume/Machine` PASS |
| Attempts | 1: exit 16, `couldn't eject "disk7" - Resource busy` | MISSING (success is silent) | 1: exit 16, same text, `disk7` | MISSING | 1: exit 16 `Resource busy` (`disk7`); 2: exit 1 `detach failed - No such file or directory`; `timeout: <nil>` |
| `hdiutil info` after failure | MISSING | MISSING | MISSING | MISSING | MISSING |
| Mount check | MISSING | MISSING | MISSING | MISSING | MISSING |
| Attach identity (`diskN` at attach) | MISSING | MISSING | MISSING | MISSING | MISSING |
| Classification | busy; then unknown | green rerun | busy; then unknown | package green rerun | busy, then missing-target error: unknown |
| Cause | unresolved | — | unresolved | — | unresolved |

O3 ran a single test of one package in its step, so a concurrent full suite
was not required for the busy signature. That is an observation of the
setting, not a cause. [#1744](https://github.com/yousan/hataori/issues/1744)
records the same busy-then-missing sequence for a different fixture
(workspace clone collision); no shared cause is established.

## Observations still missing for a cause

Each needs a later, reviewed change to the test or workflow. This document
adds none.

1. **The holder at the busy attempt.** No output names a process or open file
   on the volume when `hdiutil` reports busy. Without it, no busy is
   attributable to the fixture, the resident, Git, or the system.
2. **Busy attempts that later succeeded.** Row 2 is silent, so green runs
   cannot say how often busy occurs.
3. **Time of each attempt and the remaining deadline.** The attempt lines
   carry no timestamps; only `timeout:` reports expiry.
4. **The attached identity.** The `diskN` printed by `attach` is discarded,
   so `disk7` in the error cannot be tied to this fixture's attach except
   through the mount path given to `detach`.
5. **`info` and the mount check on a recurrence at or after #2192.** No
   recorded failure ran that code, so no existing record is classified as
   verified detached or still attached.

A causal repair, if one is needed, waits for at least observation 1 and one of
2 or 5 from an actual hosted macOS execution of the named test, recorded in
#1756.

## Blank record for a later execution

| Field | Value |
| --- | --- |
| Status | NOT RUN |
| Authorization (issue, comment) | |
| Tested SHA and its relation to main | |
| Workflow, run, attempt, job, step | |
| Original or retry; the original it retries | |
| Runner image and macOS version (job set-up log) | |
| Test and selection (`-run`) | `TestWorkerCaseInsensitiveIdentity` |
| Capability results (two lines) | |
| Fixtures-on-volume line | |
| Subtest results | |
| Each detach attempt: exit, output, time | |
| `hdiutil info` (error and raw output) | |
| Mount check (`not mounted`, `mount check`); valid only with two or more attempts | |
| Classification (decision table row) | |
| Observations 1-5 above: present or MISSING | |
| Unresolved cause | |

Record runner paths as `<parent>`, `<mount>` and `<image>`. Do not copy
machine names, user names or tokens from a log.

## What this document does not change or permit

- Ownership and identity checks stay: the fixture's paths and devices, the
  canonical image path, `identityPreservation`, and every collision and
  identity assertion of the four cases.
- Cleanup stays bounded: at most five attempts, only exit 16 retried, 50
  seconds for attempts, 5 seconds for `info`, 55 seconds in all.
- No force detach, ignored failure, skip or weakened capability check, and no
  success read from an error message.
- O1, O2 and O3 stay FAILED as recorded. O1's and O2's retries recover their
  runs only.
- No extra retry, manual `hdiutil` or other operation on a live Mac, code,
  test or workflow change is authorized here. Execution, review and the merge
  and actual-main gates remain with #1756 and their owners.
