# Approved-member private-route resume acceptance preparation

This is the documentation-only preparation for [#2470](https://github.com/yousan/hataori/issues/2470),
part of [#1321](https://github.com/yousan/hataori/issues/1321). It performs no
acceptance execution, grant, sign-in, listener, proxy, account or network operation.
Every evidence row is **NOT RUN**. Missing retained-route integration is
**NOT IMPLEMENTED**; a passing helper test cannot complete the parent.

## Source baseline and execution gates

Source paths and exact selectors below were inspected at merged main
`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`. Record the actual tested main SHA
separately when execution is authorized; this baseline is not an execution receipt.
Recheck source, issue decisions and open PR file lists at that revision.

| Boundary | Source / acceptance owner |
| --- | --- |
| Personal sign-in, listener authority and capability limits | [Overview 7.2](../design/overview.md#72-dashboard), [access journey and invariants](../onboarding/dashboard-access.md) |
| Pure eligibility, binding and observation freshness | [dashboardresume/resume.go](../../internal/dashboardresume/resume.go), [tests](../../internal/dashboardresume/resume_test.go), merged [#1557](https://github.com/yousan/hataori/issues/1557) |
| Durable member request, exact decision and current grant | [access.go](../../internal/dashboardsetup/access.go), [decisions.go](../../internal/dashboardsetup/decisions.go) |
| Actual selected listener, mint, exchange and authenticated use | [member.go](../../internal/dashboard/member.go), [private_url.go](../../internal/dashboard/private_url.go) |
| Requester-private delivery and completion receipt | [chat/dashboard_access.go](../../internal/chat/dashboard_access.go), [chat/dashboard.go](../../internal/chat/dashboard.go), [#1142](https://github.com/yousan/hataori/issues/1142) / [merged PR #1145](https://github.com/yousan/hataori/pull/1145) |
| Retained non-secret route intent only | [dashboardplan/repository.go](../../internal/dashboardplan/repository.go), [#1320 handoff](https://github.com/yousan/hataori/issues/1320) |

Execution remains gated separately from writing this document:

- [#1149's latest acceptance hold](https://github.com/yousan/hataori/issues/1149#issuecomment-7644154461)
  remains: feature PR #1163 is merged, but the recorded actual-main macOS failure
  in run `46270607983`, attempt 1, needs an accepted repair/exact-main receipt or
  explicit maintainer acceptance reconciliation. #1164/#1166 are closed and
  diagnostic PR #1179 is merged; those states do not discharge that hold. Do not
  duplicate the merged feature or infer acceptance from later cumulative CI.
- [#1320](https://github.com/yousan/hataori/issues/1320) still owns owner-route
  application, running-listener verification and its unresolved admission/quota
  and retention policy. Preserve Create only for explicitly empty new storage,
  Open thereafter, refusal for missing/corrupt/full history, non-reusable IDs and
  inspect/cancel at capacity. This document chooses no cleanup/compaction policy.
- [#2440](https://github.com/yousan/hataori/issues/2440) /
  [PR #2446](https://github.com/yousan/hataori/pull/2446) prepares the owner-route
  procedure separately. It is not an implementation prerequisite for this file,
  nor permission for a member to apply a plan or borrow an owner link.
- #1321 retains both #1149 and #1320 dependencies. At the baseline, neither
  `dashboardresume` nor `dashboardplan` has runtime consumers. Their composition
  with member authority, retained route selection and delivery is **NOT IMPLEMENTED**.
  Existing local/web member access is implemented; the missing claim is this
  complete retained-private-route journey, not every member sign-in operation.
- Keep independent implementation, separate authority/privacy and applicable
  provider reviews, protocol/version/golden rules, final-head Linux/macOS checks,
  merge-result and actual-main gates with their current owners. This preparation
  clears none of them and authorizes no provider/browser/service start or capture.

## Synthetic fixture and observation contract

The following describes future isolated fixtures, not a shipped acceptance
command or a fabricated service payload. Use normalized domain facts for helpers;
service parsing must use the committed real captures already used by the tests.
Missing integrated harnesses remain **NOT IMPLEMENTED**, observations **NOT RUN**.

Use independent fixtures per row, fake time `2026-01-02T03:04:05Z`, and the
[`resumeFixture`](../../internal/dashboardresume/resume_test.go) values:
`Request=request`, `Instance=instance`, `Requester=member`,
`Identity=distinct-identity`, `Scope=scope`, `Revision=revision`,
`Config=config-digest`, `Route=route-digest`, `Listener=listener-digest`.
Requester is the resolved person; Identity is that person's distinct authenticated
surface identity, not the same string and never the owner. Copy this complete
binding into request/grant/route facts; set generation 1 and observation time to
fake now for all four observations. Set Authenticated, ScopePresent, Active,
Grant.Valid, Matched, Serving and VerifiedPrivate true; request expiry is now plus
one minute. Other cases change exactly the named fact before the named boundary.
The one-minute retained-request expiry is distinct from the browser link lifetime.

In a future integrated fixture, authenticate a separate owner and member, retain
one exact member request and one associated non-secret route plan, and use fake
selected local/web listeners and a counting private-delivery adapter. Use a
second instance, second mapped surface identity and unrelated scope as decoys.
Track member request reference/version and route-plan ID/revision **separately**;
the existing store, plan repository and reducer types have no automatic ID or
version mapping. The #1321 integration owner must define and test that binding.
An owner fixture may decide the request; it supplies no owner credential or link.

Record these non-secret observations before fixture teardown:

- Tested main SHA, OS, selector/case, fake time and authenticated binding aliases;
  exact member request version, plan revision, configuration and listener aliases.
- Current authoritative generation/time at approval, pre-mint, pre-exchange and
  authenticated request; request/grant/scope verdict and independently observed
  selected listener/route verdict, including Host/Origin/TLS/proxy policy.
- Advice reason and whether it was discarded; mint/DM/completion counters, ordered
  delivery events, retained-reference equality across restart, expiry/single-use
  outcomes, allowed-scope read and denied-capability outcomes.

Never record links, tokens, interaction handles, real identities/hosts, private
chat content or raw service errors. Compare fixture credentials only in memory
and record equality/inequality booleans. Standard test output is bounded source
regression evidence, not a full acceptance trace. If a required observation cannot
be captured before teardown, leave it NOT RUN; do not reconstruct it from logs.

`Evaluate` and `StillCurrent` provide non-authorizing advice only. The caller must
obtain current authenticated facts again inside the eventual issuance authority
transaction and revalidate before exchange and each authenticated use. A saved
positive snapshot can remain internally consistent after a real revoke: neither
the clock, fingerprint nor matching generation proves no newer authority exists.
Generation must change after revoke/scope removal even if approval is restored.
`CheckPrivateURL` checks normalized compatibility with an observed listener; it
does not prove DNS, certificates, VPN privacy, forwarding or remote reachability.
VerifiedPrivate is separately established input, never inferred from route choice.

## Parent criteria and binary cases

The #1321 criteria map as follows: criterion 1 to M01–M06; criterion 2 to
M07–M12, M14 and R1–R6; criterion 3 to M13–M16 and the guard-removal controls.
All are **NOT RUN**. End-to-end composition in these rows is **NOT IMPLEMENTED**;
the next section identifies only the existing bounded regression coverage.

| Case | Synthetic setup and action | Binary pass condition and observation |
| --- | --- | --- |
| M01 exact eligible facts | Evaluate the complete fixture, then re-read current authority/readiness at mint. | Helper returns eligible; integrated issuance uses exactly the current instance/requester/identity/scope/request/revision/config/route/listener binding. Record advice and fresh transaction facts; advice alone mints zero links. |
| M02 same retained request after restart | Approve the exact request, retain route intent, discard process caches and reopen the same fixture stores; authenticated member asks status/resume. | Same member reference/version and plan ID/revision return without a new application. Re-read current authority/config/listener; no restored cached verdict is authority. With unchanged valid facts, resume can proceed; unready listener remains pending with zero mints. |
| M03 fresh personal link | Resume M02 with current approval, scope and verified selected listener. Include a synthetic SSH-forward route whose browser-side port differs from the instance bind. Compare the delivered link's browser base with the verified selected route in memory, exchange through the corresponding synthetic route and read scopes. | Delivered browser base equals the selected verified route, not a substituted instance-local base. One fresh short-lived single-use link belongs only to this member, exact scope, instance and selected listener. Scoped read succeeds; unrelated scope is absent; no owner link is minted, copied or forwarded. Record base-equality flags, lifetime and scope result without credentials or a real forward. |
| M04 each exact binding | Starting from complete facts, independently replace each of Request, Instance, Requester, Identity, Scope, Revision, Config, Route and Listener in each source with empty or `different`; attempt resume/mint. | Incomplete current binding is unknown; mismatched facts refuse. Zero mint/DM, no private request disclosure to a decoy. Record field/source/reason. A wholly new consistent binding needs new advice and current authenticated authority, not reuse of the old fingerprint. |
| M05 route choice is not approval | Select a private route with no current grant, then with grant valid but Matched, Serving or VerifiedPrivate false in turn. Attempt resume. | Zero usable links; requester sees accurate pending/refusal privately. Approval does not imply readiness, nor does route selection grant scope membership or owner authority. Record separate grant/listener/privacy verdicts. |
| M06 current config and revision | Change plan revision/config after observation, then try old advice/load/resume; separately change unrelated configuration with a fresh observation. | Old bound advice/load refuses. Fresh unrelated configuration may require new route advice but must not invent a new membership grant or require a new member application solely for an unrelated setting. Record request equality and distinct route/grant freshness decisions. |
| M07 wrong identity/instance/scope | Present the reference or grant as the second identity mapped to the same person, second instance, or unrelated invocation scope. | Refuse without mint or disclosure; member session cannot cross instances. A refused out-of-scope invocation does not itself revoke an otherwise valid exact-scope grant. Record denial and unchanged legitimate-scope state. |
| M08 expired/used links | At exact link expiry attempt exchange; separately exchange a fresh link twice, then explicitly resume again with current facts. | Expired and second-use exchange fail. Only explicit revalidation may mint a fresh replacement, different in memory from the old link; prior delivery/consumption proves no present authority. Record expiry boundary, two exchange outcomes and mint count. |
| M09 stale observations | Independently change request/grant/route generation, time or presence; then change all observations consistently. Also supply zero generation, future time and missing facts. | Inconsistent/unknown facts refuse. A consistent newer observation may yield new eligible advice but StillCurrent rejects the old advice. Latest authority must be fetched; replay of an old internally consistent snapshot never permits issuance. |
| M10 listener and policy mismatch | Stop/change the selected listener between observation, mint and exchange. Independently mismatch Host, Origin, TLS scheme, proxy peer or explicit forwarding destination; try the other listener and native route. | Mint/exchange/use refuse at the affected boundary, with no fallback to a different listener or weakened policy. Record actual selected listener and fixed refusal; matching URL alone proves no private connectivity. |
| M11 revoke and scope removal | Run every R1–R6 timing row below, including process restart after mutation. | No stale request, pending link, session or cached verdict regains authority. Record mutation generation, refused boundary and post-restart result. |
| M12 owner capabilities | With a valid member session attempt native identity, host screen/terminals, control sign-in, terminal input/WebSocket and owner approval operations. | Every owner-only operation refuses; scoped reads remain bounded by existing visibility checks. Approval merges no identities and adds no scope membership. Record each capability result. |
| M13 successful private completion | In both parent-channel and thread fixtures, defer a requester-private command, explicitly resume, accept one member DM, then complete the transient response via #1142. | Ordered acknowledgement → current validated mint → DM accepted → original response dismissal. One mint/DM, no permanent success post or public link; capture completion counters and event order. |
| M14 DM/open-direct failure | Inject OpenDirect or DM post rejection after a valid fresh mint; include a service error echoing submitted content. Revoke/remove scope, restart using the same retained state, redeliver the old command, then explicitly resume with the now-invalid authority. | No delivered receipt or success claim; deferred response settles with safe requester-only guidance. No public credential, scope detail or raw error. Transport/cleanup retry and post-restart redelivery add zero mints/DMs. Explicit resume revalidates and refuses the removed authority, with zero additional mint/DM, no accepted session and no owner-link fallback. A separate unchanged-valid-authority fixture may explicitly resume for a fresh member link. |
| M15 completion failure/duplicates | After successful DM, fail dismissal, redeliver the same command and recreate the front end; include gone/expired response handles. | Only cleanup retries; exactly one mint and one DM. Already-gone cleanup succeeds, expired/lost handles follow existing lifecycle without recovery/persistence of tokens. Record cleanup result separately from DM acceptance; a failed cleanup is not full completion. |
| M16 refusal and adapter compatibility | Refuse grant, mint or listener readiness; also use a text-trigger or adapter without a response handle. | No unresolved deferred spinner when a handle exists; safe private explanation on failure. Handle-free delivery remains usable without adapter concepts in authority policy; public fallback, if needed, is a fixed generic recovery hint. |

## Revocation and scope-removal timing

Run each row twice in separate fixtures: explicit owner revoke, then removal of
the exact member's scope permission (also cover disabling/removing that scope).
Inject the mutation at the specified serialized fixture boundary, increment the
authoritative generation, and record which authority read observes it. Reopen
the same retained state and repeat the refused operation after each mutation.
These describe required integrated controls, **NOT IMPLEMENTED / NOT RUN**.

| Case | Mutation boundary / attempted action | Required binary outcome |
| --- | --- | --- |
| R1 | After exact approval, before resume observation; then resume. | No eligible current grant or mint, even with a retained verified route and cached approval. |
| R2 | After positive advice/preflight, before the actual mint transaction; then mint. | Fresh transaction-time revalidation refuses. No link/DM; replaying the earlier advice cannot bypass the new generation. |
| R3 | After mint, before exchange; present pending link. | Exchange refuses, creates no authenticated session, and cannot use an owner link as fallback. |
| R4 | After exchange, before the first authenticated read; use the session. | Read refuses under current authority; no scoped data is returned. |
| R5 | After a successful authenticated read, before the next; also restart before retry. | Existing session and cached decision cannot retain removed authority. Verify the next request refuses both before and after restart. |
| R6 | After an observed removal/revoke, restore configuration or approval facts; try old advice/link/session. | Restoration does not revive revoked approval, consumed/expired links or old advice. Reducer can advise on a new coherent observation only; terminal revoked decisions require the existing lawful new-request process, never replay of the old approval. |

## Existing focused selectors and coverage limits

Each entry below is an **exact test selector**, not a test execution receipt.
For a separately authorized regression run, use `GOMAXPROCS=4 go test <package>
-run '^<selector>$' -count=1`, one selector per entry. None is run by this procedure.
No broad suite, tmux test, provider or live service operation is prescribed here.

| Package / linked test source | Exact selector(s) | Bounded coverage / cases |
| --- | --- | --- |
| `./internal/dashboardresume` [tests](../../internal/dashboardresume/resume_test.go) | `TestResumeRequiresCompleteCurrentFacts`; `TestResumeEveryBindingFieldMustMatch` | Pure M01/M04/M05 only; no mint or runtime authority. |
| Same | `TestResumeIndependentStaleObservationsRefuse`; `TestResumeAnyNewObservationInvalidatesPriorAdvice`; `TestResumeChangedExactBindingRequiresNewAdvice` | M04/M06/M09 observation and fingerprint binding only. |
| Same | `TestResumeClockExpiryBoundary`; `TestResumeRevokeBetweenObservationsCannotReviveOldAdvice`; `TestResumeAdviceContainsNoRawFactsOrCapability` | Request expiry, normalized revoke/scope-removal facts and non-authorizing advice; not browser link TTL or transaction races. |
| `./internal/dashboardsetup` [decision tests](../../internal/dashboardsetup/decisions_test.go) | `TestMemberDecisionPersistsExactApprovalAndTerminalRevocation`; `TestMemberDecisionRequiresCurrentOwnerClassIdentityScopeAndVersion` | Durable exact member decision/restart and replay refusal; not retained remote-plan composition (M02/M07/R1). |
| Same | `TestMemberGrantRemovalCannotReviveAfterConfigurationIsRestored`; `TestMemberGrantMintSecondObservationPersistsRemovalDespiteCancellation`; `TestMemberDecisionSurvivesListenerAndUnrelatedConfigurationChanges` | Observed removal, second authorization observation and independent configuration/readiness boundaries (M06/R2/R6). |
| `./internal/dashboardplan` [tests](../../internal/dashboardplan/repository_test.go) | `TestRepositoryReopenAndIdempotency`; `TestRepositoryBindingAndConfigurationGuards`; `TestRepositoryRevisionGuards` | Plan storage/binding only; no grant, listener readiness or runtime request-to-plan binding (M02/M06). |
| `./internal/dashboard` [member tests](../../internal/dashboard/member_test.go) | `TestMemberBrowserExactScopedSessionAndOwnerCapabilities`; `TestMemberBrowserSameNamedIdentityAndOtherInstanceCannotUseGrant`; `TestMemberBrowserOutOfScopeStatusAndResumePreserveSessionAndPendingLink` | Existing scoped session/capability and identity/instance checks (M03/M07/M12). |
| Same | `TestMemberBrowserRevocationCoversPendingLinkAndCurrentSession`; `TestMemberBrowserScopeRemovalAtExchangeAndAfterAuthentication`; `TestMemberBrowserExpiryReadinessAndRestart` | Pending-link/session revoke, scope removal, expiry, selected listener and restart (M08/M10/R3–R6); not every remote-route timing combination. |
| Same [private URL tests](../../internal/dashboard/private_url_test.go) | `TestPrivateURLRequiresObservedSelectedListener`; `TestPrivateURLLocalRoutes`; `TestPrivateURLWebPolicy`; `TestPrivateURLNativeListenerIsNotBrowserReadiness` | URL/listener compatibility and policy refusal (M10), not privacy/reachability proof. |
| `./internal/chat` [delivery tests](../../internal/chat/dashboard_test.go) | `TestDashboardDeliveryFinishesWithoutResending`; `TestDashboardFailuresAnswerTheRequester`; `TestAFailedLinkMessageLogsNoToken` | Existing generic/owner link delivery and cleanup, failure privacy (M13–M16); not complete retained-member resume. |
| `./internal/surface/discord` [completion tests](../../internal/surface/discord/command_finish_test.go) | `TestDashboardAcknowledgementDeliveryAndDismissal`; `TestFinishCommandGoneExpiredAndRetry` | Captured service shapes, deferred acknowledgement/DM/DELETE order and response lifecycle; not retained-member integration. |

No listed test establishes the full retained-member route journey, transaction
ordering under R1–R6, complete cross-boundary negative controls or a real private
route. Those integrated checks are **NOT IMPLEMENTED** at the baseline. Existing
fixture outputs must not be promoted into evidence for an untested composition.

## Guard-removal controls for future integration

Use only disposable test copies in a separately reviewed integration change.
Run the unmodified case first, remove one named guard, run the **same assertion**,
then restore it. A control passes only when that assertion fails under mutation
and passes when restored. A build/setup failure is not detection. Do not add
mutations or execute them as part of this documentation task.

| Control | Guard removed / case that must fail |
| --- | --- |
| G1 binding | Remove one identity/instance/scope/request/revision/config/listener equality guard at a time: M04/M07 must detect unauthorized mint or disclosure. Pure equality tests alone do not prove runtime binding. |
| G2 current authority | Reuse positive preflight advice instead of re-reading authoritative grant/scope at mint: R2 must detect a minted link after removal. |
| G3 exchange/use | Bypass grant/scope revalidation at exchange, then independently at authenticated use: R3, R4 and R5 must detect stale access. |
| G4 readiness | Bypass selected-listener readiness or Host/Origin/TLS/proxy matching independently: M05/M10 must detect issuance/exchange on an unready/mismatched route. |
| G5 observation | Ignore observation generation/time or permit old advice after restoration: M09/R6 must detect stale advice reuse. |
| G6 completion | Remove the #1142 completion call/receipt handling: M13 must detect the missing original-response dismissal even though DM succeeded; M15 must detect duplicate mint/DM if cleanup retry deduplication is removed. |
| G7 privacy/capability | Allow owner-link substitution/owner authority or public success fallback: M03/M12/M13/M14 must detect scope/capability widening, an unexpected public success post or public secret disclosure. |

The integrated controls above are **NOT IMPLEMENTED**. Existing helper assertions
are useful component checks, not evidence that these mutations have been run.

## Blank evidence matrix

Keep this template blank until authorized acceptance at an identified tested main
SHA. Use one row per variant (field/source, failure, mutation type and timing),
expanding the grouped placeholders below. Every case and control starts NOT RUN;
`—` means no observation, not success. Record private evidence references only,
with no credentials or deployment identifiers in this document or public issues.

| Cases / variants | Tested main SHA / OS / selector | Request version / plan revision / config | Current generation / authority result | Selected listener / policy result | Mint / DM / deferred completion result | Private evidence ref / outcome |
| --- | --- | --- | --- | --- | --- | --- |
| M01–M03 (each) | — | — | — | — | — | — / NOT RUN |
| M04 (each field/source/value) | — | — | — | — | — | — / NOT RUN |
| M05–M07 (each variant) | — | — | — | — | — | — / NOT RUN |
| M08 expired / used / explicit fresh resume | — | — | — | — | — | — / NOT RUN |
| M09 (each observation mutation) | — | — | — | — | — | — / NOT RUN |
| M10 (each listener/policy boundary) | — | — | — | — | — | — / NOT RUN |
| M11–M12 (each timing/capability) | — | — | — | — | — | — / NOT RUN |
| M13–M16 (each parent/thread/adapter/failure variant) | — | — | — | — | — | — / NOT RUN |
| R1–R6 (each revoke/scope removal/disable/restart variant) | — | — | — | — | — | — / NOT RUN |
| G1–G7 (unmodified / guard removed / restored, each) | — | — | — | — | — | — / NOT RUN |

PASS requires all named observations and expected outcomes for that variant;
FAIL names the violated assertion and safe evidence reference. Unavailable
integration stays NOT IMPLEMENTED and unexecuted acceptance stays NOT RUN.
Writing/reviewing this file completes only #2470's preparation boundary, never
#1321, #1320, #1149, operational rollout or their acceptance/review gates.
