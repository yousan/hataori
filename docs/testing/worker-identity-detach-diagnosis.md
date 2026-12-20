# Worker identity fixture detach: evidence and decision table

This prepares the diagnosis part of
[#1756](https://github.com/yousan/hataori/issues/1756), via
[#2442](https://github.com/yousan/hataori/issues/2442). It interprets
evidence; it does not supply any. **Nothing was executed for this document.
Every new execution row is NOT RUN.** The merged bounded repairs
([#1795](https://github.com/yousan/hataori/issues/1795) by PR #1797,
[#2190](https://github.com/yousan/hataori/issues/2190) by PR #2192) keep the
cleanup bounded and honest, and the merged evidence change (PR #2534, part of
#1756) records more of each failure; none of them identifies why `hdiutil
detach` reported `Resource busy`. A successful retry or a green rerun does not
either. #1756 stays open with its own criteria, reviews and gates.

## Baseline and references

Source references were read at merged main
`f3b674931daeacd63d247d0a6832515f1b7067fa`, which includes PR #2534. Line
numbers below are at that revision; recheck them before using this document
for a later run.

| Reference | What it establishes here |
| --- | --- |
| [`case_insensitive_identity_test.go`](../../internal/worker/case_insensitive_identity_test.go) | The fixture, its Darwin image lifecycle, the detach decision and the identity cases. |
| [`identity_detach_test.go`](../../internal/worker/identity_detach_test.go) | Injected-result tests of the detach decision. They run on Linux and macOS and use no real `hdiutil` or `lsof`. |
| [`worker-identity-proof.yml`](../../.github/workflows/worker-identity-proof.yml) | The focused hosted macOS workflow: the named test with `-v` (its log must hold both capability lines and the `hdiutil attach:` line), each case standalone, and two mutants. |
| [`ci.yml`](../../.github/workflows/ci.yml) `test-macos` | The full macOS suite on main pushes, through `go test -json` and [`go-test-timing.sh`](../../.github/ci/go-test-timing.sh), which shows the log as plain `go test` would (a passing test's log lines are not shown) and whose artifact holds per-test timings only. |
| [Overview 4.6](../design/overview.md#46-cleanup-without-losing-work) | Removal must prove there is nothing to lose and refuse when it cannot tell. The same rule governs reading this fixture's state: unknown is not success. |
| [Merge gate](../testing.md#the-merge-gate), [no macOS runner](../testing.md#ci-when-no-macos-runner-is-available), [CI policy](../design/ci-policy.md) | A rerun is for runner availability; a failure after steps started needs investigation of its own and is never cleared by a retry. |

There is no captured `hdiutil` or `lsof` output under
`internal/worker/testdata/`: the package has no `testdata` directory. The only
real `hdiutil` output available is in the three hosted job logs below, all
from before PR #2534. The injected tests' strings are fixtures of the
decision, not captures.

## Trace of `TestWorkerCaseInsensitiveIdentity`

`identityFilesystem` and its `run` helper call `t.Helper()`, so the test log
attributes their lines to the caller. At this baseline the `hdiutil attach:`
and capability lines are reported at `case_insensitive_identity_test.go:432`
and a cleanup failure at `:80`. The
historical logs below report `:141`/`:41` (main `516520ad`, `3d69e466`) and
`:263`/`:58` (branch head `978a3f82`) for the capability and cleanup-failure
places in their own source.

1. **Temporary parent.** `t.TempDir()`
   ([L26](../../internal/worker/case_insensitive_identity_test.go#L26)). Its
   removal is registered before the detach cleanup, so Go runs it after the
   detach cleanup.
2. **Canonical paths.** `identityDirectory`
   ([L28](../../internal/worker/case_insensitive_identity_test.go#L28),
   [L136-L150](../../internal/worker/case_insensitive_identity_test.go#L136-L150))
   resolves the parent, so the image path matches what `hdiutil info`
   prints. Image `<parent>/identity.sparseimage`, mount point
   `<parent>/volume` (created at
   [L34](../../internal/worker/case_insensitive_identity_test.go#L34)).
3. **Create and attach.** `hdiutil create -size 64m -type SPARSE -fs HFS+
   -volname identity-fixture <image>` and `hdiutil attach -nobrowse -owners on
   -mountpoint <mount> <image>`
   ([L37-L48](../../internal/worker/case_insensitive_identity_test.go#L37-L48)).
   A failure is fatal with the command's output. On success the create output
   is discarded and the raw attach output, which names the `diskN` devices
   this attach created, is logged as `hdiutil attach:`.
4. **Cleanup registration.** Right after attach, before the root identity is
   read and before any fixture file is created
   ([L50-L82](../../internal/worker/case_insensitive_identity_test.go#L50-L82)),
   so the subtests' cleanups (resident, session hosts, open roots) run first
   and a later fatal still detaches.
5. **Attached identity.** The mount root's device and inode are recorded
   ([L83-L99](../../internal/worker/case_insensitive_identity_test.go#L83-L99)).
   An unreadable identity, or a root on its parent's device, is fatal with
   `attached volume is not mounted at the fixture's mount path`.
6. **Capability probe.** `TMPDIR` and `GOTMPDIR` point at the mount
   ([L102-L103](../../internal/worker/case_insensitive_identity_test.go#L102-L103)).
   Files `Case` and `café` are written at the volume root and looked up as
   `case` and `café`; each logs `filesystem capability … aliases=…`
   ([L119](../../internal/worker/case_insensitive_identity_test.go#L119)). On
   Darwin a missing alias is fatal
   ([L120-L122](../../internal/worker/case_insensitive_identity_test.go#L120-L122)).
7. **Cases.** `OnVolume`
   ([L435](../../internal/worker/case_insensitive_identity_test.go#L435))
   builds the resident, workspace and Git fixtures and checks that each is on
   the probed volume's device
   ([L439-L466](../../internal/worker/case_insensitive_identity_test.go#L439-L466)),
   logging `resident, workspace and Git fixtures verified on the
   capability-probed volume`. `identityPreservation`
   ([L365-L429](../../internal/worker/case_insensitive_identity_test.go#L365-L429))
   guards an unregistered numeric workspace with unpushed and untracked work.
   `Machine`, `Session`, `FileHandle` and `Source` run, then the resident
   restarts ([L693](../../internal/worker/case_insensitive_identity_test.go#L693)).
8. **Deadlines.** `identityCleanupContexts`
   ([L152-L162](../../internal/worker/case_insensitive_identity_test.go#L152-L162)):
   55 seconds in all, detach attempts and holder listings until 50 seconds,
   the last 5 seconds reserved for `hdiutil info`. Each `hdiutil` command has
   `WaitDelay` of one second and an exit code of -1 when it did not start
   ([L54-L63](../../internal/worker/case_insensitive_identity_test.go#L54-L63)).
9. **Holder listing.** `lsof -n -P +f -- <mount>`, the open files on the
   fixture's own volume as the test's user can see them, with `WaitDelay` of
   100 ms and its output capped at 16 KiB while it is read
   ([L69-L78](../../internal/worker/case_insensitive_identity_test.go#L69-L78),
   [L179-L187](../../internal/worker/case_insensitive_identity_test.go#L179-L187),
   [L274-L305](../../internal/worker/case_insensitive_identity_test.go#L274-L305)).
   Its record is `holders after attempt N (open files on the mount as this
   user sees them; error: …):` and the raw output; a failed, empty or
   truncated listing records only that.
10. **Detach attempts.** `detachIdentityFilesystem`
    ([L191-L232](../../internal/worker/case_insensitive_identity_test.go#L191-L232))
    runs `hdiutil detach <mount>` (never `-force`) at most five times. Each
    attempt records `attempt N started at +<offset>; detach deadline: in
    <remaining>` and then its exit, error and output. Exit 0 before the
    deadline returns success; after a busy attempt it first logs `hdiutil
    detach: detached by hdiutil after a busy attempt:` with every attempt and
    listing, and runs no `hdiutil info` and no mount check. Exit 0 after the
    deadline is a failure. Any exit other than 16 stops the attempts. After
    exit 16 with a retry ahead, the holder listing runs inside the backoff (1,
    2, 4, 8 seconds), limited to the smaller of 5 seconds and the backoff less
    100 ms, and the wait is only what is left. After a fifth busy attempt, or a
    busy one at the deadline, the attempts stop and that attempt's listing
    waits until the state has been read.
11. **Observation after a failure.** `hdiutil info` always runs under the
    reserved deadline
    ([L234](../../internal/worker/case_insensitive_identity_test.go#L234)).
    Only after a busy attempt was retried (a listing ran in a backoff and more
    than one attempt ran) is the mount checked by `identityMountAbsent`
    ([L237-L251](../../internal/worker/case_insensitive_identity_test.go#L237-L251),
    [L330-L350](../../internal/worker/case_insensitive_identity_test.go#L330-L350)):
    absent when the mount path does not exist or has its parent's device;
    unknown on any other stat error or an unavailable device. On every
    failure that is not verified detached, `identityOwnedMounted`
    ([L252-L258](../../internal/worker/case_insensitive_identity_test.go#L252-L258),
    [L307-L328](../../internal/worker/case_insensitive_identity_test.go#L307-L328))
    checks whether the mount path still holds the root recorded in step 5.
    The `info` output stays raw evidence and is not parsed for this.
12. **Result.** Verified detached logs `hdiutil detach: volume was verified
    detached (state: verified detached):` with every attempt and the raw
    `hdiutil info`, and passes; a last busy attempt then gets `holders after
    attempt N: not listed: the volume was verified detached first`. Anything
    else runs the last busy attempt's listing, if any, under what is left of
    the detach deadline, and fails the test with `hdiutil detach failed (state:
    …; timeout: …; not mounted: …; mount check: …; owned volume mounted: …;
    owned check: …):`, every attempt and listing, the `info` error and the raw
    `info` output
    ([L259-L263](../../internal/worker/case_insensitive_identity_test.go#L259-L263)).
    The state is `owned image attached` or `unknown`
    ([L171-L177](../../internal/worker/case_insensitive_identity_test.go#L171-L177)).

## Decision table

Read every row with the attempt list and the `state:` word, not with the
message alone.

| Observation | Classification | Source | Focused test | What it does not show |
| --- | --- | --- | --- | --- |
| An attempt exits 16, `couldn't eject "diskN" - Resource busy` | **Busy at that moment.** Still attached then; state afterwards unknown until a later observation. A holder listing follows | [L215-L231](../../internal/worker/case_insensitive_identity_test.go#L215-L231), [L259-L261](../../internal/worker/case_insensitive_identity_test.go#L259-L261) | `BoundedBusyRetries`, `SlowHolderStaysInBackoff`, `TestIdentityDetachDeadline`, `TestIdentityHoldersBounded` | Why it was busy. A failed, empty or truncated listing, or one that cannot see another user's files, never shows that nothing held it |
| Busy, then a later attempt exits 0 within the deadline | **Detached by `hdiutil`'s own report.** Passes and logs `detached by hdiutil after a busy attempt` | [L208-L214](../../internal/worker/case_insensitive_identity_test.go#L208-L214) | `BusyThenSuccess`, `BusyHolderFailedThenSuccess` | A verified state: no `info` or mount check runs. A full-suite run does not show the log of a passing test |
| Busy, then a later attempt fails with another exit, as exit 1 `No such file or directory` | **Missing-target error: unknown by itself.** Classified only by the next rows | [L215-L217](../../internal/worker/case_insensitive_identity_test.go#L215-L217) | `StillMounted`, `MissingButImageListed` | That the volume detached: the text is never proof |
| After a retried busy attempt and a later failure: mount absent or on its parent's device, `info` succeeded, image path not in `info` | **Verified detached.** Passes with the full log | [L237-L251](../../internal/worker/case_insensitive_identity_test.go#L237-L251) | `BusyThenMissing`, `BusyThenSameDevice`, `BusyExhaustedButDetached`, `BusyHolderFailedThenMissing` | When or by what the volume detached, or why it was busy |
| Otherwise, the mount path's root has the device and inode recorded after attach, on a device other than its parent's | **`state: owned image attached`.** Fails, busy or not | [L252-L258](../../internal/worker/case_insensitive_identity_test.go#L252-L258), [L307-L328](../../internal/worker/case_insensitive_identity_test.go#L307-L328) | `StillMounted`, `StillMountedAndImageListed`, `NoBusyStillMounted`, `BoundedBusyRetries` | Which process holds it, beyond what the listings show |
| Anything else: another volume or root at the mount path, identity not recorded, image path listed in `info` without the owned root, `info` failed, a stat failed, device unavailable, deadline expired, command could not start, a single busy attempt then the deadline, or a first failure that was not busy | **`state: unknown`.** Fails; `not mounted: false` is then not an observation | [L254](../../internal/worker/case_insensitive_identity_test.go#L254), [L310-L326](../../internal/worker/case_insensitive_identity_test.go#L310-L326), [L332-L349](../../internal/worker/case_insensitive_identity_test.go#L332-L349) | `ForeignVolumeMounted`, `OtherRootOnOwnedDevice`, `NoBusyParentOnOwnedDevice`, `OwnedIdentityUnrecorded`, `MissingButImageListed`, `SameDeviceButImageListed`, `NoBusyImageListed`, `MissingButInfoFailed`, `MountCheckFailed`, `ParentCheckFailed`, `ParentCheckFailedWhileMounted`, `ParentMissing`, `UnknownDevice`, `NoBusyEvenIfMissing`, `NoBusyInfoFailed`, `CannotStart`, `CancelledBeforeLaterAttempt`, `TestIdentityDetachDeadline`, `TestIdentityDetachDeadlineInfo` | Anything about the volume |
| The test or package passes on a rerun | **Green rerun.** Recovery of that run only | — | — | Whether busy occurred (row 2 is not shown by a full-suite run), or any cause |

The mount check runs only after a busy attempt was retried. Otherwise `not
mounted: false; mount check: <nil>` in the error means "not checked", not
"still mounted". The owned check runs on every failure that is not verified
detached: `owned volume mounted: false; owned check: <nil>` means the mount
path does not hold the fixture's root, which is `unknown`, not detached. The
three historical failures below predate the `state:`, `owned` and holder
fields; their messages carry neither.

## Existing observations

Results stay as reported. "MISSING" means the source of that run did not
produce the observation; it is not a negative result.

| Field | O1 original | O1 retry | O2 original | O2 retry | O3 original |
| --- | --- | --- | --- | --- | --- |
| Record | [#1756](https://github.com/yousan/hataori/issues/1756) | #1756 comment 2026-12-06 | #1756 comment 2026-12-08 | job log | #1756 comment 2026-12-10 |
| SHA | main `516520ad4ce7fc49b37fe61e3241229ceb721a6a` | same | main `3d69e46626c3fd47d8637a48c37263b1129c8973` | same | PR branch head `978a3f825176ea2f4d00fb08476ea2d9a913eb7b` |
| Run / attempt / job | [47634028371](https://github.com/yousan/hataori/actions/runs/47634028371/attempts/1) / 1 / 146033420595 | 47634028371 / 2 / 146049355313 | [47957541782](https://github.com/yousan/hataori/actions/runs/47957541782/job/147112457083) / 1 / 147112457083 | 47957541782 / 2 / 147134161098 | [48471482814](https://github.com/yousan/hataori/actions/runs/48471482814) / 1 / 148896524201 |
| Workflow, step | CI `test-macos`, full suite | same | same | same | Worker identity filesystem proof, "Each identity case runs independently", standalone `Machine` (the preceding full named-test step passed, 13.74s) |
| Cleanup source | one `hdiutil detach`, no retry | same | same | same | #1797 retry; no #2192 `info` or mount check, no #2534 evidence |
| Test result | FAILED, 2.97s; package 61.611s | package `ok` 95.736s; job SUCCESS | FAILED, 5.08s; package 79.075s | package `ok` 73.145s; job FAILED on an unrelated `cmd/hataori` test | FAILED, 4.05s; package 4.082s |
| Capability probes | both `aliases=true` | not shown | both `aliases=true` | not shown | both `aliases=true` |
| Fixtures on volume | MISSING (not in non-verbose output) | MISSING | MISSING | MISSING | logged |
| Subtests | MISSING | MISSING | MISSING | MISSING | `OnVolume/Machine` PASS |
| Attempts | 1: exit 16, `couldn't eject "disk7" - Resource busy` | MISSING (success is silent) | 1: exit 16, same text, `disk7` | MISSING | 1: exit 16 `Resource busy` (`disk7`); 2: exit 1 `detach failed - No such file or directory`; `timeout: <nil>` |
| `hdiutil info` after failure | MISSING | MISSING | MISSING | MISSING | MISSING |
| Mount check | MISSING | MISSING | MISSING | MISSING | MISSING |
| Attach identity (`diskN` at attach) | MISSING | MISSING | MISSING | MISSING | MISSING |
| Attempt start and remaining deadline | MISSING | MISSING | MISSING | MISSING | MISSING |
| Holder listing after busy | MISSING | MISSING | MISSING | MISSING | MISSING |
| `state:` word and owned check | MISSING | MISSING | MISSING | MISSING | MISSING |
| Classification | busy; then unknown | green rerun | busy; then unknown | package green rerun | busy, then missing-target error: unknown |
| Cause | unresolved | — | unresolved | — | unresolved |

O3 ran a single test of one package in its step, so a concurrent full suite
was not required for the busy signature. That is an observation of the
setting, not a cause. [#1744](https://github.com/yousan/hataori/issues/1744)
records the same busy-then-missing sequence for a different fixture
(workspace clone collision); no shared cause is established.

## Observations still missing for a cause

Since PR #2534 the test records observations 1 to 4 below, and since PR #2192
part of 5. No existing record has any of them: none of the recorded failures
ran that code. Each stays MISSING until a recurrence is recorded.

1. **The holder at the busy attempt.** Main lists open files on the mount
   after each busy attempt (trace step 9). No recorded failure has a listing.
   A listing shows only what the test's user can see, so a failed, empty or
   truncated one still leaves the holder unknown. Without a holder, no busy is
   attributable to the fixture, the resident, Git, or the system.
2. **Busy attempts that later succeeded.** Main logs them (row 2), but only a
   run that shows a passing test's log keeps them, such as the focused
   workflow's `-v` steps; a full-suite run does not. No record counts them.
3. **Time of each attempt and the remaining deadline.** Main records both on
   every attempt line; no record has them.
4. **The attached identity.** Main logs the raw attach output and records the
   mount root's device and inode, so a later `diskN` can be tied to this
   fixture's attach. No record ties `disk7` to its attach.
5. **`info`, the mount check and the owned check on a recurrence at or after
   PR #2534.** No recorded failure ran that code, so no existing record is
   classified as verified detached or owned image attached.

A causal repair, if one is needed, waits for at least observation 1 (a
listing that ran without error) and one of 2 or 5 from an actual hosted macOS
execution of the named test at or after PR #2534, recorded in #1756. Evidence
beyond what main records needs a later, reviewed change to the test or
workflow; this document adds none.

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
| Attach output (`hdiutil attach:`, its `diskN`) | |
| Each detach attempt: start offset, remaining detach deadline, exit, output | |
| Holder listing after each busy attempt: error, raw output, truncated or not listed | |
| `hdiutil info` (error and raw output) | |
| `state:` word | |
| Mount check (`not mounted`, `mount check`); valid only after a retried busy attempt | |
| Owned check (`owned volume mounted`, `owned check`) | |
| Classification (decision table row) | |
| Observations 1-5 above: present or MISSING | |
| Unresolved cause | |

Record runner paths as `<parent>`, `<mount>` and `<image>`. Do not copy
machine names, user names or tokens from a log, including the user column of
a holder listing.

## What this document does not change or permit

- Ownership and identity checks stay: the fixture's paths and devices, the
  canonical image path, `identityPreservation`, and every collision and
  identity assertion of the four cases.
- Cleanup stays bounded: at most five attempts, only exit 16 retried, 50
  seconds for attempts and holder listings, 5 seconds for `info`, 55 seconds
  in all; each listing at most 5 seconds and 16 KiB, never delaying the next
  attempt.
- No force detach, ignored failure, skip or weakened capability check, and no
  success read from an error message.
- O1, O2 and O3 stay FAILED as recorded. O1's and O2's retries recover their
  runs only.
- No extra retry, manual `hdiutil` or other operation on a live Mac, code,
  test or workflow change is authorized here. Execution, review and the merge
  and actual-main gates remain with #1756 and their owners.
