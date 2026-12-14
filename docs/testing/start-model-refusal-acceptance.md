# Start-model refusal acceptance

Offline acceptance preparation for [#2453](https://github.com/yousan/hataori/issues/2453),
under [#1256](https://github.com/yousan/hataori/issues/1256). This document
specifies checks and a blank evidence record; it implements no validation and
provides no execution evidence. **Every acceptance case below is NOT RUN.**

## Inspected revision and contract hold

The source baseline is merged main
`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`. Relative links and existing test
names below refer to that inspection; record and recheck the tested revision
before executing the parent acceptance.

The parent requires an explicit model absent from the selected agent's own
list to be refused before any thread, workspace or event is created. Listed
explicit models and omitted models behave as before. An adapter with no model
list accepts any model, as before. These are ordinary worker starts, including
a worker started by the supervisor, not a change to the supervisor's own
confined session.

[#1230](https://github.com/yousan/hataori/issues/1230) /
[PR #1236](https://github.com/yousan/hataori/pull/1236) owns the selection API.
Coordinated Start/command hunks remain with the owners named in its checkpoint,
including #1175 for ordinary Start insertion. Its inspected head is
`062e8f591425f88d7ee219cbbd600f645f9fbc84`; the
[selection-contract checkpoint](https://github.com/yousan/hataori/blob/062e8f591425f88d7ee219cbbd600f645f9fbc84/docs/design/model-control-contract.md)
is **open, incomplete and inactive**, not merged functionality. Its optional
`SelectionValidator` and pure supported/unsupported/unknown result are proposed
integration inputs here. The checkpoint's refusal of unknown capabilities for
model-default mutations does not replace #1256's no-list start compatibility
rule. The parent owner must compose those contracts; this document chooses no
new policy for unavailable evidence and imports no donor code.

At the baseline, `api.start` checks agent and effort but does not check an
ordinary explicit model against an adapter list. The base `agent.Adapter`
interface has no ordinary model-list method. Do not treat existing confined
catalog admission as an ordinary launch catalog or infer an ordinary list from
provider/model spelling. Parent execution waits for its runtime integration;
preparing this document has no open prerequisite.

## Current source and test map

| Entry or observation | Exact current entry points | Existing checks and limits |
| --- | --- | --- |
| Order / trigger | [frontend.go](../../internal/chat/frontend.go): `FrontEnd.Message`, `handle`, `start` (via `receive` in [catchup.go](../../internal/chat/catchup.go) and `handlePrivacyRetry` in [privacy_retry.go](../../internal/chat/privacy_retry.go)); [trigger.go](../../internal/chat/trigger.go): `parseTrigger`. `start` passes `Agent`, `Model`, `Effort` to `API.Start`. | [frontend_test.go](../../internal/chat/frontend_test.go): `TestTriggerStartsAThread`; [model_test.go](../../internal/chat/model_test.go): `TestModelAndEffortFromTheTriggerLineOrTheDefaults`, `TestAgentAndItsDefaultsFromTheTriggerLineOrTheScope`. These cover forwarding/defaults, not invalid-model refusal. |
| `/new` | [commands.go](../../internal/chat/commands.go): `FrontEnd.Commands`, `Command`, `command`, `newThread` → shared `FrontEnd.start`. The command takes `repository`, `prompt`, `machine`, `model`, `effort`; there is no `agent` argument. | [commands_test.go](../../internal/chat/commands_test.go): `TestRepeatedStartCommandStartsOneThread` checks success and duplicate delivery, not a model catalog. |
| Supervisor `start_thread` | [mcp.go](../../internal/supervisor/mcp.go): `MCP.handle` (`tools/call`) → `MCP.call`, `ToolStart` branch → `API.Start`; `reason` and `toolResult` carry errors back. | [mcp_test.go](../../internal/supervisor/mcp_test.go): `TestClaudeCodeToolsList` checks the captured MCP exchange/schema; helper `call` exercises dispatch. [worker_files_test.go](../../internal/supervisor/worker_files_test.go): `workerFilesFixture`, `TestWorkerScopeFilesStartAndSend` exercise the real core through the supervisor file wrapper, not MCP model refusal. |
| Shared ordinary Start | [core.go](../../internal/core/core.go): `api.Start` → `api.start`; `Core.ModelOf` resolves fields; `ScopeOwner.NewThread` is called before the DB inserts; the transaction inserts `threads`, `sessions`, links and `thread_created`, then `Core.launch` prepares the workspace and calls the runner. | [core_test.go](../../internal/core/core_test.go): `TestStartTwiceWithOneKey`, `TestStartAsksTheOwner`; [proposal_test.go](../../internal/core/proposal_test.go): `TestProposedStartWithTheScopesDefaults`. These do not prove pre-creation model validation. |
| Adapter and launch boundary | [agent.go](../../internal/agent/agent.go): `Adapter`, `Spec`; [core.go](../../internal/core/core.go): `Workspaces`, `Runner`, `Core.launch`. | [model_test.go](../../internal/chat/model_test.go): `reports`, `workspaceDirs` show fake-agent readiness/default observations; new catalog/refusal instrumentation is proposed, not present. |
| Design and retained gates | [Turn lifecycle §4.4](../design/overview.md#44-running-a-turn), [control API §5.1](../design/overview.md#51-the-control-api), [agent adapter §5.3](../design/overview.md#53-agent-adapter), [merge gate](../testing.md#the-merge-gate). | Design requirements and landing policy, not execution results. |

No existing test selector is claimed to cover the full refusal invariant.
The catalog matrix, model-error presentation checks and counter instrumentation
below are **proposed integration checks, missing at the baseline**. Their final
file names/selectors must be recorded after implementation, not invented here.

## Deterministic fixture

Use one fresh disposable store and workspace root per case, a fake surface,
real core and caller wrappers, and an instrumented fake runner/adapter. Do not
use a running deployment, real provider, login or live chat service. Extend the
existing `newFront` fixture for order and command checks; adapt
`workerFilesFixture` for an MCP whose `Dial` returns the real scope-bound
supervisor API through the existing wrapper. A stub API that simply returns an
error can check rendering but cannot prove the core created nothing.

The proposed fake selection seam must match the eventual merged #1230 contract:

- Agent `catalog-a` lists exactly `model-a` and `model-b`. Select `catalog-a`
  in the scope and set its default to `model-b` / `medium`, distinct from
  L's explicit `model-a` / `high`. `foreign-model` is absent; a second
  registered agent lists it to catch accidental provider switching. O also
  varies configured defaults deliberately outside this list, as below.
- Agent `no-list` explicitly has no model list. Exercise arbitrary explicit
  `opaque-model` and omission separately, with a distinct configured default
  `opaque-default` / `medium`. This means absence of a catalog,
  not a failed provider lookup or an unknown/unverified capability result.
- Use allowed callers, an enabled scope and repository, valid effort, eligible
  local placement, no usage holds and sufficient budget. Supervisor autonomy
  is `Act`, with the fixture repository allowed; `Watch` or `Propose` would
  mask model validation behind another refusal/proposal.
- Count owner `NewThread`, every workspace preparation path (`Make`, `Adopt`,
  `Confined` if reached), runner `Start`, and fake adapter `Launch` when the
  runner exercises it. A runner spy must count all starts across both agents;
  a fake-runner-only case proves the launch boundary by zero `Runner.Start`,
  not by claiming a real adapter was exercised. Record filesystem inventories
  and DB/event snapshots independently of these counters. Add a proposed
  store write/commit observer for protected thread/session/link/event inserts
  and deletes, including attempts rolled back or deleted before the final
  snapshot. This observer is missing at the baseline; without equivalent
  observations, the claim that no transient creation occurred is NOT RUN.
- Disable unrelated workers/event producers. Establish an explicit completion
  barrier for caller/outbox work and any queued launch work; use bounded waits
  for positive signals, not a sleep as proof of absence. A late effect fails.

Keep model lists synthetic at the adapter boundary: this tests selection
policy, not parsing external output. Real terminal/API/stream parsing must use
sanitized real captures committed under the relevant adapter's `testdata/`,
retaining old captures when formats change. The current MCP schema capture is
[claudecode/2.1.332](../../internal/supervisor/testdata/claudecode/2.1.332).
Fake catalogs or hand-written provider JSON do not establish parser support.

## Four cases for each caller

Apply every row to order, `/new` and `start_thread` using a fresh action key.
All success expectations assume the other admission conditions above are met.

| Case | Selection/action | Required outcome |
| --- | --- | --- |
| L: listed explicit | `catalog-a`, explicit `model-a`, valid effort | Start normally with exactly the selected agent/model and unchanged effort; one worker/thread/workspace and normal events. No other adapter launches. |
| U: unlisted explicit | `catalog-a`, explicit `foreign-model` | Refuse before any thread/workspace/event or agent launch; error identifies `catalog-a`, the rejected model and how to inspect that agent's models. Run the zero-effect procedure below. |
| O: omitted model | `catalog-a`, omit model | Preserve the baseline resolution: explicit field > matching selected-agent scope field > selected-adapter section > legacy instance field only for the default agent > empty for adapter-native default. Preserve effort independently and start normally. No new fallback or default is introduced. |
| N: no list | `no-list`, explicit `opaque-model`; repeat with omitted model | Accept any explicit model unchanged; omission follows existing defaults. Preserve agent/effort and normal start behavior. No catalog alone must not become a new refusal. |

For O, vary the synthetic configured fields to observe each fallback, including
a selected nondefault agent (no leakage of another agent's scope/instance
defaults) and all fields empty (adapter-native default). Order and MCP can
override a scope's agent explicitly to test scope-default isolation; `/new`
instead uses a nondefault-agent scope to test legacy instance isolation.
For each caller also set a configured default to `configured-unlisted`, absent
from `catalog-a`, and require normal unchanged forwarding with a permissive
fake launch. Repeat at the scope, adapter-section and applicable legacy-instance
fallback tiers. #1256 checks explicit models only: validating every resolved
default against the list would change omission behavior and must fail this
check. The fake's acceptance proves forwarding, not real provider support.
L and N must likewise retain their explicit models rather than substitute
their distinct defaults. Do not populate a new overlay or activate #1230
defaults as part of this check. After that feature lands, record its
authoritative merged precedence separately before running.

Use these actions against the fixtures, not a real service:

- **Order:** inject an allowed webhook order via `FrontEnd.Message` with
  `!go repo:file:///unused model:model-a effort:high reply done`; substitute
  the case model or omit `model:`. Select the case agent in the scope; also
  check an explicit `agent:catalog-a` order against another scope default.
- **`/new`:** call `FrontEnd.Command` with `surface.Command{Name: "new"}`,
  a unique ID, an allowed author, a reply reference, and arguments
  `repository=file:///unused`, `prompt=reply done`, `model=<case model>`,
  `effort=high`. Omit the model argument for O. The scope selects the agent.
- **`start_thread`:** dispatch `tools/call` through `MCP.handle` (or `Serve`
  for the serialized response) with `name: "start_thread"`, arguments
  `repo`, `text`, `model`, `effort`, and optionally `agent`; use fixture values
  corresponding to the order above. Omit `model` for O. Call the real core,
  not a canned-error `fakeAPI`. Never launch a real supervisor to make this
  deterministic tool call.

## Zero-effect procedure for every U rejection

1. Record before-state: complete fixture `threads`, `sessions`, `links` rows,
   event count and maximum `events.pos`, workspace-root inventory, owner and
   workspace counters, protected DB write/commit observer positions, and all
   runner/adapter start counters. Use a fresh
   request, not an already accepted key. An existing supervisor fixture may
   have rows/events already: compare deltas, not absolute counts.
2. Execute exactly one caller action and wait for its completion barrier.
   Require the shared Start result to be thread ID zero plus an error;
   observe it with a delegating API spy for the chat/MCP paths. The spy must
   forward to the real core. Assert the refusal is model incompatibility,
   not permission, repository, effort, placement or budget rejection.
3. Require identical thread/session/link snapshots and zero event delta
   (count and cursor unchanged), including no `thread_created`, `input`,
   `turn_started` or failure event. A thread created and subsequently marked
   failed/removed cannot pass. Require zero `ScopeOwner.NewThread` calls, no
   fake-surface `OpenThread`, no workspace preparation calls or new entries,
   and zero runner/adapter launches on every registered agent. Instrumentation
   must catch create-then-delete effects: require zero protected DB insert
   attempts as well as unchanged snapshots, and zero workspace preparation
   calls as well as an unchanged inventory. A final empty directory alone is
   insufficient. Inspect again after draining deferred work.
4. Save the exact error. It must name the selected agent and rejected model,
   say nothing was started, and give an actionable way to inspect that
   agent's models. The final inspection command/API is **missing at this
   baseline** and belongs to the selection owner: record its actual merged
   syntax and verify that it returns this fixture's catalog. Do not invent
   `/models` or treat current `/agent` session information as a catalog.
5. For the supervisor require MCP `result.isError: true` and text preserving
   the reason and guidance, with no “Started thread” or proposal success.
   For order and `/new`, inspect both the delegated core error and the final
   user-visible refusal/reply; neither silence nor a later `api_error` is
   actionable acceptance. Current generic chat start failures may only log;
   presentation is a proposed parent integration check, not shipped behavior.
   Refusal notices/logs and frontend bookkeeping are not new control events;
   the isolated control event log must still have zero delta.
6. Repeat order/command delivery with the same inbound ID and verify no
   thread/workspace/event/launch appears. `start_thread` generates a new key
   in `MCP.call`, so a second tool call is a separate fresh rejection, not an
   idempotency guarantee. Record the repeated observation separately.

When implementing the parent regression, demonstrate that removing the
validation guard makes U fail at its intended assertions, while L/O/N preserve
their behavior; restore the guard before the passing run. Do not add tests or
mutate runtime code in this documentation PR. Focus later local runs on touched
packages with `GOMAXPROCS=4`; full OS and tmux validation stays with the applicable
CI/landing gates. No test run is needed to prepare this record.

## Blank evidence record

For each executed row record **tested revision**, **fixture/platform**
(OS/architecture and fake catalog/runner version), exact **action**, **expected
result**, **observed result**, **evidence**, and **PASS/FAIL/NOT RUN**. Evidence
must include the counter/snapshot deltas and exact error or successful selected
pair, plus the implementing test file/selector and its output. Recheck all links
and selectors at the tested SHA. A missing implementation/inspection path is a
hold, never a PASS. Add separate records for fallback and repeat subcases.

| Case / caller | Tested revision | Fixture/platform | Action | Expected result | Observed result | Evidence | Status |
| --- | --- | --- | --- | --- | --- | --- | --- |
| L / order | — | — | Listed explicit order | Exact listed pair; normal start | — | — | NOT RUN |
| U / order | — | — | Unlisted explicit order | Actionable refusal; all zero deltas | — | — | NOT RUN |
| O / order | — | — | Omit model in order | Existing defaults; normal start | — | — | NOT RUN |
| N / order | — | — | No-list explicit and omitted | Accept unchanged; existing defaults | — | — | NOT RUN |
| L / `/new` | — | — | Listed explicit command | Exact listed pair; normal start | — | — | NOT RUN |
| U / `/new` | — | — | Unlisted explicit command | Actionable refusal; all zero deltas | — | — | NOT RUN |
| O / `/new` | — | — | Omit model in command | Existing defaults; normal start | — | — | NOT RUN |
| N / `/new` | — | — | No-list explicit and omitted | Accept unchanged; existing defaults | — | — | NOT RUN |
| L / `start_thread` | — | — | Listed explicit tool call | Exact listed pair; normal start | — | — | NOT RUN |
| U / `start_thread` | — | — | Unlisted explicit tool call | Actionable tool error; all zero deltas | — | — | NOT RUN |
| O / `start_thread` | — | — | Omit model in tool call | Existing defaults; normal start | — | — | NOT RUN |
| N / `start_thread` | — | — | No-list explicit and omitted | Accept unchanged; existing defaults | — | — | NOT RUN |

Publish only sanitized fixture evidence. Preserve parent implementation,
selection-owner decisions, independent reviews (including required real-Claude
review where applicable), merge-result and final-head/actual-main gates.
This record changes no public protocol, default, fallback, provider, deployment
or existing session. Completing #2453 neither executes nor completes #1256.
