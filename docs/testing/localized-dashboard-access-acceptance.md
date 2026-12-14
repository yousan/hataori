# Localized private dashboard delivery acceptance

This prepares the acceptance of
[#1733](https://github.com/yousan/hataori/issues/1733) (localize private
dashboard access and setup messages), via
[#2486](https://github.com/yousan/hataori/issues/2486). **Nothing was executed.
Every result below is NOT RUN.** A merged procedure is neither evidence nor
completion of #1733, and it authorizes no execution.

Language is presentation only. No case in this document may treat a rendered
text, a language preference, a catalog ID or a backend message as an access
decision, a grant, listener readiness or a successful private delivery. Those
come only from the control API's typed fields (`Granted`, `Grant`, `Ready`,
`Version`, the `ErrForbidden`/`ErrNoDashboard` results) and the delivery
receipt, exactly as they do in English.

## Baseline and source boundaries

Repository references were reviewed against merged main
`215269334d8a4ceddb08d47ab16748641340004b`. Recheck them, the open issues and
current ownership before any future run.

| Reference | Established contract or limitation at this baseline |
| --- | --- |
| [Overview 5.2](../design/overview.md#52-chat-front-end-and-surface-driver) | The chat front end owns the words; drivers carry them. Core code names no surface. |
| [Overview 4.7](../design/overview.md#47-login-alert-and-relay) | A personal secret is posted at once to the person, never through the outbox, never logged, never in the conversation the request came from. |
| [Overview 7.2](../design/overview.md#72-dashboard) | Links are short-lived, single-use, personal and listener-bound. |
| [`people[].language`](../configuration.md#people) | Private messages use the person's `language`, else the top-level `language`, else `en`. Shared messages use the scope's language, else the top-level one. Unsupported values fail loading. No chat-service locale is consulted. |
| [`FrontEnd.MessageLanguage` / `ScopeLanguage`](../../internal/chat/language.go), [`textcatalog.ResolveLanguage`](../../internal/chat/textcatalog/catalog.go) | The only two language selectors. Both return `en` when nothing is configured. |
| [`textcatalog/data/dashboard.json`](../../internal/chat/textcatalog/data/dashboard.json) | 83 `en`/`ja` entries. Their English originals, with the file, function and lines that produced them, are recorded in [`testdata/dashboard/sources.json`](../../internal/chat/textcatalog/testdata/dashboard/sources.json) at the inspected revision `d27bc14e912b6235038aea1919c30ddace669d7d`, together with the intentional exclusions (command descriptions, CLI/HTTP/web text, machine fields). |
| [Dashboard access map](../onboarding/dashboard-access.md) | Target request-to-link journey and its invariants. A map, not an implementation claim. |
| Merged children of #1733 | #2076 (refusal wrappers), #2078 (owner decision reply), #2079 (setup status and failures), #2080/#2081 (help and link formatters), #2115/#2116 (explanation renderers), #2117 (owner notice), #2239 (wiring of #2080/#2081), #2288 (setup explanations from states), #2289 (durable decision explanation). |
| [PR #2096](https://github.com/yousan/hataori/pull/2096) (open, closes #2077) | Owns the request-status wrappers in `internal/chat/dashboard_access.go` and its new `dashboard_access_language*.go`. At this baseline those wrappers are still English literals on main. This document does not touch, duplicate or pre-empt that hunk. |
| [#1149](https://github.com/yousan/hataori/issues/1149), [#1320](https://github.com/yousan/hataori/issues/1320), [#1321](https://github.com/yousan/hataori/issues/1321) | Retain authority, owner-route and member-route acceptance. Owner-route cases are prepared in [the owner private-route procedure](dashboard-owner-private-route-acceptance.md). Nothing here claims or replaces them. |

## Execution gates (separate from this documentation task)

Writing and reviewing this document needs no open prerequisite. **Executing**
any case needs the gates its row names. A missing gate leaves the case NOT RUN
with that gate's number; none is resolved, decided or waived here.

1. **#1733 integration.** The rows marked NOT IMPLEMENTED in the inventory are
   wired by #1733 itself (stable backend message identifiers, setup and
   decision state labels, the help delivery-failure answer, and the connection
   of the #2116 explanation renderer to access status). The access-status state
   and notification labels are not #1733's here: PR #2096 maps them (gate 2).
2. **PR #2096.** Inventory rows T9–T11 and every case that reads them wait for
   PR #2096 to merge. Its ownership, reviews and CI disposition stay with it.
3. **#1149 acceptance hold.** Its recorded acceptance still leaves an
   actual-main macOS failure unresolved (comment of 2026-12-12 on #1149).
   Owner/member decision cases wait for that record.
4. **#1320/#1321 route integration.** Cases about a remote owner route or a
   member's verified private route wait for those issues. Local loopback and
   the existing web selection are the only routes in scope here.
5. **Parent review and CI gates.** #1733's independent implementation,
   authority/privacy and provider reviews, and ready-head plus actual-main
   Linux/macOS CI remain with the parent.
6. **Isolated environment.** A future run uses the fake surface and fake
   control API of the existing focused tests, or a disposable instance with its
   own state and configuration and an operator-authorized test identity. No
   production configuration, credential, account, network change or paid
   service is authorized here.

## Synthetic values

All values are synthetic. Never put real host names, IDs, tokens or links in
the public record.

| Alias | Meaning | Value |
| --- | --- | --- |
| `K` | Sign-in link canary | `tok-canary-2486-` followed by 16 random hex digits chosen per run, inside `http://127.0.0.1:7466/signin#t=K` (local) or `https://dashboard.example.test/signin#t=K` (web) |
| `O`, `M`, `N` | Current owner, a named member allowed in scope `S`, a recognized non-member | `people[]` entries of the run's configuration |
| `S` | Served channel and scope | Fake surface channel |
| `L-none` | No language configured | No top-level `language`, no `people[].language`, no scope language |
| `L-ja` | Instance Japanese | Top-level `"language": "ja"` |
| `L-ja-en` | Instance Japanese, requester override English | `L-ja` plus the requester's `"language": "en"` |
| `L-en-ja` | Instance English, requester override Japanese | Top-level `"language": "en"` plus the requester's `"language": "ja"` |
| `R`, `V` | Request reference and version | Exactly as returned by the control API; never retyped |
| `B-unknown` | Unknown backend text | A setup state not in `localDashboardSetupMessage` (for example `future_state`) with message `backend-opaque-2486` |

## Inventory of texts and labels

Wiring is the state at the baseline: **WIRED** (the producer renders the
catalog in the selected language), **NOT IMPLEMENTED** (English literal or raw
value on main, even where a renderer already exists without a production caller).
Language selection: *private* = `MessageLanguage` of the person resolved from
the authenticated author; *public* = `ScopeLanguage` of the channel the command
was used in; *owner* = `MessageLanguage` of the configured owner.

| Row | Text or label | Producer | Catalog IDs | Language | Wiring | English baseline | Existing focused check |
| --- | --- | --- | --- | --- | --- | --- | --- |
| T1 | Personal sign-in link message | [`sendDashboardLinkWithGrant`](../../internal/chat/dashboard.go) → [`dashboardLinkTextFor`](../../internal/chat/dashboard_guidance.go) → [`dashboardLinkTextIn`](../../internal/chat/dashboard_link_text.go) | `dashboard.link.intro`, `.instance_host`, `.unknown_host`, `.local_device`, `.web`, `.compose` | private | WIRED (#2081, #2239) | `dashboardLinkText` in `dashboard_guidance.go` (fallback) | `TestDashboardLinkTextInLanguage`, `TestDashboardLinkTextInRefusesWhatTheExistingFormatterRefuses`, `TestDashboardLinkTextInMatchesTheCatalogExample`, `TestDashboardPrivateHelpAndLinkLanguage` |
| T2 | Private refusals that made no link | `sendDashboardLinkWithGrant` → [`dashboardLinkPrivate`](../../internal/chat/dashboard_link_language.go) | `dashboard.link.approval_unavailable`, `.request_access`, `.no_dashboard`, `.listener_unavailable`, `.invalid_url` | private | WIRED (#2076) | `sources.json` entries of these IDs | `TestDashboardLinkRefusalLanguage`, `TestDashboardLinkWrappersRender` |
| T3 | Public refusal and DM-failure answer | `sendDashboardLinkWithGrant` → `dashboardLinkPublic` | `dashboard.link.forbidden`, `dashboard.link.dm_failed` | public | WIRED (#2076) | `sources.json` | `TestDashboardLinkRefusalLanguage`, `TestDashboardFailuresAnswerTheRequester` |
| T4 | Setup help and private-route help | [`dashboardSetupHelpIn`, `dashboardPrivateRouteHelpIn`](../../internal/chat/dashboard_guidance.go) → [`renderDashboardSetupHelp`](../../internal/chat/dashboard_help_text.go) | `dashboard.setup.help`, `.help_command`, `.again_command`, `.text_help`, `.text_again`, `dashboard.route.help` | private | WIRED (#2080, #2239) | `dashboardSetupHelp`, `dashboardPrivateRouteHelp` (fallbacks) | `TestRenderDashboardSetupHelp`, `TestRenderDashboardPrivateRouteHelp`, `TestRenderDashboardHelpRequiresExplicitLanguage`, `TestDashboardSetupHelpUsesTheSamePrivateRouteWithoutMinting` |
| T5 | Help could not be delivered privately | [`dashboardGuidance`](../../internal/chat/dashboard_guidance.go) | `dashboard.help.dm_failed` (catalog only) | public (intended) | NOT IMPLEMENTED: English literal | Literal in `dashboardGuidance` | `TestDashboardWrongListenerAndRejectedHelpAreSafe` (English, safety only) |
| T6 | Setup wrappers: forbidden, failed, changed, status block, routes, actions | [`dashboardSetup`](../../internal/chat/dashboard_setup.go) → [`renderDashboardSetup`](../../internal/chat/dashboard_setup_language.go) | `dashboard.setup.forbidden` (public); `.failed`, `.changed`, `.status`, `.command_route`, `.text_route`, `.actions` (private) | public / private | WIRED (#2079) | `sources.json` | `TestDashboardSetupLanguage`, `TestDashboardSetupTextRenders` |
| T7 | Setup explanation chosen from the backend state | [`localDashboardSetupMessage`](../../internal/chat/dashboard_setup_message.go) → [`dashboardSetupExplanation`](../../internal/chat/dashboard_setup_explanation.go) | `dashboard.setup.plan_help`, `.requested`, `.cancelled`, `.conflict`, `.restart_required`, `.ready` | private | WIRED (#2115, #2288); unknown states and `not_ready` keep the backend text | Backend `Message` literals in [`dashboardsetup/setup.go`](../../internal/dashboardsetup/setup.go) | `TestDashboardLocalSetupMessageLanguage`, `TestLocalDashboardSetupMessageUsesStateOnly`, `TestDashboardSetupExplanation`, `TestDashboardSetupExplanationRefusesUnknownKind` |
| T8 | Setup, access and decision state labels | `state` parameter of `dashboard.setup.status`; access status; the `decision` parameter of `dashboard.decision.status`, filled with the raw `State` in [`dashboardDecision`](../../internal/chat/dashboard_decision.go) | `dashboard.state.*` (14 entries, catalog only) | private | NOT IMPLEMENTED: raw state value, byte-identical in every language. Setup and decision labels: #1733 (gate 1); the access-status `State` label: PR #2096 (gate 2) | Raw values in `dashboardsetup` | `TestDashboardData` (catalog only) |
| T9 | Member request: forbidden, unconfirmed, status block, `retry_at`, resume route help | [`dashboardAccess`](../../internal/chat/dashboard_access.go) | `dashboard.access.forbidden`, `.unconfirmed`, `.status`, `.retry_at`, `.command_route`, `.text_route`, `.resume_help` (catalog only on main) | private | NOT IMPLEMENTED on main; owned by PR #2096 (gate 2) | Literals in `dashboardAccess` | On main: `TestMemberDashboardFakeDaemonPrivateNoticeRestartAndNoGrant`, `TestMemberDashboardTextRequestUsesTheSamePrivatePendingPath` (English) |
| T10 | Public hint after a failed private access or decision reply | [`dashboardAccessFailureHint`](../../internal/chat/dashboard_access.go) | `dashboard.access.dm_failed`, `.recovery`, `.owner_recovery` | public | NOT IMPLEMENTED on main; owned by PR #2096 (gate 2) | Literal in `dashboardAccessFailureHint` | `TestMemberDashboardRequesterDMFailureHasSafeHintAndResume`, `TestDashboardDecisionLanguageFailedDM` (English hint) |
| T11 | Owner-notification and last-outcome labels in access status | `dashboardAccess` status block | `dashboard.notification.*` (10 entries, catalog only) | private | NOT IMPLEMENTED on main; status block and its label mapping owned by PR #2096 (gate 2) | Raw values from [`store` access policy](../../internal/store/dashboard_access_policy.go) | `TestDashboardData` (catalog only) |
| T12 | Access explanation (backend `Message` of a member request) | Backend literals in [`dashboardsetup/access.go`](../../internal/dashboardsetup/access.go); renderer [`renderAccessExplanation`](../../internal/chat/dashboard_access_explanation.go) | `dashboard.access.queue_full`, `.recorded`, `.superseded`, `.authorization_changed`, `.configuration_changed`, `.intent_changed`, `.approved`, `.terminal`, suffixes `.listener_not_ready`, `.deferred`, `.delivery_unknown`, `.retry_exhausted` | private | NOT IMPLEMENTED: the formatter exists (#2116) but the member access-status producer does not call it (`dashboardDecision` uses it only for the fixed durable-decision text, T13); no stable backend message identifier (gate 1) | Backend literals in `access.go` | `TestAccessExplanationProducerBranches`, `TestAccessExplanationSuffixOrderKept`, `TestAccessExplanationOpaqueDecision`, `TestAccessExplanationRefusals` |
| T13 | Owner decision reply and its failure | [`dashboardDecision`](../../internal/chat/dashboard_decision.go) | `dashboard.decision.status`, `.unconfirmed`, `.durable` | private (the deciding owner) | Wrapper WIRED (#2078, #2289); a language error falls back to the English literal. The `decision` value is the raw state (label NOT IMPLEMENTED, T8) | Literals in `dashboardDecision`; backend literal in [`decisions.go`](../../internal/dashboardsetup/decisions.go) | `TestDashboardDecisionLanguage`, `TestDashboardDecisionLanguageFailedDM`, `TestDecisionStatusMessageMatchesCatalog` |
| T14 | Owner notice of a new member request | [`configureDashboardAccessNotices`](../../cmd/hataori/dashboard_access.go) → [`DashboardOwnerNoticeText`](../../internal/chat/dashboard_owner_notice_text.go) | `dashboard.owner.notice` | owner | WIRED (#2117) | `sources.json` | `TestDashboardOwnerNoticeText`, `TestDashboardOwnerNoticeLanguage`, `TestDashboardOwnerNoticeLanguageCurrentOwner`, `TestDashboardOwnerNoticeLanguageRevalidates`, `TestDashboardOwnerNoticeLanguageRefusesInvalidLanguage`, `TestDashboardOwnerNoticeLanguageDeliveryOutcomes`, `TestDashboardOwnerNoticeLanguageRenderedByteLimit`, `TestDashboardOwnerNoticeLanguageInputByteLimit` |
| T15 | Dashboard command and option descriptions | [`prepareCommandDescriptions`](../../internal/chat/command_descriptions.go) | `command.description.dashboard*` in `command.json` | n/a | Outside #1733: excluded by `sources.json` (parent #1643 defers command descriptions); no production caller | Command registration | `TestCommandDescriptionsCatalogAndEnglishParity` |

## Language checks

Each check applies to every WIRED row (T1–T4, T6, T7, T13, T14). When a NOT
IMPLEMENTED row is wired, it joins these checks; until then its row is NOT RUN
with the gate number. PASS only when every observation holds; FAIL when any
contradicts it.

| Check | Requirement | Source | Input | Observation required for PASS | Existing focused test / missing check |
| --- | --- | --- | --- | --- | --- |
| E1 default English | English byte-identical with no preference | `ResolveLanguage` returns `en`; `sources.json` | `L-none`; each row's triggering command | Each delivered text equals the English baseline of its row byte for byte (including newlines and the two-newline join before route help) | `TestDashboardDataOriginalFormats`, `TestDashboardDataEnglishAndInventory`; per-row English assertions in the tests of T1–T14. No single end-to-end English capture across all rows: **missing** |
| E2 explicit `en` | Same as E1 | `ResolveLanguage` | Top-level `"language": "en"` | Output byte-identical to E1 | Partial: `TestDashboardLocalSetupMessageLanguage` (`explicit-en`), `TestDashboardOwnerNoticeLanguage` (instance `en`). Explicit `en` across every WIRED row: **missing** |
| J1 Japanese | Japanese covers each text | Catalog `ja` | `L-ja` | Each private and public text is the `ja` entry with the same parameters; no English sentence remains except quoted command syntax, IDs and values | Tests of T1–T4, T6, T7, T13, T14 (Japanese cases) |
| J2 per-person override | Private text follows the person, public text follows the channel | `MessageLanguage`, `ScopeLanguage` | `L-ja-en` and `L-en-ja`, requester in `S` | Private replies (T1, T2, T4, T6 private, T7, T13) are in the requester's language; public answers (T3, T6 forbidden) are in the channel's language; T14 is in the owner's language, not the requester's | `TestDashboardPrivateTextFollowsTheRequesterNotTheChannel`, `TestDashboardSetupLanguage`, `TestDashboardOwnerNoticeLanguage` |
| J3 unknown backend text | Unknown text is passed on, not interpreted | `localDashboardSetupMessage`, `renderAccessExplanation` | `B-unknown` in `L-ja`; a terminal decision text not in the catalog | `backend-opaque-2486` appears verbatim; no state, grant or readiness is derived from it; an unknown explanation kind renders nothing and the caller keeps the backend text | `TestLocalDashboardSetupMessageUsesStateOnly`, `TestAccessExplanationOpaqueDecision`, `TestDashboardSetupExplanationRefusesUnknownKind` |
| J4 exact fields | Reference, version and other values are copied, never translated | Catalog parameters; producer validation in [`validDashboardHost`](../../internal/chat/dashboard_guidance.go) | (a) catalog substitution: `R`, `V`, listen value, quoted scope, requester and identity, route, trigger, link, each containing `{{`, `$`, `<&>`, CJK and emoji; (b) producer: a valid host label (`[A-Za-z0-9._-]`) and an invalid one containing the same characters | (a) Each value appears byte-identical in `en` and `ja` output, as many times as in the English baseline of its row (the trigger twice in setup help), and is never evaluated as a template; (b) the valid label appears byte-identical; the invalid label is omitted in both languages, as in English | (a) `TestDashboardDataLiteralSubstitution`, `TestDashboardDataExamples`; (b) `TestDashboardLinkTextInLanguage` (its invalid host-label cases) |
| J5 text grants nothing | Language does not change authorization | `Granted`, `Ready`, `Version`, receipts | Repeat A1–A10 below in `L-none` and `L-ja` with the same fake control API script | The sequence of control calls, `SignInLink` call count, grants, receipts, owner-notice outcomes and stored rows (excluding rendered text) are identical across languages; a backend `Message` that reads as approval with `Granted: false` yields no link | Per-path tests count `SignInLink` calls; a cross-language comparison of the same script is **missing** |
| J6 invalid language | Unsupported language refuses, never guesses | Config loading; `ResolveLanguage` | `"language": "fr"` at top level, on a person, on a scope | Loading fails with the exact key and without echoing the value; the owner notice with an unresolvable language reports `not_delivered` | [`docs/configuration.md`](../configuration.md#people) contract; `TestDashboardOwnerNoticeLanguageRefusesInvalidLanguage` |

## Authority and delivery cases

Each case is run in `L-none` and `L-ja` (and in `L-ja-en` where it names a
requester). The language observation is J1/J2 for the texts the case produces;
the authority observation must be identical in both languages (J5). Authority
itself is accepted by the procedures linked in the last column, not here: a
PASS here records only that localization kept the authority outcome unchanged.

| Case | Situation | Input | Observation required for PASS | Gates | Existing focused test / authority procedure |
| --- | --- | --- | --- | --- | --- |
| A1 owner | `O` asks for a link with a ready local listener | `dashboard` command in `S` | Exactly one link containing `K` reaches `O`'s direct conversation in `O`'s language (T1); one delivery receipt; deferred response dismissed | 6 | `TestDashboardDeliveryFinishesWithoutResending`, `TestDashboardPrivateHelpAndLinkLanguage` |
| A2 member pending | `M` requests access; owner not yet decided | `dashboard request` in `S` | `M` gets private pending status (T9, T12) in `M`'s language; `O` gets T14 in `O`'s language; no link; no grant | 1, 2, 3, 6 | `TestMemberDashboardFakeDaemonPrivateNoticeRestartAndNoGrant`; authority: #1149 |
| A3 non-owner decision | `M` or `N` tries approve/deny/revoke | Decision action with `R`, `V` | T13 `unconfirmed` (or T2 `request_access`/T3 `forbidden` for a link) in the right language; request state unchanged | 3, 6 | `TestMemberDecisionRequiresCurrentOwnerClassIdentityScopeAndVersion`; `TestDashboardGuidanceDoesNotGrantARecognizedNonOwner` |
| A4 denied | `O` denies `R`/`V`, then `M` resumes | `deny`, then `request-resume` | T13 status in `O`'s language; the decision is shown as the `dashboard.state.denied` label of that language once T8 is wired (gate 1), and the typed backend state stays `denied` in every language; `M`'s resume yields no link and a terminal explanation (T12, gate 1) | 1, 2, 3, 6 | **Missing:** no existing test resumes or mints from a denied request (`TestMemberGrantDescriptorAndMintCallerAreNotBearerPermissions` denies a request but then checks only a caller without a grant) |
| A5 revoked | `O` approves then revokes, then `M` resumes | `approve`, `revoke`, `request-resume` | No link after revocation; the same in both languages | 1, 2, 3, 6 | `TestMemberDecisionPersistsExactApprovalAndTerminalRevocation`, `TestMemberDecisionFakeDaemonPrivateApproveResumeRestartAndRevoke` |
| A6 pending vs ready | Approved, selected listener stopped; then started | `request-resume` twice | First: no link, T2 `approval_unavailable` or T12 `listener_not_ready`; second: exactly one link (T1) after a fresh grant check | 1, 2, 3, 4, 6 | English: `TestMemberDecisionFakeDaemonPrivateApproveResumeRestartAndRevoke` (approved, unready resume mints nothing; after the listener starts, one member link). Localized comparison: **missing**. Local setup analogues: `TestSetupFakeDaemonRechecksAccessAndListenerBeforeMint`, `TestSetupFakeDaemonDefaultLinkNeedsAnObservedLocalListener`, `TestDashboardSetupLanguage` (its `resume-*` cases) |
| A7a stale decision | `O` decides with an old `V` | `approve`/`deny`/`revoke` with `R` and a superseded `V` | Refused; T13 `unconfirmed` in `O`'s language; request state unchanged; no link | 3, 6 | `approve` on an old version: `TestMemberDecisionRequiresCurrentOwnerClassIdentityScopeAndVersion`. Stale `deny` and `revoke`: **missing** |
| A7b stale reference resume | `M` resumes naming an explicit superseded `R` (`dashboardAccess` sends no version; an explicit reference selects that stored request) | `request-resume R` after a newer request replaced `R` | No link; T12 `superseded` (gate 1) | 1, 2, 3, 6 | `TestMemberRequestPersistsDeduplicatesAndVersionsChangedIntent`, `TestMemberGrantSupersededApprovalIsForbidden` |
| A7c latest-request recovery | `M` resumes without a reference | `request-resume` with no `R` | The latest request of `M` in the current scope is used (`LatestAccessRequest` in [`access.go`](../../internal/dashboardsetup/access.go)), not an older one; its outcome is that request's outcome in `M`'s language | 1, 2, 3, 6 | English, `request-status` without a reference: `TestMemberDashboardRequesterDMFailureHasSafeHintAndResume`. Backend latest-request selection: `TestMemberRequestPersistsDeduplicatesAndVersionsChangedIntent`. A chat-level, localized reference-less `request-resume` after a newer request: **missing** |
| A7d authorization changed | After approval, `M` is removed from `people[]` or from the scope, or the owner changes; then `M` resumes. An unrelated configuration edit (listener, whitespace) is the control and must keep the approval | Edit `people[]` / scope / owner; separately an unrelated edit | Authority edit: no link, T12 `authorization_changed` (gate 1) or T9 `forbidden`; restoring the configuration does not revive the grant. Unrelated edit: approval kept, one link when ready | 1, 2, 3, 6 | `TestMemberRequestChangedAuthorizationPreservesObservedDelivery`, `TestMemberGrantRemovalCannotReviveAfterConfigurationIsRestored`; control: `TestMemberDecisionSurvivesListenerAndUnrelatedConfigurationChanges`; setup analogue `TestSetupStaleConflictAndRacingEditorPreserveConfiguration` |
| A8 restart/resume | Daemon restarts between request, decision and resume, with `L-ja-en` | Restart the fake daemon at each step | Language selection after restart is the same as before; no duplicate owner notice; a delivered command is not re-minted | 1, 2, 3, 6 | English only: `TestMemberDashboardFakeDaemonPrivateNoticeRestartAndNoGrant`, `TestMemberRequestCrashRetainsUncertaintyWithoutDuplicateNotice`. Localized restart across a person override: **missing** |
| A9a requester link or status delivery fails | The requester's direct message with a link (T1) or an access status (T9) fails | Fake driver refuses `OpenDirect` or `Post` for the requester | Owner link: T3 `dm_failed`; member link (`sendDashboardLinkWithGrant`) and access status: T10 hint; in the channel's language, without `K`, `R`, `V` or the private text; no `dashboard-delivered:` receipt for that command | 2 for T10, 6 | Owner link: `TestDashboardFailuresAnswerTheRequester`; member link: `TestMemberDecisionFakeDaemonPrivateApproveResumeRestartAndRevoke`; access status: `TestMemberDashboardRequesterDMFailureHasSafeHintAndResume` |
| A9d help delivery fails | The private help answer (T4) fails | Fake driver refuses `OpenDirect` or `Post` on a help request | The public T5 answer in the channel's language, without the private help text; no receipt. On main T5 is an English literal, so this case stays NOT RUN | 1, 6 | `TestDashboardWrongListenerAndRejectedHelpAreSafe` (English, safety only) |
| A9b owner notice fails | The owner notice (T14) fails; the requester's private status succeeds | Fake driver refuses the owner's `OpenDirect` or `Post` only | Outcome `not_delivered`/`owner_unreachable`/`delivery_unknown` stored without notice text; the requester's status is delivered privately and the `dashboard-delivered:` receipt is stored | 1, 2, 3, 6 | `TestMemberDashboardOwnerDMFailuresRemainPrivateAndBounded` |
| A9c owner decision reply fails | The deciding owner's direct message (T13) fails | Fake driver refuses the owner's `OpenDirect` or `Post` on a decision | T10 hint with `request-review` recovery in the channel's language; the durable decision is kept; no `dashboard-delivered:` receipt for that command | 2, 3, 6 | `TestDashboardDecisionLanguageFailedDM`, `TestMemberDecisionFailedApprovalDMKeepsDurableGrantAndTruthfulRecovery` |
| A10 local setup | `O` plans, applies, restarts and resumes local setup | `plan`, `apply R V`, restart, `resume R` | T6/T7 in `O`'s language with exact `R`/`V`; a ready resume mints one link only after a second status with the same `V`; a changed `V` renders `dashboard.setup.changed` and no link | 6 | `TestDashboardSetupLanguage`, `TestSetupLifecyclePersistsAndRequiresAnObservedListener` |

Owner remote routes are prepared in
[dashboard-owner-private-route-acceptance.md](dashboard-owner-private-route-acceptance.md)
(#1320). Member route resume (#1321) has no prepared procedure at this
baseline. Neither is claimed here.

## Sign-in link canary

`K` is the only value a run tracks. The link source returns a link containing
`K`; error paths inject `K` into the error text and the link as well, as the
existing fixtures do. PASS for every case above also requires the observations
below; one occurrence of `K` outside the requester's direct conversation is a
FAIL.

| Seam | Observation | Existing check | Gap |
| --- | --- | --- | --- |
| C1 channel | No post or command answer in `S` contains `K` | `assertNoLinkMarker` in [`dashboard_link_language_test.go`](../../internal/chat/dashboard_link_language_test.go), `assertNoSetupMarker` in [`dashboard_setup_language_test.go`](../../internal/chat/dashboard_setup_language_test.go) | Not applied to the decision and access paths (T9–T13) |
| C2 durable outbox and notices | No `chat_notices` or outbox row contains `K`. Rows a case expects (the `dashboard:` and `dashboard-delivered:` receipts, the failure hint of A9a/A9c) are allowed and are checked for `K` like any other | Same helpers scan every SQLite table of the test store | — |
| C3 database | No column of any table contains `K`; the database file and its WAL/journal bytes do not contain `K` | Table scan above | **Missing:** a byte scan of the database file, WAL and journal; a scan of the store used by `dashboardsetup` in the fake-daemon flows of `cmd/hataori` |
| C4 logs | No log line contains `K`, `#t=` or the private host label | Same helpers (`f.log`) check the fixture's link marker only, not `#t=` or the host label; `r.logs` checks in [`dashboard_decision_flow_test.go`](../../cmd/hataori/dashboard_decision_flow_test.go) and [`dashboard_access_flow_test.go`](../../cmd/hataori/dashboard_access_flow_test.go) | **Missing:** a daemon process's stdout/stderr and log file; driver transport logs |
| C5 direct conversation | In a step that delivers a link (A1, A6 second resume, A7d unrelated-edit control, A8 first successful resume (a replay after restart delivers none), A10 ready resume, and any A7c resume whose latest request is approved and ready), `K` appears exactly once per delivered link, only in the requester's direct conversation; in every other case it appears zero times | Mint and post counts: `TestDashboardDeliveryFinishesWithoutResending`; the link exactly once in the delivered text: `TestDashboardPrivateHelpAndLinkLanguage` | — |
| C6 owner notice and failures | No owner notice, decision reply, failure hint or stored delivery outcome contains `K` | `TestMemberDashboardOwnerDMFailuresRemainPrivateAndBounded` (owner error text) | Not asserted with a link canary in `ja` |
| C7 events and protocol | No control event and no control-socket response other than the authorized `SignInLink` response contains `K`; that response reaches only its caller ([protocol](../protocol.md)) | None found | **Missing** observation seam |
| C8 deferred interaction | A deferred command response is settled without `K` after a failed direct message | Success and duplicate acknowledgement (`TestDashboardAcknowledgementDeliveryAndDismissal`), cleanup retry (`TestFinishCommandGoneExpiredAndRetry`), both in `internal/surface/discord` | **Missing**, as recorded in the owner private-route procedure (F11) |

This document adds no fixture or test for the missing seams.

## Requirement trace

| #2486 criterion | Where | Evidence field |
| --- | --- | --- |
| Inventory with producer, catalog ID, language selection, wiring and English baseline; uncovered integration NOT IMPLEMENTED | Inventory T1–T15 | Record column "Inventory row checked against tested revision" |
| Japanese and byte-identical English checks, per-person override, unknown backend text, exact reference/version, no authorization from text | E1, E2, J1–J6 | Record columns "Language" and "Result" |
| Binary owner/member, denied/revoked, pending/ready, stale, restart/resume, failed private delivery cases with links to authority procedures | A1–A10 | Record column "Authority outcome identical across languages" |
| Synthetic-link canary for channel, outbox, database and logs, with missing seams; PR #2096 and #1149/#1320/#1321 preserved | C1–C8; gates 2–4 | Record column "Canary seams" |
| One added document; source reference, binary observation and evidence field per requirement; blank record NOT RUN | This file; record below | Record header |

## Blank evidence record

Copy one record per future run. Every result starts NOT RUN. Use the synthetic
aliases above; never paste links, tokens, real names or IDs.

Tested revision: — · Fake or isolated instance: — · Gates present: — ·
Canary `K` suffix: (private, not published)

| Case | Language | Inventory row checked against tested revision | Authority outcome identical across languages | Canary seams (C1–C8) | Result |
| --- | --- | --- | --- | --- | --- |
| E1 default English | `L-none` | — | n/a | — | NOT RUN |
| E2 explicit `en` | `en` | — | n/a | — | NOT RUN |
| J1 Japanese | `L-ja` | — | n/a | — | NOT RUN |
| J2 per-person override | `L-ja-en`, `L-en-ja` | — | n/a | — | NOT RUN |
| J3 unknown backend text | `L-ja` | — | — | — | NOT RUN |
| J4 exact fields | `en`, `ja` | — | n/a | — | NOT RUN |
| J5 text grants nothing | `L-none`, `L-ja` | — | — | — | NOT RUN |
| J6 invalid language | `fr` | — | — | — | NOT RUN |
| A1 owner | — | — | — | — | NOT RUN |
| A2 member pending | — | — | — | — | NOT RUN |
| A3 non-owner decision | — | — | — | — | NOT RUN |
| A4 denied | — | — | — | — | NOT RUN |
| A5 revoked | — | — | — | — | NOT RUN |
| A6 pending vs ready | — | — | — | — | NOT RUN |
| A7a stale decision | — | — | — | — | NOT RUN |
| A7b stale reference resume | — | — | — | — | NOT RUN |
| A7c latest-request recovery | — | — | — | — | NOT RUN |
| A7d authorization changed | — | — | — | — | NOT RUN |
| A8 restart/resume | — | — | — | — | NOT RUN |
| A9a requester link or status delivery fails | — | — | — | — | NOT RUN |
| A9b owner notice fails | — | — | — | — | NOT RUN |
| A9c owner decision reply fails | — | — | — | — | NOT RUN |
| A9d help delivery fails | — | — | — | — | NOT RUN |
| A10 local setup | — | — | — | — | NOT RUN |

Record each missing gate by number as the reason a case stayed NOT RUN, and
mark a row whose producer is still NOT IMPLEMENTED as NOT RUN with gate 1 or 2.
Publish only the scrubbed record under #1733, separating observations of the
integrated path from the existing focused tests listed above. This preparation
supplies no captures, observations or maintainer decision.
