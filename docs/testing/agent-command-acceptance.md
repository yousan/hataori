# Agent command acceptance

This prepares the fake-surface/fake-adapter acceptance of
[#2162](https://github.com/yousan/hataori/issues/2162), as the documentation-only
cut [#2449](https://github.com/yousan/hataori/issues/2449). It supplies a
procedure and blank evidence record, not execution evidence. **Every case below
is NOT RUN.** No runtime, configuration, design or fixture change is made here.

## Inspected revision and ownership

Source baseline: merged main `8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`.
Issue/PR states were inspected on 2026-12-14. Before executing, record the
tested revision, recheck the open owners and verify the paths/selectors again.
An open implementation PR is not a prerequisite for preparing this document.

| Boundary | Source/test entry points at the baseline | Availability |
| --- | --- | --- |
| Native registration and dispatch | [commands.go](../../internal/chat/commands.go): `FrontEnd.Commands`, `Command`, `command`; [agent.go](../../internal/chat/agent.go): `agentShow`, `isWorker` | Merged: one private `/agent`, no options, dispatches to read-only status. #2182/#2221 are complete. Supplied options do not execute a switch at this revision. |
| Current agent/model/effort and eligible alternatives | [agent_status_choices_test.go](../../internal/chat/agent_status_choices_test.go): `TestAgentStatusChoicesLanguageAndAvailability`; [daemon.go](../../cmd/hataori/daemon.go): `frontEnds` wires `AgentStatusChoices = c.SwitchChoices`; [daemon wiring test](../../cmd/hataori/agent_status_choices_test.go): `TestFrontEndsAgentStatusChoicesQueriesCoreForCurrentThread` | Merged #2402, building on #2314's [choices renderer](../../internal/chat/agent_choices_text.go) and #2330's [SwitchChoices](../../internal/core/switch_choices.go). Choices are a read-only snapshot, including while busy; execution rechecks eligibility. |
| Argument grammar | [agent_args.go](../../internal/chat/agent_args.go): `agentNamedArgs`, `agentTextArgs`; [parser tests](../../internal/chat/agent_args_test.go): `TestAgentArgsDecodeNamedAndTextAlike`, `TestAgentNamedArgsRefuseMalformed`, `TestAgentArgsChangeNothing` | Merged #2285: helpers only, no dispatch integration. Literal values are retained; omitted model/effort are empty for core defaults. |
| Idle core operation and pointer handoff | [switch.go](../../internal/core/switch.go): `control.API.SwitchAgent` implementation composes `handoff.Compose`; [switch tests](../../internal/core/switch_test.go): `TestSwitchAgentOfAnIdleThreadAndBack`; [handoff](../../internal/handoff/handoff.go), [handoff tests](../../internal/handoff/handoff_test.go): `TestComposeHoldsTheThreadsFacts`, `TestComposeSaysTheHistoryCanBeRead` | Merged foundations. The core operation alone does not prove chat command dispatch. |
| Native idle command execution | [PR #2409](https://github.com/yousan/hataori/pull/2409), inspected head `52fbcddc122ad0bf4b4047888f2219aa7904ec8b` | OPEN, absent from baseline: proposed `internal/chat/agent_execute.go` and `agent_execute_test.go`, including `TestAgentCommandSwitchesAnIdleWorkerThread`, `TestAgentCommandSwitchesNothingWhenRefused`, `TestAgentCommandSwitchesNoOtherThread`. Its `/agent` option/dispatch blocks own only native execution. |
| Text-trigger dispatch | [commands.go](../../internal/chat/commands.go): `textCommand`, `textCommandOnce`; [frontend.go](../../internal/chat/frontend.go) inbound path | Merged text commands recognize stop/status/dashboard only. `<trigger> agent ...` is NOT wired as an agent command; `agentTextArgs` existing does not imply otherwise. Do not inject it as a real inbound message expecting a refusal: it can fall through as ordinary input/start handling. |
| Separate model command boundary | [PR #1236](https://github.com/yousan/hataori/pull/1236), inspected head `062e8f591425f88d7ee219cbbd600f645f9fbc84` | OPEN inactive integration checkpoint: native `/model` and shared `textCommand` hunks remain with that owner. It does not supply `/agent` text dispatch. #2409 explicitly excludes those hunks. |
| Switch notice | [agent_switch_text.go](../../internal/chat/agent_switch_text.go): `agentSwitchedLine`; [notice test](../../internal/chat/agent_switch_line_test.go): `TestAnAgentSwitchPostsOneLine`; [catalog](../../internal/chat/textcatalog/data/agentswitch.json) | Merged #2273: explicit switch names the destination; usage-window fallback uses a distinct moved line. Existing pending text is wording only, not proof of queuing. |
| Busy request and application | [#2161](https://github.com/yousan/hataori/issues/2161), [#2180](https://github.com/yousan/hataori/issues/2180) / [PR #2185](https://github.com/yousan/hataori/pull/2185) | OPEN; pending store PR is not merged. Parent command-to-pending-to-application acceptance has no integrated selector at the baseline. #2409 temporarily refuses busy requests without queuing. |

The recorded direction is [#2146](https://github.com/yousan/hataori/issues/2146):
keep the thread, workspace, branch, PR and notes; start a new native conversation
with a short pointer handoff made from hataori records; never stop a running
turn to switch. [Overview 4.4](../design/overview.md#44-running-a-turn) and
[5.2](../design/overview.md#52-chat-front-end-and-surface-driver) remain the
turn and chat contracts. This procedure adds neither a command nor a new
authorization rule. Runner restart, pending replacement/cancellation and
revalidation internals remain #2161's acceptance, not a second specification here.

## Fixture and observation procedure

Use isolated test stores/workspaces with the
[fake surface](../../internal/surface/fake/fake.go) and
[fake adapter](../../internal/agent/fake/adapter.go), never deployment state or
provider transcripts. Reuse the [chat test fixture](../../internal/chat/main_test.go)
and the [chat front-end helpers](../../internal/chat/frontend_test.go). For the real-daemon/fake-adapter
boundary, [e2e_agent_switch_test.go](../../cmd/hataori/e2e_agent_switch_test.go),
`TestAgentSwitchThroughTheDaemonKeepsTheThreadAndItsWork`, is merged coverage
of the control operation, not of slash dispatch.

1. Record the tested SHA, clean/dirty diff, fixture identity, OS/architecture,
   surface command capability, scope language and test selector. Configure two
   fake adapters A and B with known distinct defaults. Use an owner, a scoped
   non-owner and an outsider under the existing caller rules. Create one ordinary
   worker, another worker as a wrong-target sentinel, and channel/unknown-thread/
   supervisor/conversation contexts. Repeat language assertions in English and
   Japanese, with instance language different from scope language.
2. Wait for the worker's first turn to finish and drain unrelated output. Save
   thread/session/turn IDs and state, input/event counts, links, workspace path,
   branch/commit, untracked sentinel and notes bytes. Keep an adapter start/input/
   interrupt log and separate counts of public posts and private command answers.
   Preserve the snapshot for each case. On a refusal or status read, compare
   `threads`, `sessions`, `turns`, `events`, `inbox`, `pending_inputs`, `links`
   and, once implemented, the pending-switch record. Command answer/outbox receipt
   bookkeeping and refusal logs may change; worker execution state must not.
3. For native cases, deliver `surface.Command{Name: "agent", ...}` through
   `FrontEnd.Command`, with the fixture's author, exact conversation and reply
   reference. Named options are `agent`, `model`, `effort`; use the same command
   ID on duplicate delivery. Check the caller is derived from the author and the
   target is the worker resolved in that conversation, not the sentinel worker.
   For private native answers, check `CommandSpec.Private` and the matching
   command reply reference; a fake post alone does not prove real-service
   visibility to other people.
   #2409 proposes key `agent:<command id>` and `OpRead|OpStart`; verify that
   implementation after merge rather than bypassing dispatch with a core call.
4. For text cases use a fake driver with `Limits().Commands == false`, entering
   through the normal inbound path and `textCommandOnce`. At the baseline,
   inspect `textCommand` alone to establish the missing agent route safely.
   Full text command cases remain NOT RUN until integration exists. Then repeat
   applicable status/switch/refusal/duplicate assertions using `<trigger> agent`
   and `<trigger> agent B [model] [effort]` and the same inbound message ID.
   Share worker-state, authority and notice assertions, but record the reply
   mechanism separately: native commands have private command responses; the
   current text-command machinery answers with a `ReplyTo` conversation post.
   This procedure adds no private-message requirement for text replies. Recheck
   the integrated route's existing response contract before judging visibility.
   Named-option duplicate/unknown/missing-agent cases are native/parser cases,
   not positional text inputs; text malformed cases use its expressible grammar,
   such as extra positional words. With native commands enabled the text parser
   is disabled. Do not change or
   exercise `/model` as a substitute for the agent command.
5. For an idle switch, observe exactly one new session and `session_replaced`
   event with reason `agent switched`, one destination adapter launch and its
   first input. Compare that input with the fixture's `handoff.Compose` result;
   require the original order, available work pointers/recent reports/open
   questions, and the statement that full thread history can be read on demand.
   Check the bounded composition and literal facts, not a provider summary.
   The baseline core's `handoffFacts` supplies only a readable local branch;
   PR/state/head/notes facts supported by the composer are optional and must not
   be invented. Record gaps against #2146's direction for parent integration.
   The actual scoped-history tool remains [#2158](https://github.com/yousan/hataori/issues/2158);
   a read-tool statement alone does not prove that tool works.
6. Redeliver the identical successful command, drain output and replay the same
   replacement event through the chat reader. Counts remain one replacement,
   one launch, one first handoff and one public switch notice per fixture link.
   The notice says `This thread switched to B.` in English (or the catalog's
   Japanese equivalent), names B, and claims neither lost conversation nor a
   usage-window fallback. #2409's success path posts no additional command
   success line and dismisses the transient response. Check thread/workspace/
   branch/PR/notes/link continuity and the untouched sentinel worker. A daemon
   process start is not proof of a successfully started agent: require the
   fake adapter's actual first input.
7. For busy cases, hold a fake turn open, take its snapshot, then issue the
   command. Under #2409's temporary contract expect a localized busy refusal,
   zero queued request, no replacement, no interrupt and no handoff; release
   the turn and verify no delayed switch. That bounded PASS cannot pass the
   parent's busy criterion. Under the eventual parent contract require one
   pending request and one waiting notice, keep the running session through
   turn completion, then observe one switch and handoff at the eligible idle
   boundary. Refer recovery/replace/cancel details and evidence to #2161.

Missing integration leaves a case NOT RUN with its dependency stated. Once a
path is available and exercised, any mismatch is FAIL; a known temporary busy
refusal must never be recorded as successful parent queuing. Parser-only,
core-only and notice-only tests provide evidence for their own boundaries only.

## Parent criteria and binary expectations

Each row below is a separate case; expand subcases/languages/routes into
separate evidence rows when executing. Status is PASS only if all stated
observations hold, otherwise FAIL when executed. Unexecuted cases stay NOT RUN.

| Case | #2162 criterion | Fake-surface action | Required result | Baseline boundary |
| --- | --- | --- | --- | --- |
| S1 | 3: no arguments | Owner sends native `/agent`, idle and busy; explicit and default model/effort | One private answer identifies current worker agent/model/effort and correct alternatives; no worker state or adapter input changes | Merged |
| S2 | 3 | Repeat with eligible list, known empty list, unavailable/error query in each language | Exact list when known; empty and unavailable remain distinct; current status still shown; private query errors not exposed; no mutation | Merged |
| A1 | 1: idle new session/handoff | Owner sends native `/agent B`; then fresh fixture for `/agent B model-x high` and agent+model | One switch to B; explicit values reach launch unchanged; omissions take B's configured defaults; same thread/work retained; first input is pointer handoff | Native integration unmerged #2409 |
| A2 | 1 and recorded notice requirement | Redeliver A1's same command ID and replay its event | One replacement, launch, handoff and correctly worded public switch notice; no extra success reply or other-worker mutation | Native integration unmerged; notice replay test merged |
| B1 | Temporary child contract, NOT criterion 2 | Send explicit switch during a held turn under #2409 | Busy refusal says idle-only, nothing switched or queued; no execution-state change, interrupt or delayed switch | Unmerged #2409; core busy refusal merged |
| B2 | 2: pending request | Same busy command under final parent integration; redeliver; finish held turn | One pending request and waiting notice, no stopped turn; then one new destination session/handoff and switch notice | Missing command/pending integration; #2161/#2180 |
| R1 | 4: non-owner | Scoped non-owner, outsider and webhook send no-arg and explicit command | Refused/ignored with existing logging, no status disclosure, no reply to non-owner, no adapter calls or worker/pending state changes | Status merged; explicit path unmerged |
| R2 | 4: outside worker | Owner sends no-arg and explicit command in channel, unknown thread, supervisor and conversation thread | One localized not-worker answer, no worker/session/pending state changes; no accidental start or switch | Status merged; explicit path unmerged |
| R3 | 1: argument/refusal boundary | Owner sends duplicate/unknown/blank options, model/effort without agent; unknown destination, same agent, invalid effort or core-ineligible destination | Parser or execution refusal as appropriate; no replacement/input/interrupt/pending change. Preserve existing core eligibility checks | Parser/core merged; execution unmerged |
| T1 | 1–4 through text boundary | Once wired, repeat applicable S1/S2/A1/A2/B2/R1/R2 outcomes via trigger text; R3 only for expressible positional malformations and ineligible values | Same worker-state/notice/authority results under the existing grammar; duplicate message consumed once; response mechanism/visibility recorded for the integrated text route, without importing native private-reply or named-option assertions | Missing; no full text dispatch selector at baseline |
| D1 | 5: docs and final-head CI | Inspect final parent config/design diff, reviews and checks | Documentation describes actually integrated command and busy behavior; required reviews and exact-head CI present | Parent completion still pending |

## Blank execution record

Prepared from the inspected revision only. Tested revision and fixture/platform
are deliberately unset until a run occurs. Record evidence links to observations
(including before/after snapshots, caller/target, adapter inputs, event and post
counts), not only a test name or a worker's completion claim.

| Case | Tested revision | Fixture/platform | Action | Expected result | Observed result | Evidence | PASS/FAIL/NOT RUN |
| --- | --- | --- | --- | --- | --- | --- | --- |
| S1 | — | — | Status idle/busy/defaults | S1 above | — | — | NOT RUN |
| S2 | — | — | Choices/language/error | S2 above | — | — | NOT RUN |
| A1 | — | — | Idle agent/model/effort | A1 above | — | — | NOT RUN |
| A2 | — | — | Duplicate/replay/notice | A2 above | — | — | NOT RUN |
| B1 | — | — | Temporary busy refusal | B1 above, child only | — | — | NOT RUN |
| B2 | — | — | Parent busy pending/apply | B2 above | — | — | NOT RUN |
| R1 | — | — | Non-owner variants | R1 above | — | — | NOT RUN |
| R2 | — | — | Non-worker variants | R2 above | — | — | NOT RUN |
| R3 | — | — | Malformed/ineligible | R3 above | — | — | NOT RUN |
| T1 | — | — | Text parity and duplicates | T1 above | — | — | NOT RUN |
| D1 | — | — | Parent docs/reviews/CI | D1 above | — | — | NOT RUN |

## Parent completion checklist

- [ ] Reconcile all five #2162 criteria with separate execution evidence, keeping
  idle-only refusal distinct from pending acceptance. Recheck #2409/#1236 and
  #2161/#2180 ownership before integrating shared command hunks.
- [ ] Complete the command documentation in [configuration](../configuration.md)
  and [overview](../design/overview.md), including sections 4.4/5.2 as needed,
  for actual no-arg/explicit/native/text/busy behavior and retained authority.
  This document does not edit those contracts or complete that parent criterion.
- [ ] Retain #2146/#2162's Claude and Codex reviews of final integration/docs/design.
  Missing required Claude review remains a hold; a preparation review or fake
  test does not replace it. Preserve any separate authority review requirements.
- [ ] Record exact final-head CI and applicable [merge gate](../testing.md#the-merge-gate),
  independent landing and actual-main verification; retain #2161 recovery and
  #2158 scoped-history gates. A merged child, blank matrix or test selector is
  not parent acceptance or permission to deploy.
- [ ] The documentation PR records its source/link/selector verification against
  the inspected SHA. Reverify references at execution time; proposed files and
  missing integrations above must not be reported as existing main coverage.
