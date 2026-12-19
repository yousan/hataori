# Dashboard owner private-route resume and refusal acceptance

This prepares the owner acceptance of
[#1320](https://github.com/yousan/hataori/issues/1320) (persist and resume an
owner's private remote route), via
[#2440](https://github.com/yousan/hataori/issues/2440). **Nothing was executed.
Every result below is NOT RUN.** A merged procedure is neither evidence nor
completion of #1320, and it authorizes no execution.

A durable, non-secret, unverified route plan is intent only. It is not listener
readiness, not an access decision and not a successful private delivery. No
case in this document may treat a saved plan, a passing helper or an owner
notice as any of those.

## Baseline and source boundaries

Repository references were reviewed against merged main
`3dd045b651ceb1dd3a9c1e851181372ab471fbbc`. Recheck them, the open issues and
current ownership before any future run.

| Reference | Established contract or limitation at this baseline |
| --- | --- |
| [Overview 7.2](../design/overview.md#72-dashboard) | Three ways in (native socket, loopback over SSH, web over HTTPS); links are short-lived, single-use, personal and listener-bound; every request is checked for `Host`/`Origin`; the loopback listener refuses proxied requests. A VPN or tunnel fits the web way without hataori detecting it. |
| [Dashboard access map](../onboarding/dashboard-access.md) | Target journey and invariants: help, plan, explicit apply and observed readiness are distinct; remote completion rechecks listener, URL, Host/Origin and TLS/proxy; no public exposure fallback. A map, not an implementation claim. |
| [`instance.PlanRemoteDashboard` / `ValidateRemoteDashboardPlan`](../../internal/instance/dashboard_remote_plan.go) (#1267) | Pure plan builder for `ssh-forward` (computer, loopback `http`), `private-vpn` and `internal-https` (computer or phone, `https`, private literal or unresolved DNS name). Status is always `unverified`. A changed source configuration makes the plan stale. No file, network, process or link action. |
| [`dashboard.Server.CheckPrivateURL`](../../internal/dashboard/private_url.go) (#1268) | Compares an explicit `PrivateURLRoute` with the selected, currently serving browser listener's accepted base, Host/Origin policy, TLS scheme, proxy peer and actual bound address. No probe, no link, no grant; success is not reusable readiness evidence. |
| [`dashboardplan.Repository`](../../internal/dashboardplan/repository.go) (#1457, PR #1491) | Private store of unverified plans under a fingerprint binding (instance, scope, requester), random 128-bit request IDs and revisions; `Save`, `Load`, `Status`, `Cancel`; terminal `cancelled`/`expired` states; 256-request bound with `ErrFull`. **Not wired into any caller at this baseline.** |
| [`dashboardsetup.Service`](../../internal/dashboardsetup/setup.go) (#1147) | Current-owner-only local setup: plan, apply an exact reference/version, status, resume, cancel; `Ready` observes the running listener. It handles the loopback listen value only, not a remote route plan. |
| [Chat link delivery](../../internal/chat/dashboard.go), [Discord command finish](../../internal/surface/discord/command_finish.go) (#1142, PR #1145) | One link per command, sent only by direct message; a durable delivery receipt (never the link); success dismisses the deferred response; DM failure answers the requester privately without a link; retries never mint or resend. |
| [#1149](https://github.com/yousan/hataori/issues/1149) | Owner decisions and member sign-in (PR #1163 merged). Its acceptance is held on a recorded failed actual-main macOS run; see "Execution gates". |
| [#1321](https://github.com/yousan/hataori/issues/1321) | The separate member route. Its merged pure advice helper, [`dashboardresume`](../../internal/dashboardresume/resume.go) (#1557), is member-only and unwired. Out of scope here: no case below covers member resume or grants. |

## Execution gates (separate from this documentation task)

Writing and reviewing this document needs no open prerequisite. **Executing**
any case needs every gate below. Each is named here so that a missing one
leaves its dependent cases NOT RUN with that exact reason; none is resolved,
decided or waived by this document.

1. **#1149 acceptance hold.** #1320 lists #1149 as its parent integration
   prerequisite. #1149's recorded acceptance still leaves actual-main macOS
   failure 46270607983 attempt 1 unresolved and asks the maintainer which
   repair, exact-main evidence or acceptance decision discharges it (comment of
   2026-12-12 on #1149). Until that is recorded there, #1320 execution waits.
2. **Owner route integration (#1320 implementation).** At this baseline there
   is no operation that lets an owner choose a remote route, persist it,
   resume it, apply it or obtain a link for it. Specifically missing:
   - a caller that opens the route-plan repository (Create only for an
     explicitly empty new directory, Open thereafter) under the instance's
     state directory;
   - a trusted derivation of the binding fingerprints from authenticated,
     non-secret identities, and random request-ID generation;
   - an owner-only control/chat action for choose, status, resume, apply and
     cancel of a remote plan, with its protocol version and golden files;
   - a mapping from a `RemoteDashboardPlan` (route, device, URL) to a
     `PrivateURLRoute` (way, device, URL, `ForwardTo`, `Proxy`). The plan has
     no field for the SSH forward destination or the expected proxy peer;
   - a call to `CheckPrivateURL` immediately before `SignInLink` on resume,
     and a definition of what "apply" changes for a remote plan, if anything.
   The cases describe the boundary each of these must keep; they do not choose
   the command names, fields or behaviour.
3. **Admission, quota and retention policy, unresolved on #1320.** The
   repository returns `ErrFull` at 256 retained requests and never deletes
   terminal history. Before a live request path exists, #1320 must settle
   caller admission/quota and retention or compaction that cannot make
   cancelled or expired IDs reusable. **This document chooses no compaction,
   tombstone, reset or cleanup policy.** Interrupted initialization and private
   scratch files need evidence-preserving recovery, not automatic deletion.
4. **Parent review and CI gates.** #1320's independent implementation,
   authority/privacy and provider reviews, protocol version/golden rule and
   ready-head plus actual-main Linux/macOS CI remain with the parent.
5. **Isolated environment.** A future run uses a disposable instance, its own
   state and configuration, a test chat surface already supported by the
   tested revision, and an operator-authorized test identity. No production
   configuration, credential, workspace, network change, DNS, certificate,
   VPN, proxy or paid service is authorized here.

## Synthetic fixtures and aliases

All values are synthetic. They combine existing merged test fixtures with
variations this document defines explicitly (`C1`, `P-ssh`, `P-vpn`, `P-https`,
`P-public`, `B-other`, `Q2`); the table says which is which. Never substitute
real host names, addresses, IDs, tokens or links in the public record; keep any
private alias map private.

| Alias | Meaning | Exact synthetic value |
| --- | --- | --- |
| `C0` | Source configuration for planning and repository cases | The `source` constant in [`internal/dashboardplan/repository_test.go`](../../internal/dashboardplan/repository_test.go), byte for byte |
| `C1` | A changed source version | `C0` with `"idle":"30m"` replaced by `"idle":"45m"`; nothing else changes |
| `T0`, `E` | Clock and request expiry | `T0` = `2026-01-01T00:00:00Z`; `E` = `T0` + 1 hour, as in `newFixture` |
| `B` | Binding: instance `I`, scope `S`, requester `O` (the current owner) | `I` = 64 × `1`, `S` = 64 × `2`, `O` = 64 × `3`, as in `newFixture` |
| `B-other` | `B` with exactly one field changed: requester `M`, scope `S2` or instance `I2` | The changed field becomes 64 × `4` |
| `Q1`, `Q2` | Request IDs | `Q1` = 32 × `a` (the fixture's ID), `Q2` = 32 × `b`. Fixed only in fixtures: an integrated caller must generate random 128-bit IDs |
| `P-ssh` | `PlanRemoteDashboard(C0, {ssh-forward, computer, http://127.0.0.1:9000})` | Built, not hand-written |
| `P-vpn` | `PlanRemoteDashboard(C0, {private-vpn, phone, https://dashboard.example.test})` | Built from `C0` |
| `P-https` | `PlanRemoteDashboard(C0, {internal-https, computer, https://dashboard.example.test})` | Built from `C0` |
| `P-public` | Choice `{internal-https, phone, https://203.0.113.10}` (a public documentation address) | Must be rejected at planning. Not itself in the focused test, which covers the public literal `https://8.8.8.8` |
| `L-local` | Observed loopback listener | `privateURLFixture(t, &Local{Listen: "127.0.0.1:0"}, nil)` in [`internal/dashboard/private_url_test.go`](../../internal/dashboard/private_url_test.go): an in-memory listener observed at `127.0.0.1:7466`, serving after `serve()`; "stopped" means `serve()` was not called |
| `L-web` | Observed web listener | The same fixture with `&Web{Listen: "127.0.0.1:0", URL: "https://dashboard.example.test", TLS: &tls.Certificate{}}` (direct, `L-web-direct`) or `&Web{Listen: "127.0.0.1:0", URL: "https://dashboard.example.test", Proxy: "127.0.0.1"}` (behind the expected proxy peer, `L-web-proxy`), as in `TestPrivateURLWebPolicy` |
| `D` | Test surface's direct-message conversation for `O` | Fake or authorized test surface only |

Revisions: O1 creates `Q1` at revision 1. F1's update moves it to revision 2.
Observing cancellation or expiry (`Cancel`, or `Load`/`Status` at a time ≥ `E`)
commits the terminal state once and increments the revision by exactly one; a
repeated `Cancel` at that new revision returns the same status.

The planning/repository fixtures (`C0`) and the listener fixtures (`L-local`,
`L-web`) are separate today. A single instance configuration that both plans
the route and serves the listener exists only after the #1320 integration
(gate 2); a future run records the exact configuration it used.

## Owner-route cases

Each case names the #1320 criterion it covers, the source boundary that must
hold, the exact synthetic input, the observation and a binary result: PASS
only when every observation holds; FAIL when any contradicts it; NOT RUN when a
gate above is missing. A focused test listed as "existing" covers the
boundary in isolation only; the end-to-end check through an owner operation is
**missing** at this baseline (gate 2).

| Case | #1320 criterion | Source boundary | Synthetic input | Observation required for PASS | Existing focused test / missing check |
| --- | --- | --- | --- | --- | --- |
| O1 explicit choice | 1: an explicit owner choice persists a non-secret unverified plan | `PlanRemoteDashboard`, `Repository.Save` | Owner `O` explicitly chooses `P-vpn` for `Q1`, expected revision 0, source `C0` | `Request{ID: Q1, Revision: 1, State: unverified}` and `Plan.Status == unverified`; stored journal contains the plan and bounded metadata only (no link, token, credential or configuration contents) | [`TestRemoteDashboardPlanRoutesAndRoundTrip`](../../internal/instance/dashboard_remote_plan_test.go), [`TestRepositoryReopenAndIdempotency`](../../internal/dashboardplan/repository_test.go), [`TestRepositoryRejectsSecretOrUnverifiedIntentChanges`](../../internal/dashboardplan/repository_test.go); owner operation missing |
| O2 no implicit choice | 1: only an explicit choice persists | Help/guidance path (#1266) | Owner `O` in a served channel of the fake surface sends the `dashboard` command with argument `action=help`, and separately the text message `!go dashboard help` (trigger `!go`) | No request is created (repository unchanged), `SignInLink` is not called, exactly one private help message reaches `O`'s direct conversation and nothing is posted in the channel | [`TestDashboardSetupHelpUsesTheSamePrivateRouteWithoutMinting`](../../internal/chat/dashboard_guidance_test.go), [`TestDashboardPrivateDeviceHelp`](../../internal/chat/dashboard_guidance_test.go); repository-level check missing |
| O3 restart, status, resume | 1: status/resume recovers the same request after restart without changing networking | `Repository.Close`, `Open` (never `Create`), `Status`, `Load` | After O1: close; reopen with `Open` and the same instance fingerprint; `Status(B, Q1)`; then `Load(B, Q1, 1, C0)` | `Status` returns `Q1`, revision 1, `unverified`, same expiry; `Load` returns the exact `P-vpn` plan and revision; listener inventory, configuration bytes and outbound messages are unchanged | [`TestRepositoryReopenAndIdempotency`](../../internal/dashboardplan/repository_test.go), [`TestRepositoryStatusRecoversLostRepliesWithoutResumingStalePlans`](../../internal/dashboardplan/repository_test.go); daemon-restart resume through an owner operation missing |
| O4 lost reply | 1: same request, idempotent | `Repository.Save` idempotency | Repeat O1's identical save with expected revision 0, then with revision 1 | Both return revision 1 unchanged; expiry is not extended; no second request | [`TestRepositoryReopenAndIdempotency`](../../internal/dashboardplan/repository_test.go) |
| O5 exact-current-owner apply | 2: only an explicit current-owner action applies a current plan | Owner authorization as in `dashboardsetup.authorize` (current configured owner, resolved identity) plus exact request revision and current source | Owner `O` applies `Q1` at its current revision with `C0` | Only this input proceeds to the readiness check (O6). The same action by `M`, by `O` after ownership moved in configuration, with an old revision, with `C1` or for `B-other` is refused (see F1–F4, F12) | Local analogue: [`TestSetupAllActionsRequireCurrentOwnerAndNonBearerIdentity`](../../internal/dashboardsetup/setup_test.go), [`TestSetupStaleConflictAndRacingEditorPreserveConfiguration`](../../internal/dashboardsetup/setup_test.go); remote apply operation missing |
| O6 readiness before link | 2: readiness is checked against the running listener and Host/Origin/TLS/proxy policy before a personal link is issued | `CheckPrivateURL` immediately before `SignInLink`; #1142 delivery | `P-https` mapped to `PrivateURLRoute{Way: web, Device: "computer", URL: "https://dashboard.example.test", Proxy: ""}` against serving `L-web-direct` | Check succeeds against the actual listener, then exactly one personal web-listener link is minted and delivered only in `D`; the deferred response is dismissed; the durable receipt holds no link | [`TestPrivateURLWebPolicy`](../../internal/dashboard/private_url_test.go), [`TestDashboardDeliveryFinishesWithoutResending`](../../internal/chat/dashboard_test.go), [`TestDashboardAcknowledgementDeliveryAndDismissal`](../../internal/surface/discord/command_finish_test.go); plan-to-route mapping and resume wiring missing |
| O7 no networking side effect from planning | 1 and the parent's "without changing networking" | Pure planning and repository operations | O1, O3, O4 and `Cancel(B, Q1, rev)` | Before/after: configuration source bytes identical; no listener opened or closed; no forward, proxy or VPN started; no DNS lookup; no `SignInLink` call; no message posted | Local analogue: [`TestLocalDashboardPlanChangesNothingAndPreservesOpaqueConfig`](../../internal/instance/dashboard_setup_test.go); integration-level observation missing |

## Refusal matrix

For every row, PASS also requires: **no personal link is delivered or
reported as ready**; no link or token appears in a channel, log or issue; the
request stays pending or fails privately; no public sharing, proxy, paid
fallback or weakened guard is introduced. For F1–F10, F12 and F13 the refusal
comes before issuance, so `SignInLink` is not called at all. F11 is different:
the current link path mints one link before it tries the direct message, so F11
requires instead no successful delivery, no delivery receipt, no readiness
claim, no disclosure of the link and no further mint or resend on a duplicate
delivery of the same command. A refusal that the fixture cannot observe is NOT
RUN, never PASS.

| Case | Condition | Synthetic input | Expected refusal | Existing focused test / missing check |
| --- | --- | --- | --- | --- |
| F1 | Stale revision | After `Q1` moved from `P-vpn` (revision 1) to `P-https` (revision 2): `Load` or `Cancel` at revision 1, and `Save` of `P-vpn` with expected revision 1. (An identical retry of the revision-2 save is accepted as idempotent; that is O4, not a refusal.) | `ErrConflict`; plan and revision unchanged | [`TestRepositoryRevisionGuards`](../../internal/dashboardplan/repository_test.go) |
| F2 | Changed configuration | `Load(B, Q1, rev, C1)`; `Save` of `Q1` with a plan built from `C1` | `ErrConflict`; a different source needs a new request ID. `Status` still returns metadata only, without a plan or readiness claim | [`TestRepositoryBindingAndConfigurationGuards`](../../internal/dashboardplan/repository_test.go), [`TestRepositoryExpirySurvivesConfigurationChange`](../../internal/dashboardplan/repository_test.go), [`TestRemoteDashboardPlanFreshnessAndEditedIntent`](../../internal/instance/dashboard_remote_plan_test.go) |
| F3 | Wrong binding | `Status`/`Load`/`Save` of `Q1` under each `B-other`; a new request under instance `I2` | `ErrBinding`; another requester cannot inspect or resume `Q1` | [`TestRepositoryBindingAndConfigurationGuards`](../../internal/dashboardplan/repository_test.go), [`TestRepositoryRefusesNewRequestBoundToAnotherInstance`](../../internal/dashboardplan/repository_test.go) |
| F4 | Cancelled or expired request | `Save` after `Cancel`; `Load` at or after expiry, also after reopen and with an earlier clock | `ErrInactive` on save; `Load` returns the terminal state with the unmodified plan, never readiness | [`TestRepositoryTerminalStatusSurvivesRestartAndClockRollback`](../../internal/dashboardplan/repository_test.go) |
| F5 | Stopped listener | `PrivateURLRoute{Way: web, Device: "instance", URL: "https://dashboard.example.test"}` checked against `L-web-direct` that is absent (`new(Server)`), bound but not served, and served then closed; the same with `{Way: local, Device: "instance", URL: "http://127.0.0.1:7466"}` against `L-local` | Refused in all three states; no link or grant recorded | [`TestPrivateURLRequiresObservedSelectedListener`](../../internal/dashboard/private_url_test.go) |
| F6 | Mismatched listener | Against serving `L-local`: the F5 local route with `Way` set to `""`, `"unknown"`, the native way or `web`; `{Way: local, Device: "instance", URL: "http://127.0.0.1:7467"}` (wrong port); `{Way: local, Device: "computer", URL: "http://localhost:9000", ForwardTo: "[::1]:7466"}` when the observed bound address is `127.0.0.1:7466`. Against a native-only server: `{Way: local\|web\|native, Device: "instance", URL: "http://instance"}` | Refused | [`TestPrivateURLRequiresObservedSelectedListener`](../../internal/dashboard/private_url_test.go), [`TestPrivateURLLocalRoutes`](../../internal/dashboard/private_url_test.go), [`TestPrivateURLLocalDestinationUsesObservedIP`](../../internal/dashboard/private_url_test.go), [`TestPrivateURLNativeListenerIsNotBrowserReadiness`](../../internal/dashboard/private_url_test.go) |
| F7 | Host mismatch | Against `L-web-direct`, each of `"https://other.example.test"` and `"https://localhost:7466"` as `URL` with `Way: web` and device `instance`, `computer` or `phone`; and a real handler request to `https://dashboard.example.test` from `127.0.0.1:9000` with `Origin: https://dashboard.example.test` and `Host` changed to `other.example.test`. Separately, a web listener whose own URL is `https://127.0.0.1:7466` (or `https://localhost:7466`) checked with device `computer` or `phone` | `CheckPrivateURL` refuses; the handler answers 403; a loopback web address matches only for device `instance` | [`TestPrivateURLWebPolicy`](../../internal/dashboard/private_url_test.go), [`TestPrivateURLWebLoopbackRemainsOnInstance`](../../internal/dashboard/private_url_test.go) |
| F8 | Origin mismatch | Real handler request to `https://dashboard.example.test` from `127.0.0.1:9000` on `L-web-direct` and `L-web-proxy`, with `Origin` set to each of `https://other.example.test`, `http://dashboard.example.test`, `https://dashboard.example.test:8443`, `https://user@dashboard.example.test`. Positive control: `Origin: https://dashboard.example.test` | Each mutation answers 403; the positive control reaches sign-in (401), with no link or session issued | [`TestPrivateURLWebPolicy`](../../internal/dashboard/private_url_test.go) (handler sub-check) |
| F9 | TLS/scheme or port mismatch | Against `L-web-direct`: `"http://dashboard.example.test"`, `"https://dashboard.example.test:8443"`, `"https://user:secret@dashboard.example.test"`. Against `L-local`: `{Way: local, Device: "phone", URL: "http://127.0.0.1:7466"}` | Refused; the diagnostic does not contain `secret` | [`TestPrivateURLWebPolicy`](../../internal/dashboard/private_url_test.go), [`TestPrivateURLLocalRoutes`](../../internal/dashboard/private_url_test.go) |
| F10 | Proxy mismatch | `{Way: web, Device: "phone", URL: "https://dashboard.example.test", Proxy: X}` with `X` = `""` or `"192.0.2.1"` against `L-web-proxy`, and `X` = `"192.0.2.1"` against `L-web-direct`; the same route with `ForwardTo: "127.0.0.1:7466"` | Refused; a web route is not reinterpreted as an SSH forward | [`TestPrivateURLWebPolicy`](../../internal/dashboard/private_url_test.go) |
| F11 | Failed private delivery | Owner `O` sends the `dashboard` command in a served channel of the fake surface; the link source is the counting test source; the driver is wrapped in the existing `echoing` test driver, whose `Post` to a direct conversation fails with an error that repeats the posted text | One link is minted and not delivered or disclosed; no delivery receipt; exactly one reply to the command's own reply reference, containing "direct message could not be sent" and not the token; the log contains "dashboard link: not sent" and not the token | [`TestDashboardFailuresAnswerTheRequester`](../../internal/chat/dashboard_test.go) (`dm` case), [`TestAFailedLinkMessageLogsNoToken`](../../internal/chat/dashboard_test.go); no delivery receipt and no re-mint, second answer or private post on a duplicate delivery, in the same front end and after a front-end restart: [`TestDashboardRedeliveryAfterAFailedPrivateMessage`](../../internal/chat/dashboard_failed_dm_replay_test.go). **Missing:** settlement of a deferred interaction response after a failed DM on a real driver (the cited [`TestDashboardAcknowledgementDeliveryAndDismissal`](../../internal/surface/discord/command_finish_test.go) and [`TestFinishCommandGoneExpiredAndRetry`](../../internal/surface/discord/command_finish_test.go) cover success and cleanup retry only), and the remote-route resume path |
| F12 | Non-owner or former owner | O5 by `M`, or by `O` after the configured owner changed | Forbidden before any plan, check or link | Local analogue: [`TestSetupAllActionsRequireCurrentOwnerAndNonBearerIdentity`](../../internal/dashboardsetup/setup_test.go); remote operation missing |
| F13 | Public, credential-bearing or ambiguous choice | `P-public`; route `public` or `funnel`; for `private-vpn` and `internal-https` on a phone, each of `"https://user:private-sentinel@dashboard.example"`, `"https://dashboard.example/?token=private-sentinel"`, `"https://dashboard.example/#private-sentinel"`, `"https://dashboard.example/signin"`, `"https://8.8.8.8"`, `"https://localhost"`; `ssh-forward` with device `phone` or with `"http://192.168.1.1:7466"` | `ErrRemotePlanInvalid`, an empty plan, nothing persisted, and the error does not contain `private-sentinel`. A root path (`/`) alone is accepted and is not a refusal case | [`TestRemoteDashboardPlanRejectsPublicFallbackAndCredentials`](../../internal/instance/dashboard_remote_plan_test.go) |

The parent also requires focused negative controls that fail when the
current-plan or readiness checks are removed. Those belong to the #1320
implementation and are not supplied here.

## Route-plan repository contract to preserve (#1457)

A future integration and its acceptance run must keep these, recorded in
#1457 / PR #1491 and the handoff comment on #1320. Each is a pass condition of
any case that touches the repository.

| Contract | Existing focused test | Gap |
| --- | --- | --- |
| `Create` only for an explicitly empty new directory; `Open` thereafter; never fall back to `Create` after `Open` fails | [`TestRepositoryMissingJournalIsNotReinitializedWhileOpen`](../../internal/dashboardplan/storage_test.go) | Caller wiring missing (gate 2) |
| Missing, corrupt, oversized, unsafe or linked journal is refused with `ErrStorage`, not repaired or reset | [`TestRepositoryRefusesUnsafeStorageWithoutRepair`](../../internal/dashboardplan/storage_test.go), [`TestRepositoryRejectsUnsafeDirectoryAndLock`](../../internal/dashboardplan/storage_test.go), [`TestRepositoryRefusesWorkAfterFailedWriteUntilReopen`](../../internal/dashboardplan/storage_test.go) | — |
| Full history (256 retained requests) refuses a new request with `ErrFull` and keeps terminal history byte-for-byte | [`TestRepositoryCapacityPreservesTerminalHistory`](../../internal/dashboardplan/storage_test.go) | — |
| Request IDs are not reusable: a cancelled or expired ID cannot be revived | [`TestRepositoryTerminalStatusSurvivesRestartAndClockRollback`](../../internal/dashboardplan/repository_test.go) | — |
| Existing requests remain inspectable at capacity | [`TestRepositoryCapacityPreservesTerminalHistory`](../../internal/dashboardplan/storage_test.go) (`Status` after `ErrFull`) | — |
| Existing unverified requests remain cancellable at capacity | None found | Missing focused check; describe, do not add in this cut |
| Concurrent updates have one winner | [`TestRepositoryConcurrentUpdatesHaveOneWinner`](../../internal/dashboardplan/repository_test.go) | — |

Admission, quota and retention decisions remain **explicitly unresolved on
#1320** (gate 3). No case here deletes, compacts, tombstones or resets history
to make room, and a full repository is a recorded refusal, not a fixture to
clear.

## Blank evidence record

Copy one record per future run. Every result starts NOT RUN. Use the synthetic
aliases above; never paste links, tokens, real names or addresses.

| Case | Tested revision | Request version (`Q`/revision) | Listener result | Delivery result | Result |
| --- | --- | --- | --- | --- | --- |
| O1 explicit choice | — | — | — | — | NOT RUN |
| O2 no implicit choice | — | — | — | — | NOT RUN |
| O3 restart, status, resume | — | — | — | — | NOT RUN |
| O4 lost reply | — | — | — | — | NOT RUN |
| O5 exact-current-owner apply | — | — | — | — | NOT RUN |
| O6 readiness before link | — | — | — | — | NOT RUN |
| O7 no networking side effect | — | — | — | — | NOT RUN |
| F1 stale revision | — | — | — | — | NOT RUN |
| F2 changed configuration | — | — | — | — | NOT RUN |
| F3 wrong binding | — | — | — | — | NOT RUN |
| F4 cancelled or expired | — | — | — | — | NOT RUN |
| F5 stopped listener | — | — | — | — | NOT RUN |
| F6 mismatched listener | — | — | — | — | NOT RUN |
| F7 Host mismatch | — | — | — | — | NOT RUN |
| F8 Origin mismatch | — | — | — | — | NOT RUN |
| F9 TLS/scheme mismatch | — | — | — | — | NOT RUN |
| F10 proxy mismatch | — | — | — | — | NOT RUN |
| F11 failed private delivery | — | — | — | — | NOT RUN |
| F12 non-owner or former owner | — | — | — | — | NOT RUN |
| F13 public or credential choice | — | — | — | — | NOT RUN |

Record each missing gate by number as the reason a case stayed NOT RUN.
Publish only the scrubbed record under #1320, separating observations of the
integrated owner path from the existing focused tests listed above. This
preparation supplies no captures, observations or maintainer decision.
