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
| [#1321](https://github.com/yousan/hataori/issues/1321) | The separate member route. Out of scope here: no case below covers member resume or grants. |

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

All values are synthetic. Never substitute real host names, addresses, IDs,
tokens or links in the public record; keep any private alias map private.

| Alias | Meaning | Synthetic value |
| --- | --- | --- |
| `C0` | Source configuration with a loopback `dashboard.listen` and a `dashboard.web` listener named `dashboard.example.test` | Fixture bytes, as in the existing tests |
| `C1` | `C0` with one unrelated byte-level change (a different source version) | Fixture bytes |
| `B` | Binding: instance `I`, scope `S`, requester `O` (the current owner) | Three 64-hex fingerprints, for example `aaaa…`, `bbbb…`, `cccc…` |
| `B-other` | `B` with requester `M` (a non-owner), with scope `S2`, or with instance `I2` | One fingerprint changed per case |
| `Q1`, `Q2` | Request IDs | Random 128-bit lowercase hex; never derived from inputs |
| `P-ssh` | Route `ssh-forward`, device `computer`, URL `http://127.0.0.1:9000` | Built by `PlanRemoteDashboard(C0, …)` |
| `P-vpn` | Route `private-vpn`, device `phone`, URL `https://dashboard.example.test` | Built from `C0` |
| `P-https` | Route `internal-https`, device `computer`, URL `https://dashboard.example.test` | Built from `C0` |
| `P-public` | Route `internal-https`, device `phone`, URL `https://203.0.113.10` (public documentation address) | Must be rejected at planning |
| `L-local` | Observed loopback listener, bound `127.0.0.1:<p>` | Started by the fixture server |
| `L-web` | Observed web listener for `dashboard.example.test`, direct or behind expected proxy peer `127.0.0.1` | Started by the fixture server |
| `D` | Test surface's direct-message conversation for `O` | Fake or authorized test surface only |

## Owner-route cases

Each case names the #1320 criterion it covers, the source boundary that must
hold, the exact synthetic input, the observation and a binary result: PASS
only when every observation holds; FAIL when any contradicts it; NOT RUN when a
gate above is missing. A focused test listed as "existing" covers the
boundary in isolation only; the end-to-end check through an owner operation is
**missing** at this baseline (gate 2).

| Case | #1320 criterion | Source boundary | Synthetic input | Observation required for PASS | Existing focused test / missing check |
| --- | --- | --- | --- | --- | --- |
| O1 explicit choice | 1: an explicit owner choice persists a non-secret unverified plan | `PlanRemoteDashboard`, `Repository.Save` | Owner `O` explicitly chooses `P-vpn` for `Q1`, expected revision 0, source `C0` | `Request{ID: Q1, Revision: 1, State: unverified}` and `Plan.Status == unverified`; stored journal contains the plan and bounded metadata only (no link, token, credential or configuration contents) | `TestRemoteDashboardPlanRoutesAndRoundTrip`, `TestRepositoryReopenAndIdempotency`, `TestRepositoryRejectsSecretOrUnverifiedIntentChanges`; owner operation missing |
| O2 no implicit choice | 1: only an explicit choice persists | Help/guidance path (#1266) | Owner asks for dashboard help or private-route guidance without choosing a route | No request is created (repository unchanged), no link is minted, guidance only | `TestDashboardSetupHelpUsesTheSamePrivateRouteWithoutMinting`, `TestDashboardPrivateDeviceHelp`; repository-level check missing |
| O3 restart, status, resume | 1: status/resume recovers the same request after restart without changing networking | `Repository.Close`, `Open` (never `Create`), `Status`, `Load` | After O1: close; reopen with `Open` and the same instance fingerprint; `Status(B, Q1)`; then `Load(B, Q1, 1, C0)` | `Status` returns `Q1`, revision 1, `unverified`, same expiry; `Load` returns the exact `P-vpn` plan and revision; listener inventory, configuration bytes and outbound messages are unchanged | `TestRepositoryReopenAndIdempotency`, `TestRepositoryStatusRecoversLostRepliesWithoutResumingStalePlans`; daemon-restart resume through an owner operation missing |
| O4 lost reply | 1: same request, idempotent | `Repository.Save` idempotency | Repeat O1's identical save with expected revision 0, then with revision 1 | Both return revision 1 unchanged; expiry is not extended; no second request | `TestRepositoryReopenAndIdempotency` |
| O5 exact-current-owner apply | 2: only an explicit current-owner action applies a current plan | Owner authorization as in `dashboardsetup.authorize` (current configured owner, resolved identity) plus exact request revision and current source | Owner `O` applies `Q1` at its current revision with `C0` | Only this input proceeds to the readiness check (O6). The same action by `M`, by `O` after ownership moved in configuration, with an old revision, with `C1` or for `B-other` is refused (see F1–F4, F12) | Local analogue: `TestSetupAllActionsRequireCurrentOwnerAndNonBearerIdentity`, `TestSetupStaleConflictAndRacingEditorPreserveConfiguration`; remote apply operation missing |
| O6 readiness before link | 2: readiness is checked against the running listener and Host/Origin/TLS/proxy policy before a personal link is issued | `CheckPrivateURL` immediately before `SignInLink`; #1142 delivery | `P-https` mapped to `PrivateURLRoute{Way: web, Device: computer, URL: https://dashboard.example.test}` against serving `L-web` | Check succeeds against the actual listener, then exactly one personal web-listener link is minted and delivered only in `D`; the deferred response is dismissed; the durable receipt holds no link | `TestPrivateURLWebPolicy`, `TestDashboardDeliveryFinishesWithoutResending`, `TestDashboardAcknowledgementDeliveryAndDismissal`; plan-to-route mapping and resume wiring missing |
| O7 no networking side effect from planning | 1 and the parent's "without changing networking" | Pure planning and repository operations | O1, O3, O4 and `Cancel(B, Q1, rev)` | Before/after: configuration source bytes identical; no listener opened or closed; no forward, proxy or VPN started; no DNS lookup; no `SignInLink` call; no message posted | Local analogue: `TestLocalDashboardPlanChangesNothingAndPreservesOpaqueConfig`; integration-level observation missing |

## Refusal matrix

For every row, PASS also requires: **no personal link is minted, delivered or
reported as ready**; no link or token appears in a channel, log or issue; the
request stays pending or fails privately; no public sharing, proxy, paid
fallback or weakened guard is introduced. A refusal that the fixture cannot
observe is NOT RUN, never PASS.

| Case | Condition | Synthetic input | Expected refusal | Existing focused test / missing check |
| --- | --- | --- | --- | --- |
| F1 | Stale revision | After `Q1` moved from `P-vpn` (revision 1) to `P-https` (revision 2): `Load` or `Cancel` at revision 1, and `Save` of `P-vpn` with expected revision 1. (An identical retry of the revision-2 save is accepted as idempotent; that is O4, not a refusal.) | `ErrConflict`; plan and revision unchanged | `TestRepositoryRevisionGuards` |
| F2 | Changed configuration | `Load(B, Q1, rev, C1)`; `Save` of `Q1` with a plan built from `C1` | `ErrConflict`; a different source needs a new request ID. `Status` still returns metadata only, without a plan or readiness claim | `TestRepositoryBindingAndConfigurationGuards`, `TestRepositoryExpirySurvivesConfigurationChange`, `TestRemoteDashboardPlanFreshnessAndEditedIntent` |
| F3 | Wrong binding | `Status`/`Load`/`Save` of `Q1` under each `B-other`; a new request under instance `I2` | `ErrBinding`; another requester cannot inspect or resume `Q1` | `TestRepositoryBindingAndConfigurationGuards`, `TestRepositoryRefusesNewRequestBoundToAnotherInstance` |
| F4 | Cancelled or expired request | `Save` after `Cancel`; `Load` at or after expiry, also after reopen and with an earlier clock | `ErrInactive` on save; `Load` returns the terminal state with the unmodified plan, never readiness | `TestRepositoryTerminalStatusSurvivesRestartAndClockRollback` |
| F5 | Stopped listener | `CheckPrivateURL` for `P-https` when `L-web` is configured but not serving | "selected browser listener is not serving" | `TestPrivateURLRequiresObservedSelectedListener` |
| F6 | Mismatched listener | Web URL checked against `L-local`; a phone on the loopback way; native listener as a browser route; SSH `ForwardTo` not equal to the observed bound address | Refused | `TestPrivateURLLocalRoutes`, `TestPrivateURLNativeListenerIsNotBrowserReadiness`, `TestPrivateURLLocalDestinationUsesObservedIP` |
| F7 | Host mismatch | `https://other.example.test`, `https://localhost:7466` or a numeric loopback alias on `L-web` | Refused; a loopback web address stays on the instance | `TestPrivateURLWebPolicy`, `TestPrivateURLWebLoopbackRemainsOnInstance` |
| F8 | Origin mismatch | Real handler request with `Origin` of another host, `http`, another port or userinfo | Refused by the unchanged serving guard | `TestPrivateURLWebPolicy` (handler sub-check) |
| F9 | TLS/scheme mismatch | `http://dashboard.example.test` on `L-web`; `https` on `L-local` | Refused | `TestPrivateURLWebPolicy`, `TestPrivateURLLocalRoutes` |
| F10 | Proxy mismatch | `L-web` behind `127.0.0.1` checked with proxy `""` or `192.0.2.1`; direct `L-web` with a proxy | Refused | `TestPrivateURLWebPolicy` |
| F11 | Failed private delivery | O6 with the test surface refusing the direct message | No delivery receipt; requester gets a private, link-free failure; the deferred response is settled, not left pending; a retry does not mint or resend | `TestDashboardFailuresAnswerTheRequester`, `TestFinishCommandGoneExpiredAndRetry`; remote-route resume path missing |
| F12 | Non-owner or former owner | O5 by `M`, or by `O` after the configured owner changed | Forbidden before any plan, check or link | Local analogue: `TestSetupAllActionsRequireCurrentOwnerAndNonBearerIdentity`; remote operation missing |
| F13 | Public or credential-bearing choice | `P-public`; URLs with userinfo, path, query or fragment | Rejected at planning; nothing persisted | `TestRemoteDashboardPlanRejectsPublicFallbackAndCredentials` |

The parent also requires focused negative controls that fail when the
current-plan or readiness checks are removed. Those belong to the #1320
implementation and are not supplied here.

## Route-plan repository contract to preserve (#1457)

A future integration and its acceptance run must keep these, recorded in
#1457 / PR #1491 and the handoff comment on #1320. Each is a pass condition of
any case that touches the repository.

| Contract | Existing focused test | Gap |
| --- | --- | --- |
| `Create` only for an explicitly empty new directory; `Open` thereafter; never fall back to `Create` after `Open` fails | `TestRepositoryMissingJournalIsNotReinitializedWhileOpen` | Caller wiring missing (gate 2) |
| Missing, corrupt, oversized, unsafe or linked journal is refused with `ErrStorage`, not repaired or reset | `TestRepositoryRefusesUnsafeStorageWithoutRepair`, `TestRepositoryRejectsUnsafeDirectoryAndLock`, `TestRepositoryRefusesWorkAfterFailedWriteUntilReopen` | — |
| Full history (256 retained requests) refuses a new request with `ErrFull` and keeps terminal history byte-for-byte | `TestRepositoryCapacityPreservesTerminalHistory` | — |
| Request IDs are not reusable: a cancelled or expired ID cannot be revived | `TestRepositoryTerminalStatusSurvivesRestartAndClockRollback` | — |
| Existing requests remain inspectable at capacity | `TestRepositoryCapacityPreservesTerminalHistory` (`Status` after `ErrFull`) | — |
| Existing unverified requests remain cancellable at capacity | None found | Missing focused check; describe, do not add in this cut |
| Concurrent updates have one winner | `TestRepositoryConcurrentUpdatesHaveOneWinner` | — |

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
