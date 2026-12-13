# Acceptance procedure: macOS GUI login, menu and notifications

Preparation for [#2388](https://github.com/yousan/hataori/issues/2388), covering
only the first three acceptance clauses of
[#1410](https://github.com/yousan/hataori/issues/1410). This procedure and its
empty record are not real-Mac evidence. Writing or merging them changes no
runtime, login, Keychain, setting or permission and closes no parent gate.

Execution requires a separately authorized disposable GUI environment and a
DMG built from actual merged desktop source. This document grants no account,
credential, device, permission, signing, paid-resource, tag, Release,
publication or deployment operation. Do not use production state or copy a
person's credentials. If the authorized fixture or an observation seam is
missing, record UNRUN and the exact prerequisite; do not improvise commands.

Persistent Stop, launch-at-login opt-in/out, restarts, updates as lifecycle
transitions, sleep/wake, reconnect, teardown, uninstall and data recovery
belong to the separate [#2389](https://github.com/yousan/hataori/issues/2389)
procedure. The menu checks here cover immediate state, routing and confinement
only; they cannot substitute for those lifecycle proofs.

## Source baseline and limits

Inspected merged `main`: `ee528cd431748d0aec88b560513e8c06f9f4eec9`.
Before a run, reconcile these source facts with the actual merged DMG commit.

| Contract | Source and current limit |
| --- | --- |
| GUI boundary, explicit environment, platform evidence | [Overview §7.4 C, E and I](../design/overview.md#74-desktop-apps-macos-then-windows-through-wsl); [desktop README](../../desktop/README.md). GUI Keychain/login and interactive menu/notification behavior remain unverified. |
| Agent login stays with the installed CLI | [Overview §4.7](../design/overview.md#47-login-alert-and-relay), [agent discovery](../../cmd/hataori/desktop_setup.go). Discovery checks executable presence, not login/Keychain usability. No new Electron login or credential store is specified. |
| App binding, menu and fixed notifications | [main.mjs](../../desktop/src/main.mjs). `open()` uses the app user-data `instances/default` root; there is no general root-picker or external-instance attachment entry here. `managed` becomes true after prepare. Single-instance coordination only shows the window; argv does not select another root. |
| GUI environment and action sequencing | [lifecycle.mjs](../../desktop/src/lifecycle.mjs), [lifecycle tests](../../desktop/test/lifecycle.test.mjs). Children receive only the allowlisted environment; a shell's PATH is not proof of Finder/GUI availability. Tests use injected children/service calls and do not prove real GUI login or launchd behavior. |
| Actual instance observations | [desktop commands](../../cmd/hataori/desktop.go), [selection and launcher lease](../../internal/desktopstate/state.go), [helper](../../cmd/hataori-desktop-transport/main.go). `desktop status` reports desired intent/version/binary; `launcher-status` probes the launcher lease, not daemon readiness. Helper `--inspect` checks a live native binding. |
| Bundle identity | [packaging](../../desktop/scripts/package.mjs), [manifest verification](../../desktop/src/manifest.mjs), [daemon metadata](../../cmd/hataori/desktop_metadata.go). The helper has no standalone version command; use its manifest checksum and matching live binding, not an invented flag. |
| Renderer permissions | [window.mjs](../../desktop/src/window.mjs), [policy.mjs](../../desktop/src/policy.mjs). Renderer permissions are denied. Native main-process notifications are a separate path; renderer refusal is not proof of macOS notification consent. |

The menu currently lists Show hataori, Start daemon, Stop daemon, Register
login launcher…, Use installed app’s daemon version…, Disable login
launcher…, and Quit window (keep daemon running). Start/Stop and the other
managed actions use `managed && !busy`; Show uses window existence. They do
not display a running/stopped status or disable Start because a daemon is
already running. Observe that limitation rather than infer actual state
from enabled labels. There is no supported entry to force `managed = false`;
do not patch the candidate to fabricate an external-instance case.

`notify()` checks `Notification.isSupported()` and shows title `hataori` with
one of three fixed bodies: `Daemon started.`, `Daemon stop requested. Session
hosts are retained.`, or `Installed daemon version selected. Persistent
Start/Stop was retained.` There is no app notification preference control or
preference check in this function, nor a completion/failure event notifier.
The third body needs a version-selection lifecycle action; its live proof
waits for that action's separate authorization/procedure. These source facts
do not establish permission, display, suppression or private-content behavior.

## Authorized disposable setup and observation

The future operator records authorization for each capability used below.
Use a dedicated disposable macOS GUI user/profile with fresh app user data;
the default-root behavior makes the ordinary user's existing app unsafe as
a fixture. Launch the packaged app through Finder/Launchpad in that GUI
session, not from a credential-bearing shell. A remote shell's success is
not GUI-session evidence. Repeat with a separate record per architecture
actually exercised; one Mac does not prove the other architecture. Parent
#1410 requires the maintainer's Mac: another authorized Mac can supply
supplementary observations but cannot complete that parent acceptance.

| Alias | Operator-supplied fixture and boundary |
| --- | --- |
| `APP`, `DMG`, `SOURCE` | Private merged-source candidate, its original DMG with provider-recorded SHA-256, and disposable source checkout. `APP` must be the verified copy taken from that exact DMG, never a separately built same-version app. No candidate tag, signing or public upload is authorized here. |
| `A` / `ROOT_A` | The app-owned default root in the disposable GUI profile, already initialized by the supported app flow, with no real work. Verify canonical root and installation identity before every action. |
| `B` / `ROOT_B` | A second, independently authorized disposable control instance with distinct canonical root, identity and harmless state/heartbeat markers. It is not selected by the app. Its owner supplies before/after observations; do not attach the app or copy its credentials. |
| `LOGIN-AVAILABLE` | Separately provisioned installed CLI and authorized test login in the disposable GUI account. No credentials copied from another account. Operator confirms its credential/configuration selection privately. |
| `LOGIN-UNAVAILABLE` | A separate fresh disposable GUI account/profile without a login, or an independently provisioned inaccessible test credential fixture. Never log out, revoke, lock or change the person's existing login/Keychain to manufacture failure. A locked-Keychain variant needs its own explicit disposable-fixture authorization. |
| `NOTICE-ALLOW`, `NOTICE-DENY` | Disposable macOS notification authorization states for this app, with the exact OS app entry, banner/Notification Center settings, previews and Focus state recorded. Changing them requires separate operator authorization; never reset shared notification databases or global preferences. |
| `EVIDENCE` | Private observation storage outside the repository. Publish only sanitized extracts with fixture aliases; retain no tokens, codes, login links, account IDs, private paths, prompts or credential/environment dumps. |

For all login cases, require an already provisioned local-only fixture:
effective `login_relay: false`, no chat drivers/scopes or connected external
chat frontend, and no live integration association. Verify those conditions
privately before submitting any task and after the case; if they cannot be
established, leave the case UNRUN. The fresh local desktop configuration
has these defaults ([desktop_defaults.go](../../cmd/hataori/desktop_defaults.go)),
but an existing configuration is preserved and must not be assumed safe.
A login failure can otherwise start the installed CLI's login command
automatically through the [relay](../../internal/relay/relay.go). Do not
change existing configuration, connect Discord, or rely on a post-failure
check to prevent an unauthorized login command or external message.

Before and after each case, compare only the approved fixture inventory:
A/B selection and process identities, independently observed liveness,
configuration and harmless file markers, test-login availability, and any
authorized fixture registration/preferences. Preserve unrelated logins,
credentials, instances and registrations. Do not enumerate unrelated
Keychain items to prove preservation. Operator custody and scoped canary
observations must be sufficient; if they cannot establish preservation,
leave the preservation result UNRUN. Stop on any unexpected scope change.

Before executing any bundled binary, compare the DMG's hash to its trusted
candidate-delivery checksum, inspect that exact image in the authorized
disposable environment, and copy its `hataori.app` to the approved private
test installation location as `APP`. Retain a private provenance record
linking the DMG digest, mounted image and installed copy; verify the complete
bundle file inventory, file hashes and symlink targets against the image,
including the Electron executable, app archive and resources. Do not
overwrite an existing installation. Launch this exact verified `APP` through
Finder, recording the running app's resolved bundle/executable identity;
another installed copy or an already running app cannot supply its evidence.
If this chain cannot be observed or any comparison differs, block live cases.

The following are future observation commands, after the operator supplies
private absolute paths for the verified bundle and already initialized roots:

```sh
shasum -a 256 "$DMG"
git -C "$SOURCE" rev-parse HEAD
uname -m
sw_vers
"$APP/Contents/MacOS/hataori" --desktop-build-version
"$APP/Contents/Resources/hataori" desktop metadata
shasum -a 256 "$APP/Contents/Resources/hataori" \
  "$APP/Contents/Resources/hataori-desktop-transport"
"$APP/Contents/Resources/hataori" desktop status --root "$ROOT_A"
"$APP/Contents/Resources/hataori" desktop launcher-status --root "$ROOT_A"
"$APP/Contents/Resources/hataori-desktop-transport" --inspect --root "$ROOT_A"
```

Compare `Contents/Resources/desktop-manifest.json` with these results:
exact merged commit, `darwin`, architecture (`arm64` corresponds to manifest
`arm64`; `x86_64` to `x64`), app/daemon version, and both executable hashes.
Record schema, control protocol and host capability too. Require clean
candidate provenance and matching source/build identities; mismatch blocks
all live cases. The helper's live `Version` must match `hataori <version>`;
its canonical `Root` and `Instance` must be A's. A matching semver alone does
not identify the build; retain the manifest commit and hashes.

`desktop status` and `launcher-status` open desktop state and are not a
general read-only probe of an arbitrary directory: state initialization or
SQLite recovery may write. Use only authorized, initialized fixture roots.
Observe B with its own matching binary and operator-provided equivalent
checks. Do not create or repair state to make a probe pass. `--inspect`
failure is not by itself proof of a stopped daemon: correlate it with A's
known launcher/daemon lifetime and fixture liveness observations. Keep raw
binding/status outputs private because they include paths and identities.

For login cases the operator must supply a bounded harmless real-CLI task
through A's supported GUI flow, existing CLI availability/status observation
in the same GUI context, and start/end/failure receipts bound to that
instance, CLI and credential selection. No universal login-test command or
GUI credential-profile selector is supplied here. The allowlisted GUI
environment does not forward arbitrary config-directory variables. If the
installed CLI cannot be isolated without modifying shared credentials or
injecting a new launch path, stop that case as UNRUN. Provider usage and
Keychain prompts require separate authorization; do not perform a new login
or relay exchange under this document.

## Expected results and required evidence

Execute each row only after its fixture and observations are available.
Capture the GUI indication and independent A/B observations on one timestamped
timeline. Expected results below are acceptance targets, not claims that
the inspected implementation already meets them.

| Case | Setup and bounded action | Expected result | Evidence needed beyond the UI |
| --- | --- | --- | --- |
| L1: GUI login available | A + LOGIN-AVAILABLE; open via Finder and submit one authorized harmless task. | The intended installed CLI can use its test login from the GUI-launched daemon and complete the task. No app sign-in, credential copying or unrelated login change. | App/daemon/CLI launch context and version, credential-selection alias, scoped pre/post availability observation, A-bound task start and successful completion. A visible first screen, detected executable or submitted request alone cannot pass. Record Keychain prompt occurrence/outcome without contents. |
| L2: GUI login unavailable | Fresh LOGIN-UNAVAILABLE + its own A with the local-only/relay-disabled preconditions verified; submit the same bounded task only if authorized. Do not induce a failure in LOGIN-AVAILABLE. | Availability/login failure is represented truthfully; no false successful task or silent use of another profile. Existing installed-CLI/login-availability handling remains the route, with no new Electron credential store. | Independent unavailable status in the same context, A-bound refusal/failure reason and absence of successful completion, visible indication, no unauthorized relay/login attempt and unchanged control fixture. A missing executable and an expired/missing login are separate observations; do not substitute one for the other. |
| L3: inaccessible test Keychain | Only an explicitly authorized disposable inaccessible-credential variant, if applicable to that CLI, with the same local-only/relay-disabled preconditions verified. | Missing/locked access follows availability handling without bypass, credential migration or changes to unrelated items. | Scoped test-fixture accessibility before/after, actual CLI failure and GUI result. Missing safe invocation/observation or a CLI not using that fixture leaves this variant UNRUN with reason; L2 does not prove it. |
| M1: menu state matches observations | A and B in known states; open the tray menu before/during/after a supported action. | Labels/indications are truthful; no reported readiness is inferred solely from enabled Start/Stop. Action availability and failure are understandable. | Menu screenshots correlated with A desired intent, live binding and known liveness; B unchanged. Record the current absence of explicit running/stopped menu state. If that prevents the parent's actual-state requirement, record the gap, not PASS. |
| M2: Show confines selection | A open, B independently running; choose Show hataori and click the tray. | The existing A window is focused and bound to A; B is neither selected nor changed. | Before/after A live identity and window content marker, B identity/liveness/state markers; window title alone is insufficient. No root-picker is assumed. |
| M3: Start/Stop action confinement | Disposable idle A, no detached work; explicit Stop, wait for confirmed shutdown, then explicit Start once. Do not Start if shutdown cannot be established within the recorded observation bound. | Only A's desired state and owned daemon change. Stop is reported as requested, not proof of completed shutdown; Start success requires a new owned daemon lifetime with A's matching live binding. B and credentials remain unchanged. | Three timestamped observations: before Stop; after intent is stopped, the known owned daemon has exited and its binding is unavailable; after Start, intent is running and a new known owned daemon answers with A's binding. Record launcher lifetime separately. An immediate Start could reuse the old daemon while the launcher is still polling. Include action/error indications and B continuous heartbeat/identity/configuration markers. Persistent Stop, restart and host-survival proof stay with #2389. |
| M4: other managed menu routes | A and B; open then Cancel version-selection and registration/disable confirmation dialogs where offered. If no registration exists, choose Disable login launcher… once. | Cancel changes nothing; no-registration reports `No login launcher is registered for this instance.` / `Nothing was changed.` without stopping A. Dialogs and any error describe the selected action, not a startup refusal or advice to move instance data. | Pre/post A selection/intent/binding, scoped registration observation and B markers. Successful registration, disable and version-change routing can be recorded only alongside separately authorized lifecycle cases from #2389; cancellation alone cannot prove their side effects are confined. Missing safe failure injection stays UNRUN. |
| M5: external/multiple selection boundary | Review supported selection entries in the actual candidate before attempting an external-root case. | No silent redirection to B or control of an external instance. | Current `open()` exposes only the default app-owned root. Record an unavailable external-attachment/selection seam as UNRUN for that variant, with source identity; do not pass a fabricated `--root`, modify app globals or weaken single-instance coordination. |
| N1: permission allowed | NOTICE-ALLOW + A/B, already authorized to display banners and Notification Center entries with Focus/scheduled suppression absent; trigger one authorized M3 notification. | The native notification is actually displayed with its fixed title/body and no private content. | OS authorization/presentation state, actual successful A action and timestamped observed banner/Notification Center content. Known suppression or unavailable display observation leaves the main case UNRUN; unexpected non-display under confirmed display conditions is FAIL. A separately authorized Focus-suppression variant cannot substitute for this positive display proof. `isSupported()` alone proves neither consent nor display. B stays unchanged. |
| N2: permission denied | Separate NOTICE-DENY fixture; repeat the same authorized action. | No user-visible notification despite a successful A action; permission denial does not redirect the action or expose private content elsewhere. | Denied OS app entry, action receipt and bounded banner/Notification Center observation. No notification-database reset; missing authorized deny fixture leaves UNRUN. |
| N3: app preferences | Inspect candidate for an app-level notification control and, only if present and separately authorized, compare enabled/disabled with OS permission allowed. | Documented preferences are honored without changing OS permission or another instance's preferences. | Exact control/default, scoped stored/effective state and paired identical triggers with outcomes. Baseline has no such control/check: leave preference-honoring proof UNRUN, explicitly naming the missing implementation/seam; OS denial is not an app-preference test. No new default is decided here. |
| N4: private-content boundary | A contains only operator-generated harmless canaries in a task title/draft/output and a disposable path alias; trigger supported fixed notifications. Use authorized OS preview settings. | Banner, Notification Center, preview and any supported click behavior expose only intended fixed content, never canaries, login URLs/codes or credentials; no cross-instance navigation. | List canary categories privately, sanitized observed text/screens and A/B binding before/after any supported click. Do not introduce real secrets. Inventory all three fixed bodies; the version-selection body's runtime observation remains UNRUN until the separately authorized lifecycle action. No completion/failure notification trigger is invented. |

If an exercised behavior contradicts an expected result, use FAIL with the
observation. If execution/observation is unavailable, use UNRUN and identify
the missing seam or authorization, even when source review predicts a gap.
Neither value is a waiver. Capture the exact maintainer question on #1410
when a product decision is needed; this child supplies no new decision.

## Empty execution record

Copy for each separately authorized merged-DMG/architecture run. Every
result starts UNRUN. Allowed results are PASS, FAIL and UNRUN; record actual
observations separately from the expectations above. PASS requires all
named evidence and preservation observations for that case, including its
variants; partial coverage remains UNRUN with the completed subset listed.

| Identity or prerequisite | Recorded value | Result |
| --- | --- | --- |
| Authorization reference, operator alias, UTC date, disposable GUI fixture; maintainer-Mac identity confirmed privately for parent acceptance | — | UNRUN |
| Actual merged desktop SHA; containing-main CI and source reconciliation | — | UNRUN |
| Candidate-delivery checksum, exact DMG filename/SHA-256; image-to-installed-APP inventory/hash/link comparison; Finder-launched bundle identity | — | UNRUN |
| macOS version; hardware and app/binary architecture; translation mode | — | UNRUN |
| App runtime version; bundled daemon metadata version/commit | — | UNRUN |
| Manifest commit/version/platform/arch, schema/protocol/host capability | — | UNRUN |
| Bundled daemon/helper SHA-256 versus manifest; helper live version | — | UNRUN |
| A/B root/installation aliases and independent liveness baseline | — | UNRUN |
| Installed agent CLI/version; GUI-context test-login selection/availability | — | UNRUN |
| Effective local-only fixture: relay disabled, no external chat drivers/scopes/frontend or integration association; pre/post verification | — | UNRUN |
| OS notification authorization, presentation, previews, Focus; app preference availability | — | UNRUN |
| Scoped preservation inventory and evidence storage/redaction check | — | UNRUN |

| Case | Expected-result reference | Actual observation and sanitized evidence reference | PASS/FAIL/UNRUN | Missing prerequisite or follow-up |
| --- | --- | --- | --- | --- |
| L1 | GUI login available | — | UNRUN | — |
| L2 | GUI login unavailable | — | UNRUN | — |
| L3 | Inaccessible test Keychain | — | UNRUN | — |
| M1 | Menu state | — | UNRUN | — |
| M2 | Show selected instance | — | UNRUN | — |
| M3 | Start/Stop confinement | — | UNRUN | — |
| M4 | Other menu routes; list each action/cancel/no-registration variant | — | UNRUN | — |
| M5 | External/multiple selection boundary | — | UNRUN | — |
| N1 | Permission allowed | — | UNRUN | — |
| N2 | Permission denied | — | UNRUN | — |
| N3 | App preferences | — | UNRUN | — |
| N4 | Private content; list each body/preview/click variant | — | UNRUN | — |
| Preservation | A/B and unrelated credentials/instances remain within authorized scope | — | UNRUN | — |
| Parent clause 1 | L1–L3 with applicable variants resolved by parent owner | — | UNRUN | — |
| Parent clause 2 | M1–M5 plus referenced lifecycle routing evidence | — | UNRUN | — |
| Parent clause 3 | N1–N4 with missing preferences/trigger coverage resolved | — | UNRUN | — |

Keep evidence classes separate:

| Evidence class | What it can establish | What it cannot establish |
| --- | --- | --- |
| Existing hosted fake/isolated checks | Only assertions actually executed at their recorded source head, such as transport/fixture/lifecycle sequencing | Interactive Keychain/login, real menu/notification consent or this merged DMG's acceptance |
| Earlier maintainer report | #1410 records drag installation, first screen and a submitted request on Dec 1 candidate `c62f8819` | Completed turn, the three GUI clauses or any later build |
| New real-Mac execution | Only cases actually observed above, tied to the full merged-DMG identity and authorization | Unrun cases, another architecture/build, lifecycle/recovery or general platform support |

Leave #1410's implementation, execution, platform acceptance and decisions
with its owner. Preserve independent Codex implementation, applicable
other-vendor/Claude and separate authority reviews, the repository
[merge gate](../testing.md#the-merge-gate), exact final-head and actual-main
checks, and [#1074](https://github.com/yousan/hataori/issues/1074)'s signing
and publication hold. Documentation, filtered CI, fake evidence and earlier
observations satisfy none of the new real-Mac rows.
