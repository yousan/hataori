# Managed agent update rollout and recovery acceptance

This is the documentation preparation for
[#2390](https://github.com/yousan/hataori/issues/2390), part of
[#1470](https://github.com/yousan/hataori/issues/1470) under the tracking issue
[#1463](https://github.com/yousan/hataori/issues/1463). It maps the parent's
acceptance to the checks that have merged and to the observations that the
future integration must still provide. It is not evidence: every row below is
**UNRUN**. Writing or merging this file performs no installation, update,
promotion, launch, certification, signing, release or deployment, and it does
not satisfy, waive or reorder any gate of #1467, #1468, #1469 or #1470.

## Merged source baseline

Every statement about current behavior was checked against merged main
**`ee528cd431748d0aec88b560513e8c06f9f4eec9`**. Relative links refer to this
checkout. Recheck each link, test name and quoted behavior at the tested commit
before execution; a changed contract makes the affected rows UNRUN until this
document is revised.

| Contract | Source at the baseline | State |
| --- | --- | --- |
| Operator policy keys, defaults, cadence bounds and the startup refusal of `managed` | [Agent update policy](../configuration.md#agent-update-policy), [policy parser](../../internal/instance/agent_updates.go), [startup refusal](../../internal/instance/config.go), [`Policy.Automatic`](../../internal/agentupdate/policy.go) | Merged (#1465) |
| Policy semantics and later-child requirements | [Managed update design](../design/agent-updates.md) | Merged design; later sections are requirements |
| Admission, generations, cancellation, retries, cleanup, status, selection, `Close` | [Coordinator boundary](../../internal/agentupdate/COORDINATOR.md), [coordinator](../../internal/agentupdate/coordinator.go), [interfaces](../../internal/agentupdate/coordinator_interfaces.go) | Merged (#1466); not connected to the daemon |
| Trusted store, immutable slots, receipt validation, race-free launch object | [Immutable slots and confined selection](../design/agent-updates.md#immutable-slots-and-confined-selection-1467) | Pending: #1467 |
| Codex and Claude Code release discovery and staging | [Integration and proof](../design/agent-updates.md#integration-and-proof-14681470) | Pending: #1468, #1469 |
| Daemon wiring, scheduler, launch selection, session lifetime, operator status | Same section; parent #1470 | Pending: #1470 |
| Reviews and landing | [The merge gate](../testing.md#the-merge-gate) | Unchanged |

What exists today is configuration parsing and a coordinator that nothing in
the daemon constructs. There is no trusted store, installer, scheduler,
managed launch, status surface or rollback operation. A configuration that
selects `installation: "managed"` for any adapter refuses at startup, whatever
`agent_updates.enabled` and `auto_update` say, and never falls back to the
external command.

## Merged regression checks

These offline checks show the merged behavior that the rows rely on. They use
fakes and the `testing/synctest` clock; no artifact is downloaded or run.
Running them is background evidence only. Record their results, tested SHA and
platform in a separate background record, never in the live cells below.

```sh
GOMAXPROCS=4 go test ./internal/agentupdate/ -run 'TestAutomatic|TestCoordinator'
GOMAXPROCS=4 go test ./internal/instance/ -run 'TestAgentUpdate'
```

| Check | Test | What it shows | What it does not show |
| --- | --- | --- | --- |
| P1 Every operator gate is required | `TestAutomaticRequiresEveryOperatorGate`, `TestAutomaticRejectsInvalidCadence` | Automatic work needs global enable, explicit `managed` and adapter enable; zero and invalid values fail closed | Any scheduler acting on it |
| P2 External, custom and pinned commands stay external | `TestAgentUpdateExternalCommandsRemainUnchanged`, `TestAgentUpdateCommonSettingsAreRemovedBeforeFactory`, `TestAgentUpdateRefusesReorderingExternalSettings`, `TestAgentUpdateRefusesCollapsingExternalSettings` | Defaults keep `external`; the policy keys never change which command the adapter reads | Behavior of vendor self-updaters |
| P3 Managed opt-in refuses today | `TestAgentUpdateManagedRefusesBeforeExternalFallback`, `TestAgentUpdateManagedCommandConflict` | `managed` refuses at startup under every switch combination and cannot be combined with `command` | Any managed launch |
| P4 Policy errors stay private | `TestAgentUpdateConfigRefusals` | Errors name the key without the value | Runtime status |
| P5 Disable and re-enable invalidate every phase | `TestCoordinatorDisableInvalidatesEveryPhaseAndReenable` | Global and per-adapter disable cancel queued and in-flight work, clear candidate and retry status, refuse new work, leave other adapters alone; an old generation cannot publish after re-enable | Daemon restart with a new configuration |
| P6 Off-switch and promotion serialize | `TestCoordinatorSerializesLaunchPromotionAndOffSwitch`, `TestCoordinatorSerializesPromotionAndAdapterOffSwitch` | A setter returns only after an already-started publication; acquisition waits for publication | A real cross-process lock |
| P7 Failed updates keep the previous selection | `TestCoordinatorFailureKeepsBothSelectionsAndHidesErrors` | Discovery, staging, install, validation and promotion failures keep selections usable and keep provider text out of status | Real installer failures |
| P8 Bounded retries, deadlines and cleanup | `TestCoordinatorFakeClockCappedRetries`, `TestCoordinatorFakeClockTimeoutIncludesBackoff`, `TestCoordinatorFakeClockCancelsInFlightAndBoundsCleanup`, `TestCoordinatorUpdateDeadlineIndependentOfOtherAdapterSelection`, `TestCoordinatorSelectionWaitHonorsDeadline` | Capped attempts and backoff inside one deadline; cleanup failure quarantines the adapter | Disk quota across crashes |
| P9 External and invalid bounds refuse | `TestCoordinatorRefusesExternalAndInvalidBounds` | An external or disabled adapter is never discovered; unbounded options refuse | — |
| P10 Selections and session leases are independent | `TestCoordinatorIndependentSelectionsAndSessionContinuity` | Ordinary promotion changes `Current` only; an existing lease keeps its object; a missing confined selection refuses without blocking ordinary use | Real launch or receipt integrity |
| P11 Shutdown cancels then joins | `TestCoordinatorCloseCancelsAndJoinsPrivateStage`, `TestCoordinatorCloseCancelsBeforeHonoringCallerContext`, `TestCoordinatorCloseWithDoneContextAndNoWorkIsFullJoin` | Work is canceled before any wait; an incomplete join is reported, not hidden | Replacement-daemon ordering |

The coordinator documentation itself states that these fake-store tests prove
coordinator reference retention, not real launch or receipt integrity.

## Acceptance mapping

Each row names the merged checks it relies on and the observation that the
integration must add. A row passes only when its future observation is made on
the integrated build; a merged check alone never passes a row. "Missing seam"
names what does not exist yet, so the row cannot be executed until its owner
delivers it. This document does not invent commands, keys or flags for those
seams.

### Policy and lifecycle

| ID | Requirement | Merged checks | Future integration observation | Missing seam (owner) |
| --- | --- | --- | --- | --- |
| A1 | Explicit managed opt-in creates a managed installation | P1, P3 | With every switch on and `installation: "managed"`, the daemon starts, a supported installer stages into a store-issued stage, the store validates it, and the first new session launches the selected immutable object | Store (#1467), installers (#1468/#1469), daemon wiring and removal of the startup refusal (#1470) |
| A2 | External, custom and pinned commands are preserved | P2, P9 | With the defaults and with an explicit `command`, the integrated daemon never discovers, stages or launches a managed artifact for that adapter, and the command's bytes and path are unchanged | Daemon wiring (#1470) |
| A3 | Global disable reaches queued and in-flight work | P5, P6, P11 | After restart with `agent_updates.enabled: false`, no adapter starts work; work in flight at shutdown was canceled and joined before the replacement daemon starts; the existing selection and running sessions are unchanged | Scheduler, restart recovery, status (#1470) |
| A4 | Per-adapter disable reaches queued and in-flight work | P5, P6 | After restart with that adapter's `auto_update: false`, only that adapter stops; others keep their cadence | Same as A3 |
| A5 | Queued and in-flight cancellation | P5, P8, P11 | An update interrupted at discovery, install, validation and while waiting for publication leaves only private staging, which is discarded; nothing is selected after disable | Real installer cancellation (#1468/#1469), store discard and quota (#1467) |
| A6 | A failed update keeps the previous version | P7 | A real discovery, download, digest, archive or validation failure leaves `Current`, `Confined`, `LastVerified` and `LastWorking` unchanged, and new sessions still launch the previous object | Installers (#1468/#1469), store (#1467), status (#1470) |
| A7 | Status shows cadence and retry without secrets | P4, P7, P8 | The operator-visible status shows the cadence, attempt, retry time and a typed reason, and contains no URL, token, path or provider output | Status surface (#1470) |
| A8 | No requester or agent authority over policy | P1 | No chat, agent, plugin, dashboard or protocol operation changes the policy or certifies an artifact | Daemon wiring (#1470) |
| A9 | No remote-worker installation | — | Reconnecting a remote worker installs nothing; a worker updates only under its own local operator policy and managed store | Worker-local authority (#1470) |

### Selection, receipts and sessions

| ID | Requirement | Merged checks | Future integration observation | Missing seam (owner) |
| --- | --- | --- | --- | --- |
| B1 | Ordinary selection advances independently | P10 | An ordinary launch uses a source-verified new `Current` while the confined selection stays on its last certified object | Store and launch (#1467, #1470) |
| B2 | Confined selection uses only a certified object | P10 | A confined launch uses the last certified object, or refuses when there is none; it never falls back to the ordinary or external command | Receipt validation and confined launch (#1467) |
| B3 | Uncertified candidate refused before probes | — | A candidate without a receipt is never executed for a confined launch, including `--version` and other probes | Receipt validation (#1467) |
| B4 | Forged receipt refused before probes | — | A receipt with an invalid signature, from an untrusted authority, expired or revoked, is refused before any candidate code runs | Trust anchor custody and receipt validation (#1467) |
| B5 | Mismatched receipt refused before probes | — | A valid receipt bound to other contents, version, OS/architecture or confinement contract is refused before any candidate code runs | Receipt validation (#1467) |
| B6 | Concurrent launch and update | P6, P10 | A launch racing a promotion gets either the old or the new object whole, and executes the object it validated, without a replacement window between hashing and execution | Cross-process lock and launch object (#1467, #1470) |
| B7 | Existing session lifetime | P10 | A running session keeps its executable and confinement contract across a promotion and a policy change; no active turn restarts | Session host lease use (#1470) |
| B8 | Reconnect and resume lifetime | P10 | A reconnect keeps the session's object; a resume uses the object the explicit resume compatibility rule chooses, never a silent re-resolution | Resume compatibility decision and lease storage (#1470) |
| B9 | Failed start keeps the last working selection | — | A new object that fails to start does not erase `LastWorking`, and the operator can see which object is last working | `LastWorking` maintenance (#1470) |

## Operator guidance

### Today: activation is refused

The current binary parses the policy but cannot install, update or launch a
managed agent CLI. Selecting `installation: "managed"` makes the daemon refuse
to start. Keep every adapter `external`, which is the default, and keep
updating external installations as before. The `agent_updates` and
`auto_update` switches do not disable a vendor's own self-updater for an
external installation. There is no supported way to enable managed updates in
this binary, and this document gives none.

### Future rollout

Rollout becomes possible only after #1467, #1468, #1469 and #1470 have merged
with their own reviews and CI, the startup refusal has been removed by #1470,
and the rows above have been executed. Until then, any description of a managed
rollout is a requirement, not an instruction. When it is available, adoption is
per adapter and explicit; enabling updates globally never adopts an external
installation.

### Fallback and rollback limits

- Disabling updates, globally or for one adapter, stops future work only. It
  does not roll back a promotion that already committed and does not stop
  running turns.
- Changing the configuration takes effect at daemon restart, not when the file
  is saved.
- The merged code has no rollback operation and no artifact deletion. A future
  explicit ordinary rollback must go through the trusted store's separately
  reviewed operator selection path to a retained immutable object, with
  updates disabled, preserving confined and verified selections and running
  sessions' leases.
- There is no automatic pruning. Old objects stay retained while sessions,
  resumes or rollback references need them.
- Returning an adapter from `managed` to `external` is a configuration change
  that takes effect for new sessions at restart. Whether existing managed
  sessions continue on their object, and what happens to managed storage, is
  for #1470 to define; this document does not claim either.
- Remote workers are never updated by a reconnect. Each worker needs its own
  local operator authority and managed store.

## Gates this document preserves

- #1467 owns the trusted store, receipt validation, platform execution boundary
  and its authority review. #1468 and #1469 own their installers, captured
  release responses and supported-platform matrices. #1444 and #1459 keep
  version certification. #1470 owns integration, the end-to-end fake adapter
  tests and platform evidence.
- Real-agent verification stays explicit: no row passes from fake tests, CLI
  version output or an installer's own report.
- Each implementation child still requires independent other-vendor final-head
  review, a separate authority-focused review, full applicable final-head CI and
  actual merge-main CI. A required Claude review waits for that reviewer.
- The owner hands off acceptance; this document does not. No live account,
  platform access, credential, signing, paid resource, release publication or
  deployment is authorized by it.

## Evidence record

Copy this blank record for an execution. Keep private originals private and
publish only reviewed, sanitized excerpts. Do not record tokens, login
material, host paths, user or channel IDs, or provider output.

| Execution fact | Value (blank until execution) |
| --- | --- |
| Tested commit / document revision / source-audit commit / date | |
| Merged children and their merge commits (#1467, #1468, #1469, #1470) | |
| Platform / architecture / adapter / managed store identity | |
| Configuration fixture alias / switches set / restart times | |
| Artifact identities (current, candidate, confined, last verified, last working) | |
| Receipt fixtures (valid, forged, mismatched) and their authority | |
| Session, turn and lease aliases / event positions | |
| Reviewers / authority review / remaining holds | |

| ID | Expected result | Actual result | Result | Sanitized evidence locations |
| --- | --- | --- | --- | --- |
| A1 | Managed opt-in installs and launches the selected immutable object | | UNRUN | |
| A2 | External, custom and pinned commands untouched | | UNRUN | |
| A3 | Global disable stops all work; in-flight work canceled and joined | | UNRUN | |
| A4 | Per-adapter disable stops only that adapter | | UNRUN | |
| A5 | Canceled work leaves no selection; staging discarded | | UNRUN | |
| A6 | Failed update keeps every selection and launches the previous object | | UNRUN | |
| A7 | Status shows cadence, retry and typed reason without secrets | | UNRUN | |
| A8 | No requester, agent or dashboard policy or certification setter | | UNRUN | |
| A9 | Remote-worker reconnect installs nothing | | UNRUN | |
| B1 | Ordinary selection advances; confined unchanged | | UNRUN | |
| B2 | Confined launch uses certified object or refuses; no fallback | | UNRUN | |
| B3 | Uncertified candidate never executed for confined launch | | UNRUN | |
| B4 | Forged receipt refused before any candidate code runs | | UNRUN | |
| B5 | Mismatched receipt refused before any candidate code runs | | UNRUN | |
| B6 | Concurrent launch gets one whole validated object | | UNRUN | |
| B7 | Running session keeps its object; no turn restarts | | UNRUN | |
| B8 | Reconnect keeps object; resume follows the explicit rule | | UNRUN | |
| B9 | Failed start keeps `LastWorking` | | UNRUN | |

A row passes only with every expected observation on the integrated build at
the recorded commit. A missing seam leaves the row UNRUN with its owner named;
it is never inferred as PASS.
