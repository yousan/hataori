# Test-helper lifetime acceptance after suite exit

Preparation for [#2406](https://github.com/yousan/hataori/issues/2406), the
documentation child of [#2248](https://github.com/yousan/hataori/issues/2248).
No lifetime experiment or full suite was run for this document. Every execution
row below is **NOT RUN**. This child does not complete the parent.

## Baseline and remaining gates

Source audit: merged main `718bc362b54d721a07caf6c4935130a14e0797f7`.
The foundations #2251 / #2252 and merged package children are available; no open
prerequisite is needed to prepare this recipe. Recheck source, issue decisions,
open PR inventories and the applicable test policy at the eventual tested SHA.
Source links below refer to this checkout, not immutable execution evidence.

| Contract / existing evidence | Source and boundary |
| --- | --- |
| Session host and terminal-holder model | [Overview §4.3](../design/overview.md#43-the-session-host-and-terminal-holders) |
| Exact-head checks, merge-result validation and actual-main gates | [Testing](../testing.md#the-merge-gate), [CI policy](../design/ci-policy.md), [CI workflow](../../.github/workflows/ci.yml) |
| Runner daemon/host/fake lifetime lock, pass/timeout/kill cases | [helpers_2251_test.go](../../internal/runner/helpers_2251_test.go): `TestHelpersEndWithTheTestBinary`, `TestHelpersLeftRunning` |
| Same-executable ancestry guard, inherited helper chains | [EndWithTest](../../internal/proctest/endwithtest.go), [proctest tests](../../internal/proctest/proctest_test.go) |
| PID-file ownership and platform process start/end inspection | [proctest](../../internal/proctest/proctest.go), [Linux](../../internal/proctest/start_linux.go), [macOS](../../internal/proctest/start_darwin.go) |
| Command session-host coverage | [helpers_end_linux_test.go](../../cmd/hataori/helpers_end_linux_test.go): `TestHelpersEndWithTheTestBinary` (Linux only) |
| Host pipe/terminal and worker helpers, with unrelated sentinels | [host lifetime](../../internal/host/helper_lifetime_test.go): `TestHostHelpersEndWithTestRun`; [worker lifetime](../../internal/worker/helper_lifetime_test.go): `TestWorkerHelpersEndWithTestRun` |
| Fake and adapter role helpers | [fake lifetime](../../internal/agent/fake/lifetime_linux_test.go): `TestFakeHelpersEndWithTestRun`; [adapter lifetime](../../internal/agent/claudecode/helper_lifetime_linux_test.go): `TestRoleHelpersEndWithTestRun` (Linux only) |
| Private tmux server, monitor, pane/pipe descendants and identity refusal | [tmux lifetime](../../internal/holder/tmux/lifetime_test.go): `TestPrivateServerEndsWithKilledTestRun`, `TestPrivateServerStartupEndsWithKilledTestRun`, `TestFixtureSignalRefusesUnknownAndReusedIdentities` (CI only) |
| SSH relay/stderr and real fixture sshd connection descendants | [SSH helper lifetime](../../internal/workerssh/helper_lifetime_test.go): `TestSSHHelpersEndWithTheirTestRun`; [fixture lifetime](../../internal/workerssh/fixture_lifetime_linux_test.go): `TestSSHFixtureEndsWithItsTestRun`; [guardian](../../internal/workerssh/fixture_sshd_test.go) |
| Remaining supervisor crash-role implementation | [PR #2324](https://github.com/yousan/hataori/pull/2324), issue #2320; snapshot / Put back preparation / Linux restore helpers remain that owner's execution gate |
| Remaining supervisor Files / restore work and retention decision | [PR #1497](https://github.com/yousan/hataori/pull/1497), issue #1464; retain its owner hold, unresolved findings and restore gates |

Do not import those open PRs, change their fixtures or `TestMain`, add a process
scanner/killer, run the full suite or rerun CI as part of this documentation PR.
Their remaining hunks stay with their owners. The parent retains its original
acceptance, recorded decisions, independent/provider/authority reviews and
merge/actual-main gates. A blank recipe is not implementation or runtime proof.

## Execution boundary and evidence contract

Execution belongs to the authorized #2248 owner, separately from this child.
Use disposable test-only state and fakes, with no production data/configuration,
real accounts or user work. No deployment, restart or system configuration
change is prescribed. Linux whole-suite execution needs the private PID namespace,
own `/proc`, reaper and serial package scheduling described in [Testing](../testing.md)
and the current CI workflow. For this observation, keep namespace PID 1 and its
reaper alive until the final sample and inventory reconciliation finish: the
observer, not `go test`, must own that lifetime. Do not use a wrapper that tears
down the namespace when its `go test` child exits (for example, making `go test`
the main child of `tini`). Namespace teardown would kill surviving helpers and
hide a leak. Keep the external sentinel inside the same namespace but outside
the test tree, so it also witnesses an unexpected namespace shutdown. A lost
namespace/reaper, automatic runner teardown or external cleanup before the final
sample makes the observation inconclusive. Record their retained identities and
continuous survival alongside the sentinel. tmux and Linux-only cases stay in CI;
a Mac worker runs only its touched packages and importers, with `GOMAXPROCS=4`, one Go test
command at a time. This document changes none of those limits.

Before launching each case, create a private evidence bundle and unique fresh
fixture root. Record the full tested commit, clean tree, base/merge-result SHA
where applicable, OS/architecture, Go version, workflow/policy revision, exact
test selection and flags. Give roots and executables evidence-local aliases
(`root-A`, `binary-A`); retain their file identities privately. `TMPDIR` alone
does not contain every fixture: some tests create short socket roots directly
under `/tmp`. Correlate and alias those roots too; never delete unknown roots.

The owner must have read-only process inspection and an observer outside the
tested run, alive through the observation window. Use existing platform tools
and fixture records; this deliverable supplies no new observer executable.
Verify that the chosen observation method can retain the following facts before
the processes or their parents disappear. If it cannot, the case is inconclusive,
not a reason to improvise broad cleanup or claim a pass.

1. Start an unrelated harmless sentinel as the observer's own direct child,
   outside the test's ancestry, groups, lifetime pipes and fixture cleanup.
   For example, use `sleep 3600` only for a case whose predeclared total duration
   is shorter. Keep its child handle unreaped, record its start identity, and
   require it alive before launch, at test exit and at the 60-second sample.
   A test's internal sentinel is background evidence; it cannot replace this
   external sentinel after that test has exited.
2. Retain the launched `go test` process, each package test binary and every
   discovered helper's identity **while alive**: PID plus kernel start identity,
   executable file identity, parent PID/start identity and observed ancestry,
   process group/session, fixture root alias and role. PID alone, executable
   name, command substring, UID, start time alone or a root prefix is insufficient.
   Keep direct-child handles unreaped until any signalling is finished; Linux
   pidfds can bind a signal to a retained process incarnation. Never signal a
   process merely because a PID was read from a file.
3. Observe launches throughout the run, not just after exit. Begin from the
   observer's retained test child, follow descendants before reparenting, and
   correlate fixture-created PID files/readiness with live parent/start identity.
   Runner `role daemon` / `host` / `fake`, command hosts, worker roles, fake
   children, tmux monitor/server/pane/pipe helpers and sshd guardian/listener/
   connection children all count. Include children in separate sessions/groups.
   Record guards/monitors too. Preserve identity through reparenting to init or a
   reaper; a changed PPID does not remove a helper from the inventory.
4. For tmux, bind the server and descendants to the exclusively created private
   socket and fixture monitor; never contact the default/user server. For sshd,
   bind the listener and connection descendants to the fixture guardian and
   its recorded daemon identity, never an existing service. Read any arguments
   needed for correlation privately and reduce them immediately to a role and
   root alias. Do not save or publish raw arguments, environment, hostnames,
   user/channel IDs or private paths, including in stack dumps or test logs.
5. Reconcile the retained inventory with a final independent read-only inventory
   in the isolated boundary. Read-only `ps` columns such as PID, PPID, PGID, state
   and start time can aid correlation; coarse displayed start times do not prove
   identity. Use kernel start facts (Linux `/proc/<pid>/stat` start ticks plus
   execution/boot context; macOS process start timeval) and the contracts linked
   above. Enumeration gaps, unreadable ownership or helpers that escaped before
   identity capture make the result inconclusive. An empty name search cannot
   prove completeness. Do not copy the older command test's command-substring
   discovery as signal authority for this acceptance.

## Cases and the common 60-second observation

Run each case once with a new root and a new evidence row. Establish observation
and the external sentinel first. Commands below are selections for the authorized
owner, not instructions to execute this child PR. `case_root` is an owner-created
fresh private directory; values remain private. Do not inherit the special host
lifetime variable except in the two cases that explicitly set it.

| Case | Exact selection / trigger | Required exit evidence |
| --- | --- | --- |
| Focused pass | `go test -count=1 -parallel=1 -timeout=150s ./internal/host -run '^TestHostHelpersEndWithTestRun$'` with `HATAORI_HOST_LIFETIME_STATE` unset | Outer package and `go test` exit 0; observe its nested disposable run and live pipe/terminal host/fake identities. Its internal SIGKILL is a separate nested event, not an intentional assertion failure. |
| Intentional assertion failure | `HATAORI_HOST_LIFETIME_STATE="$case_root" go test -count=1 -parallel=1 -timeout=150s ./internal/host -run '^TestHostHelpersEndWithTestRun$'` | The existing sacrificial branch publishes `ready`, sleeps two minutes and calls `t.Fatal("the test run was not killed")`. Deliberately let that assertion fire; verify that exact failure and nonzero `go test` status, not a startup error or timeout. No fixture edit is needed. |
| Timeout | `HATAORI_HOST_LIFETIME_STATE="$case_root" go test -count=1 -parallel=1 -timeout=60s ./internal/host -run '^TestHostHelpersEndWithTestRun$'` | Both pipe/terminal hosts and fakes are ready and identified before the existing two-minute wait is cut short by Go's 60-second timeout. Retain the timeout reason and nonzero status. A timeout before readiness is inconclusive for live-helper cleanup. |
| Parent-listed focused tests | Select the tests in the table below, with `-count=1` and the owner's fixed ordinary timeout | Record each package's actual result. These observations cover the reported examples only. |
| Separate full suite | The authorized owner's current policy command selecting **all** `./...` packages, with `-count=1`, in its prescribed isolation; copy the exact command/flags into the record before launch | Inventory the whole run, including failed/timed-out package binaries and their descendants. Record full `go test` result and per-package exits. A filtered selection or compile-only run is not this case. |

The failure case intentionally exercises normal failure cleanup; the timeout case
exercises loss of `t.Cleanup`. Do not set the special host environment variable
on a full suite: it would change unrelated host tests. Do not globally shorten
full-suite deadlines to manufacture a failure before helpers start. If the parent
owner needs full-suite failure/timeout evidence beyond the focused cases, use a
separately authorized fault plan and separate rows; do not relabel the focused
experiments as whole-suite failure/timeout observations.

For **every** row, including a naturally failing or timed-out full suite:

1. Record each package test binary's exit reason/status and UTC exit timestamp.
   Record the outer `go test` wait status and UTC exit time as `t0`, with the
   observer's monotonic time for elapsed measurements. Do not mask a failed
   command through a logging pipeline or replace its status with the observer's.
2. From `t0` to `t0 + 60s`, inspect retained identities at a bounded cadence
   (at most one second between samples). Take a final sample at 60 seconds and
   record its actual elapsed time. Set a fixed observer deadline of 65 seconds
   after `t0`; a missing/late final sample is inconclusive, never a longer grace
   period. No manual signal/cleanup of surviving helpers occurs during this
   window. Existing test/guardian cleanup remains under observation.
3. Compare each process with its saved incarnation, not just its number. Prove
   it exited, is absent, or is a non-running zombie awaiting the recorded reaper;
   record zombie/reaping state separately. A new process at the same PID is not
   the old helper and must not be signalled. Permission errors, parse errors or
   loss of start identity without positive exit/absence evidence are unknown,
   even if a convenience `Ended` check reports true.
4. At the final sample require no test-owned helper still running, a complete
   reconciled inventory, and the same external sentinel still alive. A helper
   alive at 60 seconds is **FAIL**. Unknown ownership/coverage is **inconclusive**
   (record as FAIL with that qualifier), never PASS. A sentinel that dies or
   changes identity also fails the isolation check. Record original test result
   separately: an expected failed assertion/timeout may pass its *lifetime*
   criterion but remains a failed test execution.
5. Preserve the original failure and observations before any owner-only recovery.
   No retries, skipped assertions, increased deadlines, CI reruns or selected
   package passes may convert that result into success. Stop on an unexpected
   failure and leave subsequent rows NOT RUN. Later fixes require a new explicit
   run/record on the new SHA; retain the failed row. Any eventual cleanup targets
   only verified owned processes through retained identity/handles, after the
   observation; never `pkill`, `killall`, substring kills or a bare PID/group.
   Unknown ownership means refuse cleanup and retain state for its owner.
   End and reap the observer's own sentinel after recording the final sample.

### Reported examples to include in the parent's focused inventory

These repository-relative source links name existing tests at the audit SHA.
Use an anchored alternation of these exact test names per package; preserve any
platform/CI restrictions. Focused success never proves the separate full-suite
one-minute condition.

| Package | Test / source |
| --- | --- |
| `internal/runner` | `TestWrittenInputIsNotWrittenAgain` ([written_test.go](../../internal/runner/written_test.go)); `TestResidentCapPreservesProtectedAgents` ([resident_test.go](../../internal/runner/resident_test.go)); `TestReconnectPutsAStaleSessionToSleep` ([stale_test.go](../../internal/runner/stale_test.go)) |
| `cmd/hataori` | `TestDashboardNarrowRebuiltOutput` ([dashboard_narrow_test.go](../../cmd/hataori/dashboard_narrow_test.go)); `TestSupervisorWakeLateUsage` and `TestSupervisorNextStartOnceAcrossARestart` ([e2e_supervisor_own_test.go](../../cmd/hataori/e2e_supervisor_own_test.go)); `TestSupervisorLimitPluginStoppedRetargetedHeldMessage` ([e2e_supervisor_limit_test.go](../../cmd/hataori/e2e_supervisor_limit_test.go)) |

## Initial execution ledger and handoff

Copy a row per OS, tested SHA and case. All cells awaiting observation stay blank.
Public artifacts contain only scrubbed facts and bundle-relative evidence names;
do not attach raw process listings, timeout stacks, command arguments or paths.
Record test flags/selections separately from private expanded fixture arguments.

| Case / OS | Tested SHA; base/result SHA; policy/workflow | Fixture/root and binary aliases; pre-exit identity/ancestry evidence | Exit reason/status, UTC times and t0 | 60s elapsed / helper inventory / sentinel evidence | Original test result | Lifetime result |
| --- | --- | --- | --- | --- | --- | --- |
| Focused pass | | | | | | NOT RUN |
| Intentional assertion failure | | | | | | NOT RUN |
| Timeout with live helpers | | | | | | NOT RUN |
| Parent-listed focused packages | | | | | | NOT RUN |
| Separate full suite | | | | | | NOT RUN |
| Full-suite failure/timeout, if separately planned | | | | | | NOT RUN |

For this documentation PR, validate relative links, Markdown, `git diff --check`,
`gofmt -l .` and `GOMAXPROCS=4 go vet ./...`. No Go package is touched; there is
no local package test or full-suite observation to claim. Docs-only CI skips
must be reported as skips, not executed Linux/macOS evidence. If exact-head full
CI is required by the delivery owner, that owner supplies the separate existing
validation route; this recipe grants no full-suite execution or CI-rerun authority.

The landing owner retains normal merge-result validation, current-main own-only
diff, required independent/provider/authority reviews and actual-main checks.
Keep any required Claude review pending until its exact-head receipt exists.
This worker leaves the PR open and never merges. Attach this ledger to #2248
only after its authorized owner executes it; do not close the parent from this
documentation, focused package passes or someone else's older green run.
