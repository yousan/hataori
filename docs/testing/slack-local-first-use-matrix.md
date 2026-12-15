# Local Slack first-use test matrix

This is the documentation-only preparation for
[#2403](https://github.com/yousan/hataori/issues/2403), part of
[#1276](https://github.com/yousan/hataori/issues/1276) and
[#346](https://github.com/yousan/hataori/issues/346). **All matrix results and
negative controls are NOT RUN.** This document implements no fixture, driver
or test and completes neither parent. Future local runs use the real Slack
driver against a local server and a fake agent; they are distinct from the
real-workspace/real-agent proof in
[#1303](https://github.com/yousan/hataori/issues/1303) and the preparation in
[#2380](https://github.com/yousan/hataori/issues/2380).

## Checked merged baseline

Paths, symbols, test selectors and command forms below were checked against
merged main **`58cce2ae59af5a8be9c5120fdd1cde8f4218ea30`**. Relative source links
refer to that inventory; recheck them at the eventual tested commit. Issue
status was checked on 2026-12-14. Open-issue text supplies requirements, not
implemented behavior or capture evidence.

| Contract | Merged source or recorded requirement |
| --- | --- |
| Shared front end, core authorization, conversation links | [Overview section 5.2](../design/overview.md#52-chat-front-end-and-surface-driver), [front end](../../internal/chat/frontend.go), [surface interface](../../internal/surface/surface.go) |
| Slack design and acceptance | [Overview section 8](../design/overview.md#8-phases), [Appendix E Slack](../design/overview.md#slack) |
| Settled automation policy | [#337 maintainer decision](https://github.com/yousan/hataori/issues/337#issuecomment-6999844275): other-app incoming webhook maps to `Webhook`, allowed only through a configured person; other apps' ordinary bots are dropped; all own-app posts are dropped |
| Required real input inventory | [#341](https://github.com/yousan/hataori/issues/341); captures must land and be accepted before wire decoding/integration |
| Existing CLI observations and disposable repository | [CLI](../../cmd/hataori/main.go), [test command helpers](../../cmd/hataori/command_test.go) |
| Store observations | [Read-only test DB helper and session assertions](../../cmd/hataori/e2e_turns_test.go), [question assertions](../../cmd/hataori/e2e_questions_test.go) |

At this baseline, `internal/surface/slack` contains normalized helpers, but
`internal/surface/slack/testdata/` is **MISSING** and
[production registrations](../../cmd/hataori/main.go) register Discord, not a
Slack driver. No end-to-end Slack selector, local Socket Mode/Web API server,
wire decoder or supported Slack launch command exists here. The offline
[settings decoder](../../internal/surface/slack/config.go) is not a working
driver factory or permission to load real token files.

The open capture PR [#1128](https://github.com/yousan/hataori/pull/1128) is not
a merged foundation. Do not import its artifacts, scripts, conclusions or
payload shapes into this matrix as accepted evidence. Every required capture
below is **MISSING from merged main**, irrespective of that candidate's contents.
No example JSON substitutes for a real capture.

## Reuse and execution prerequisites

| Merged helper or pattern | Reuse and remaining boundary |
| --- | --- |
| [e2e_test.go](../../cmd/hataori/e2e_test.go): `newChatRoot`, `eventually`, `numberOf`, `events`, `TestOneThreadOneTurn` | Temporary instance, bounded waits, link lookup, final reply and one `turn_ended` observation. Its `fakeDriver`, `connected`, `thread` and `posted` use a fake surface; they do not exercise Slack and need server-backed equivalents. In particular, the fixed startup sleep is not a Slack readiness barrier. |
| [command_test.go](../../cmd/hataori/command_test.go): `bareRepo`, `startDaemonLog`, `killSessions` | Disposable local repository, daemon lifecycle and fixture-root-scoped session cleanup. Keep the fake agent; replace the configured surface with the future real driver. |
| [e2e_access_test.go](../../cmd/hataori/e2e_access_test.go): `TestRefusedTriggersStartNothingAndLogOneLine`, `TestGuestInputDoesNotReachTheAgent` | Negative-input ordering and refusal observations. Use independent cases so disabled-channel and guest failures cannot mask each other. |
| [e2e_turns_test.go](../../cmd/hataori/e2e_turns_test.go): `db`, `TestFollowUpContinuesTheSameAgentSession`, `TestQuestionIsShownBlocksAndTakesTheNextPost` | Read-only fixture-store queries, nonempty unchanged `agent_session_id`, and fake-agent text answer. |
| [e2e_questions_test.go](../../cmd/hataori/e2e_questions_test.go): `choiceToken`, `TestQuestionWithButtonsIsAnsweredByAPress`, `TestTypedMessageStillAnswersAnOpenQuestion` | Question/token binding, answer marker and removal of choices. The `procRoot` bridge in [e2e_restart_test.go](../../cmd/hataori/e2e_restart_test.go) and [fake surface](../../internal/surface/fake/fake.go) are lifecycle/assertion patterns, not a Slack server. `PressMany` must not replace a captured interaction through the real driver. |
| [Fake agent program](../../internal/agent/fake/program.go) | Existing scripts `reply first`, `reply second`, `ask Which colour?` and `ask Which colour? -- red \| green \| blue`; answers produce `answer: blue` or `answer: green`. These are synthetic agent instructions, not Slack captures. |
| [inbound_author.go](../../internal/surface/slack/inbound_author.go), [inbound_address.go](../../internal/surface/slack/inbound_address.go) | `classifyInboundAuthor` takes verified provenance; `projectInboundAddress` binds roots and suppresses edits/deletes. Both are unexported normalized helpers, not wire decoding, authentication, text/time normalization or authorization. |
| [ack_dispatch.go](../../internal/surface/slack/ack_dispatch.go), [event_receipts.go](../../internal/surface/slack/event_receipts.go) | ACK-before-admission and event tickets can underpin scheduling; no socket, service deadline, wire identity or restart durability is established by them. |
| [thread_open_plan.go](../../internal/surface/slack/thread_open_plan.go), [thread_open_executor.go](../../internal/surface/slack/thread_open_executor.go), [choice_dispatch.go](../../internal/surface/slack/choice_dispatch.go), [choice_blocks.go](../../internal/surface/slack/choice_blocks.go) | Root reuse, normalized single-choice dispatch and outgoing block construction are available inside the adapter package. Integration must supply authenticated bindings, captured API decoding, opaque token association and the actual driver calls. |

Execution remains gated by #1276's **#342, #343, #344 and #345**; #227/#257
are merged foundations, not proof of Slack links/buttons. #341 capture
acceptance still gates decoding, and #346 retains its broader integration.
The future fixture also needs injectable local connection/API endpoints,
fixture-only dummy credential handling, captured identity/bootstrap responses,
outbound request recording and explicit readiness/drain barriers. These are
**MISSING integration prerequisites**, not proposed flags or changes in this PR.
An offline helper pass cannot waive any of them. Restart/catch-up and a blocked
sink's ACK deadline belong to #1277/#1304, outside this first-use slice.

## Input labels and capture inventory

All labels below are synthetic aliases. Use one workspace W, own app A0/bot
B0, other app A1 and its incoming-webhook author H1, allowed person P with
human author U1, guest G, enabled channel C1 and disabled channel C2. Configure
both `slack:<H1>` and `slack:<U1>` under P and allow P in both fixture scopes;
G has no people entry. U1 supplies the human edits and button press.
The own-app webhook and A1's ordinary bot remain excluded even if their IDs
are listed under P. Never infer webhook provenance from displayed names or
text. The decoder must establish it from accepted captures before core checks.

Map only scrubbed placeholders consistently across an accepted recording's
events, API responses, references, times, and app/bot/person identities. C1/C2,
H1/G changes for the policy cases are labelled fixture substitutions of that
same captured category, not evidence of additional Slack observations. Keep
the recorded wire structure, subtype/provenance distinction and timestamp
ordering. Synthetic prompt text may change to a fake-agent script after its
encoding is established by captures; record every substitution. A new wire
shape or missing provenance requires another capture, never guessed fields.

| Category | Required captured input/response evidence | Merged availability |
| --- | --- | --- |
| C-BOOT | Socket Mode hello/connection and `auth.test` identity/bootstrap request/response used by the eventual driver | **MISSING** |
| C-WEB | Other-app incoming-webhook channel order and threaded reply; linked evidence distinguishing it from a human, another app's ordinary bot and an own-app webhook/post | **MISSING**; #341 includes the webhook scenarios, with ordinary-bot comparison still an acceptance gap |
| C-EDIT | Allowed human's original channel message, its edit, and original order plus its edit; preserve message identity and original/updated bodies. A captured reply edit alone does not establish channel-edit decoding | **MISSING**; channel-edit coverage must be supplied if the accepted inventory lacks it |
| C-TEXT | Allowed author's ordinary text reply in a thread and associated root/time binding; use a captured webhook threaded reply for H1 | **MISSING** |
| C-OUT | `chat.postMessage` channel/thread request/response and own-post event, `markdown` plus notification `text`, metadata and thread identity; reads/reconciliation used by the driver | **MISSING** |
| C-BUTTON | Outgoing actions/buttons request/response, person press envelope with question message identity and opaque value, ACK, and `chat.update` request/response removing choices | **MISSING** |

## Case-to-assertion matrix

Use a fresh fixture for each row. F first executes O in its own fixture.
T/B reuse O's allowed-author/root setup with the order's `reply first` script
replaced by `ask Which colour?` / `ask Which colour? -- red | green | blue`
respectively. Their setup waits for a blocked turn, the stored open request
and the posted question, not O's completed turn or `first` response. E has
the two isolated variants below. `Delta`
means since that case's recorded baseline, filtered by its thread/message/key.
Surface observations are completed requests recorded by the local server, not
only outbox intents. Store reads are restricted to the disposable instance.
All exact-count assertions, including zero and one, are evaluated after the
drain barriers described below, not at the first matching post or event.

| Case / labelled input | Required capture categories | Observable daemon/store/surface result | Binary assertion |
| --- | --- | --- | --- |
| O: webhook order; H1/A1 in C1, unique message M1, trigger `!go repo:<fixture-repo> reply first` | C-BOOT, C-WEB, C-OUT: **MISSING** | Accepted core start identifies P from `slack:<H1>`; one workspace, one linked thread rooted at M1, one fake-agent session, prompt and final response in that thread | Exactly one `thread_created`, one thread/link/session/workspace and one `turn_ended` with `outcome=completion`; session ID nonempty, final `first` posted exactly once to M1's thread. Opening from this existing root posts no new channel parent. |
| D: disabled channel; the same allowed H1 category and valid order, unique M2 in C2 | C-BOOT, C-WEB; C-OUT for the progress witness: **MISSING** | Driver processes/ACKs input but front end refuses the disabled scope; no work starts | Delta threads/links/sessions/workspaces/agent inputs and application reply posts all zero; fixture log has one `the scope is not enabled` refusal. |
| G: guest order; unlisted G with the same verified webhook category in C1, unique M3 | C-BOOT, C-WEB; C-OUT for witness: **MISSING** | Core rejects guest before asking the surface to open a thread | Same zero deltas as D; one `a guest` refusal and no `thread_created` or `input` for M3. A stored inbound/refusal receipt alone is not a started workspace. |
| E: edited order; allowed U1 in C1, E1 originally non-trigger M4 edited into a valid order; E2 accepted order M5 edited to a different prompt | C-BOOT, C-EDIT, C-OUT: **MISSING** | Edit produces no new `surface.Inbound` input; E1 remains unstarted; E2 retains its original start and prompt | E1: zero work/reply deltas. E2: one original thread/session/workspace and original `first` response only; edit adds zero `input`, `answer`, turns or starts and never runs the replacement prompt. |
| F: same-session follow-up; H1 threaded reply M6, `reply second`, root from O | C-BOOT, C-WEB, C-TEXT, C-OUT: **MISSING** | Link resolves to O's thread; second input runs in its original workspace and agent conversation | Before/after same thread/link/workspace and nonempty `agent_session_id`, session count remains one; delta one input for M6, one completed turn and one final `second` response in that root. |
| T: text answer; the T setup asks `Which colour?`; H1 replies M7 with `blue` only after request Q1 is open | C-BOOT, C-WEB, C-TEXT, C-OUT: **MISSING** | One open request, blocked turn, then text is delivered as Q1's answer through the ordinary core input path | One matching `answer` event with `text=blue`, Q1 no longer open, same session, and `answer: blue` posted exactly once; no second thread/session or unrelated open request is answered. |
| B: button answer; the B setup asks `Which colour? -- red \| green \| blue`; U1/P presses Q2's green choice on its posted question | C-BOOT, C-WEB, C-OUT, C-BUTTON: **MISSING** | Real driver ACKs and dispatches a selection bound to Q2's actual outgoing opaque token and message reference; core accepts the answer | One answer selecting green for Q2, same session and exactly one `answer: green` post; Q2 closes and its question is updated to remove choices and indicate `Answered: green`. ACK completion precedes callback admission. |

## Deterministic local scheduling and observation

The following is a future fixture contract, not an existing helper/API:

1. Bind servers only on test-owned loopback endpoints and ephemeral ports (or
   a test-owned socket). Refuse nonlocal endpoints and external redirects;
   no live Slack, user config, tokens or provider endpoint is used. Serve only
   accepted captured categories, with the declared substitutions, and fail an
   unexpected API method, destination or unconsumed scripted request.
2. Use `t.TempDir` for the instance, bare repository, sockets and evidence.
   Select the fake agent with a controlled environment and no login relay or
   supervisor. Reserve immutable identities/message keys per row. Establish
   connection/authentication and the initial empty catch-up cursor for enabled
   C1 before releasing input; a connected socket or startup sleep is insufficient.
   Disabled C2 has no startup catch-up cursor: observe its live dispatch/drain
   rather than waiting for a cursor the front end does not create.
3. Release one scripted envelope at a time per conversation. Record receive,
   ACK completion, callback admission/completion and outbound response completion
   with a monotonic sequence and elapsed time. ACK precedes sink work; wait
   for that case's completion before releasing the next dependent step.
   No wall-clock sleep decides that an input has been consumed. Preserve the
   captured service-time ordering when substituting times, so replies occur
   at/after the link's boundary and are not discarded as pre-link history.
4. For O/F, wait for the matching completed turn **and** recorded final post;
   snapshot the thread/link/workspace/session before F. For T/B, wait for the
   blocked turn, stored open request and completed question post before sending
   its answer. After the answer, wait for the matching answer event, resumed
   turn completion and final post; B also waits for the question update to
   complete. Record the exact request/session/message/token association. Do
   not use an arbitrary token or answer through the control API instead.
5. For every row, wait for ACK and dispatch completion or explicit decoder-drop
   completion, then a fixture barrier covering pending input handlers, core
   launches, agent/runner output, outbox and server requests before evaluating
   exact counts. Drain after positive final posts/updates as well as before
   zero-delta snapshots; a duplicate still pending must not escape detection. A later
   allowed order on that lane (C2 may use a separate progress witness) proves
   progress but does not alone drain other lanes. Record it separately and
   exclude it from case deltas. An ACK alone proves no rejection or completion.
   These barriers are among the missing fixture work; lack of them is NOT RUN,
   never a passing absence observed during a short sleep.
6. Bound each row to 30 seconds, each staged wait to the lesser of 15 seconds
   and the remaining row deadline, and teardown to a separate 15 seconds.
   A timeout fails an attempted row; do not extend it until it passes. Record
   step/queue/store/server diagnostics. The initial Socket Mode three-second
   expectation remains **unverified** as a service fact in Appendix E; record
   local ACK elapsed time and ordering without claiming real-service timing
   acceptance or #1277/#1304's blocked-sink proof.

## Causal negative controls

Each control uses the exact same accepted captured fixture as its positive
run, with only the named implementation behavior disabled in a disposable
candidate. Do not change input or expected assertions to make it fail. Record
both heads and the minimal mutation; restore the behavior and rerun the row.
An unrelated setup error, compile failure, missing capture or a passing mutant
does not prove the assertion is sensitive. None of these mutations is made by
this document.

| Case | Behavior removed and required observed failure |
| --- | --- |
| O | Suppress delivery of the admitted webhook to the sink: the one-start/final-post assertions must fail. |
| D | Remove disabled-Start enforcement for fixture C2 in both the front end and [core Start](../../internal/core/core.go), retaining P's configured authorization in C2. Any start/workspace/reply must fail D's zero assertions. Removing only one guard leaves the other effective and is not this control. |
| G | Bypass only the core's guest refusal for G in this fixture: opening/starting work must fail G's zero assertions. |
| E | Forward an edit as a fresh channel input rather than suppressing it: E1's non-trigger-to-trigger edit must start work and fail its zero assertion. E2 alone may still deduplicate and is insufficient as this control. |
| F | Start a new agent session for the follow-up rather than reuse O's session: the session-count/ID assertion must fail even if `second` is posted. |
| T | Drop the text-to-open-request answer delivery: Q1 remains open or the fake agent never produces its answer marker, failing T. |
| B | Drop choice dispatch after ACK: ACK may still succeed, but Q2 remains open and no answer marker/update arrives, failing B. |

## Bounded teardown and blank results

Register cleanup when each resource is created. On success or failure, stop
accepting input, cancel fixture contexts, release blocked fixture callbacks,
close servers/connections, stop and wait only the daemon/fake-agent/session
processes this fixture started, and close fixture DB readers before temporary
directories are reclaimed. Existing `procRoot`/`killSessions` patterns are scoped
to the fixture root; never use a global process-name kill or a deployment root.
If an owned process survives the teardown deadline, report teardown FAIL and
retain diagnostics rather than claiming clean completion. Preserve only the
fixture's scrubbed evidence before automatic temporary cleanup; no existing
workspace, unpushed work, config or account state is reset or removed.

For each later run record: tested commit/base, Go/OS and eventual driver/SDK
versions, accepted capture commit/paths/categories, fixture aliases and
substitution manifest, expected versus actual counts, event positions and
session/request bindings, monotonic ACK observations, evidence location,
negative-control head/mutation/failure, restored positive result, and teardown
outcome. Use PASS/FAIL/NOT RUN; missing prerequisites remain NOT RUN with their
exact reason. Current expected results are the matrix assertions; actual and
evidence fields are deliberately empty of execution claims.

| Case | Expected | Actual / evidence | Positive | Negative control | Restored run / teardown |
| --- | --- | --- | --- | --- | --- |
| O | One accepted rooted conversation and final `first` | —; captures/driver/fixture MISSING | NOT RUN | NOT RUN | NOT RUN / NOT RUN |
| D | Disabled input starts nothing | —; captures/driver/fixture MISSING | NOT RUN | NOT RUN | NOT RUN / NOT RUN |
| G | Guest input starts nothing | —; captures/driver/fixture MISSING | NOT RUN | NOT RUN | NOT RUN / NOT RUN |
| E1 / E2 | Edit adds no work or replacement prompt | —; captures/driver/fixture MISSING | NOT RUN | NOT RUN | NOT RUN / NOT RUN |
| F | Same session, second completed reply | —; captures/driver/fixture MISSING | NOT RUN | NOT RUN | NOT RUN / NOT RUN |
| T | Q1 receives text once | —; captures/driver/fixture MISSING | NOT RUN | NOT RUN | NOT RUN / NOT RUN |
| B | Q2 receives selected choice once | —; captures/driver/fixture MISSING | NOT RUN | NOT RUN | NOT RUN / NOT RUN |

## Documentation validation and delivery boundary

For this document, validate relative source links and the named symbols/selectors
against the merged baseline, inspect the own-file diff, and use the existing
checks `gofmt -l .`, `GOMAXPROCS=4 go vet ./...` and `git diff --check`.
No Go package changes here, so no local runtime test is needed. Existing test
names above are reference patterns, not new Slack tests or instructions to run
the entire command package. There is **no current execution command** for this
matrix; add and verify one only with the future test implementation.

The [CI path filters](../../.github/filters.yml),
[CI workflow](../../.github/workflows/ci.yml) and
[merge gate](../testing.md#the-merge-gate) distinguish skipped docs-only jobs,
executed checks and landing/main verification. Skips are not Linux/macOS runtime
passes. Keep #1276/#346's dependencies, recorded decisions, independent/provider
and authority reviews, applicable protocol/golden requirements, final-head
checks and merge/actual-main gates. This child supplies only a reviewed matrix;
parent integration excludes this preparation, and no parent-completion,
executed-test, live-service, deployment or merge claim follows from it.
