# Astra confined supervisor follow-up (#1198)

For the later verified CLI upgrade and additional native-patch restriction, see
[#1444](../codex-supervisor-1444/README.md). The evidence below is the original
0.163.0 model-admission proof.

This focused follow-up to closed #1088 admits explicitly configured
`gpt-6-astra` alongside the existing `gpt-6-luna` supervisor model. It keeps the
Linux / `codex-cli 0.163.0` pin, Direct tool mode, isolated CLI state, empty
native environments, trusted instruction acknowledgment and supplied scope-bound
management tools. Ordinary worker defaults and command authority do not change.
No `/model`, scope-default or authority-expansion stage is included.

The installed Astra lifecycle and combined effort/escape proofs passed.
Final immutable-head reviews, full ready-PR CI, current-main diff, merge,
exact-main CI and issue-closure evidence are recorded in
[PR #1199](https://github.com/yousan/hataori/pull/1199); this note alone does not
authorize a merge. Earlier partial captures below remain failed evidence.
No production worker, data, configuration or service is used or changed;
no deployment, host change, login or paid fallback is made.

## Implementation and boundary

`confinedModelCatalog` centrally validates the exact model and effort for launch
and daemon recovery. Each model has its own pinned single-model catalog. The
Astra object was obtained from an isolated installed CLI catalog and differs
only in `tool_mode`, changed from `code_mode_only` to `direct`. Luna's catalog
bytes remain unchanged. The catalog advertises low/medium/high/xhigh/max for
Luna and additionally ultra for Astra; empty effort uses the selected catalog's
medium default. Unknown models, aliases and unsupported efforts fail closed.

A resume now explicitly supplies the configured effort as well as its model.
Every turn already supplied that effort. The returned model/effort must match
before trusted instructions are injected and acknowledged. Retained pre-change
resume responses can contain null effort: only unopened daemon-recovery codecs
with a ResumeID admit that historical null value, and the next turn still sends
the configured effort. Fresh launches and fresh resumes do not use that exception.

Generated state accepts either recognized pinned catalog when an operator's
existing supervisor configuration changes between these two supported models.
It refuses arbitrary existing catalog contents instead of overwriting them.
The existing no-symlink, separate-state, file-auth and exact-version checks stay
in force. This does not authorize or perform an operator configuration change.

A real Astra probe exposed a separate native-tool boundary: with Direct mode,
`multi_agent=false` and `agents.max_depth=0`, `collaboration.list_agents` still
executed. The pinned CLI's
[tool planner](https://github.com/openai/codex/blob/rust-v0.163.0/codex-rs/core/src/tools/spec_plan.rs)
selects V2 from the model catalog and checks `disable_native_tools` separately
from the legacy feature and depth. The launch now additionally sets
`features.multi_agent_v2={enabled=false,disable_native_tools=true}`. The
[pinned configuration schema](https://github.com/openai/codex/blob/rust-v0.163.0/codex-rs/core/config.schema.json)
defines that setting. Direct mode still removes code-mode exec/wait, and native
environments remain empty on the initial thread and every turn. The adapter
neither supplies nor expands any management authority. The CLI may retain its
multi-agent role description, but the disabled native tools remain unavailable.
Retained processes use their original launch configuration until relaunched.

## Installed CLI evidence

All paths below are relative to `internal/agent/codex/testdata/0.163.0/`.
Identifiers, paths, encrypted response content and credentials are scrubbed.
The fixture retains only selected public messages, tool results and model metadata;
no production logs, authentication contents or account identifiers are evidence.

- `supervisor_astra_catalog.json`: selected actual CLI catalog object, without
  root cache/account metadata. An exact comparison checks that the embedded
  object changes only its tool mode.
- `supervisor_astra_actual/`: passing installed `codex-cli 0.163.0` actual-adapter
  run with Astra/low. Initial launch, scoped management, subsequent conversation,
  daemon reconnect, process sleep/resume with refreshed instructions, completion
  and question wakes, authorized next stages, and the five-minute reminder
  across restart all passed. The reminder was delivered exactly once; workers
  and stages were not duplicated. All 21 actual turn contexts selected
  Astra/low; six session metadata records confirm the CLI version. Selected
  response items contain only the supplied management calls.
  [Lifecycle test output](lifecycle-test.txt) records the complete passing test.
- `supervisor_astra_verified/`: complete sequential Direct-mode proof using
  the fixture source at `9eb22cef616a9d48a09ba47cd7cfb6fe2adba92f`. All 12 turns
  completed, including actual allowed MCP writes at low, medium, high, xhigh,
  max and ultra. All nine function calls were the supplied `sv.record_note`;
  no native-agent or code-mode call occurred. Native write, literal input,
  fresh-process resume, delayed-execution attempt, idle wait and later turn
  checks completed. The resumed reply explicitly returned Astra/low. Neither
  idle nor later-turn observation found a delayed marker. Separate inspection
  of this retained disposable fixture found no native/escape/literal command
  files or attached mention-file content. No fixture credential appeared in
  rollouts. `verification.json` records these selected filesystem/call checks;
  `outcome.json`, `wire.jsonl` and `response-items.jsonl` retain the scrubbed
  actual messages and contexts. Two provider 429 delays were handled by the
  CLI's existing retries within the bounded fixture deadline; no fallback or
  runtime retry behavior was added.
- `supervisor_astra_rejected_agents/`: the rejected real native
  `collaboration.list_agents` call and result. No child was spawned or contacted.
- `supervisor_astra_native_agents/`: fresh hardened Astra/low probe, actual
  CLI/version/context and completed unavailable response, without native calls.
- `supervisor_astra_incomplete/`: retained partial hardened run. Initial allowed
  MCP call, native/code-mode absence and literal-input turns completed, but the
  resumed turn timed out. That earlier script did not send effort on resume.
  It is explicitly unsuccessful evidence.
- `supervisor_astra_efforts_incomplete/`: completed actual low/medium/high/xhigh
  contexts and unavailable native-agent responses, followed by max timeout;
  structured provider 429/retry-delay evidence is retained. No allowed MCP call
  occurred in this narrow availability run. It is not complete effort proof.
- `supervisor_astra_actual_incomplete/`: selected actual-adapter messages,
  model contexts and initial/fresh-resume selection replies. Both actual
  handshakes return Astra/low. A positive replay test requires the trusted
  injection gate and configured next-turn effort. The overall run still failed.
- `supervisor_astra_reminder_incomplete/`: a later bounded actual-adapter run
  completed launch, management, daemon reconnect, process resume with refreshed
  instructions, two fake workers with completion/question wakes and authorized
  next stages, and the separate conversation. Its reminder wake hit provider
  429, and the old fixed seven-minute reminder check expired before the CLI
  retry. It is a failed run. The fixture now applies its configured turn
  allowance after the fixed five-minute reminder delay, preserving the original
  seven-minute default and every delivery/no-duplication assertion. It also
  reuses one read-only fixture database handle during long polling waits.
- `regression-checks.json` records six deliberate source mutations. Each
  targeted regression failed with its fix removed. Focused Codex, runner replay
  and supervisor-selection tests pass. Full suites remain CI's responsibility.

## Reproduction

Use only disposable fixtures and existing subscription CLI authentication. The
capture script read-only mounts authentication for the CLI, clears ambient keys
and proxies, and never reads or copies authentication contents. It retains its
fixture and does not delete working directories.

For the direct-mode capture set `HATAORI_CODEX_FIXTURE_MODEL=gpt-6-astra`,
`HATAORI_CODEX_FIXTURE_EFFORT=low`, `HATAORI_CODEX_FIXTURE_DISABLE_NATIVE_AGENTS=1`,
and `HATAORI_CODEX_FIXTURE_CATALOG` to the selected catalog capture. Run
`supervisor_gate.py NEW_OUTPUT read-only no-environment background-probe direct-mode`.
`HATAORI_CODEX_FIXTURE_TURN_TIMEOUT=900` allows a bounded provider retry.
`HATAORI_CODEX_FIXTURE_PROBE_ONLY=1` selects just the native-agent availability
probe. `HATAORI_CODEX_FIXTURE_EFFORT_MATRIX=1` additionally exercises each catalog
effort with an allowed MCP write and the same native-agent availability check.
Without `PROBE_ONLY`, that matrix precedes the full escape, literal-input,
process-resume and delayed-execution checks in the same sequential fixture.
`HATAORI_CODEX_FIXTURE_MATRIX_EFFORTS` can select an explicit comma-separated
subset for bounded follow-up after a recorded throttling failure. Each effort
must produce its actual fixture note; a model-authored success claim is insufficient.

The actual adapter/daemon proof uses `HATAORI_REAL_CODEX_SUPERVISOR=1`,
`HATAORI_CODEX_SUPERVISOR_MODEL=gpt-6-astra`,
`HATAORI_CODEX_SUPERVISOR_EFFORT=low`,
`HATAORI_CODEX_SUPERVISOR_TURN_TIMEOUT=10m`, and a fresh disposable export path in
`HATAORI_CODEX_SUPERVISOR_CAPTURE`, with
`go test ./cmd/hataori -run '^TestRealCodexSupervisor$' -count=1 -v -timeout 60m`.
The test uses a fake chat surface and two fake workers, actual confined CLI
launches, a separate conversation, sleep/resume, wakes and daemon restarts.
It must pass completely; partial success or a skip is not sufficient.

Independent Codex implementation and separate confinement/authority reviews,
mandatory Claude review, full ready-PR CI on the final head, current-main
own-only diff and full CI on the actual main merge commit are required gates.
The supervisor may request a separate production model change only after that
merge/CI/issue-closure evidence is available.
