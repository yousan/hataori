# Execution-target evidence and integration handoffs

This bounded #1230 continuation uses repository source and retained sanitized
captures only. It extends the [shared contract](model-control-contract.md)
under #1233. No CLI, execution target, provider or running session was probed.
Compatibility below describes the adapter contract, not a deployment.

## Supported and unknown tuples

Every supported row still requires a trusted observation of the actual eligible
execution target. No runtime producer supplies ModelControlService.Evidence yet.

| Adapter, platform, CLI | Mode/policy and selection | Contract result |
| --- | --- | --- |
| Codex, Linux, 0.163.0 | Ordinary, workspace-write/never, gpt-6-luna / low | Supported by retained start/wire.jsonl: exact request and matching thread/start response. |
| Codex, Linux, 0.163.0 | Confined, existing isolated Direct catalog and all confinement checks; gpt-6-luna / low, medium, high, xhigh, max | Supported by confinedModelCatalog. Empty effort resolves to medium. Original #1088 lifecycle/escape proof used low; catalog admission is not a separate lifecycle capture at each effort. |
| Codex, Linux, 0.163.0 | Same confined boundary; gpt-6-astra / low, medium, high, xhigh, max, ultra | Supported by confinedModelCatalog. Empty effort resolves to medium. #1198 retains actual-adapter lifecycle proof at low and completed Direct-mode allowed-tool proof at all six efforts. |
| Codex, Linux, 0.163.0 | Ordinary with another sandbox/approval policy, model/effort, or empty native-default field | Unknown, including every ordinary Astra pair. Confined evidence cannot establish ordinary support. |
| Codex, another/missing CLI version or platform | Any pair/mode | Unknown; no version range or platform equivalence inferred. |
| Codex, Linux, 0.163.0 | Confined, model/alias/effort outside the selected pinned catalog | Unsupported, without substitution. |
| Any adapter/target/version | Existing-session application, any pair | Unknown under the current contract. Same-pair fresh-process resume does not prove changing an existing native conversation at a safe boundary. |
| Claude Code or another adapter lacking SelectionValidator | Any pair/mode | Unknown under this optional contract; launch flag syntax and unrelated captures are insufficient. |

