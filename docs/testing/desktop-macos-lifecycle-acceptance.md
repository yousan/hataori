# macOS desktop lifecycle and data-preservation acceptance procedure

Preparation for [#1410](https://github.com/yousan/hataori/issues/1410), delivered
by [#2389](https://github.com/yousan/hataori/issues/2389). This document covers
the parent's last four acceptance clauses. No live check was performed; every
case starts **UNRUN**. Writing or reviewing this procedure does not accept the
parent, establish platform support, or authorize execution.

## Scope, source and authority

Source and test references were inspected on merged main
`ee528cd431748d0aec88b560513e8c06f9f4eec9`. Before a future run, recheck the
parent criteria, recorded maintainer decisions, source contracts and artifact
identity. Repository-relative links describe that baseline, not an unmerged
implementation or proof that a test has run on a later candidate.

The contract comes from [session-host lifetime](../design/overview.md#43-the-session-host-and-terminal-holders),
[preservation rules](../design/overview.md#46-cleanup-without-losing-work) and
[desktop design D–G](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl).
The later maintainer correction in [Local first use](../../desktop/LOCAL-FIRST.md)
and #1410 require **optional login startup, default off**, independent of
Start/Stop. Preserve that correction rather than treating the older design's
macOS login-startup recommendation as current authority.

This is a procedure, not a runbook granting access. Future execution requires
a separately authorized disposable instance on the maintainer's Mac and the
designated operator described in Local first use. No live launchd, app, login
session, sleep/device, settings, credentials, signing, deployment or release
operation is authorized here. Do not use production or an existing personal
instance. No cleanup, reset, deletion, forced quit, process-tree signal or
replacement of unknown files is authorized, even after a failed test.

GUI-session login/Keychain, menu-state presentation and notification permission/
preference/privacy proof remain the separate procedure owned by
[#2388](https://github.com/yousan/hataori/issues/2388). It is not a prerequisite
for writing this document. Using a named menu action below tests its lifecycle
effect; it does not discharge those GUI criteria. Implementation, execution,
independent/provider/authority reviews, repository merge checks, exact-main
validation and publication gates (including #1074) retain their existing owners.

## Existing proof references and limits

These references describe test coverage and source behavior. They are not fresh
PASS results, real-service evidence or a substitute for the merged-DMG cases.

| Reference | Existing behavior or proof boundary | Remaining platform gap |
| --- | --- | --- |
| [Desktop README](../../desktop/README.md), [main](../../desktop/src/main.mjs), [lifecycle](../../desktop/src/lifecycle.mjs), [opening](../../desktop/src/opening.mjs) | Local launcher is independent of login registration; explicit Start changes intent, Stop persists before closing transport; opening respects Stop; disable targets a verified registration | Actual GUI login/start/stop/disable effects and independent state observation |
| [Lifecycle tests](../../desktop/test/lifecycle.test.mjs) | Fake child/command checks: private input, consent/cancellation, exact service target, revalidation after consent, no-registration no-op and readiness identity refusal | No launchd, app installation, GUI login or device operation is exercised |
| [State tests](../../internal/desktopstate/state_test.go), [controller tests](../../internal/desktopstate/controller_test.go), [integration test](../../internal/desktopstate/integration_test.go) | Scratch files/fake children retain Stop across selection/reopen, serialize replacement after child join, respect Stop races and bound retries | Real launcher/service-manager behavior and detached-host survival |
| [Login tests](../../internal/desktopstate/login_test.go) | Explicit root-bound registration, unchanged plist on selection, foreign registration refusal, Stop retained; plist includes process-group abandonment policy | Actual login session/environment, default-off and exact opt-out effects |
| [Bundle tests](../../internal/desktopstate/bundle_test.go), [selection guard tests](../../internal/desktopstate/update_selection_guard_test.go) | Verify staged binaries/schema compatibility; retain prior versions and intent; refuse stale selection proof | Real app replacement with stopped/running instances and referenced binaries |
| [Quit implementation](../../desktop/src/quit.mjs), [quit tests](../../desktop/test/quit.test.mjs), [local task tests](../../cmd/hataori/desktop_tasks_test.go) | Save latest draft and join owned operations before Quit/reload; refusal retains window; persistent drafts and request identities tested through scratch records/wire | Latest unsaved edit at actual GUI close/Quit, sleep and interrupted reply boundaries |
| [Daemon lifetime tests](../../cmd/hataori/desktop_test.go), [hosted fixture](../../cmd/hataori/desktop_hosted_test.go), [runtime window fixture](../../desktop/test/runtime-main.mjs), [hosted entry](../../desktop/scripts/hosted-check.sh) | README describes hosted scratch/fake-agent held-turn replacement with resumed terminal offset, same host run and old binary retained | Hosted-only entry points must not run on an operator host; no interactive sleep/login/uninstall or real-agent proof |
| [Binary retention](../../desktop/src/binary-retention.mjs), [tests](../../desktop/test/binary-retention.test.mjs) | Pure advice retains current/candidate and exact host/hook references, including daemonless hosts; incomplete inventory retains observed releases | No production collector or deletion permission follows from this helper |
| #1410's Dec 1 `c62f8819` maintainer report | Drag install, first screen and a submitted request only | No completed-turn/lifecycle proof and no acceptance of a later build |

## Required fixture and observation seams

Execution must stop at a missing seam rather than inventing a command, launch
flag, root selector, service registration or filesystem repair. The current
app opens its recognized default root under Electron userData; it exposes no
general external-root picker. A disposable GUI user/profile and an approved
installation/observation plan must isolate that default from existing data.
Do not redirect it by editing app configuration or borrowing a personal root.

Before any case, the operator must establish all of the following privately:

- **A**, the selected app-owned disposable root with known canonical identity;
  **B**, a separate disposable instance/control; and **R**, an unrelated
  disposable registration/control. B/R stand in for unrelated user resources:
  do not manipulate actual unrelated registrations to construct the test.
- **P**, a manifest of disposable preservation sentinels: configuration and
  owner/login-setting records; data/task receipts and event positions; a
  workspace with staged, modified, untracked and ignored markers, an unpushed
  commit, a stash, a nested repository and a submodule marker. Record contents,
  Git refs and filesystem identities before/after using an approved observer.
  Existing-folder sentinels must remain at the selected folder identity.
- **D**, a draft with a unique harmless marker, including a latest edit whose
  save acknowledgement can be distinguished; **T**, one controlled held turn
  emitting numbered output/progress markers; and **U**, one uniquely identified
  input whose receipt can deliberately remain uncertain across a disconnect.
  Use disposable content only. A fake-agent harness can prove its controlled
  boundary but cannot be recorded as real-agent/provider acceptance.
- **H**, a detached session host with known run identity and owned lifetime;
  **V**, its exact referenced versioned daemon/helper/hook binaries. Include a
  daemonless detached-host observation for Stop/teardown. Record hashes and
  references without executing an old binary merely to discover its identity.
- A trusted independent observer of desired intent, selected version/revision,
  daemon and launcher readiness/lifetime, root/installation binding, service
  registration contents/enabled state, host run identities, request receipts,
  event cursor and terminal byte offsets. Record the observer's method and
  positive control. A PID, process name, menu toast, socket pathname or absent
  window alone proves none of these. Observe daemon shutdown separately from
  the Stop request. A launcher can remain alive with its daemon stopped.
- An approved way to observe input delivery/counts and distinguish receipt
  reconciliation from a new input/turn. UI output alone cannot prove no replay.
  Current private `desktop status`, `launcher-status`, `login-info` and helper
  inspection paths in [the command](../../cmd/hataori/desktop.go) and lifecycle
  source are implementation references, not a general read-only evidence CLI:
  state opening may initialize bookkeeping. Do not run them against arbitrary
  roots. A safe observer and controlled disconnect/uncertain-receipt seam still
  need to be specified and reviewed for a real-Mac run.

The baseline does not supply a complete disposable interactive lifecycle
harness, an external-root GUI selector, an independently collected complete
host/hook inventory, or a safe sleep/login/disconnect injector. Record missing
invocation/observation seams as UNRUN with the exact missing prerequisite and
return to #1410's implementation/execution owner. Do not infer new support,
patch product state or use hosted-only fixtures on the maintainer's Mac.

For login-cycle cases, record the exact A launcher/daemon/service lifetimes
immediately before logout and observe the GUI login **before manually opening
the app**. Quit leaves the local launcher alive; registration itself can
bootstrap/kickstart a service. Neither is proof of launch at a later login.
Opt-in requires independently observed login-initiated activation of the exact
registered A launcher, including the stopped variant where that launcher
must run without starting a daemon. Default-off/opt-out require evidence that
login did not activate A, distinguished from a pre-existing local lifetime.
If surviving processes or missing observation make that attribution unknown,
leave the case UNRUN; do not kill processes to arrange the precondition.

## Artifact binding and common assertions

Each case gets its own run record with **artifact ID M**: exact actual merged
main SHA, source/build provenance, macOS version, architecture, DMG filename
and SHA-256, app version, matching bundled daemon/helper versions and manifest/
binary hashes. Establish trusted provenance from that DMG to the installed
app's actual resources; a matching version string or a different DMG's checksum
is insufficient. For updates also bind **M-old** and **M-new** independently
to their merged source and verified installed/staged bytes. No candidate build,
mount/copy/launch, signature bypass or publication is authorized by filling
this record. Missing identity keeps the case UNRUN.

Every row below inherits these fixture and M requirements. Record its actual
before snapshot, action and bounded observation interval, after snapshot,
expected/actual comparison, PASS/FAIL/UNRUN and sanitized evidence location.
Choose and record a timeout before execution; a timeout or absent observation
cannot be counted as success. Evidence spans the entire transition, not just
matching endpoints. Distinguish allowed event/progress advancement from loss
or duplication; compare stable P files/refs/hashes exactly, not a running
database file byte-for-byte. Record durable logical records with the approved
observer without editing or copying a live database unsafely.

For **every case**, B/R identities, files, settings and observed lifetimes must
be unchanged by A's action; P remains intact; detached H and referenced V are
retained unless a separately stated login-session boundary interrupts the
host. No unknown ownership permits action or cleanup. Stop immediately if
process/data/root/registration ownership is unknown, a binding changes, a
sentinel cannot be read, or evidence is ambiguous. Retain everything and
record the point of uncertainty. Confirmed damage is FAIL; missing proof is
UNRUN, never PASS. Even a complete unreferenced-binary inventory does not
authorize removal. This procedure never invokes workspace reclamation.

## Case table

Each row is an independent evidence obligation. Split listed variants into
separate records; all initially have result/evidence **UNRUN**. Actions are
descriptions for a future authorized operator, not executable instructions.

| Case / fixtures (all also use A/B/R/P/M) | Observable before | Future transition | Expected after and continuous observation | Result / evidence |
| --- | --- | --- | --- | --- |
| L1 explicit Stop then Start; H/V/T | A intent running, one ready daemon, known H run; T held | Choose Stop daemon; wait for independently confirmed daemon end; then explicitly choose Start daemon | Stop durably precedes daemon end, only owned daemon ends, H continues with V retained; no restart before Start. Start persists running, establishes exactly one bound ready daemon and reconciles T once | UNRUN |
| L2 Stop across app Quit/reopen; D/H/V | Confirm A stopped and daemon absent; D saved, known H | Quit window, reopen same app without Start | Same identity, stopped intent and absent daemon throughout; independent observer confirms D's durable record and H/V retained. Stopped/recovery UI remains reachable, without clearing Stop. Draft UI restoration is observed separately after a subsequent explicit Start | UNRUN |
| L3 Stop across GUI logout/login; H/V and opted-in registration | Confirm stopped, exact registered service and its settings; P and host records known | Separately authorized logout/login of disposable GUI user; reopen app, no Start | Stop survives session restart; registration/launcher cannot restart daemon. Preserve data, work and V. Observe H across boundary; if OS session termination interrupts it, record interruption and reconcile without replay, never claim survival | UNRUN |
| L4 Stop across update; D/H/V; M-old/M-new | Old selection stopped, daemon absent, old H references known | Authorized manual app replacement and explicit installed-version selection; reopen, no Start | New verified selection, same identity/Stop, daemon absent throughout; D/P retained, H and old referenced V remain. Only later explicit Start may run new daemon | UNRUN |
| L5 login startup default off; fresh A, D | No A registration/enabled service before first launch; R/B baseline; trace any local launcher/daemon lifetime before logout | First launch/use, Quit/reopen and separately authorized GUI login cycle without opt-in; observe login before manual reopen | No A login registration or login-initiated launcher/daemon. Distinguish any surviving local lifetime; ordinary explicit app opening may run local launcher according to intent and is not login startup. Draft records and user settings persist | UNRUN |
| L6 login opt-in; running and stopped variants; H/V | A registration absent; record intent in each variant and exact root binding; trace registration-time and pre-logout launcher/daemon lifetimes | Explicit Register login launcher consent, then authorized GUI login cycle; observe exact service/launcher activation before manual app reopen | Only A's root-derived GUI-user registration appears; login independently activates its bound launcher, distinct from registration-time activation or a surviving local launcher. Running variant starts only selected A daemon; stopped variant proves active launcher with daemon absent. Registration never clears Stop or alters B/R/environment/settings | UNRUN |
| L7 login opt-out; H/V | A has verified stored registration, running intent, known daemon/H | Confirm Disable login launcher; separately authorized login cycle and reopen, no Start | Stop committed before exact service disable/bootout; daemon ends, no login restart. All P/H/V retained; stored files may remain. App removal is not implied | UNRUN |
| L8 no registration / cancellation / changed registration; D/H/V | Separate variants: absent registration; valid registration; disposable registration changed after consent boundary | Choose disable with none; cancel register/disable; or exercise approved revalidation seam | None reports no registration and changes nothing; cancellation changes nothing; changed/unproven registration refuses without disabling another service or clearing Stop. Retain all files, intent and work; do not repair collision | UNRUN |
| L9 sleep/wake; D/T/H/V/U | Latest D known, T progress/cursor/byte offsets and receipt/input counts recorded, held H run | Authorized device sleep/wake with app open; no resend | D/choice restored, same run where survival is proven, progress resumes from durable offsets with no missing/duplicate events/turns or terminal-input replay. Unknown receipt stays uncertain/reconciled, never automatically resent | UNRUN |
| L10 transport disconnect/reconnect; D/T/H/V/U | Daemon/H demonstrably live; record last acknowledged cursors/offsets and U receipt boundary | Controlled private transport loss and reconnect only; no Start or resend | Disconnect is visible; H/daemon survival measured independently; reconnect binds same instance, resumes output/progress without gaps/duplication, preserves D and reconciles U without replay. Relay loss alone never proves H died | UNRUN |
| L11 window close/show; D/T/H/V | Latest D, running daemon/launcher and H identities observed | Close window, then Show hataori/activate app | Close hides window while owned daemon/host continue; show restores latest draft/choice and current progress. No duplicate task/turn, no input replay, no new daemon | UNRUN |
| L12 app Quit/reopen while running; D/T/H/V | Latest unsaved D edit identified, earlier save distinguishable; T held | Quit window (keep daemon running), then reopen | Latest draft flush and owned helper join precede Quit; daemon/host stay alive; reopen restores latest D and reconciles progress once. Failed/timed-out flush retains window/draft and reports refusal rather than losing edit | UNRUN |
| L13 daemon teardown/replacement; D/T/H/V; M-old/M-new if updating | Running A, held T, durable offsets/receipts and old binary references known | Approved owned lifetime teardown or compatible manual update; reopen/reconnect as applicable | Only owned daemon lifetime ends, successor waits for join; same live H continues with exact old V retained. Same logical data/work and draft; offsets/progress/receipts reconciled without new input or duplicate turn. Stop racing selection wins | UNRUN |
| L14 supported uninstall; D/H/V | Exact registered A fixture and app provenance, P/D saved; H including daemonless reference identified | Separately authorized Disable login launcher; independently confirm exact service disabled/booted out, daemon ended, latest D saved, owned helpers joined and app fully exited; freshly recheck H/V and all references before authorized manual removal of only proven app bundle | Exact registration disabled and app removed; all instance data/config/logins/settings, workspaces, detached H and referenced V remain outside removed bundle and usable. Quit/flush refusal, unknown exit, or any reference into app bundle stops removal. No implicit root/bin/userData cleanup | UNRUN |

L3 does not weaken the parent's detached-host requirement: an interrupted H
is not a PASS for host preservation. Record host survival and durable-data
preservation separately; keep the affected parent criterion unverified or
failing until its owner resolves it. L9/L10 must include both a save-in-flight
draft and an input/receipt ambiguity boundary when approved seams exist;
ordinary idle reconnect alone does not establish these results. L13 is a
focused lifetime/preservation check, not the full updater/recovery acceptance
owned by [#2387](https://github.com/yousan/hataori/issues/2387). No automatic
updater, rollback, process kill or cleanup command is invented here.

The supported removal boundary at this baseline is the README's explicit
disable action plus manual app removal, with all instance files retained.
An absent registration is a no-op, not permission to delete a plist or root.
L14 uses a registered fixture: neither a no-registration notice nor a
successful disable request proves the app has exited. Quit can refuse while
flushing a draft or joining owned helpers. Do not remove the bundle until the
stated exit, durability and fresh reference checks are independently proven;
record a failed transition as FAIL or missing observation as UNRUN and retain
the bundle. There is no forced-quit fallback.
There is no supported destructive data-uninstall step in this procedure.

## Blank evidence record and parent traceability

Copy this record for each case and variant. Until separately authorized and
actually observed, leave result and evidence as UNRUN.

| Field | Initial value |
| --- | --- |
| Case / variant / parent clause | UNRUN |
| Operator authorization and disposable environment reference (private) | UNRUN |
| M (and M-old/M-new), merged SHA, architecture, macOS, DMG checksum | UNRUN |
| Trusted build-to-DMG-to-installed-resources provenance; matching app/daemon/helper identities | UNRUN |
| A/B/R/P/D/T/U/H/V aliases, observation methods and positive controls | UNRUN |
| Before snapshot / timestamps / offsets / receipts / preservation manifest | UNRUN |
| Exact approved action, observation interval and timeout | UNRUN |
| Expected result (case row plus common assertions) | UNRUN |
| After snapshot; continuous lifetime, input/event counts and preservation comparison | UNRUN |
| Actual result / PASS, FAIL or UNRUN / missing seam or failure | UNRUN |
| Sanitized evidence location and limitations; retained fixture inventory | UNRUN |

| #1410 clause | Required records | Current result |
| --- | --- | --- |
| Explicit Start/Stop; Stop across app/login restart and update, detached-host isolation | L1–L4, L6 stopped variant, L13 and common B/R checks | UNRUN |
| Optional login startup default off, correct root, existing settings/registrations preserved | L5–L8 and common B/R checks | UNRUN |
| Sleep/wake/reconnect retain drafts/offsets/progress without uncertain-input replay or duplicate turns | L9–L10, including ambiguity variants | UNRUN |
| Close/reopen, daemon teardown and supported uninstall preserve data/workspaces/detached work/referenced binaries | L11–L14 and common P/H/V checks | UNRUN |

Publish only sanitized relative evidence references, fixture aliases and
public build identities. Keep raw roots, hostnames, user/channel/session IDs,
tokens, credentials, terminal contents and private work out of issues/PRs.
Missing real-agent or real-Mac evidence stays explicitly UNRUN; fake results,
historical reports, another architecture and skipped CI jobs cannot fill it.

## Verification of this documentation change

Check relative links/headings, table structure and acceptance coverage, plus
`git diff --check`, empty `gofmt -l .` and `GOMAXPROCS=4 go vet ./...`.
No runtime package is changed, so this document adds no local Go/Node/tmux or
device test invocation. CI owns the remaining checks; record documentation
filter skips accurately rather than claiming Linux/macOS runtime execution.
Landing remains with the landing thread under the repository merge gate;
this worker does not merge or change parent acceptance status.
