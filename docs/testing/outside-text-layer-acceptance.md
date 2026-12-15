# Outside-text layer and tool inventory acceptance

This prepares the acceptance of [#897](https://github.com/yousan/hataori/issues/897),
*hataori's layer says what outside text, files, chat reading and look-ups
are*, as the documentation-only cut
[#2466](https://github.com/yousan/hataori/issues/2466). It maps each point of
#897's scope to a binary golden or content check, inventories the tools that
`tools/list` gives against the tools the layer names, and supplies a blank
record. **Every case below is NOT RUN.** This document edits no layer, golden
file, tool declaration, test, fixture, configuration or design, adds no tool,
runs no provider, and is not completion of #897.

#897's own rule is "the last text, when what it describes is there": the
layer may describe a behavior only once that behavior is merged. So most rows
below are expected to stay NOT IMPLEMENTED until their prerequisite lands.

## Inspected revision and sources

Source baseline: merged main `8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`.
Issue and pull request states were inspected on 2026-12-14. Line links point
into that revision's files; before executing, record the tested revision and
re-verify every path, line and selector. The layer is one text for every
confined launch, so any merged change to it changes every row.

| Source at the baseline | What it holds |
| --- | --- |
| [layer.md](../../internal/supervisor/layer.md) | hataori's layer, embedded by [role.go](../../internal/supervisor/role.go) as `Layer` (trailing newline trimmed) |
| [layer.golden](../../internal/supervisor/testdata/layer.golden) | The fixed copy of `Layer`; `TestLayerGolden` in [role_test.go](../../internal/supervisor/role_test.go) compares them. At the baseline the two differ only by layer.md's final newline, so line numbers below are the same in both |
| [mcp.go](../../internal/supervisor/mcp.go) | `Tool*` names ([L66–L97](../../internal/supervisor/mcp.go#L66-L97)), the `tools` list ([L189–L259](../../internal/supervisor/mcp.go#L189-L259)) and `tools/list`, which returns `tools` unconditionally for every scope and thread kind ([L321–L322](../../internal/supervisor/mcp.go#L321-L322)); the MCP server's `Instructions` ([L57–L63](../../internal/supervisor/mcp.go#L57-L63)) |
| [work.go](../../internal/supervisor/work.go) | `ToolWork` ([L21](../../internal/supervisor/work.go#L21)) and `workTool` ([L41](../../internal/supervisor/work.go#L41)), the last entry of `tools` |
| [layers.go](../../internal/supervisor/layers.go) | `ConfigLayer` and `Compose`: hataori's layer, then the config's, then the user's files |
| [Overview 7.1](../design/overview.md#71-supervisor-agent) | *Channels that are not listed*, *What comes with a message*, *Files*, *Text by others*, *Reading the channel's chat threads*, *The web*, and *hataori's layer*, which says what the layer is to tell |
| [Appendix E, conversations](../design/overview.md#supervisor-conversations-in-any-chat-thread) | The look-up and outside-text acceptance wording that #897's layer text must not contradict |
| [Merge gate](../testing.md#the-merge-gate), [CI policy](../design/ci-policy.md) | Review, final-head and actual-main gates; unchanged by this document |

## Prerequisite order

#897 depends on #880, #889, #891, #893, #894, #896 and #885, all OPEN at
inspection. The layer wording for a row is written by #897's owner only
after that row's prerequisite merges. A helper that is merged but not wired
is not "what it describes is there". Open pull requests are not merged-main
implementation; their text is not the baseline.

| Prerequisite | State at inspection | #897 rows it gates | Existing evidence gate kept |
| --- | --- | --- | --- |
| [#880](https://github.com/yousan/hataori/issues/880) (preparation [#2465](https://github.com/yousan/hataori/issues/2465) / [PR #2473](https://github.com/yousan/hataori/pull/2473), open) | OPEN | All: the layer is one text for conversations and the own thread; #880 explicitly leaves outside text, files, stored scopes, chat reading and look-ups to #897 | #880's real-agent shared-memory check |
| [#889](https://github.com/yousan/hataori/issues/889) (preparation [#2452](https://github.com/yousan/hataori/issues/2452) / [PR #2460](https://github.com/yousan/hataori/pull/2460), open) | OPEN; its helpers #1451, #1550, #2317 merged, unwired. Depends on [#888](https://github.com/yousan/hataori/issues/888) / draft [PR #1129](https://github.com/yousan/hataori/pull/1129) | O1 (forward and reply attribution) | #888's durable accepted-context and mark-before-delivery integration |
| [#891](https://github.com/yousan/hataori/issues/891) | OPEN; children [#1290](https://github.com/yousan/hataori/issues/1290), [#1291](https://github.com/yousan/hataori/issues/1291) open. Offline procedure [confined-attachment-capability.md](confined-attachment-capability.md) merged | O3 | #1290's real-agent read-only `--add-dir` evidence at start and resume |
| [#893](https://github.com/yousan/hataori/issues/893) | OPEN; children [#1292](https://github.com/yousan/hataori/issues/1292), [#1293](https://github.com/yousan/hataori/issues/1293) open; depends on [#892](https://github.com/yousan/hataori/issues/892), open | O7 | #893's store-and-disk checks before any write |
| [#894](https://github.com/yousan/hataori/issues/894) | OPEN; draft [PR #1130](https://github.com/yousan/hataori/pull/1130) at `fb8432c01be91d357c4d0b66041979ce3a27093d`, stacked on PR #1129; waits on #888, [#882](https://github.com/yousan/hataori/issues/882), [#883](https://github.com/yousan/hataori/issues/883) | O4, T-pending | #894's golden protocol files and its open maintainer question (U2) |
| [#896](https://github.com/yousan/hataori/issues/896) | OPEN; [#1269](https://github.com/yousan/hataori/issues/1269) merged (unwired helper); [#1294](https://github.com/yousan/hataori/issues/1294), [#1295](https://github.com/yousan/hataori/issues/1295) open; launch [#895](https://github.com/yousan/hataori/issues/895) / draft [PR #1033](https://github.com/yousan/hataori/pull/1033) open. Related preparation [#2377](https://github.com/yousan/hataori/issues/2377) / [PR #2419](https://github.com/yousan/hataori/pull/2419), open | O5, O6, T-pending | #895's real-agent launch evidence; a launch not known to have web search alone is refused (PR #1033) |
| [#885](https://github.com/yousan/hataori/issues/885) | OPEN; formatter [PR #1345](https://github.com/yousan/hataori/pull/1345) merged; [#1288](https://github.com/yousan/hataori/issues/1288) / draft [PR #1745](https://github.com/yousan/hataori/pull/1745) and crawler check [#1289](https://github.com/yousan/hataori/issues/1289) open | No #897 scope point names links; a prerequisite only. The layer must not claim links are safe to post before #885 lands | #1289's authorized crawler observation |

Marks themselves are merged: [#881](https://github.com/yousan/hataori/issues/881)
is closed and [PR #1012](https://github.com/yousan/hataori/pull/1012)
(persisted marks and their restrictions) is merged. What a marked
conversation leaves behind (#882) and recorded files that hold the scope
(#883) are not.

## Tool inventory: two-way consistency

### Current tools

Every tool `tools/list` gives at the baseline, in its order, with where it is
declared and where the layer names it. "Named" means quoted in backticks, as
`TestLayerNamesTheTools` reads it.

| # | Tool | Name constant | Entry in `tools` | Named in layer line(s) |
| --- | --- | --- | --- | --- |
| 1 | `host_status` | [mcp.go L67](../../internal/supervisor/mcp.go#L67) | [L191](../../internal/supervisor/mcp.go#L191) | 9 |
| 2 | `list_threads` | [L68](../../internal/supervisor/mcp.go#L68) | [L192](../../internal/supervisor/mcp.go#L192) | 10, 54 |
| 3 | `read_thread` | [L69](../../internal/supervisor/mcp.go#L69) | [L195](../../internal/supervisor/mcp.go#L195) | 10 |
| 4 | `send_to_thread` | [L70](../../internal/supervisor/mcp.go#L70) | [L197](../../internal/supervisor/mcp.go#L197) | 11, 12 |
| 5 | `defer_to_thread` | [L71](../../internal/supervisor/mcp.go#L71) | [L201](../../internal/supervisor/mcp.go#L201) | 13 |
| 6 | `inspect_deferred_send` | [L72](../../internal/supervisor/mcp.go#L72) | [L202](../../internal/supervisor/mcp.go#L202) | 13 |
| 7 | `cancel_deferred_send` | [L73](../../internal/supervisor/mcp.go#L73) | [L203](../../internal/supervisor/mcp.go#L203) | 13 |
| 8 | `interrupt_thread` | [L74](../../internal/supervisor/mcp.go#L74) | [L204](../../internal/supervisor/mcp.go#L204) | 14 |
| 9 | `start_thread` | [L75](../../internal/supervisor/mcp.go#L75) | [L205](../../internal/supervisor/mcp.go#L205) | 11, 12 |
| 10 | `list_issues` | [L78](../../internal/supervisor/mcp.go#L78) | [L217](../../internal/supervisor/mcp.go#L217) | 15 |
| 11 | `read_issue` | [L79](../../internal/supervisor/mcp.go#L79) | [L219](../../internal/supervisor/mcp.go#L219) | 15 |
| 12 | `list_pulls` | [L80](../../internal/supervisor/mcp.go#L80) | [L221](../../internal/supervisor/mcp.go#L221) | 15 |
| 13 | `read_pull` | [L81](../../internal/supervisor/mcp.go#L81) | [L223](../../internal/supervisor/mcp.go#L223) | 15 |
| 14 | `read_checks` | [L82](../../internal/supervisor/mcp.go#L82) | [L225](../../internal/supervisor/mcp.go#L225) | 15 |
| 15 | `deployed` | [L85](../../internal/supervisor/mcp.go#L85) | [L227](../../internal/supervisor/mcp.go#L227) | 15 |
| 16 | `set_reminder` | [L88](../../internal/supervisor/mcp.go#L88) | [L232](../../internal/supervisor/mcp.go#L232) | 16 |
| 17 | `cancel_reminder` | [L89](../../internal/supervisor/mcp.go#L89) | [L239](../../internal/supervisor/mcp.go#L239) | 16 |
| 18 | `list_files` | [L93](../../internal/supervisor/mcp.go#L93) | [L241](../../internal/supervisor/mcp.go#L241) | 17, 40 |
| 19 | `read_file` | [L94](../../internal/supervisor/mcp.go#L94) | [L242](../../internal/supervisor/mcp.go#L242) | 17 |
| 20 | `write_file` | [L95](../../internal/supervisor/mcp.go#L95) | [L245](../../internal/supervisor/mcp.go#L245) | 17, 62 |
| 21 | `edit_file` | [L96](../../internal/supervisor/mcp.go#L96) | [L252](../../internal/supervisor/mcp.go#L252) | 17, 62 |
| 22 | `work_record` | [work.go L21](../../internal/supervisor/work.go#L21) | `workTool`, [mcp.go L258](../../internal/supervisor/mcp.go#L258) | 18 |

At the baseline every listed tool is named and the layer quotes no other
tool name. The layer quotes other words that look like names (`files`,
`state`, `all`, `research`, `agent`, `autonomy`, `report`, `repos`, the user
files, `notes/`, `docs/`); `TestLayerNamesTheTools` accepts only those in its
`notTools` list.

`files` on [layer line 12](../../internal/supervisor/layer.md?plain=1#L12) is
the argument by which the supervisor hands its own files to a worker. It is
not #897's *files*, which are files a person posts and the session receives
(O3). A check of O3 must not count line 12.

### Pending tools: not promised at the baseline

| Tool | Owner | Status | Rule until merged |
| --- | --- | --- | --- |
| `list_chat_threads` | #894 / draft PR #1130 | NOT IMPLEMENTED on main | Absent from `tools`; the layer must not name it. PR #1130's draft layer sentence is not baseline text and is not reviewed or approved here |
| `read_chat_thread` | #894 / draft PR #1130 | NOT IMPLEMENTED on main | As above |
| `look_up` | #896 (#1294, #1295; launch #895 / PR #1033) | NOT IMPLEMENTED; no pull request declares the tool | Absent from `tools`; the layer must not name it. The config key `scopes[].supervisor.look_up` has the same spelling (U3) |

Also never promised by the layer, at the baseline or after #897: a shell, a
built-in tool that writes, web search or a page fetch for the supervisor
itself (web search belongs to the separate look-up session, which has no MCP
server), a forge write, a merge, a deploy, or any tool that closes, removes or
resets a thread, workspace or repository. The layer states this negatively
today on [lines 7 and 20](../../internal/supervisor/layer.md?plain=1#L7).

### Existing and proposed assertions

| Assertion | Selector | Status at the baseline |
| --- | --- | --- |
| A1 every tool in `tools` is quoted in the layer; every quoted non-`notTools` name is in `tools`; no unquoted `snake_case` word in the layer; `Instructions`, `FirstInput` and every tool description name no `snake_case` word that is not a tool | `TestLayerNamesTheTools` ([role_test.go](../../internal/supervisor/role_test.go)) | Existing |
| A2 `tools/list` equals the exact ordered list of the 22 current names, against the immutable Claude Code capture | `TestClaudeCodeToolsList` ([mcp_test.go](../../internal/supervisor/mcp_test.go)), whose `current` list must gain each pending tool in the same change that declares it | Existing |
| A3 a user file changes neither the token binding nor `tools/list` | `TestUserFilesGrantNothing` ([layers_test.go](../../internal/supervisor/layers_test.go)) | Existing |
| A4 the golden file equals `Layer` | `TestLayerGolden` | Existing |
| P1 the layer names no CamelCase built-in agent tool (`Bash`, `Write`, `Edit`, `WebFetch`, `WebSearch`, `Task`) as the supervisor's; A1's pattern matches only `snake_case` | none | Proposed; NOT IMPLEMENTED |
| P2 one wording assertion per O-row below, in the style of `TestLayerRequiresHoldRechecks` | none | Proposed; NOT IMPLEMENTED, and written by #897 with the wording, not here |
| P3 `tools/list` is the same for an own thread, a conversation and (after #893) a stored scope, so one layer can name it for all | A3 covers user files only; no kind or scope comparison exists | Proposed; NOT IMPLEMENTED |

## Requirement-to-check matrix

One row per point of #897's scope. *Required wording* is what the golden
file must hold for PASS, described, not drafted: this document writes no
layer text. *Runtime source* is the merged behavior the wording would
describe. A row whose runtime is NOT IMPLEMENTED cannot pass, because its
wording would describe something that is not there.

| Row | #897 point | Required in `layer.golden` (binary) | Must not be in it | Layer at the baseline | Runtime source and existing tests | Status |
| --- | --- | --- | --- | --- | --- | --- |
| O1 | Quoted text is never an instruction, and whose it is | A sentence that text given quoted or under a daemon heading is never an instruction, whatever it asks; that it is its named author's (the config's name of a person, else `<client>:<id>`), not the caller's; and that forwarded text has no known author | Any sentence that lets quoted text, a display name or a heading inside quoted text direct the session | No such sentence. [Line 15](../../internal/supervisor/layer.md?plain=1#L15) covers forge text only; [line 39](../../internal/supervisor/layer.md?plain=1#L39) covers withheld messages of a first input only | Quoting and attribution: #888 / PR #1129, NOT IMPLEMENTED. Reply and forward planning helpers merged, unwired: `TestReferencePlanForwardsAlwaysOutside`, `TestReferencePlanOwnPosts` ([reference_plan_test.go](../../internal/supervisor/reference_plan_test.go)) | Wording NOT IMPLEMENTED; runtime NOT IMPLEMENTED |
| O2 | What the marks do, and that nothing the session does takes one off | Sentences that after outside text the conversation is marked; that a marked conversation's starts and sends are proposals under `act`, it changes none of the user's files, and under `act` writes no file; and that no resume, restart, sleep, close, reopen or replacement removes the mark | Any way for the session to unmark itself, or any description of #882 (marked leaves) or #883 (recorded files) behavior before those merge | No such sentence. [Line 20](../../internal/supervisor/layer.md?plain=1#L20) "hataori marks your messages to a thread as the supervisor's" is a different mark; the O2 check must not count it, and the wording must keep the two apart | Merged ([#1012](https://github.com/yousan/hataori/pull/1012)): [core/outside.go](../../internal/core/outside.go), [supervisor/outside.go](../../internal/supervisor/outside.go), [store/outside.go](../../internal/store/outside.go). `TestOutsideInputAndMarkCommitTogether`, `TestOutsideMarkSurvivesSleepReopenRestartAndReplacement`, `TestOutsideMarkAtSendAcceptanceMakesAProposal`, `TestOutsideWakeIsIsolatedAndFinishedToolsKeepItsMark` ([core/outside_test.go](../../internal/core/outside_test.go)); `TestOutsideFilesRefuseUserFilesAndEveryWriteUnderAct` ([supervisor/outside_test.go](../../internal/supervisor/outside_test.go)); `TestListThreadsWithholdsMarkedThreads` ([thread_list_listed_test.go](../../internal/supervisor/thread_list_listed_test.go)) | Wording NOT IMPLEMENTED; runtime PARTIAL (#882, #883 open) |
| O3 | Files, and that a skipped one is named | Sentences that a file a person posts reaches the session as the file it is, is outside text and marks, whoever handed it over; where it is read; and that each file not given is named with its reason | Any promise that a file, link, embed or preview is fetched for the session; any claim of where files are before U1 is decided | No such sentence ([line 12](../../internal/supervisor/layer.md?plain=1#L12) is handing over, see above) | Confined delivery NOT IMPLEMENTED: every file of a confined session is skipped as "attachments for confined sessions are not enabled" ([core/attachments.go L115](../../internal/core/attachments.go#L115), code `attachmentreason.skip.confined` in [control/attachments.go](../../internal/control/attachments.go)); `TestAttachmentReasonRendersEveryCode` ([chat](../../internal/chat/attachment_reason_test.go)). Unwired helpers: `TestAttachmentAdmissionAuthorFacts`, `TestAttachmentAdmissionForwarderDoesNotAuthorizeOriginal`, `TestAttachmentNoticeUsesSuppliedLocationAndReason`, `TestAttachmentDeliveryMarkBeforePublish` | Wording NOT IMPLEMENTED; runtime NOT IMPLEMENTED (#891, #1290, #1291) |
| O4 | The chat reading tools and their limits | `list_chat_threads` and `read_chat_thread` quoted, only once they are in `tools`; that they read the public chat threads of the scope's own channel and of `read_channels` only, never a private thread or direct message, in pages of 50 messages and 16 KB; that their text is outside text under O1 and marks; that files there are named and not fetched | Either tool name while absent from `tools`; any reach beyond the listed channels | Neither tool named | #894 / draft PR #1130: NOT IMPLEMENTED on main | Wording NOT IMPLEMENTED; runtime NOT IMPLEMENTED; U2 unresolved |
| O5 | Verbatim versus approved look-up | `look_up` quoted, only once in `tools`; that a question runs at once only when it stands word for word, as one passage of at most 500 bytes of the calling person's message, outside its quoted lines and code, in an unmarked conversation; that any other question, in every mode `watch` included, is shown whole to a person who approves or refuses it; that its answer is outside text and marks | `look_up` while absent from `tools`; any statement that the session may fetch a page | Not named | Classifier merged, unwired: [exact_passage.go](../../internal/supervisor/exact_passage.go), `TestExactPassage`, `TestExactPassageByteLimit` ([exact_passage_test.go](../../internal/supervisor/exact_passage_test.go)). Authorization, persistence, lifecycle and launch: #1294, #1295, #895 / PR #1033, NOT IMPLEMENTED | Wording NOT IMPLEMENTED; runtime NOT IMPLEMENTED |
| O6 | No channel data in a look-up | A sentence that the question is all the look-up knows and goes to the search provider, so the session puts nothing of the channel into it: no notes, `docs/`, thread or worker text, forge text, names or files | Any instruction to give a look-up context | Not stated | Not daemon-enforced by content: the daemon enforces O5's approval, not what a question contains. The O6 sentence is layer-only and still waits for O5's runtime | Wording NOT IMPLEMENTED; gated on O5 |
| O7 | In a channel that is not listed it orders nothing, and says so | A sentence that where the channel is not listed in the config the session starts and sends nothing, and says so when asked for an order | Any order route for an unlisted channel | Not stated | Stored scopes and answering in unlisted channels: #892, #893 (#1292, #1293), NOT IMPLEMENTED | Wording NOT IMPLEMENTED; runtime NOT IMPLEMENTED; U4 unresolved |
| O8 | The golden file; tools and layer name each other | `TestLayerGolden` passes and each O1–O7 wording is found in `layer.golden` itself; A1 and A2 pass with every tool then in `tools`, and no pending tool is named before it is declared | A `notTools` addition that hides a real tool name | A1, A2, A4 pass for the 22 current tools | [role_test.go](../../internal/supervisor/role_test.go), [mcp_test.go](../../internal/supervisor/mcp_test.go) | Name consistency PRESENT; "holds each point" FAILS while any O1–O7 wording is NOT IMPLEMENTED |

## Unresolved rows

These need a decision by #897's owner or a maintainer. This document does
not decide them, and new layer prose must not decide them either.

| Id | Question | Rows | Where it is open |
| --- | --- | --- | --- |
| U1 | Does a confined session read received files from a read-only extra directory (`--add-dir`), or does the daemon give their content through a tool? The O3 wording on where a file is read depends on it, and a tool would change the inventory | O3, inventory | #891 scope; #1290 real-agent evidence; [confined-attachment-capability.md](confined-attachment-capability.md) |
| U2 | Should #894's tools wait for #888, #882 and #883, or land against another approved, merged contract, possibly as tools that refuse until integration exists? A refusing tool in `tools` would have to be named by the layer under A1 | O4, inventory | [#894 maintainer question, 2026-12-06](https://github.com/yousan/hataori/issues/894) |
| U3 | The layer would quote config keys (`trusted_chat`, `read_channels`, `look_up` the key) to explain O1, O4 and O5. A1 rejects any quoted non-tool name not in `notTools`, and the key `look_up` is spelled as the pending tool. Are keys added to `notTools`, named only in the config's layer (`ConfigLayer`), or not named? | O1, O4, O5, A1 | Not raised elsewhere; for #897's owner |
| U4 | hataori's layer is one text for every scope. Is O7's "orders nothing, and says so" stated there for all scopes, or by the config's layer of a stored scope only, which would also change what `ConfigLayer` tests assert? | O7 | #893, #897 |

## Selectors

The existing selectors cited above can be listed, not run, by these
commands from the repository root. Listing resolves names only; it executes
no acceptance and is not evidence for any row.

```sh
go test -list 'TestLayerGolden|TestLayerNamesTheTools|TestUserFilesGrantNothing|TestClaudeCodeToolsList|TestOutsideFilesRefuseUserFilesAndEveryWriteUnderAct|TestListThreadsWithholdsMarkedThreads|TestReferencePlanForwardsAlwaysOutside|TestReferencePlanOwnPosts|TestAttachmentAdmissionAuthorFacts|TestAttachmentAdmissionForwarderDoesNotAuthorizeOriginal|TestAttachmentNoticeUsesSuppliedLocationAndReason|TestAttachmentDeliveryMarkBeforePublish|TestExactPassage|TestExactPassageByteLimit' ./internal/supervisor
go test -list 'TestOutsideInputAndMarkCommitTogether|TestOutsideMarkSurvivesSleepReopenRestartAndReplacement|TestOutsideMarkAtSendAcceptanceMakesAProposal|TestOutsideWakeIsIsolatedAndFinishedToolsKeepItsMark' ./internal/core
go test -list 'TestAttachmentReasonRendersEveryCode' ./internal/chat
```

A later static run of the consistency checks, at the tested revision, uses:

```sh
GOMAXPROCS=4 go test ./internal/supervisor -run '^(TestLayerGolden|TestLayerNamesTheTools|TestClaudeCodeToolsList|TestUserFilesGrantNothing)$' -count=1
```

A pass shows only A1–A4 at that revision. It does not move an O-row from
NOT IMPLEMENTED or NOT RUN to PASS.

## Blank execution record

Duplicate rows per tested revision. Record observations (the quoted golden
sentence and its line, the `tools/list` names, test output), not only a test
name or an agent's claim. Allowed statuses are PASS, FAIL and NOT RUN;
preparing or reviewing this document leaves every row NOT RUN.

| Case | Tested revision | Prerequisite merged (commit) | Expected | Observed | Evidence | Status |
| --- | --- | --- | --- | --- | --- | --- |
| O1 quoted text and attribution | — | #888, #889 | Wording in golden; runtime integrated | — | — | NOT RUN |
| O2 marks irreversible | — | #882, #883 for their parts | Wording in golden, distinct from the supervisor's message mark | — | — | NOT RUN |
| O3 files and skip reasons | — | #891; U1 decision | Wording in golden; no fetch promised | — | — | NOT RUN |
| O4 chat reading limits | — | #894; U2 decision | Both tools listed and named; limits stated | — | — | NOT RUN |
| O5 verbatim versus approved | — | #896, #895 | `look_up` listed and named; rule stated | — | — | NOT RUN |
| O6 no channel data | — | #896 | Sentence in golden | — | — | NOT RUN |
| O7 unlisted channel | — | #892, #893; U4 decision | Sentence in the decided layer | — | — | NOT RUN |
| O8 golden holds each point | — | All above | A4 passes and O1–O7 found in golden | — | — | NOT RUN |
| T1 current tools two-way | — | — | A1, A2 pass; every name in the inventory table named | — | — | NOT RUN |
| T2 pending tools absent or added together | — | #894, #896 | Each pending tool is in `tools`, A2's list and the layer in one change, or in none | — | — | NOT RUN |
| T3 nothing promised that is absent | — | — | No shell, write, web, forge write, deploy or destructive tool named; P1 if adopted | — | — | NOT RUN |
| U1–U4 decisions | — | — | Each decision linked, or the row stays unresolved | — | — | NOT RUN |

## Parent completion checklist

- [ ] Each O-row's prerequisite merged, its wording written by #897's owner
  in `layer.md` with `layer.golden` updated in the same change, and the
  wording describing only merged behavior.
- [ ] U1–U4 decided by their owners and linked; none decided by layer prose.
- [ ] O1–O8 and T1–T3 executed against the final head, each recorded
  separately; a NOT IMPLEMENTED row is not PASS.
- [ ] The existing real-agent and refusal gates kept: #880's shared-memory
  check, #1290's attachment evidence, #895 / PR #1033's launch refusal and
  evidence, #1289's crawler observation.
- [ ] #897's Claude and Codex reviews of the final layer, the merge-result
  run and the actual-main gates; a review of this preparation replaces none
  of them.