Ordinary provenance: internal/agent/codex/testdata/README.md and
testdata/0.163.0/start/wire.jsonl. Confined provenance and limits:
[#1088](../notes/codex-supervisor-1088/README.md) and
[#1198](../notes/codex-supervisor-1198/README.md). Partial/failed captures are
not completed proof. Adapter selection and non-widening tests are in
internal/agent/codex/selection.go and selection_test.go.

Operator reports of deployment or an active model remain operator evidence;
they do not identify every eligible execution target's capability or prove
in-place model switching. No rollout is inspected, changed or repeated here.

## Where the observation is lost

| Source seam | Available information | Missing selection information |
| --- | --- | --- |
| agent.Health; Codex/Claude Code Adapter.Probe | CLI version and installation/login result | Platform, target/policy identity and freshness contract. Probe executes processes; it is not called by this work. |
| cmd/hataori/placement.go, local Observe | Resource/readiness and installation/login flags | Discards Health.Version; callback performs I/O/reconciliation and cannot run inside preference transactions. It is absent in never-enabled implicit-local placement mode. |
| internal/worker/resident.go, probe/health | Registered agent/config, boot, installation/login | Discards CLI version; no platform or adapter launch-policy identity. |
| internal/workerproto/bodies.go and protocol.go | Registration binding, boot, agent/config, negotiated transport | Protocol 1.3 is not CLI 0.163.0. AgentHealth lacks CLI version/platform and a negotiated selection-observation capability. ConfigDir metadata is not capability evidence. |
| cmd/hataori/machines.go, remote Observe | Cached health matched to agent/config default, connection/inventory checks | Ready remote targets cannot inherit the local daemon's CLI version or adapter policy. |
| internal/core/placement.go, choosePlacement | Configured machines, scope allowance, adapter allowance | Preference evidence must cover every target policy may select, not merely one currently ready target. |
| internal/worker/operations.go, start | Registered configuration and installation/login recheck | No selection-observation generation is carried or compared before launch. Preference-time compatibility is not a launch receipt. |

## Smallest missing interface or observation

The missing producer is a pure read of an already obtained, immutable snapshot,
not another Probe call in Evidence or ValidateSelection. Its logical tuple is:

- Coverage: scope, selected adapter, selection mode, complete eligible-target
  set and revision. Configured/allowed but unavailable targets stay included
  with unknown observations, rather than disappearing until they can launch.
- Each target: opaque configured/registered binding and generation; local
  observation generation or remote connection generation plus worker boot;
  exact agent/config key; observed CLI version/platform; actual launch-policy
  identity needed by the adapter; adapter evidence/catalog revision; validity
  and expiry. All values must come from the authoritative target, not a chat
  argument, copied local version or model label.
- Public readback excludes credentials, config contents and host paths. The
  snapshot changes neither adapter/provider nor permission/confinement policy.

ModelSelectionEvidence currently carries one Version/Platform/Validator and an
opaque Revision. Its smallest safe producer covers **one complete target**
(including implicit local), or a separately proven uniform set. It cannot
represent an arbitrary heterogeneous set by assuming the local sample applies.
Until an adapter-owned aggregate explicitly validates complete target coverage
and identical resolved pairs, heterogeneous/partial coverage stays unknown.
No aggregate is implemented; the local producer below covers one target.

The outer Revision covers target coverage, binding, launch policy and
observation validity. Expiry, disconnect/rebind, boot/version/policy changes
invalidate it, including a return to an old version after an intervening
generation. A missing/expired snapshot reads unknown. Preference CAS includes
this revision and the adapter's evidence revision, and rechecks both before
commit. Synthetic tests cover missing evidence, mid-write changes and rollback
of both fields/revisions/receipts when even the resolved pair stays unchanged.

Actual start/dispatch also needs a narrow selected-target generation check:
current binding/policy/capability must still match. Changed or unknown targets
refuse or remain pending without silent rerouting/substitution. Existing
installation/login/confinement admission remains necessary. Compatibility does
not promise present provider availability. This identifies a Start/admission
handoff; it does not release SAME213's owned Start hunks.

For local-only operation, the smallest missing operator observation is an
authorized, trusted version/platform/policy/binding-generation sample for that
exact configured target, with complete eligibility coverage and invalidation
rules. An old capture supplies compatibility, not that sample. Remote operation
needs an additive negotiated worker observation and launch-generation check;
old peers remain unknown. Any wire extension follows docs/protocol.md and
worker version/golden rules. A typed observation and authoritative provenance
are needed, not a screenshot or another target's version. No new operator
observation or capture is requested or performed here.

## Snapshot source owners and minimal proposed handoffs

This map distinguishes source provenance, an active reserved hunk and an
unassigned new seam. A commit author or shared filename is not a release.
The bounded source/forge check below makes no claim of exclusive ownership of
any whole file and reserves no protocol version.

| Required hunk | Established owner/provenance | Minimal proposal; status |
| --- | --- | --- |
| Local Observe in cmd/hataori/placement.go; eligibility in core/placement.go; remote cached Observe in cmd/hataori/machines.go | Merged machine-core #963 / PR #1090, commit 5222b39e; the remote availability guard is #964 / PR #1098. The #963 claim identifies the reserved machine-core session. No current producer assignment/release is established for the new selection snapshot. | Machine-core producer supplies a read-only immutable target inventory accessor, including implicit local, complete eligible coverage and binding/observation generations. Preserve resource/reconciliation callbacks; do not invoke them from preference transactions. SAME221 consumes only the accessor. This producer is proposed, not implemented/claimed. |
| Resident.probe/health in internal/worker/resident.go | Merged machine-worker #959 / PR #1082, commit 039fd170; agent/config metadata also comes from #962 / PR #1085. Active #966 / PR #1109 edits Options.LoginGuard/LoginTimeout and Resident.loginAttempts, not probe/health. | A narrowly assigned resident producer retains the already-authorized observation's CLI version/platform and effective policy identity under the exact registered config/boot. A distinct generation changes on invalidation. No authorization to run Probe, expose ConfigDir or edit login lifecycle follows from this proposal. |
| workerproto AgentHealth/Health/Start; negotiated capability, version and goldens | Original worker protocol #957 / PR #1078. Active machine-login #966 / PR #1109 owns its login capability/negotiation and 1.3 -> 1.4 version/golden append. #967 / PR #1110 is next in that integration chain and explicitly awaits a release for compatibility/protocol integration. | Coordinate one additive selection-observation capability and Start expected-generation/refusal contract with that owner. Keep 1.0-1.3 immutable, preserve #966's future 1.4 corpus, and choose the version only after the actual integration base is known. Old peers remain unknown. No release has been supplied for this new capability. |
| Remote Start generation binding in runner/machines.go and worker/operations.go | Existing machine-core/worker implementation. SAME205 / #1242 / PR #1246 owns only actRemote and machineEffectFor error classification; #985 / PR #1049 separately owns launchRemote repository-environment additions. | Carry and compare the selected target's generation immediately before the effect, without editing those error/env hunks. Resident admission owns refusal on mismatch. New selection-generation integration has no assigned/released owner yet. |
| ModelControlService.Evidence consumer, pair/CAS validation and readback | SAME221 / #1230, PR #1236 | Already owned. Consume the released snapshot as data, require complete compatible coverage and freshness, and keep unknown paths inactive. Neither #1175 nor #1232 is asked to implement remote observation. |

The exact active coordination records are
[#966's login-only protocol handoff](https://github.com/yousan/hataori/issues/966#issuecomment-7235047754),
[#967's held integration boundary](https://github.com/yousan/hataori/issues/967#issuecomment-7234406290),
and [SAME205's limited #1242 claim](https://github.com/yousan/hataori/issues/1242#issuecomment-7337989248).
The #1109 patches confirm that its resident change does not edit probe/health
and its protocol additions describe ephemeral login, not selection support.
#1110 currently contains standalone installer files, not this observation
producer. An installed worker binary/platform is also not the selected agent
CLI's version/platform. These are narrow coordination points, not a dependency
on completing all login/installer work before independent snapshot tests.

The smallest unresolved producer handoff is therefore a named implementation
owner plus an exact read-only inventory signature and invalidation/expiry
semantics. A single-target local producer may be developed independently of
the remote wire extension if it proves complete local-only eligibility and
returns unknown otherwise. The supervisor has since assigned that local
producer to #1230 (below). Runtime collection stays outside this task.

### Local producer (implemented)

The supervisor assigned the pure local producer to #1230. It lives only in the
new files internal/core/selection_candidates.go and its test; no existing hunk
is edited.

- `SelectionObservations` holds local samples in memory. `Record` takes a
  `SelectionSample` (agent, CLI version, platform, opaque launch-policy
  identity, expiry) and refuses one with any field empty. Nothing is filled
  from a default, `runtime.GOOS`, a model label or another target. `Forget`
  drops a sample. Each record or forget gets a new generation under a random
  per-process epoch, so a return to earlier values (A -> B -> A) or a restart
  never reproduces an earlier revision. A restart starts with no samples.
- `Core.ReadSelectionCandidates(obs, scope, selected, now) CandidateSnapshot`
  lists every target the configuration lets the scope's ordinary starts of the
  agent use (implicit local, or every allowed placement machine, whether or not
  it is ready). It copies the recorded local sample and starts no probe,
  reconciliation, transaction or process. A remote target is always "not
  observed". The snapshot is complete only when every eligible target has a
  current, unexpired sample for that agent.
- `SelectionEvidence(snapshot, validator)` yields ModelSelectionEvidence only
  for a complete snapshot of exactly one observed target; anything else is the
  empty evidence, which the model controls read as unknown and refuse.
  `Core.LocalSelectionEvidence` adapts it to `ModelControlService.Evidence`.

Synthetic tests cover each unknown case (no sample, expired, other agent,
forgotten, scope or agent excluding local, remote also eligible), refusal of
incomplete samples, revision non-reuse across A -> B -> A and a new epoch, and
the model controls end to end: unknown refuses, a sample makes the pair
supported, a re-observation invalidates a held version, expiry returns to
unknown.

**Not done here, and the exact remaining gap.** Nothing calls `Record` yet,
and the daemon does not construct ModelControlService. The only local source of
a CLI version today is `agent.Health.Version` from `Adapter.Probe`, called in
the local `p.Observe` closure in cmd/hataori/placement.go (machine-core #963,
PR #1090). It discards the version, and it does not exist in never-enabled
implicit-local mode. A launch-policy identity and an expiry are not produced by
any adapter today. Feeding `Record` therefore needs either a narrow hunk in
that closure (owner: machine-core) or a new, separately authorized local
observation. Neither is taken or inferred here. Platform must also come from
that observer, not from a default. Remote targets stay unknown until the
worker-protocol owner (#966) releases an observation capability and real
evidence exists. No protocol version is allocated here.

## Dispatch-ready boundaries

| Issue / owner | Independent slice | Exact insertion or dependency |
| --- | --- | --- |
| #1230 / SAME221 | Model modules, synthetic evidence/CAS regressions and this source map. | #1175 comment 7338142786's readback/version/reset/binding and transaction/Start seam, plus trusted target snapshot above. Service remains inactive. |
| #1232 / SAME227 | New durable selection intent/revision/idempotence/recovery modules; busy-boundary tests with synthetic adapters; separate thread handler/resolver. | Shared types must reach main; connect only core/model_authority.go target resolution and chat/model.go command arguments/target dispatch after reviewed helper/schema handoff. Actual apply additionally needs target-bound native identity, application evidence, boundary attribution and receipts. Ordinary Settings/effort UI are not dependencies. |
| #1229 / SAME221 as later assignment, not started here | Separate issue branch after claim checks: supervisor overlay store/resolver, pure precedence/binding/CAS/refusal tests, separate chat/Settings handler. | Supervisor case in common authority; narrow Sessions.Config model/effort overlay; runtime invalidation notification to existing safe-idle refresh. Mutation exposure needs confined-target observation; existing-session refresh needs #1232's verified identity/apply/receipt contract. No dependency on ordinary UI completion. |

#1232's thread resolver preserves scope hiding, current private-read policy and
OrdinaryOnly, and binds the session's agent/native identity rather than today's
scope default. In-transaction rechecks use the active reader; the existing
Store.DB-based threadScope cannot be called unchanged from Store.Update.
Person/grant/revocation decisions stay in the shared checker. Omitted chat
target resolves only an already linked thread; otherwise refuse. Explicit scope
requests reject thread-only arguments rather than silently ignoring them.

#1229 precedence: explicit same-session selection > valid supervisor overlay >
configured supervisor fields > existing configured model fallback/high effort.
Ordinary stored overlays never enter shared ModelOf. A saved default is not an
applied model: running sessions retain old verified state and pending desired
state until safe refresh/readback. Preserve identity, questions, pending input,
background work, attached users, notes and confinement; never force-stop.
#641 safe-idle behavior alone does not prove arbitrary model-change support.

SAME213 retains #1175 effort/store/Start/UI hunks and the accepted order
#1174 -> #1226 -> #1175 -> #1176 -> #1177. The retained request is next-idle,
not an interruption or whole-file release. No donor branch is imported and no
implementation/claim of #1232/#1229 occurs in this continuation.

Every implementation retains independent Codex implementation review, separate
authority/privacy review, mandatory real-Claude final-head review through the
authorized lane, focused tests, exact ready-head full CI, current-main own-diff,
normal authorized merge after genuine holds clear, actual-main full green CI
including macOS, and issue closure. Existing authority/session/privacy,
desktop, provider/reviewer/integration holds remain. Draft OS skips are not
completion. No new approval gate, local full/tmux tests, provider/capture/host/
runtime/config/credential/deployment/release/tag actions. Every downstream
dispatch explicitly requires reading deployment ops AGENTS.md first; ops #23
says it is not injected.
