# Localized login notice and secret-exclusion acceptance

Preparation for [#2471](https://github.com/yousan/hataori/issues/2471),
mapping [#1731](https://github.com/yousan/hataori/issues/1731). Inspected main:
`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32` (2026-12-14).
This is a source inventory and an unexecuted acceptance procedure. Every evidence
row below is **NOT RUN**. Existing tests are references, not results of this
procedure; a missing integrated check is **NOT IMPLEMENTED**.

The boundaries are [overview §4.7](../design/overview.md#47-login-alert-and-relay)
and [§5.2](../design/overview.md#52-chat-front-end-and-surface-driver).
[#1918](https://github.com/yousan/hataori/issues/1918),
[#2114](https://github.com/yousan/hataori/issues/2114) and
[#2238](https://github.com/yousan/hataori/issues/2238) supplied merged version
delivery, in-memory login composition and partial login delivery wiring.
They do not establish complete parent acceptance.

## Isolation and language fixtures

Use a new disposable store and state directory per case, fake chat driver,
fake relay/agent, captured logger, and distinct synthetic owner/non-owner
identities. Give two linked stopped threads to one outage and keep a second
outage separate. For worker integration, also distinguish machine, agent and
configuration directory, including equal directory strings on two machines.
Use fixture clocks/deadlines and fake delivery errors rather than provider login.
No live message, provider command, existing credential, secret read, deployment,
runtime change or test change is part of this document's delivery.

Private notices select the configured owner through
[`MessageLanguage`](../../internal/chat/language.go), independently of
authorization. Repeat every applicable row in the branch inventory with these
settings; compare complete text, recipient and action token, not just a Japanese
substring. Shared restored-thread messages use the shared presentation boundary
and must not expose a person's private language override to a shared conversation.

| Case | Instance language | Owner override | Expected private text |
| --- | --- | --- | --- |
| L0 | unset | unset | Existing English bytes |
| L1 | `en` | unset | Existing English bytes |
| L2 | `ja` | unset | Japanese |
| L3 | `en` | `ja` | Japanese |
| L4 | `ja` | `en` | Existing English bytes |
| L5 | unset | `ja` | Japanese |

Give a non-owner and a shared scope the opposite language to the expected
owner language. Changing either must not change a private notice. Login
fallback on an unreadable/invalid language is English; version rendering
returns an error and leaves the notice retryable. Do not treat these different
error paths as permission to change outage identity or authorization.

## Parent criterion map

| #1731 criterion | Isolated setup and action | Binary expected result | Observation point / cases |
| --- | --- | --- | --- |
| 1: every login DM branch and version outage; Japanese, unchanged English, override wins | Run L0–L5 through each B row below, using the same opaque inputs and contrasting non-owner/scope languages | Every Japanese case equals its recorded Japanese expectation; every English case equals an independent pre-catalog baseline; only the owner's override controls private text | Fake driver's owner DM posts/edits and serialized requests; B1–B12, V1–V3; S1–S4 |
| 2: links/codes only in ephemeral memory/direct delivery; no durable secrets | Supply independent synthetic link, display-code, inbound-code and error-detail markers through code-back and device flows; scan before/after each lifecycle transition | Markers positively observed at the permitted live sink; zero occurrences in every durable sink, other recipient or diagnostic sink | P1–P5, full store/file inventory and captured logs, not just the rendered text |
| 3: one notice per outage, refusal/no-code/timeout/restart/no resend; captured driver limits | Repeat outage events, add stopped threads, refuse input, expire, reconstruct components, restore, inject delivery errors and reconnect; render Japanese label through captured driver boundary | One known outage alert is edited in place, no unauthorized relay input, no old secret replay and no failed turn automatically resent; labels preserved within driver limits | B1–B12, V1–V3, D1–D3; driver call counts, relay/agent input counts, outage/ref rows |
| 4: recipient/exclusion controls fail; protocol version/goldens if needed | In a separate disposable implementation checkout, remove one selection or secrecy guard at a time, run its exact baseline selector, then restore and rerun | Baseline passes, mutation causes the intended assertion failure, restoration passes; a zero-match or unrelated failure is not evidence | N1–N5; source diff/hash and assertion location. Any future wire/event change follows [protocol rules](../protocol.md); this document changes no protocol |

## Login branch inventory

Source: [`login.go`](../../internal/chat/login.go) (`loginMessage`,
`loginPresentation`, `LoginUpdate`, `direct`, `Choice`, `loginEvent`,
`runLogins`, `showOutage`) and
[`login_text.go`](../../internal/chat/login_text.go). The
[`login.json` catalog](../../internal/chat/textcatalog/data/login.json),
[`source inventory`](../../internal/chat/textcatalog/testdata/login/inventory.json)
and [examples](../../internal/chat/textcatalog/testdata/login/examples.json)
include text assets for branches that are not wired yet.

Selectors S1–S9 below refer to existing tests on the inspected main. An existing
English behavioral test does not prove Japanese integration or every L case.

| ID / branch | Fixture setup and action | Binary expected result and observation | Coverage / missing integration |
| --- | --- | --- | --- |
| B1: initial DM, stopped threads, config directory, overflow | Open one outage; stop a second thread; separately create 17 stopped threads; repeat event and reconstruct front end using same store | One owner alert, edits rather than a second alert; first 15 names plus correct overflow count; directory verbatim; unchanged outage token; owner language | S1, S2. L5 and contrasting scope/non-owner variants need integrated coverage |
| B2: relay disabled | Use nil relay and open outage | Owner still receives localized host-login guidance, no link/button | S1, S3 |
| B3: code-back link, optional display code | Update live flow with link, deadline, `NoCode=false`; test both empty/nonempty display code | Only owner DM contains link/code once; UTC deadline and send-code instruction; same button token | S1, S2. Display-code plus code-back delivery combination needs a dedicated integrated check |
| B4: device / no-code-back | Update with link, display code, `NoCode=true`; send a code-shaped owner DM | Localized automatic-completion guidance; displayed code goes nowhere back to relay | S1, S3; no-code rejection reply is still English in `direct()` |
| B5: refused code, retry | Start waiting flow, submit rejected code, inject `Refused`, then submit next code | Localized refusal in owner DM replying to outage message; still waiting; next input goes only to same relay target | S1, S3; full localized code-routing integration remains with parent |
| B6: failed login / expired deadline | Inject `Failed` (empty and multiline detail) or `Expired`; reconstruct front end from same store after clearing live flow | Correct localized failure/expiry and fresh-link button; no old link/code; persisted `ended` is outcome only, no detail or secret | S1, S3, S6. Localized restart/failure matrix and timer-to-localized-DM integration are NOT IMPLEMENTED as a combined check |
| B7: success / restored elsewhere | Inject `LoggedIn` or `Restored`; emit matching `login_restored` event | Live flow discarded; closed owner alert has localized restored text and no button; `LoggedIn` reply localized, `Restored` creates no extra success reply; linked threads told to resend manually; zero automatic input | S1, S3, S6. S3 already asserts English manual-resend guidance and zero agent input. `loginEvent` shared restored line remains English; localized shared wiring and its combined language/no-resend assertion are NOT IMPLEMENTED |
| B8: no waiting flow, empty/invalid code, absent relay | Owner sends code with no waiter, whitespace/nonprinting input, or relay removed after wait began | No code forwarded; appropriate private refusal, no secret logged | S2, S3. Composer has localized `login.direct.*` assets; `direct()` replies still English: Japanese integration NOT IMPLEMENTED |
| B9: multiple waiters / reply selection | Two outages of same agent with distinct links; send bare code, then valid replies to each outage. Separately keep exactly one current waiter and submit unrelated, unknown and stale reply refs; contrast with an explicitly correct reply to that waiter | Bare ambiguous code refused; valid reply goes only to its exact waiting outage. With one waiter, correct ref delivers once, each unrelated/unknown/stale ref causes zero relay/agent calls; ambiguity must not mask missing ref validation | S3 establishes older two-outage behavior only. Main may fall through to the sole waiter for an unresolved ref; exact ref rejection and worker integration remain owned by #1109, NOT IMPLEMENTED on inspected main |
| B10: reply lookup error / relay code error / new-link error | Separately inject an `outages(...)` DB read error when processing an owner's reply with `ReplyTo`, a fake `Code` error, and a fake `Start` error; include synthetic marker in adversarial error detail; repeat L0–L5 | Private error follows owner language; zero marker in logs/durable data; no retry of code. Reply-lookup failure returns before relay/agent invocation: both call counts remain zero | S2 covers composer text only. `direct()` has separate English `The code was not taken: …` branches for reply lookup and relay errors; `Choice` also concatenates English. These paths log the errors; adversarial-error secrecy and localized delivery checks are NOT IMPLEMENTED |
| B11: button and authority refusals | Press fresh/legacy token as owner; malformed token, non-owner, bot DM, disabled relay; reopen after restart | Only authorized valid press starts intended flow; ignored branches emit safe reason metadata, no secret or unauthorized DM; new link requires explicit press | S3, S6. Existing silent refusal branches need no invented translation; real worker authority binding stays with #1109/#1013 |
| B12: undeliverable / uncertain direct delivery | Fail `OpenDirect`, `Post`, `Edit`; separately simulate remote acceptance followed by lost acknowledgment, and DB ref-write failure; restart/reconnect | Safe diagnostic only; no secret in durable queue/error. Old link/code must not be replayed after restart; no automatic resubmission of a code or failed thread input | S3 covers undeliverable alert only. Failure/uncertainty/restart marker matrix is NOT IMPLEMENTED. Retry of an alert is distinct from replay of a secret; exactly-once remote receipt cannot be inferred from a failed acknowledgment |

For B12 record attempted posts, acknowledged posts and the fake remote sink's
accepted message IDs/copies separately, including remote acceptance before a
lost acknowledgment or DB ref-write failure. More than one accepted alert copy
for an outage fails exactly-once acceptance even if only one is acknowledged.
`showOutage` retries direct delivery with stable key `login.<outage>` and persists
only the message reference after posting; the key alone does not prove remote
deduplication. An acknowledgment/reference-write gap is not proof of exactly-once
delivery, and never justifies adding a link/code to the outbox or a replay record.
Record any resulting acceptance failure rather than silently weakening the
criterion. Restart with a durable known reference must edit that same alert.

## Version notices and English compatibility

[`version_notice.go`](../../internal/runner/version_notice.go) passes structured
`UnverifiedCLI` data; [`version_text.go`](../../internal/chat/version_text.go)
selects owner language and calls the durable `TellOwner` path.
[`configureVersionNotices`](../../cmd/hataori/version_notice.go) fans out to
front ends that have an owner identity, with independent timeouts. These notices
contain version facts, not login secrets: durable keyed delivery is allowed for
them only. Do not route a login link/code through that path.

| ID | Setup and action | Binary expected result / observation | Coverage gap |
| --- | --- | --- | --- |
| V1: confined version outage | Repeat same mismatch on launch/resume, reconstruct notifier/store, fail one destination, restore verified version, then recur | One keyed outbox notice per episode/client, retries don't duplicate the reachable owner's notice; recurrence gets a new episode/key; no login outage created | S4/S5. S5 uses English only and skips non-Linux; combined L0–L5 episode integration remains NOT IMPLEMENTED |
| V2: opaque version inputs | Deliver all five committed raw-input examples under L0–L5 | Default English equals independent `fmt.Sprintf` oracle byte for byte; installed/verified quoted exactly once; empty, non-ASCII, quote/control and template-like inputs literal; Japanese says confined launch refused | S4/S7. No version parsing, substitution evaluation or translated parameter values |
| V3: unchecked CLI / rendering failure | Emit unchecked-version notice; repeat version and restart notifier, then change to another unchecked version; separately invalidate selected language/catalog in disposable fixture and restore it | Existing unchecked guidance in owner language; checked version queues zero notices, same unchecked version queues once across restart, another version queues once more; render error queues no malformed text or secret, remains retryable, then delivers with same key | S4 checks default and person-ja unchecked text; S10 checks default-English version/restart deduplication. Complete language/retry matrix is NOT IMPLEMENTED |

Preserve [#1726's recorded handoff](https://github.com/yousan/hataori/issues/1731#issuecomment-7452709853)
and the independent oracle in
[`version_data_test.go`](../../internal/chat/textcatalog/version_data_test.go)
and its [inventory README](../../internal/chat/textcatalog/testdata/version/README.md).
The handoff described extracting `text := fmt.Sprintf(...)` from the old runner.
On the inspected main, that source-shape dependency has already been replaced
with constant `versionEnglishFormat`, checked against the recorded README.
Keep this independent baseline: do not derive expected English from the catalog.
The chat caller uses `strconv.Quote` once for each raw installed/verified version;
the agent is raw. Retain missing-language/placeholder negative controls and
[`examples.json`](../../internal/chat/textcatalog/testdata/version/examples.json).
Pin/update/reopen words are preserved notice text, not authorization to perform
those operations during this preparation.

## Secret-marker checks

Create distinct ASCII markers for link query state, displayed device code,
owner-submitted code, and refusal/error detail. Use a reserved example-domain
URL and fake input only. Keep markers in the test process; report sink names,
counts and assertion IDs, not secret-bearing payload dumps. An intentionally
marked error tests diagnostics too; a successful render alone proves nothing.

| ID / sink | Setup and action | Binary expected result and observation |
| --- | --- | --- |
| P1: allowed ephemeral path | Send link/display-code update, then owner code while correct flow waits | Positive marker count at owner DM `Post`/`Edit`, in-memory flow and selected live relay input only. No channel/other-person sink contains any marker. The direct service message is the allowed recipient copy, not an application durable replay record |
| P2: outbox and database | Snapshot before and after update, code, refusal, expiry/failure, restoration and restart | Zero markers in `chat_outbox.message`, all `chat_logins` fields, `inbox.data`, `events.data`, and every other text/blob column of all fixture tables. Check SQLite DB/WAL/journal bytes before checkpoint/close and after reopen too; an unreadable/missing expected sink fails the check |
| P3: event/log/file persistence | Capture event stream, structured/default logs, delivery error diagnostics and fixture state tree during every P2 step | Zero raw or JSON-escaped markers in events, logs, session output, worker receipts, spool/replay/diagnostic files. Decode structured/encoded representations (including base64) where used; plain substring checks cannot exclude encoded persistence |
| P4: lifecycle / delivery uncertainty | With marked flow live, expire/cancel, disconnect, restart main/front end or worker; inject definitive failure and accepted-but-unacknowledged delivery; reconnect without a press | Zero replay of any old code/link into a new driver/transport/process; no stored code/link; fresh explicit press creates a new attempt with new markers. Existing owner DM need not be deleted. Durable outcome/ref metadata is allowed; secret persistence is never a recovery mechanism |
| P5: command/worker boundary | In the eventual integrated fake-worker fixture, inspect command arguments, attempts and matching machine-agent-directory outage closure | No markers in argv or durable receipts; only selected waiting attempt gets inbound marker; clean success/status closes only matching outage, no automatic failed-turn resend |

Existing S1 scans selected columns and captured front-end logs, including
`chat_logins.ended`/`agent`; S2 checks composer diagnostics; S3 scans older
selected store columns. None establishes the complete all-table/raw-file,
encoded, adversarial-error or uncertain-delivery matrix above. Those expanded
checks and the complete localized worker path are NOT IMPLEMENTED here.
S6's `TestLoginThroughTheRelay` additionally scans the fixture state tree after
checkpoint, served events and the log on successful code-back completion. That
existing unlocalized scan does not cover the full lifecycle/failure matrix.

## Captures, focused selectors and gaps

All commands below are future reference selectors, not an execution log.
Run from repository root with `GOMAXPROCS=4 go test -p 1 -count=1`, the listed
package and `-run '<expression>'`; use `-v` to verify intended tests actually
matched. No `TestRealLogin`, live provider, real chat or tmux test is requested.
Local execution is limited to touched packages; this documentation-only PR
touches none. CI and the landing owner retain their wider gates.

| Selector | Package and exact anchored expression | Reference source / what it establishes |
| --- | --- | --- |
| S1 | `./internal/chat` `^(TestLoginOutageMessageLanguage|TestLoginOutageThreadOverflowLanguage|TestLoginRepliesLanguage|TestLoginLanguageFallsBackToEnglish|TestLoginLanguageSecretsStayInTheDirectConversation)$` | [Login language fixtures](../../internal/chat/login_language_test.go): L0–L4, selected branches and selected durable sinks |
| S2 | `./internal/chat` `^(TestLoginTextCommittedExamples|TestLoginTextEnglishMatchesProducer|TestLoginTextReplies|TestLoginTextJapaneseOpaqueValuesAndThreadBound|TestLoginTextSecretsStayInMemory)$` | [Composer tests](../../internal/chat/login_text_test.go): in-memory rendering, English baseline, literal values, bounded names, diagnostics |
| S3 | `./internal/chat` `^(TestOneDirectMessagePerOutage|TestAtMostFifteenThreadsAreNamed|TestTheOwnersCodeGoesToTheRelayAndTheLinkStaysInTheDirectConversation|TestDirectMessagesThatAreNoCode|TestExpiredLinkKeepsItsButtonAlsoAfterARestart|TestRelayOffStillSendsTheAlert|TestUndeliverableAlert|TestARefusedCodeAndTheNextOne|TestDeviceLoginMessage|TestTwoLoginsOfOneAgent)$` | [Behavior fixtures](../../internal/chat/login_test.go): existing English alert/reply/outage/restart behavior, not complete new worker binding |
| S4 | `./internal/chat` `^(TestUnverifiedCLINoticeLanguage|TestUncheckedCLINoticeLanguage)$` | [Version delivery tests](../../internal/chat/version_text_test.go): owner selection, exact delivered text |
| S5 | `./cmd/hataori` `^TestConfinedVersionRefusalTellsOwnerOnce$` | [Version integration fixture](../../cmd/hataori/version_notice_test.go): Linux-only version episodes, independent destinations/timeouts, restart and recurrence |
| S6 | `./internal/relay` `^(TestLoginThroughTheRelay|TestRefusedCodeAndWaitingGoesOn|TestCodeOnlyWhenAskedAndOneWord|TestOnlyTheOwner|TestTimeLimit|TestCleanEndWithoutLogin|TestOutageClosedElsewhere|TestRelaySwitchedOff|TestDaemonDeathEndsTheLogin|TestDeviceLogin|TestStartForAnOutageThatClosed)$`; `./internal/session` `^(TestLoginOutage|TestLoginOutageOfEachConfigDir|TestLoginOutageOfOneDirUnderTwoNames|TestLoginOutageSurvivesRestart|TestLoginOutagesOfDifferentMachinesDoNotJoinOrClose)$` | [Relay](../../internal/relay/relay_test.go), [session](../../internal/session/login_test.go), [machine isolation](../../internal/session/machine_login_test.go): existing authority/lifecycle/outage facts, not localized complete delivery |
| S7 | `./internal/chat/textcatalog` `^(TestLoginFamilyIsValid|TestLoginFamilyValidationCatchesBreakage|TestLoginParametersAreLiteral|TestLoginExamples|TestLoginSourceInventory|TestVersionCatalogExamples|TestVersionCatalogRejectsIncompleteData)$` | [Login data checks](../../internal/chat/textcatalog/login_data_test.go) and independent version oracle; includes missing translations and placeholder controls |
| S8 | `./internal/agent/codex` `^(TestLoginDecodeCapture|TestLoginLaunchAndCode)$`; `./internal/agent/claudecode` `^(TestLoginDecodeCaptures|TestLoginCode|TestParseStatusCaptures)$` | Existing real CLI capture decoders and input framing; does not prove a successful live login |
| S9 | `./internal/runner` `^TestRunnerHasNoTranslations$` | [Source boundary check](../../internal/runner/version_notice_text_test.go); runner passes facts rather than catalog text |
| S10 | `./cmd/hataori` `^TestUncheckedCLIVersionTellsOwnerOnce$` | [Unchecked-version integration fixture](../../cmd/hataori/cli_check_test.go): checked version is silent; same unchecked version stays deduplicated across restart; another unchecked version gets a new notice, in default English |

| ID | Committed driver/agent capture and selector | Planned check and explicit limit |
| --- | --- | --- |
| D1 | Discord [open DM](../../internal/surface/discord/testdata/v10/person/rest-open-direct.json), [post button](../../internal/surface/discord/testdata/v10/person/rest-post-button.json), [edit DM](../../internal/surface/discord/testdata/v10/person/rest-edit-direct.json), [press](../../internal/surface/discord/testdata/v10/person/gw-05-INTERACTION_CREATE.json). `./internal/surface/discord` `^(TestOpenDirectPostEdit|TestPressAfterRestart|TestButtonsLikeCapture|TestButtonPressCapture)$` ([direct](../../internal/surface/discord/direct_test.go), [choices](../../internal/surface/discord/choices_test.go)) | Replay captured response/envelope shapes offline; feed composed `新しいリンク` into outgoing request; assert exact label, unchanged token and owner DM target, label ≤80 runes. Current selectors validate captured shapes/English buttons, not this Japanese composer-to-driver integration: NOT IMPLEMENTED |
| D2 | Slack has no `internal/surface/slack/testdata` real service capture on inspected main. `./internal/surface/slack` `^(TestChoiceBlockCountsAndWireShape|TestChoiceBlockPreservesLiteralLabelsAndOpaqueTokens|TestChoiceBlockBoundsAndRefusals|TestBuildChoicePostContent|TestDispatchChoicePreservesPresses)$` ([block tests](../../internal/surface/slack/choice_blocks_test.go), [post tests](../../internal/surface/slack/choice_post_content_test.go), [dispatch](../../internal/surface/slack/choice_dispatch_test.go)) | Synthetic structure/literal/bounds tests only, not real captured evidence. Japanese login-label rendering against a real Slack capture is NOT IMPLEMENTED; do not invent a capture or send a live message here. Current shared catalog bound is ≤75 runes, no line break; assert full label/token unchanged in eventual integration |
| D3 | Codex [device output](../../internal/agent/codex/testdata/0.163.0/login_device/output.jsonl) and [notes](../../internal/agent/codex/testdata/0.163.0/login_device/notes.json); Claude Code [code prompt](../../internal/agent/claudecode/testdata/2.1.322/login/stdout-before-code.txt), [refusal](../../internal/agent/claudecode/testdata/2.1.322/login/stderr.txt), [terminal](../../internal/agent/claudecode/testdata/2.1.322/login_terminal/terminal.raw); S8 | Decode only these real scrubbed outputs, then feed structured updates into localized fixture, never feed translated prose to agent parser. Successful completion plus status for both real worker flows is missing; source-derived Codex finish strings and synthetic fake success are not captures |

Use the tighter 75-rune limit for the login catalog label in both languages.
Application-owned catalog examples are expected-text fixtures, not service or
CLI captures. Captured response reuse is not evidence that a Japanese request
was accepted by a live service.
D1's choice selectors additionally use the committed
[button request/response](../../internal/surface/discord/testdata/v10/choices/rest-post-buttons.json),
[choice press](../../internal/surface/discord/testdata/v10/choices/gw-01-INTERACTION_CREATE.json)
and [acknowledgment](../../internal/surface/discord/testdata/v10/choices/rest-button-ack.json).

## Causal negative controls

These are plans for the implementation owner, not edits authorized by #2471.
Record one mutation at a time, exact source head/diff, selector, intended failing
assertion and restored passing run. Never disable the observer as the mutation.

| ID | Mutation / baseline setup | Required failure and observation |
| --- | --- | --- |
| N1: wrong language recipient | Replace owner `MessageLanguage` selection with instance/default, scope or contrasting non-owner selection; use L3 and L4 | S1/S4 exact owner text assertions fail; default-English branch remains a comparison control. Add scope/non-owner integrated variant before claiming their guard-removal proof |
| N2: wrong delivery recipient | In disposable fake fixture, redirect owner DM to configured non-owner or choose first identity globally | Owner-positive and non-owner-zero-marker assertions fail; no real message. Current broad recipient-routing mutation check is NOT IMPLEMENTED |
| N3: durable secret | Deliberately insert one synthetic marker into outbox, outage, inbox, event, then a log/file sink, separately; include one encoded variant. Separately replace `showOutage`'s direct `Driver.Post` delivery of the marked login message with normal durable outbox delivery of that same message; run the fixture outbox and await the owner's copy | P2/P3 independently fail at each injected sink. For the behavioral routing mutation, P1 still observes the owner's marker through the running outbox, while P2 must fail on `chat_outbox.message`; check that the row exists and carries the marker. This removes the direct-delivery exclusion while retaining the positive delivery observer. Sink injection alone only calibrates the scanner. Full controls are NOT IMPLEMENTED |
| N4: outage/replay | Disable outage/ref deduplication; separately preserve/replay old secret or resend failed thread input after restart | B1/V1 count/key assertions or P4 relay/input count assertions fail for the intended reason; reconstructed known-reference case still has its independent observer. Complete localized controls are NOT IMPLEMENTED |
| N5: oracle/placeholder/limits | Remove Japanese, change a declared placeholder, quote a raw version twice, evaluate a template-like value, or exceed label limit | S7 validation and S4 exact version text fail; D1/D2 bounds must fail without changing expected bytes or tokens. Existing catalog negative cases cover only their documented validation boundary |

## Unmerged implementation references and ownership

Checked 2026-12-14: [PR #1109](https://github.com/yousan/hataori/pull/1109)
is open at `cda597d2fddac902f82aca3693b6cfa493b6c515`;
[PR #1013](https://github.com/yousan/hataori/pull/1013) is open at
`eb4779e3cc0090b374edcd9377b895d14c727e62`. Their login/producer hunks
remain with their owners. This document does not build on or import those
branches. Recheck heads, issue decisions and open-PR files before execution.

The pinned #1109 implementation references are
[validation](https://github.com/yousan/hataori/blob/cda597d2fddac902f82aca3693b6cfa493b6c515/docs/notes/worker-login/validation.json),
[negative guards](https://github.com/yousan/hataori/blob/cda597d2fddac902f82aca3693b6cfa493b6c515/docs/notes/worker-login/negative-guards.json),
[protocol preflight](https://github.com/yousan/hataori/blob/cda597d2fddac902f82aca3693b6cfa493b6c515/docs/notes/worker-login/protocol-preflight.json)
and [UTF-8 regression](https://github.com/yousan/hataori/blob/cda597d2fddac902f82aca3693b6cfa493b6c515/docs/notes/worker-login/utf8-regression.json).
Their source hashes and focused command records describe component fixtures on
that branch. They do not prove localized branches are wired on current main,
real successful provider completion/status, detached-descendant containment,
whole-issue authority/nonpersistence acceptance, or present protocol allocation.
Do not execute linked scripts or import those hunks to prepare this document.

[#966's recorded questions](https://github.com/yousan/hataori/issues/966#issuecomment-7453656750)
about disposable successful captures, code-back worker adapter and detached
descendants remain with that owner/maintainer. Missing acceptance integration is
NOT IMPLEMENTED, not an exemption. The original parent dependencies, decisions,
independent/provider/authority reviews, repository merge-result and actual-main
gates remain intact. Document approval does not close #1731 or approve #1109/#1013.

## Blank acceptance evidence matrix

Expand each applicable row per L case and per lifecycle/failure variant at run
time. Record exact head/base, OS, fixture/capture IDs, selector and observer,
expected/actual counts, safe artifact link, reviewer and outcome. Leave actual
evidence blank until executed; CI skips and component references are not PASS.

| Cases | Head/base; OS | Fixture / selector | Actual observation / safe artifact | Reviewer | Result |
| --- | --- | --- | --- | --- | --- |
| B1–B3 × L0–L5 | | | | | NOT RUN |
| B4–B6 × L0–L5 | | | | | NOT RUN |
| B7–B9 × L0–L5 | | | | | NOT RUN |
| B10–B12 × L0–L5 | | | | | NOT RUN |
| V1–V3 × L0–L5 | | | | | NOT RUN |
| P1–P3, each durable/diagnostic sink | | | | | NOT RUN |
| P4–P5, each lifecycle/failure variant | | | | | NOT RUN |
| D1–D3, both languages | | | | | NOT RUN |
| N1–N2, baseline/mutation/restored | | | | | NOT RUN |
| N3, each sink and behavioral guard | | | | | NOT RUN |
| N4–N5, baseline/mutation/restored | | | | | NOT RUN |
| Parent integration and required reviews/gates | | | | | NOT RUN |
