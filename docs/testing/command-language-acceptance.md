# Command language and picker-localization acceptance

Preparation for [#2487](https://github.com/yousan/hataori/issues/2487),
mapping [#1734](https://github.com/yousan/hataori/issues/1734) (part of
[#1644](https://github.com/yousan/hataori/issues/1644)). Inspected main:
`535f996824f4b026c9b490c6e990d573cebbd3ac` (2026-12-14).
This is a source inventory and an unexecuted acceptance procedure. Every evidence
row below is **NOT RUN**. Existing tests are references, not results of this
procedure; a runtime path that does not exist on the inspected main is
**NOT IMPLEMENTED**; a real service capture or human observation that nobody has
made is **MISSING**.

The boundary is [overview §5.2](../design/overview.md#52-chat-front-end-and-surface-driver);
the user-facing contract is [`scopes[]`](../configuration.md#scopes),
[`drivers.discord`](../configuration.md#driversdiscord) and
[Commands](../configuration.md#commands) in the configuration reference.
Merged foundations: [#1917](https://github.com/yousan/hataori/issues/1917)
(scope language), [#1998](https://github.com/yousan/hataori/issues/1998) (/attach),
[#2118](https://github.com/yousan/hataori/issues/2118) (status composers),
[#2222](https://github.com/yousan/hataori/issues/2222) (/status),
[#2223](https://github.com/yousan/hataori/issues/2223) (/stop and /new),
[#2290](https://github.com/yousan/hataori/issues/2290) (description projection) and
[#2319](https://github.com/yousan/hataori/issues/2319) (offline localization collector).
They do not establish complete parent acceptance, and this document neither
enables the feature nor proves it.

## Isolation and language fixtures

Use a new disposable store per case, the fake chat driver
([`internal/surface/fake`](../../internal/surface/fake/fake.go)), a fake core
answering `Stop`/`Thread`/`Threads` as each row says, a captured logger, and
synthetic people `ada` (owner) and `bea` (scope member). Configure two scopes of
one client, `room` and `hall`, and one configured channel of another client
(`Languages`). No live message, registration, account, token, deployment,
runtime change or test change is part of this document's delivery.

Shared command replies select the language of the channel the reply is posted in
through [`ScopeLanguage`](../../internal/chat/language.go): the scope's
`language`, else the instance's, else `en`. A private message follows
`MessageLanguage` (the person's override, else the instance) and never a scope.
Repeat every applicable reply row with these settings and compare complete
bytes, not a Japanese substring:

| Case | Instance `language` | `room` | `hall` | `ada` override | Expected in `room` / `hall` |
| --- | --- | --- | --- | --- | --- |
| G0 | unset | unset | unset | unset | Existing English bytes / existing English bytes |
| G1 | `ja` | unset | unset | unset | Japanese / Japanese |
| G2 | unset | `ja` | unset | `en` | Japanese / English |
| G3 | `ja` | `en` | unset | unset | English / Japanese |
| G4 | `en` | `ja` | `en` | `en` | Japanese / English |
| G5 | unset | unset | unset | `ja` | English / English (a person's override never reaches a shared reply) |

In G0–G5 also give the Discord interaction a contrasting client `locale` and
`guild_locale` (see C1): the expected column must not change.

## Parent criterion map

| #1734 criterion | Isolated setup and action | Binary expected result | Observation point / rows |
| --- | --- | --- | --- |
| 1: scope override wins; unrelated scopes keep their language; invalid values name the key | Load G0–G5 and the invalid values of R4 through `instance.ParseConfig`; resolve every scope and person | Each resolution equals the table; each invalid value fails loading with the exact `scopes[index].language` key and without its value | R1–R5; selectors S1, S2 |
| 2: no settings preserves replies/descriptions; `ja` renders all command replies and state names | Run every A row under G0–G5 | G0 bytes equal the independent English baseline; every Japanese case equals its catalog expectation; silent rows (A4b, A5, A13, A18b, A28 refusals) stay silent; unknown states stay literal | A1–A28, T1–T2; S3–S7, S11 |
| 3: every command/option has `ja` description localizations in registration, verified against real capture format; names/arguments/semantics unchanged | Project every spec in both languages, then compare the outgoing registration with a reviewed real localized capture | 18 of 18 descriptions mapped and within 1–100 Unicode characters; names, order, required flags and privacy unchanged; real wire format MISSING until collected | D1–D6, K1–K3; S7–S9 |
| 4: service locale affects only the picker; equality handles localization without needless re-registration | Deliver captured interactions with contrasting locales; start the driver twice with the same localized specs, then with one changed localization | Reply language follows only G0–G5; unchanged registration issues zero writes; one changed localization issues one write | C1–C4c; S8–S10 |
| 5: configuration docs and focused fake/capture-backed tests | Review the configuration reference against R and C rows; run the focused selectors | Docs state every R/C behavior; selectors match and pass on the head under review | R1–R5, C1–C4c; S1–S10 |

## Scope-language resolution

Sources: [`configLanguage` and `scopes[].language`](../../internal/instance/config.go)
(decoding), [`ScopeLanguage`/`MessageLanguage`](../../internal/chat/language.go)
(selection), [`commandLine`](../../internal/chat/command_text.go) and
[`statusReply`](../../internal/chat/commands.go) (use and fallback).

| ID | Fixture setup and action | Binary expected result and observation | Coverage / gap |
| --- | --- | --- | --- |
| R1: instance default | G0 and G1; resolve `room`, `hall` and an unconfigured channel | Each equals the instance language, `en` when unset | S1 (`missing`, `empty-scope-inherits`) |
| R2: scope override | G2, G3, G4 | `room` follows its own value whichever way it differs from the instance | S1 (`scope-only`, `scope-over-instance`) |
| R3: unrelated-scope isolation | G2 and G4; resolve `hall` and an unconfigured channel; also set another scope's language and send /stop and /new in `room` | `hall` and the unconfigured channel keep their own effective language; replies in `room` unchanged by another scope's value | S1, S3 (`TestStopAndNewRepliesIgnoreAnotherScopesLanguage`). An equivalent isolation check for /status and /attach is not separate: NOT IMPLEMENTED as a combined check |
| R4: invalid scope language | `scopes[1].language` set to `private-invalid-token`, `JA`, `en-US`, `true`, `42`, a list, an object, `null`, and a case-variant key | Loading fails; error contains `"scopes[1].language"`; error contains neither the value nor a line break | S1 (`TestLanguageConfigScopeInvalid`) |
| R5: unusable language at runtime | Bypass loading: give a front end scope language `fr`; send /status, /stop, /new and /attach | Every reply is the English fallback; /status logs `status: replied in English` once per reply | S4 (`TestStatusFallsBackToEnglishWhenTheLanguageFails`). `commandLine` (/stop, /new, /attach) falls back silently without a log line; whether that difference is acceptable is the parent's to decide, not this document's |

Language settings grant no access: S1 also asserts authorization, automation and
identity are unchanged. Keep that observer in every R row.

## Command reply inventory

Sources: [`commands.go`](../../internal/chat/commands.go) (`newThread`,
`stopTurn`, `status`, `unserved`), [`attach.go`](../../internal/chat/attach.go),
[`command_status_text.go`](../../internal/chat/command_status_text.go),
[`frontend.go`](../../internal/chat/frontend.go) (`refuseEffort`,
`refuseStopped`, `start`), the [command catalog](../../internal/chat/textcatalog/data/command.json),
its [source inventory](../../internal/chat/textcatalog/testdata/command/source-inventory.json),
[examples](../../internal/chat/textcatalog/testdata/command/examples.json) and
[README](../../internal/chat/textcatalog/testdata/command/README.md).
The English baseline is the source fallback string pinned by the catalog's
producer check, not the catalog itself. Preserve every existing semantic: who may
use a command, once-only handling of a redelivered command, and silent refusals.

| ID | Command / branch | Catalog id | Runtime on inspected main | Selector |
| --- | --- | --- | --- | --- |
| A1 | /new: started | `command.new.started` | Wired, channel language | S3 |
| A2 | /new: a plugin stopped the start | `command.new.refused` | Wired through `refuseStopped`, scope language | S6 |
| A3 | /new: unknown effort | `command.new.invalid_effort` | `refuseEffort` posts English only: NOT IMPLEMENTED | none |
| A4 | /new: start refused by the session or surface, with a machine named and no thread started | `command.new.refused` (the source inventory maps `start`'s `"Nothing was started: " + startErr.Error()` to it) | `start` posts the English envelope only; its localization is NOT IMPLEMENTED | none |
| A4b | /new: any other start error with no thread started (none of A2–A5) | none | Logged and returned; no reply. No text is invented | none |
| A5 | /new: scope disabled, no repository/prompt, forbidden; unknown agent not refused by a session, for anyone but the owner (`ErrUnknownAgent` without `session.ErrRefused`: `start` returns nil, the core logs it) | none | Silent; no text is invented | Forbidden: `TestCommandsMessagesAndButtonsOfOthersDoNothingAndLogOneLine`; trigger analogue `TestRefusedTriggersStartNothingAndLogOneLine`; unknown-agent and G0–G5 cases: none |
| A6–A12 | /stop: not a thread, pending, not interrupted, error, stopped, not running, unknown state | `command.stop.not_thread`, `.pending`, `.not_interrupted`, `.error`, `.stopped`, `.not_running` (+ `command.state.*`) | Wired, channel language; unknown state literal | S3 |
| A13 | /stop: forbidden | none | Silent | English only: `TestCommandsMessagesAndButtonsOfOthersDoNothingAndLogOneLine`; G0–G5: none |
| A14 | /stop: redelivered | none | Stops once | `TestRepeatedStopCommandStopsOnce` |
| A15–A16 | /status in a thread: not a thread; thread detail | `command.status.not_thread`; `command.status.thread*`, `.last_known_at`, `.placement`, `.machine`, `.unavailable`, `.model`, `.effort`, `.last` | Wired, channel language, logged English fallback | S4, S5 |
| A17–A18 | /status in a channel: not a scope's own channel; thread list | `command.status.no_scope_threads`; `command.status.no_open`, `.heading`, `.older`, `.row*`, `.closed` | Wired; other scopes' threads never listed | S4, S5, `TestStatusInAChannelShowsNoThreadOfAnotherScope` |
| A18b | /status: thread or channel read forbidden (`ErrForbidden` from `Thread` or `Threads`) | none | Silent; zero replies under every G case; the core logs it | English only: `TestCommandsMessagesAndButtonsOfOthersDoNothingAndLogOneLine` (both); G0–G5: none |
| A19–A26 | /attach: A19 usage, A20 forbidden, A21 elsewhere, A22 not found, A23 error, A24 already, A25 too (notice in the newly shown conversation), A26 shown | `command.attach.*` | Wired, language of the channel each line is posted in | S11 |
| A27 | Any command outside the scopes | `command.not_served` | `unserved` posts the English constant `notServed`: NOT IMPLEMENTED | `TestCommandsOutsideTheScopesAnswerThatTheInstanceDoesNotServeThem` (English only) |
| A28 | `<trigger> attach <number>` on a surface without commands; also from a bot account | `command.attach.too` only | Refusals and direct answers silent; only A25 posted; a bot account's post does nothing | `TestTextAttachOnlyWithoutCommandsAndNotFromABot`; language of A25, silent refusals and a bot's post through words: `TestAttachWordsPostOnlyTheNoticeInItsChannelsLanguage`, `TestWordsCommandsOfABotGetNoAnswer` |

| ID | State names | Expected |
| --- | --- | --- |
| T1 | `creating`, `idle`, `running`, `waiting`, `asleep`, `closed`, `removed`, `failed` | Each rendered through `command.state.<state>` in the channel language when shown by /stop or /status; stored and protocol tokens unchanged. Coverage: S7 checks every `command.state.*` entry in both languages against `control.State`; S3 renders only `idle` through /stop (`running` gives the stopped reply, no label); S5 renders a subset through /status. A G0–G5 /stop `not_running` check of each remaining state is NOT IMPLEMENTED |
| T2 | Any other value (for example `dreaming`) | Shown as it is in both languages, never guessed to be a known state |

Text commands on a surface without commands: `<trigger> stop` and
`<trigger> status` reach the same handlers through `textCommand`, so A6–A18
apply unchanged. `<trigger> new ...` is no command: `newWords` turns it into the
order itself, handled by the trigger path, which opens the thread on the message
and posts no A1 reply; only the start refusals A2–A4b apply to it.
`internal/chat/command_words_language_test.go` drives the words path with a `ja`
scope, a `ja` instance and an `en` scope under a `ja` instance: A6–A12,
A15–A18, A28 and a bot account's words. A G0–G5 check of A2–A4, A13, A14 and
A18b through words is NOT IMPLEMENTED. Do not add an A1 reply to that path.
`<trigger> attach <number>` reaches `attach` with no reply target: every
answer of A19–A24 and A26 is silent there (A28), while the `too` notice
(A25) is still posted in the newly shown conversation, in that channel's language. /dashboard replies belong to the
dashboard family and /agent replies to [PR #2409](https://github.com/yousan/hataori/pull/2409);
neither is inventoried here beyond their descriptions.

## Command and option descriptions

Sources: [`Commands`](../../internal/chat/commands.go) (registered specs),
[`prepareCommandDescriptions`](../../internal/chat/command_descriptions.go)
(catalog projection), [`wireCommands`/`description`/`register`/`sameCommands`](../../internal/surface/discord/commands.go)
(Discord limits and registration). All 18 entries use catalog id
`command.description.<command>[.<option>]`.

| ID | Command | Options in registered order (required marked) |
| --- | --- | --- |
| D1 | `new` | `repository`*, `prompt`*, `machine`, `model`, `effort` (rendered with `efforts` = `control.Efforts` joined by `, `) |
| D2 | `stop` | none |
| D3 | `status` | none |
| D4 | `dashboard` | `action`, `reference`, `version`, `listen`, `scope`, `route` |
| D5 | `attach` | `number`* |
| D6 | `agent` | none on inspected main; options and their rows are owned by PR #2409 |

For each D row: (a) the English projection equals `Commands()` byte for byte;
(b) the Japanese projection equals the catalog's `ja`; (c) both are 1–100 Unicode
characters (the projection's check and Discord's `maxCommandDescription`);
(d) names, order, required flags and `Private` are identical between languages;
(e) an unknown command, option or language and a missing entry return no
projection. S7 covers (a)–(e) for the projection only.

Keep three kinds of evidence apart. Only K1 exists:

| ID | Kind | State on inspected main |
| --- | --- | --- |
| K1 | Prepared localized specification | `prepareCommandDescriptions` produces it offline; nothing calls it at runtime, so registration still sends `Commands()` English |
| K2 | Real registration wire capture | `wireCommand`/`wireOption` have no localization fields; the committed [registration capture](../../internal/surface/discord/testdata/v10/commands/rest-commands-set.json) shows `description_localizations: null` for its English test command, and its [readback](../../internal/surface/discord/testdata/v10/commands/rest-commands-after.json) has none. A Japanese registration and full-dictionary readback are MISSING; runtime localized registration is NOT IMPLEMENTED |
| K3 | Visible service-picker behavior | No English/Japanese client observation exists: MISSING, NOT RUN |

## Service locale and re-registration

| ID | Fixture setup and action | Binary expected result and observation | Coverage / gap |
| --- | --- | --- | --- |
| C1: locale does not pick reply language | Under G0, deliver copies of the captured [channel](../../internal/surface/discord/testdata/v10/commands/gw-01-INTERACTION_CREATE.json) and [thread](../../internal/surface/discord/testdata/v10/commands/gw-02-INTERACTION_CREATE.json) interactions, whose `locale` is `ja` and `guild_locale` `en-US`, with only the command name changed from the test app's `hataori-test` to `status` (no options) and the channel and author mapped to the G case's scope and an allowed person, so `FrontEnd.command` reaches a real handler (A15–A18); repeat under G4 with the locale values swapped | Reply bytes follow only G0/G4 | The Discord driver decodes no locale field today; no test asserts reply language against a captured locale: NOT IMPLEMENTED |
| C2: locale changes only the picker | With K2 localized registration in an authorized isolated test app, view the picker with the client in English, then Japanese | Picker descriptions change with the client; names and options do not; ordinary replies keep G-case language | MISSING, NOT RUN |
| C3: unchanged localized registration does not re-register | Start the driver twice with identical localized specs against a fake REST whose first readback is empty and whose second is the real localized capture of that first write | Exactly one write in total, by the first start; the second start reads the registration again (as today) and writes nothing. A start whose first readback already matches writes nothing | English-only S8 (`TestCommandsRegisteredOnce`). `sameCommands` compares only `wireCommand` fields, so a localization-only difference is invisible to it today; localized equality is NOT IMPLEMENTED |
| C4a: changed command localization re-registers | Same, then change only one command's `ja` description | Exactly one more write | English-only S8 (`TestChangedCommandsRegistered`); localized case NOT IMPLEMENTED |
| C4b: changed option localization re-registers | Same, then change only one option's `ja` description, command dictionaries identical | Exactly one more write; an equality that ignores option dictionaries fails here | NOT IMPLEMENTED |
| C4c: dictionary shape | Serve readbacks whose dictionaries differ only in locale-key order, or that are missing, `null` or empty where the reviewed real capture shows the service returns them so | Key order alone: zero writes. Missing/`null`/empty: the result the reviewed real capture justifies, recorded with that capture's ID | NOT IMPLEMENTED; needs K2 |

C2–C4c need real captures that do not exist. Missing captures and picker
observations stay **MISSING / NOT RUN**. Collecting them requires the existing,
separate authorization for an isolated test application and guild, following
[command-localization-capture.md](../../internal/surface/discord/testdata/command-localization-capture.md);
its offline plan and tests (S9) are not evidence that Discord accepted anything.
Do not invent a capture, register live commands or use a production bot here.
Only the Discord driver sets `Limits().Commands` on inspected main, so C rows
are Discord-only; a surface without commands is covered by the text-command gap above.

## Focused selectors

All commands below are future reference selectors, not an execution log. Run from
the repository root with `GOMAXPROCS=4 go test -p 1 -count=1`, the listed package
and `-run '<expression>'`; use `-v` to verify the intended tests matched. No live
chat, registration or tmux test is requested. This documentation-only PR touches
no package; CI and the landing owner keep their wider gates.

| Selector | Package and exact anchored expression | What it establishes |
| --- | --- | --- |
| S1 | `./internal/instance` `^(TestLanguageConfigScope\|TestLanguageConfigScopeInvalid\|TestLanguageConfigSelectionIsolation\|TestLanguageConfigInvalidEntryPrivacy)$` | [Resolution and invalid-key fixtures](../../internal/instance/language_test.go): R1–R4, authorization unchanged |
| S2 | `./internal/instance` `^TestLanguageConfigOldFormAndUnrelatedSettings$` | Old-form configs and unrelated settings unchanged |
| S3 | `./internal/chat` `^(TestStopAndNewRepliesWithoutLanguageAreUnchanged\|TestStopAndNewRepliesFollowTheChannelsLanguage\|TestStopAndNewRepliesIgnoreAnotherScopesLanguage)$` | [/stop and /new replies](../../internal/chat/stop_new_language_test.go): A1, A6–A12, T1 (`idle` only) and T2 for G0, scope `ja`, instance `ja`, scope `en` under instance `ja` |
| S4 | `./internal/chat` `^(TestStatusRepliesWithoutLanguageAreUnchanged\|TestStatusRepliesFollowTheChannelsLanguage\|TestStatusFallsBackToEnglishWhenTheLanguageFails\|TestStatusReplyFallsBackToEnglishWhenTheRenderFails)$` | [/status replies](../../internal/chat/status_language_test.go): A15–A18 and R5 for /status |
| S5 | `./internal/chat` `^(TestRenderThreadStatusEnglishMatchesThreadStatus\|TestRenderThreadStatusJapanese\|TestRenderChannelStatusEnglishMatchesChannelStatus\|TestRenderChannelStatusJapanese\|TestRenderStatusRefusesAnUnsupportedLanguage)$` | [Status composers](../../internal/chat/command_status_text_test.go): English byte parity and Japanese composition |
| S6 | `./internal/chat` `^(TestStoppedNoticeAtEverySite\|TestStoppedInputIsReportedInTheScopesLanguage)$` | [Plugin-stop envelope](../../internal/chat/pluginstop_text_test.go): A2 |
| S7 | `./internal/chat` `^(TestCommandDescriptionsCatalogAndEnglishParity\|TestCommandDescriptionsExplicitNamesAndOrder\|TestCommandDescriptionsRefuseUnknownNamesAndLanguages\|TestCommandDescriptionsMissingCatalogEntries\|TestCommandDescriptionsUnicodeLength)$`; `./internal/chat/textcatalog` `^(TestCommandCatalogData\|TestCommandCatalogRejectsIncompleteData\|TestCommandCatalogSourceCoverage)$` | [Projection](../../internal/chat/command_descriptions_test.go) and [catalog data](../../internal/chat/textcatalog/command_data_test.go): K1, D1–D6 (a)–(e), English producer parity |
| S8 | `./internal/surface/discord` `^(TestCommandsRegisteredOnce\|TestChangedCommandsRegistered\|TestCommandPrefix\|TestCommandSpecsRefused\|TestLimitsCommands)$` | [Registration](../../internal/surface/discord/commands_test.go) against English captures; not localized |
| S9 | `./internal/surface/discord` `^(TestCommandLocalizationCollectorOffline\|TestCapturesAreScrubbed)$` | Offline collector plan/replay and capture scrubbing; no live evidence |
| S10 | `./internal/surface/discord` `^(TestCommandInChannel\|TestCommandInThread)$` | Captured interactions (with `locale`) delivered as commands; reply language not asserted |
| S11 | `./internal/chat` `^(TestAttachRepliesWithoutLanguageAreUnchanged\|TestAttachRepliesFollowTheChannelsLanguage\|TestAttachNoticeFollowsTheChannelItIsPostedIn)$` | [/attach replies](../../internal/chat/attach_language_test.go): A19–A26 |

## Causal negative controls

These are plans for the implementation owner, not edits authorized by #2487.
Record one mutation at a time with exact head and diff, selector, intended
failing assertion and the restored passing run. A zero-match run or an unrelated
failure is not evidence. Never disable the observer as the mutation.

| ID | Mutation in a disposable checkout | Required failure |
| --- | --- | --- |
| N1: wrong language source | Make `ScopeLanguage` return the instance language, or select by the person's override | S1 `scope-*` cases and S3/S4 scope-`ja` cases fail; G0 control still passes |
| N2: invalid key disclosure | Echo the rejected value in the `scopes[index].language` error | S1 `TestLanguageConfigScopeInvalid` fails on the privacy assertion |
| N3: description drift | Change one `ja` description, drop an option entry, or make one exceed 100 characters | S7 fails on that entry (`TestCommandDescriptionsUnicodeLength` for the length). Discord's own `description()` guard in `wireCommands` also refuses an over-limit description, but no focused test sends one: that Discord-side control is NOT IMPLEMENTED |
| N4: locale leak (future) | In the eventual integration, choose reply language from the interaction `locale` | C1 fails under G0 with locale `ja`. Not possible on inspected main: NOT IMPLEMENTED |
| N5: needless or missed registration (future) | Drop localization dictionaries from the equality, or compare them order-sensitively | C3, C4b or C4c fails against the reviewed real capture. NOT IMPLEMENTED |

## Unmerged references and ownership

Checked 2026-12-14: [PR #2409](https://github.com/yousan/hataori/pull/2409) is
open at `52fbcddc122ad0bf4b4047888f2219aa7904ec8b` and changes
`command_descriptions.go`, `commands.go` and `command.json` for /agent options;
[PR #1236](https://github.com/yousan/hataori/pull/1236) is open (draft) at
`062e8f591425f88d7ee219cbbd600f645f9fbc84` and owns /model and text-command
integration in `commands.go`; [PR #1013](https://github.com/yousan/hataori/pull/1013)
is open (draft) at `eb4779e3cc0090b374edcd9377b895d14c727e62` and owns
unlisted-scope handling in `commands.go`. This document does not build on or
import those branches. Recheck heads, issue decisions and the D, A and K rows
against main after any of them merges.

The parent's original criteria, recorded maintainer decisions, current owners
and dependencies, authority/provider reviews, merge-result and actual-main gates
remain intact. Approving this document does not close #1734.

## Blank acceptance evidence matrix

Expand each row per G case and per variant at run time. Record exact head/base,
OS, fixture or capture IDs, selector and observer, expected/actual result, safe
artifact link, reviewer and outcome. Leave actual evidence blank until executed;
CI skips, component references and offline plans are not PASS.

| Rows | Head/base; OS | Fixture / selector | Actual observation / safe artifact | Reviewer | Result |
| --- | --- | --- | --- | --- | --- |
| R1–R5 × G0–G5 | | | | | NOT RUN |
| A1–A14 (with A4b) × G0–G5 | | | | | NOT RUN |
| A15–A28, T1–T2 × G0–G5 | | | | | NOT RUN |
| Text-command path, A2–A4 and A6–A18b × G0–G5 | | | | | NOT RUN |
| D1–D6 (a)–(e), both languages | | | | | NOT RUN |
| K2 real localized registration and readback | | | | | MISSING / NOT RUN |
| K3 and C2 picker, English and Japanese client | | | | | MISSING / NOT RUN |
| C1, C3, C4a–C4c | | | | | NOT RUN |
| N1–N3, baseline/mutation/restored | | | | | NOT RUN |
| N4–N5 after integration | | | | | NOT RUN |
| Parent integration and required reviews/gates | | | | | NOT RUN |
