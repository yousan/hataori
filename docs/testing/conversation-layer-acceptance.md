# Conversation instruction-layer acceptance

This prepares the acceptance of [#880](https://github.com/yousan/hataori/issues/880),
*hataori's layer says what a conversation is*, as the documentation-only cut
[#2465](https://github.com/yousan/hataori/issues/2465). It maps the parent's
scope to the merged layer, golden file, tool list and first messages, and
supplies binary checks and a blank record. **Every case below is NOT RUN.**
It edits no layer, golden file, tool declaration, test, fixture,
configuration or design, and it is not completion of #880.

## Inspected revision and ownership

Source baseline: merged main `8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`.
Issue and pull request states were inspected on 2026-12-14. Before executing,
record the tested revision, recheck the open owners below and verify every
path and selector again: the layer is one text, so any merged change to it
changes every row.

| Source at the baseline | What it holds |
| --- | --- |
| [layer.md](../../internal/supervisor/layer.md) | hataori's layer, embedded by [role.go](../../internal/supervisor/role.go) as `Layer` |
| [layer.golden](../../internal/supervisor/testdata/layer.golden) | The fixed copy of `Layer`; [role_test.go](../../internal/supervisor/role_test.go) `TestLayerGolden` compares them |
| [layers.go](../../internal/supervisor/layers.go) | `Compose`: hataori's layer, then `ConfigLayer`, then the user's files; `FilesChanged`, the wake line that names changed user files |
| [sessions.go](../../internal/supervisor/sessions.go) | `Confine`, which composes every confined launch's instructions; `FirstInput`, the own thread's first message |
| [converse.go](../../internal/supervisor/converse.go) | `Converse` and `firstConversationInput`, a conversation's first input |
| [mcp.go](../../internal/supervisor/mcp.go) | The `tools` list that `tools/list` gives, the `Tool*` names and the MCP server's `Instructions`; `work_record` is declared in [work.go](../../internal/supervisor/work.go) |
| [Overview 7.1](../design/overview.md#71-supervisor-agent) | The design: *Conversations in any chat thread*, including what the layer is to tell a conversation |

| Owner | State at inspection | Boundary for this document |
| --- | --- | --- |
| [#873](https://github.com/yousan/hataori/issues/873) / [PR #1196](https://github.com/yousan/hataori/pull/1196) | OPEN; head `b3266dd3f8d6a51249506e9960790de40f6237bb` changes `mcp.go` | When a conversation answers. Its tool-file hunks are not on the baseline; recheck tool-name rows after it merges |
| [#875](https://github.com/yousan/hataori/issues/875) | CLOSED | Conversations at once; merged source only |
| [#876](https://github.com/yousan/hataori/issues/876) / [PR #1005](https://github.com/yousan/hataori/pull/1005) | OPEN; head `d9100f3c2bc7eb57f991a5a08de7425f9d8f2849` changes `layers.go` | The line naming changed notes and user files at a conversation's turn start. NOT IMPLEMENTED on the baseline |
| [#878](https://github.com/yousan/hataori/issues/878) | CLOSED | Reminders and decided requests return to their conversation; merged source only |
| [#879](https://github.com/yousan/hataori/issues/879) | OPEN | Budget and loop guard with conversations; retains its own gates |
| [#894](https://github.com/yousan/hataori/issues/894) / [PR #1130](https://github.com/yousan/hataori/pull/1130) | OPEN draft; changes `layer.md`, `layer.golden` and `mcp.go` | Outside #880's scope, but it edits the same text: rerun every static row after it or any other layer change merges |
| [#897](https://github.com/yousan/hataori/issues/897) | OPEN | Outside text, files, chat reading and look-ups: excluded by #880 |

## Requirement-to-check table

One row per point of #880's scope. *Layer wording* quotes the baseline layer
(identical in the golden file). *Test* names an existing selector of the
wording or of the runtime behavior the wording describes; a runtime test
does not prove the layer says it. A point with no wording, or no test, is
**NOT IMPLEMENTED** in that column; nothing is marked covered by inference.

| Row | #880 point | Layer wording at the baseline | Runtime source | Existing test | Status at the baseline |
| --- | --- | --- | --- | --- | --- |
| L1 | Own thread versus conversation: this session may be a conversation beside others, and what its own thread is | *When you run*, first bullet: "In the supervisor's own thread, a wake runs in a fresh conversation…" and "In a conversation that a person called, a wake resumes the same exchange with them." *Your tools*, `list_files` bullet: "Your conversations and wakes share these files, and may run at the same time". No sentence says that this session may itself be a conversation, nor what makes a thread the own thread | `Confine` (one composition for both kinds); [kind tests](../../internal/supervisor/kind_test.go) | `TestStartFindsTheOwnThread`, `TestWakerFindsTheOwnThread` ([kind_test.go](../../internal/supervisor/kind_test.go)); `TestChatCallsStartAndContinueIndependentConversations` ([e2e](../../cmd/hataori/e2e_chat_conversations_test.go)). Wording test: NOT IMPLEMENTED | PARTIAL: explicit statement of "this session may be a conversation" and of "the own thread" NOT IMPLEMENTED |
| L2 | Read `notes/` again at the start of a turn | *How you work*: "In a conversation, read `notes/index.md` when you start and whenever you do not remember" and "Asked about the work, the plan or the orders, read `notes/index.md` again first… the own thread's wakes and the channel's other conversations change them". No instruction to reread the files a turn-start line names | `FilesChanged` names changed user files in a wake, compared with what the own thread's session was given or told; it names no notes and starts no turn a person's message starts. The conversation turn-start line of the design is #876 / PR #1005: NOT IMPLEMENTED | `TestLayerBoundsWhatAWakeReads`, `TestFirstMessageReadsTheIndexNote` ([role_test.go](../../internal/supervisor/role_test.go)) cover the wake and first-message reads, not a conversation's turn. Conversation wording test: NOT IMPLEMENTED | PARTIAL: rereading what a turn-start line names NOT IMPLEMENTED (wording and runtime) |
| L3 | Write what it decided before the turn ends | *How you work*: "Keep in `notes/`, current and short, the plan, your decisions with their reasons…" and "Keep `notes/index.md` up to date… Update it in the turn that changes any of these". No sentence tells a conversation to write its decisions before it ends its turn | Writes go through the file tools; `TestFilesTurnEndWaitsForTheWrite` keeps a turn end after its write | `TestFilesOfATurn`, `TestFilesTurnEndWaitsForTheWrite` ([files_test.go](../../internal/supervisor/files_test.go)) are runtime only. Wording test: NOT IMPLEMENTED | PARTIAL: "before the turn ends" wording NOT IMPLEMENTED |
| L4 | The file tools, and what to do with a refused write | *Your tools*, opening paragraph: built-in file tools "only read, in your own directory only"; `list_files` bullet: "a write that does not fit the file as it is now changes nothing and shows you what is there: put your change into that, and write again… Nothing removes a file"; *How you work*: "you cannot write in `docs/`". Other refusals (a path outside scope, a limit) have no instruction | [mcp_files.go](../../internal/supervisor/mcp_files.go), [files.go](../../internal/supervisor/files.go); built-in tools restricted by the confined launch of the [Claude Code adapter](../../internal/agent/claudecode/adapter.go) | `TestFilesWritesThatDoNotFit`, `TestFilesPathsRefused`, `TestFilesCallsRefused` ([files_test.go](../../internal/supervisor/files_test.go)); `TestFileToolsRefuse` ([mcp_files_test.go](../../internal/supervisor/mcp_files_test.go)); `TestConfinedHasNoBuiltInToolThatWrites` ([launch_test.go](../../internal/agent/claudecode/launch_test.go)); names by `TestLayerNamesTheTools` | PRESENT for the tools and a write that does not fit; what to do after any other refusal NOT IMPLEMENTED |
| L5 | A worker, a reminder and a request come back to the conversation that made them | *When you run*, first bullet: "A worker's turn end or failure to start wakes the confined thread that last gave it input; if that home is closed, failed or gone, it wakes the own thread instead." For reminders and decided proposals or interrupt requests the layer says only that a wake names them ("A wake tells you what came of each proposal and each interrupt you asked for"), not which conversation it reaches | [home.go](../../internal/supervisor/home.go), [reminder_destination.go](../../internal/supervisor/reminder_destination.go), [reminders.go](../../internal/supervisor/reminders.go) | `TestWorkerEndsHaveIndependentHomeReaders`, `TestAcceptedHomeReceivesPersonCreatedWorkersResumeFailure` ([home_test.go](../../internal/supervisor/home_test.go)); `TestConversationReminderWakesItsConversation`, `TestCancelOnlyOwnReminders`, `TestDecisionsComeBackToTheirConversation` ([conversation_reminders_test.go](../../internal/supervisor/conversation_reminders_test.go)); `TestReminderDestinationScopeAndConversations` ([reminder_destination_test.go](../../internal/supervisor/reminder_destination_test.go)). Wording test: NOT IMPLEMENTED | PRESENT for workers; reminder and request destination wording NOT IMPLEMENTED |
| L6 | What is the own thread's only | Qualified sentences: a fresh conversation per wake and the line for each wake answered (*When you run*, first bullet); `work_record` reports "to its recorded own supervisor thread". No sentence lists what only the own thread does | Own-thread-only behavior in code: wake fallback, budget and loop-guard notices, answered-wake lines, started-by, user-file change lines, the first message | `TestNoticesGoToTheOwnThread`, `TestConversationsWakeNothing`, `TestLoopGuardCountsInTheOwnThread`, `TestStartedByIsTheOwnThread`, `TestAnsweredIsTheOwnThreads` ([kind_test.go](../../internal/supervisor/kind_test.go)); `TestAConversationsLaunchIsNotTheOwnThreads` ([converse_test.go](../../internal/supervisor/converse_test.go)). Wording test: NOT IMPLEMENTED | PARTIAL: a statement of what is the own thread's only NOT IMPLEMENTED |
| L7 | Two short first messages: the own thread's, as today, and none in a conversation | *How you work*, first bullet: a conversation whose first input has no text "answer in one line that you cannot see what the thread is about"; no layer sentence describes the own thread's first message: the design puts it in `FirstInput` and the MCP `instructions`, not in the layer | `FirstInput` (`sessions.go`); `firstConversationInput` (`converse.go`): the call's text, or "Conversation without context" with a second line when it is empty | `TestFirstMessage`, `TestFirstMessageReadsTheIndexNote` ([role_test.go](../../internal/supervisor/role_test.go)); `TestConversationCallsRouteAndDeduplicate` ([conversations_test.go](../../internal/chat/conversations_test.go)); `TestEmptyConversationCallStatesMissingContextAndRoutesReply`, `TestEmptyConversationRetryStatesMissingContext`, `TestEmptyConversationInChannelUsesShortTitle` ([empty_conversation_test.go](../../internal/chat/empty_conversation_test.go)) | PRESENT |
| L8 | The golden file holds each point; every tool it names is in `tools/list`, and the other way round | The golden file equals `Layer` byte for byte at the baseline | `tools` in `mcp.go`, `ToolWork` in `work.go` | `TestLayerGolden`, `TestLayerNamesTheTools`, `TestLayerIsFirst` ([role_test.go](../../internal/supervisor/role_test.go)); `TestClaudeCodeToolsList` ([mcp_test.go](../../internal/supervisor/mcp_test.go)) | Golden and name consistency PRESENT; "holds each point" is as L1 to L7 |

## Binary static checks

Each check is PASS or FAIL when it is executed against one recorded
revision, and NOT RUN until then. Do not edit the layer, the golden file or
a tool declaration to make one pass: a failure is reported to #880's owner.

| Check | #880 criterion | Action | PASS only if |
| --- | --- | --- | --- |
| C1 one layer for both kinds | 2: "one text for both kinds" | Read `Confine` and `Compose` at the tested revision. With one scope and one directory, compose the launch of the own thread and of a conversation | `Compose` takes no thread kind; `Confine` passes the same scope, forges and user files for both; the two launches' `Instructions` are byte-identical; `Config`'s "hataori's instructions" digest is of `Layer` alone. A test asserting the equality is NOT IMPLEMENTED at the baseline (`TestAConversationsLaunchIsNotTheOwnThreads` checks that a conversation's launch is given the user's file and that it leaves what the own thread was told unchanged; it does not compare the two launches' `Instructions`, and L6 is the row that relies on it), so this check is by source inspection until one exists |
| C2 no own-thread-only authority promised to a conversation | 2: "tells a conversation nothing that only the own thread may do" | List every layer sentence that says "own thread", "your thread", "a wake" or names an operation. For each, decide whether a conversation reading it would be told to do what is the own thread's only (L6's runtime list) | Every own-thread-only statement is qualified as the own thread's, and no sentence grants a conversation such an operation. The design decides the user's files: [Overview 7.1](../design/overview.md#71-supervisor-agent) says the supervisor changes them "only when a person asks in its own thread or in a conversation", so editing them is not the own thread's only, and "your thread" in *The layers* ("Change these files only when a person in your thread asks") is, for a conversation, its own chat thread: that sentence is not a grant of an own-thread-only operation and does not fail this check. `TestUserFilesGrantNothing` ([layers_test.go](../../internal/supervisor/layers_test.go)) shows only that user files change no token, caller or tool |
| C3 the two first messages | Scope point L7 | Inspect `FirstInput` and `firstConversationInput`; list the selectors of L7 | The own thread's first input is `FirstInput`, whose first line is "Supervisor of this channel"; a conversation gets no such message: its first input is the call's text, or, for an empty call, the fixed "Conversation without context" text, which the layer's first *How you work* bullet answers |
| C4 exact tool names | Scope: "every tool it names is in `tools/list` and the other way round" | Run the L8 selectors at the tested revision | `TestLayerNamesTheTools` passes: every quoted tool name in the layer is in `tools`, every tool in `tools` is quoted, nothing tool-like is unquoted, and `Instructions`, `FirstInput` and the tool descriptions name no other tool. The `notTools` list in that test is unchanged or each addition is reviewed. After PR #1196 or PR #1130 merges, rerun: either may add a tool |
| C5 the golden file | 1: "the golden file holds each of the points" | Run `TestLayerGolden`; then for each row L1 to L7 find its wording in `layer.golden` itself | The test passes, and each point's wording is in the golden file. Any row whose wording is NOT IMPLEMENTED above makes C5 FAIL at that revision |

At the baseline, C5 cannot pass: L1, L2, L3, L5 and L6 lack wording. That is
the parent's remaining implementation, not a defect of this document.

The selectors above are listed, not run, by this command, which resolves
each name without executing acceptance:

```sh
go test -list 'TestLayerGolden|TestLayerIsFirst|TestLayerNamesTheTools|TestLayerBoundsWhatAWakeReads|TestFirstMessage|TestFirstMessageReadsTheIndexNote|TestUserFilesGrantNothing|TestClaudeCodeToolsList|TestFilesWritesThatDoNotFit|TestFilesPathsRefused|TestFilesCallsRefused|TestFilesOfATurn|TestFilesTurnEndWaitsForTheWrite|TestFileToolsRefuse|TestWorkerEndsHaveIndependentHomeReaders|TestAcceptedHomeReceivesPersonCreatedWorkersResumeFailure|TestConversationReminderWakesItsConversation|TestCancelOnlyOwnReminders|TestDecisionsComeBackToTheirConversation|TestReminderDestinationScopeAndConversations|TestStartFindsTheOwnThread|TestWakerFindsTheOwnThread|TestNoticesGoToTheOwnThread|TestConversationsWakeNothing|TestLoopGuardCountsInTheOwnThread|TestStartedByIsTheOwnThread|TestAnsweredIsTheOwnThreads|TestAConversationsLaunchIsNotTheOwnThreads' ./internal/supervisor
go test -list 'TestConversationCallsRouteAndDeduplicate|TestEmptyConversation' ./internal/chat
go test -list 'TestConfinedHasNoBuiltInToolThatWrites' ./internal/agent/claudecode
go test -list 'TestChatCallsStartAndContinueIndependentConversations' ./cmd/hataori
```

## The real-agent shared-memory check

#880's third criterion, "checked once with the real agent, in a directory of
a test: a conversation started after another decided something answers with
it", is not a static check. It uses the existing
[two-conversation procedure](supervisor-conversations-acceptance.md) and is
not copied here:

- Its [S0 execution gates](supervisor-conversations-acceptance.md#s0--execution-gates),
  which list #880 itself, and its operator authorization of an isolated chat
  bot and a real agent environment. Without them this check is NOT RUN.
- Its [S1 fixture](supervisor-conversations-acceptance.md#s1--disposable-fixture-and-observation-setup),
  [S3 decision write and recall](supervisor-conversations-acceptance.md#s3--write-a-synthetic-decision-in-a-recall-it-in-b)
  and [S6 stop and scrubbing](supervisor-conversations-acceptance.md#s6--fixture-scoped-stop-retention-and-scrubbing),
  with one difference that #880's wording needs: B's conversation is
  **started** by its first call only after A's turn that wrote the decision
  has ended, so B has no earlier session. S3 as written asks an
  already-running B; record which form was run. A B started before the write
  does not satisfy #880's criterion.

The static checks and this check are separate rows. A passing golden or tool
test is no evidence that a real agent rereads or writes notes, and a real
run does not establish the static rows.

## Blank execution record

Prepared from the inspected revision only. Tested revision, environment and
evidence are deliberately unset. Record observations (quoted golden lines,
compared instruction digests, test output, file deltas), not only a test name
or an agent's claim.

| Case | Tested revision | Source or selector | Expected | Observed | Evidence | PASS/FAIL/NOT RUN |
| --- | --- | --- | --- | --- | --- | --- |
| L1 own thread / conversation | — | L1 | Wording in golden; runtime tests pass | — | — | NOT RUN |
| L2 notes reread | — | L2 | Wording and turn-start line integrated | — | — | NOT RUN |
| L3 decision before turn end | — | L3 | Wording in golden | — | — | NOT RUN |
| L4 file tools and refusals | — | L4 | Wording in golden; tests pass | — | — | NOT RUN |
| L5 destinations | — | L5 | Worker, reminder and request wording; tests pass | — | — | NOT RUN |
| L6 own thread's only | — | L6 | Statement in golden; tests pass | — | — | NOT RUN |
| L7 first messages | — | L7 | Both behaviors; tests pass | — | — | NOT RUN |
| L8 golden and tool names | — | L8 | Tests pass | — | — | NOT RUN |
| C1 one layer | — | C1 | Byte-identical launches | — | — | NOT RUN |
| C2 no own-thread authority | — | C2 | Every own-thread statement qualified; reviewer decision recorded | — | — | NOT RUN |
| C3 first messages | — | C3 | As C3 | — | — | NOT RUN |
| C4 tool names | — | C4 | As C4 | — | — | NOT RUN |
| C5 golden holds each point | — | C5 | As C5 | — | — | NOT RUN |
| R1 real-agent shared memory | — | Two-conversation S0, S1, S3 (B started after the write), S6 | B answers with A's decision after a fresh read | — | — | NOT RUN |

## Parent completion checklist

- [ ] Integrate the layer wording for L1, L2, L3, L5 and L6 and any test it
  needs, under #880, with the golden file updated in the same change. This
  document does not write that wording.
- [ ] Keep #880's dependencies: #873 / PR #1196, #876 / PR #1005 and #879
  until merged, plus merged #875 and #878. Recheck PR #1130 and any other open
  change to `layer.md`, `layer.golden` or `mcp.go` before integrating.
- [ ] Execute C1 to C5 against the final head and R1 in the authorized
  environment, each recorded separately; a NOT IMPLEMENTED row is not PASS.
- [ ] Keep #880's Claude and Codex reviews of the final layer; a review of
  this preparation does not replace them. Keep the
  [merge gate](../testing.md#the-merge-gate), final-head CI and actual-main
  verification. A merged preparation, a blank record or a test selector is
  not parent acceptance.
- [ ] The documentation PR records that its links and selectors were
  checked against the inspected SHA. Recheck them at execution time.
