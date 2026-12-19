# Acceptance procedure: desktop update continuity and recovery

Preparation for [#1298](https://github.com/yousan/hataori/issues/1298), under
[#1074](https://github.com/yousan/hataori/issues/1074). This is a procedure,
a traceability table and a blank record, not an execution receipt. No
process was stopped, no binary or data was removed, no platform, device or
update was exercised to write it. It establishes no continuity, recovery or
platform claim and satisfies none of #1298's criteria.

#1298 keeps its implementation, execution, platform evidence, decisions and
acceptance. [#1531](https://github.com/yousan/hataori/issues/1531)'s
completion validation, [#1297](https://github.com/yousan/hataori/issues/1297)
and the owned [#1073](https://github.com/yousan/hataori/issues/1073) remain
parent gates. Independent/provider/authority reviews, final-head CI, the
merge gate and actual-main acceptance still apply. Nothing here authorizes a
live account, platform access, credential use, signing, paid resource,
release publication, deployment, process stop, binary/data removal or update
execution.

## Source baseline

Every path, symbol and test name below was checked against merged `main` at
`ee528cd431748d0aec88b560513e8c06f9f4eec9` (the baseline). Before any
execution, record the actual source and candidate revisions and reconcile
every difference with these sources.

| Contract | Source at the baseline |
| --- | --- |
| Requirement | [Design §7.4 G and E](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl), [§4.3 session host](../design/overview.md#43-the-session-host-and-terminal-holders), [§4.5](../design/overview.md#45-sleep-wake-restart), #1298 |
| Desktop scope, hosted proof boundary and gates | [desktop README](../../desktop/README.md) |
| Persisted intent/selection, staging and manual selection | [state](../../internal/desktopstate/state.go) (`Select`, `SetIntent`, `Read`), [bundle](../../internal/desktopstate/bundle.go) (`VerifySelection`, `Stage`), [`hataori desktop`](../../cmd/hataori/desktop.go) |
| Launcher replacement of its owned daemon child | [controller](../../internal/desktopstate/controller.go) (`Tick`) |
| Host compatibility preflight | [hosts](../../internal/desktopstate/hosts.go) (`CheckHosts`) |
| App-side manual update | [main](../../desktop/src/main.mjs) (`update`), [opening](../../desktop/src/opening.mjs) (`useInstalled`, `openSelected`) |
| Update-attempt receipt (unwired) | [update_attempt](../../internal/desktopstate/update_attempt.go) |
| Guarded selection change (unwired) | [update_selection_guard](../../internal/desktopstate/update_selection_guard.go) |
| Compatibility observation and decision (unwired) | [update-observation](../../desktop/src/update-observation.mjs), [update-compatibility](../../desktop/src/update-compatibility.mjs) |
| Retention planning and inventory (unwired) | [binary-retention](../../desktop/src/binary-retention.mjs), [binary-inventory](../../desktop/src/binary-inventory.mjs) |
| Interrupted-update classification (unwired) | [update-recovery](../../desktop/src/update-recovery.mjs) |
| WSL keeper handoff advice (unwired) | [keeper-handoff](../../desktop/src/keeper-handoff.mjs) |
| Update status projection (unwired) | [update-status](../../desktop/src/update-status.mjs) |
| Hook executable path | [Claude adapter](../../internal/agent/claudecode/adapter.go) (`hataori`, defaulting to the daemon's `os.Executable`) |
| Stored host-event and screen offsets | [runner](../../internal/runner/runner.go), [machines](../../internal/runner/machines.go) (`log_offset`, `screen_offset`) |
| Hosted fake-turn replacement fixture | [runtime proof](../../desktop/test/runtime-main.mjs), [`TestDesktopHostedFixture`](../../cmd/hataori/desktop_hosted_test.go) |

"Unwired" means that, at the baseline, no production execution path reaches
the helper: only its own tests and other unwired helpers call it
(`update-observation.mjs` calls `update-compatibility.mjs`;
`binary-inventory.mjs` calls `binary-retention.mjs`). Each helper's comment limits it to advice
or evidence; none grants authority to switch, stop, delete, retry, roll back
or start.

## What exists and what is still required

Existing behavior at the baseline:

- A manual update stages the app's bundled daemon into a versioned directory
  and changes only the persisted selection (`hataori desktop stage`,
  `hataori desktop select`); `Select` keeps the persisted intent. The app
  launches the selected daemon again only when the intent was `running`.
- The launcher joins its owned daemon child before starting the newly
  selected binary, repeats `CheckHosts` first, and never restarts a daemon
  whose persisted intent is `stopped`.
- `CheckHosts` refuses a replacement when an existing session host cannot
  prove the current input capability or relay protocol, leaving hosts,
  daemon and selection unchanged.
- The hosted fixture holds a fake-agent turn, selects a second separately
  compiled daemon through the production launcher, and checks that the host
  run, the instance and the terminal stream position survive and that the
  answer is posted once. It runs only on standard disposable hosted macOS
  runners. It is a scratch proof, not this acceptance (see the README).

Required by #1298 and the design but not implemented at the baseline:

- An update flow that binds a verified release, observes compatibility,
  records an attempt, changes the selection under a guard and settles. Today
  the manual path selects without an attempt receipt, a compatibility
  observation or the selection guard.
- Retention decisions from a complete inventory of host and hook references.
  No code at the baseline removes versioned binaries, and nothing records
  hook references.
- Recovery after an interrupted update, rollback when proven compatible, and
  failure reporting that leaves data intact.
- Any Windows app or WSL keeper; [#1073](https://github.com/yousan/hataori/issues/1073)
  owns it. The handoff helper consumes facts nothing produces yet.
- Signed and verified updater packages ([#1297](https://github.com/yousan/hataori/issues/1297)).

### Missing execution and observation seams

These are named, not invented. A row that needs one stays `UNRUN` (or
becomes `BLOCKED`) until its owner supplies it. Do not substitute an ad hoc
command, a direct database edit, a PID lookup or a process signal.

| Seam | Missing piece |
| --- | --- |
| S1 | An update orchestration that calls `collectUpdateObservation`, creates and advances an `UpdateAttempt`, and changes the selection through `UpdateSelectionGuard`. |
| S2 | The independent durable caller checkpoint store (`UpdateAttemptCheckpoint`, `ReserveUpdateAttempt`) and the attempt directory's provisioning. |
| S3 | Authoritative collectors for the helpers' callbacks: the monotonic generation, release/host/hook pages, `probeDatabase`, `probeHost`. |
| S4 | A durable record of which release each host and hook refers to. The Claude adapter's hook path is its configured `hataori` executable, defaulting to the daemon's own executable; no inventory records the resolved path or its release later. The record must name the actual resolved hook executable, not assume the default. |
| S5 | An operator-facing read of a session's stored `log_offset`/`screen_offset` and the host run identity. No CLI reports them; never read the live database by hand while a daemon runs. |
| S6 | A recovery consumer of `classifyUpdateRecovery` that reports and refuses, with its observation bound to the attempt. |
| S7 | A Windows app, a WSL launcher/keeper and a keeper observation collector (#1073). |
| S8 | A verified, signed release candidate and its manifest from the updater pipeline (#1297), instead of a locally staged bundle. |
| S9 | An invocation that interrupts an update at a chosen stage in a disposable fixture, and a fault seam to make recovery fail. Unit tests use private fault injection only. |
| S10 | A read-only check that a retained versioned bundle is present and still matches its manifest digests. `VerifySelection` is not that check: it also refuses a database schema newer than the bundle's manifest and runs `CheckHosts`, so after a schema-migrating update it reports rollback incompatibility, not lost binaries. |

## Authorization and disposable fixtures

Execution belongs to #1298's authorized environment. Stop if a step needs
anything that authorization does not cover. The operator supplies, per
platform, and keeps the mapping from aliases to paths, PIDs and identities
private:

| Alias | Required fixture |
| --- | --- |
| `SOURCE` | Exact source commit of the build under test. |
| `CURRENT`, `CANDIDATE` | Two distinct releases with manifests whose `updateReleaseIdentity` differs; `CANDIDATE` comes from S8 when signed updates are in scope. |
| `ROOT` | A fresh, app-managed, isolated instance root with private configuration. No production state, configuration or symlink into one. |
| `THREAD`, `WORK` | One thread on a fake chat surface with a fake agent, and its disposable working directory. |
| `TURN` | A held fake-agent turn that emits unique start, middle and final markers and waits long enough to span the replacement. |
| `ATTEMPT` | The attempt identity and its private attempt directory, from S1/S2. |
| `WSL` | (Windows rows only) a disposable WSL 2 distribution and user that nothing else uses. Never the operator's running host. |
| `EVIDENCE` | A private observation directory outside the repository; only sanitized extracts are published. |

Record a before/after inventory of `ROOT`'s versioned binaries, selection,
intent, session directories, host run identities, `WORK`'s commits and
tracked, untracked and ignored files, stashes, nested repositories and
submodules. Never reset, delete or overwrite a working directory, an
instance database or a versioned binary.

## Rules for every row

- Bind every observation to the run fields below: source SHA, `CURRENT` and
  `CANDIDATE` identities, instance identity, `ATTEMPT` identity and the
  instance attempt counter (first try, second try, ...). An observation
  without that binding does not count.
- Unknown facts refuse. An unknown stage outcome, compatibility, selection,
  intent or keeper state must produce a refusal or a reconciliation report,
  never an automatic retry, rollback, Start or keeper release. Record which.
- Never restore a database copy over a database that may hold newer events,
  even when a rollback is offered. A row that would require it is `FAIL`.
- Never kill a session host, use a process-tree kill, `kill-server`,
  `wsl --shutdown`, or terminate a distribution other than `WSL`.
- A helper's unit test or the hosted fixture is supporting evidence only.
  It never fills an actual cell; normalized facts are not platform
  continuity.
- `FAIL` is a measured contradiction. `BLOCKED` names the missing seam or
  authorization. Do not retry until green; preserve the evidence.

## Procedure

### R1. Active turn across daemon replacement

1. Start `ROOT` on `CURRENT` with intent `running`. Record the instance
   identity, the daemon version, `THREAD`'s session directory and its host
   run identity, and the session's stored offsets (S5).
2. Start `TURN`. Wait for its start and middle markers in the event stream,
   the dashboard terminal and the fake surface. Record the terminal stream
   position (`id: <offset>:<run>`) and the fake surface's post count.
3. While `TURN` is held, update to `CANDIDATE` through S1. Record each
   attempt receipt stage, the selection revision before and after, and the
   time the replacement daemon became ready. The replacement must be ready
   before `TURN` could finish.
4. Without restarting the host, record: the same instance identity, the
   same host run identity, `CANDIDATE` as the running daemon version, the
   stored offsets not behind step 1, a terminal stream resumed from the
   step 2 position with the same run part, and `CURRENT`'s versioned
   bundle still present with unchanged manifest digests (S10). Record a
   `VerifySelection` result for `CURRENT` separately, as rollback
   compatibility: after a schema migration its refusal is expected and is
   not a retention failure.
5. For hooks, record which release each live hook invocation in `TURN`
   uses (S4). A hook still on `CURRENT` must find its binary present.
6. Let `TURN` finish. Expected: the final marker appears once in events,
   once on the fake surface and once in the dashboard; no start or middle
   marker is replayed; no input is replayed to the agent; turn counts match
   one started and one finished turn.

### R2. Persistent Stop

1. With intent `stopped` and no running daemon, perform the update through
   S1. Expected: selection changes to `CANDIDATE`, intent stays `stopped`,
   no daemon starts across a launcher restart and three or more launcher
   ticks, and every host run identity is unchanged.
2. Repeat with Stop requested after the attempt's `prepared` receipt and
   before selection. Expected: the guard refuses the stale snapshot
   (`ErrUpdateSelectionRefused`) or the update completes with Stop
   retained; never a Start. Record which.
3. Only an explicit Start may run the daemon again. Record it separately.

### R3. Continuous WSL keeper handoff (Windows)

Requires S7; `BLOCKED` until #1073 supplies it.

1. With a held `TURN` inside `WSL`, perform the update. Record the old and
   replacement keeper run identities and an explicit overlap observation in
   which both are present, owned and ready at the same generation.
2. Expected: the old keeper is released only after that overlap, `WSL`
   never stops, and R1's expectations hold for `TURN`.
3. Relay loss alone is not a distribution shutdown: record it, and expect
   no shutdown or interruption claim. A release with the relay lost still
   needs the same proven owned, ready overlap at the current generation;
   with that overlap missing or the distribution state unknown, expected:
   wait, not release. With a confirmed distribution shutdown
   (only on `WSL`, by its operator), expected: interrupted-session
   reconciliation, no claim that `TURN` survived and no input replay.

### R4. Interruption before selection

Requires S9. Interrupt the update after `prepared` and before the
selection commit (verification or compatibility stage), then restart the
app and launcher.

Expected: selection is still `CURRENT` at its pre-update revision, the
recovery classification is `pending` for a known not-completed stage or
`reconciliation_required` for an unknown one, nothing is retried or
replayed, the attempt directory keeps its receipts, and hosts and `TURN`
continue.

### R5. Interruption after selection

Requires S9. Interrupt after the selection commit and before settlement
(replacement not yet observed running), then restart.

Expected: the selection is `CANDIDATE` with the committed revision, the
attempt receipt is `switch-started` or reconciled, recovery requires the
desired postcondition (candidate running for `running`, Stop retained for
`stopped`) before `complete`, and a lost commit response is reported as
unknown rather than retried. No rollback runs automatically.

### R6. Unknown compatibility

Make one fact unknown, one at a time: database compatibility, one host's
compatibility proof (including a detached host), host protocol, or a host
enumeration that is not complete.

Expected: no selection change, `CURRENT` keeps running or stays stopped as
its intent says, every host is untouched, and the refusal reason is
reported. Rollback is offered only with fresh, explicit, candidate-bound
database and host compatibility; with any unknown fact it is not offered.

### R7. Failed recovery

Requires S6 and S9. Make the replacement fail to become ready, then make the
recovery itself fail (for example, the previous release no longer proves
compatible with the migrated database).

Expected: data, attempt receipts, both releases and hosts are retained; the
failure is reported with its stage; no older database is restored over
newer events; no automatic retry or rollback; the next action is a person's
explicit decision.

## Traceability

Existing tests are listed only as supporting evidence. None proves platform
continuity, and none is duplicated here.

| Row | Requirement | Supporting tests and helpers at the baseline | Remaining integration observation | Seams |
| --- | --- | --- | --- | --- |
| R1 | Turn survives install and daemon replacement; host/hook binaries and offsets retained; no loss or duplicate | `TestDesktopHostedFixture` with `runtime-main.mjs` (hosted macOS, fake turn, same host run, resumed terminal position, one post, old selection verifies with no schema migration); `TestReplacementWaitsForOwnedChildAndRespectsStop`; `TestHostCompatibilityBindsComputedPrivateEndpoint`; binary-retention and binary-inventory tests | The real update path (not a direct `Select`), attempt receipts, stored offsets, hook references, binary integrity independent of schema compatibility, both platforms on a real device | S1, S2, S3, S4, S5, S8, S10 |
| R2 | Updates preserve Stop and never start a stopped instance | `TestStoppedSurvivesSelectionAndReopen`; `TestUpdateSelectionPreservesIntent`; `TestUpdateSelectionRejectsInterleavedStopAndReplacement`; update-recovery Stop cases; hosted `persistent-stop` step | Stop across the real update flow and a login/app restart on a device | S1, S2 |
| R3 | Continuous WSL keeper; shutdown is interruption, not survival | keeper-handoff tests (overlap, relay loss, confirmed shutdown, malformed plans) | Everything: no Windows app or keeper exists | S7 |
| R4 | Interruption before selection is reconciled without replay | update-recovery restart/pending/unknown cases; `TestUpdateAttemptRestartAndExactReplay`; `TestUpdateAttemptIndependentPendingSurvivesLostUnacknowledgedTail`; `TestUpdateAttemptFaultsRetainUncertaintyAndLeaveInstanceUntouched` | A real interrupted process and restart on each platform | S1, S2, S6, S9 |
| R5 | Interruption after selection requires the postcondition; lost response is unknown | update-recovery switch/selection-mismatch cases; `TestUpdateSelectionFailureDoesNotRetryOrRollback`; `TestUpdateSelectionPreservesCommitCancellation` | Same as R4, after commit | S1, S2, S6, S9 |
| R6 | Incompatible protocols refused; rollback only with proven compatibility | update-compatibility tests (including guard-removal detection); update-observation tests; `TestUpdateSelectionRequiresFreshBoundProof`; `TestHostCompatibilityRefusesAmbiguousOrUnprovenOwnershipWithoutPIDs` | Real candidate/database/host probes, including detached hosts | S1, S3, S8 |
| R7 | Failure keeps data; no stale database restored; no forced rollback | update-recovery "incompatible rollback only reconciles"; `TestUpdateAttemptMissingCorruptOrUnknownHistoryRefusesWithoutReset`; `TestUncertainStateAndRepeatedFailuresNeverSpin` | A real failed replacement and failed recovery | S1, S2, S6, S9 |

#1298's third criterion (crash/compatibility tests fail with guards removed)
is supported at helper level by the guard-removal tests named above. It
still needs the same check on the integrated path.

## Blank evidence record

Copy into #1298's evidence file only when executing; do not create that file
from this template. Every status starts `UNRUN`.

| Run field | Value |
| --- | --- |
| Authorization reference (sanitized), date, operator alias | |
| Source SHA and reconciliation with the baseline | |
| `CURRENT` identity (`updateReleaseIdentity`) and version | |
| `CANDIDATE` identity, version and provenance (S8 or local stage) | |
| Instance identity alias | |
| `ATTEMPT` identity and instance attempt counter | |
| Platform, OS version, architecture; WSL version and distribution alias | |
| Seams used, with their own source revisions | |
| Private raw evidence inventory; sanitized evidence locations | |

Each platform cell records `actual; status; evidence location`.

| Row | Expected observation | macOS | Windows/WSL |
| --- | --- | --- | --- |
| R1 identity | Same instance and host run; candidate daemon running | UNRUN | UNRUN |
| R1 binaries | Current release and hook binaries present with unchanged digests (S10); rollback compatibility recorded separately | UNRUN | UNRUN |
| R1 offsets | Stored offsets and terminal position not behind; same run | UNRUN | UNRUN |
| R1 no loss/duplicate | Each marker once in events, surface and dashboard; no input replay | UNRUN | UNRUN |
| R2 Stop during update | Selection changed, intent `stopped`, no daemon, hosts unchanged | UNRUN | UNRUN |
| R2 Stop interleaved | Guard refusal or Stop retained; never Start | UNRUN | UNRUN |
| R3 keeper overlap | Release only after owned ready overlap; distribution continuous | n/a | UNRUN |
| R3 relay loss / shutdown | Relay loss is not shutdown; release only with proven overlap, else wait; interrupted reconciliation on shutdown | n/a | UNRUN |
| R4 before selection | Previous selection and revision; pending or reconcile; no retry | UNRUN | UNRUN |
| R5 after selection | Postcondition required; unknown not retried; no rollback | UNRUN | UNRUN |
| R6 unknown compatibility (per fact) | Refusal reason; nothing changed; no rollback offered | UNRUN | UNRUN |
| R7 failed recovery | Data, receipts, releases, hosts retained; no stale restore | UNRUN | UNRUN |
| Cleanup | Only owned fixtures stopped by their operator; nothing removed | UNRUN | UNRUN |

For each row also record the exact action through its seam, the interval,
the refusal or classification reason and any limitation. Never publish
host names, absolute paths, user, channel or session IDs, tokens or working
content; replace them with the aliases.

## Repository verification reference (not live acceptance)

The Go tests named in the traceability table run in the repository's `CI`
workflow; the desktop `node --test` files and the `internal/desktopstate`
tests also run in the `Desktop` workflow's Linux job.
`TestDesktopHostedFixture` and `runtime-main.mjs` run only in the `Desktop`
workflow on hosted macOS runners; do not run them on an operator host. This documentation change selects no runtime test. Check
relative links, `git diff --check`, `gofmt -l .` and `go vet ./...`; record
which hosted jobs a documentation-only diff skipped, and never count a skip
as runtime proof.
