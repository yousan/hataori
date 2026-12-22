# Model-control implementation contract

Implementation contract for #1230 under #1233. #1175 retains the ordinary
effort store/resolver/UI owner; #1232 owns existing-thread application and
#1229 owns supervisor defaults. The current checkpoint contains independent
storage, core operations, chat/HTTP handlers and an unmounted Settings editor.
It does not activate the composed service or change an actual launch/session.

## Shared authority

`control.ModelTarget` names `ordinary-default`, `supervisor-default`, or
`thread`; actions are `read`, `set`, and `clear`. The first operation accepts
only ordinary defaults. Other target kinds return `ErrNotSupported` without
reading a session. Later owners add their exact target-resolution case, not
another person/permission implementation.

`api.authorizeModelControl` is the one model-control authority path. It
re-resolves a relayed `From`, then uses the existing `act/check/granted`
chain. Reads require current scoped membership and the operation read grant.
Writes additionally require `OpModelControl` and the current human instance
owner; input grants do not imply it. Agent/session, proposal and limited
plugin callers cannot write. The client named by `Scope.Owner` is not a
human permission role. The returned scope/client/owner/agent tuple is
server-resolved and must be checked again in the write transaction; it is
not a durable bearer grant. Frontends must bind the new grant only through
their authenticated human caller factories. Chat binds it only for a surface
Person, with From and the channel's scopes; the core still decides ownership.
Dashboard grant activation awaits the composed service. Agent, plugin and
control-socket factories receive no new grant.

Future thread resolution must use the existing scope-hiding and private-read
checks, preserve `OrdinaryOnly`, and bind session/native identity before
exposing a value. No thread implementation is supplied here. Unknown target
or action names never fall through to another operation.

## Adapter compatibility

`agent.SelectionValidator.ValidateSelection(SelectionRequest)` is an optional
pure adapter capability, wrapped by `agent.ValidateSelection`. Its inputs
are the pair, mode (`ordinary-launch`, `confined-launch`, `existing-session`),
and daemon-observed execution-target version/platform. They are not supplied
by chat or a browser. Validation does no process, network, credential, login,
or provider I/O. An absent validator/observation is unknown, not supported.

The result has supported/unsupported/unknown state, exact resolved pair,
evidence revision and refusal reason. Support must resolve both fields and
preserve any explicitly selected value. There is no silent effort downgrade,
model alias substitution, agent/provider switch or mode widening. The evidence
revision participates in preference CAS. Compatibility is neither permission
nor an applied-model receipt. Adapter implementations own names and supported
pairs; the core never maintains a provider model list.

## Persistence and the exact #1175 handoff

The effort owner supplies the exact readback/version/reset DTO, binding tuple,
transaction helper and ordinary-start insertion. #1230 will compose model
selection with that contract rather than create a second effort store or
edit the owned resolver/UI. The integration must compare both field revisions
and validate the resulting pair atomically. Reset retains monotonic history
against ABA, and config/scope/owner/agent changes invalidate old bindings.

The independent implementation now provides:

- `store.ModelDefault`: model-only rows keyed by scope/selected agent; durable
  revisions, clear tombstones, sticky stale state and transaction-bound receipts.
  `InvalidateModelDefaults` observes the complete configuration at activation,
  not during reads. Configuration ABA never reactivates a retired row.
- `control.ModelPreferences`: optional in-process read/update API. Omitted
  fields retain values, empty fields clear, version and key are explicit.
  Readback separates stored/configured/requested and verified next-start pair;
  unknown capabilities leave the verified pair empty. A duplicate returns the
  exact original committed receipt after current authorization, not a claim
  that its old version is still current.
- `core.ModelEffortStore.Read(ctx, q, scope)` returns
  `ModelEffortSnapshot{Agent, Stored, Configured, Effective, Version}`;
  `Write(ctx, tx, scope, value, expectedVersion)` changes only effort inside
  the caller's transaction, without committing. This is a proposed narrow
  adapter over #1175's existing helpers, not a second effort schema.
- `ModelControlService.Evidence(scope, agent)` is a pure snapshot of trusted
  version/platform/capability revision for that scope's eligible execution
  targets. A local observation cannot establish support for a remote target.
  Missing evidence refuses writes; no new probe/provider execution is added.
- `ordinaryPreferenceSelection(ctx, tx, scope, selected, model, effort)` is
  ready for the owned insertion. The start owner preserves authorization,
  accepted-key order, confined exclusion and approved-proposal replay. Initial
  proposal resolution and actual new-start resolution must consume a coherent
  transaction. This helper is not yet called from Start or shared ModelOf.

The remaining owner handoff is the small adapter over `readWorkerEffort` and
an extracted transactional effort write, plus coordination of the existing
effort-only route through shared authority and pair validation. A successful
legacy effort edit must invalidate model CAS too. The current #1175 DTO and
binding were inspected on its published PR; no donor source was imported.
`InitializeModelDefaults` must not be wired until this composition is complete.

### Provisional #1175 reconciliation

SAME213's [comment 7338887283](https://github.com/yousan/hataori/issues/1175#issuecomment-7338887283),
based on #1235 at `2977db99cd79ecda6240eff0abba8dd4158310b2`, agrees with the
published Read/Write and ordinaryPreferenceSelection signatures. This releases
the **contract for independent consumer work**, not any adapter source,
invalidation clearance, caller hunk or activation:

| Seam | Owner and status |
| --- | --- |
| ModelEffortStore shape; ModelControlService; shared authority/pair validation; ordinaryPreferenceSelection helper | SAME221 owns these existing #1230 modules. The provisional mapping is usable for composition tests. |
| Adapter over readWorkerEffort; extracted transactional effort CAS | SAME213 will supply it. Read uses only q; Write uses only tx, rejects empty/stale field version, advances revision on clear/same-value edits, and neither authorizes nor validates the pair nor commits. No second effort schema. |
| Legacy effort setter | SAME213 retains its hunk and existing dashboard/Origin/proof restrictions, adding shared authority and full-pair validation before activation. An effort-only edit must invalidate the combined version. |
| Ordinary Start and initial proposal insertions | SAME213 retains caller hunks. Preserve authorization/validation and accepted-key order; exclude confined work and approved-proposal replay. Freeze the initial proposal pair in its transaction; approval does not resolve defaults again. |
| Effort source/owner-return invalidation | Uses #1175's durable per-scope source generation. `observeModelSource` commits the observation in its own transaction before any preference transaction; the binding, version and receipt include the generation, so a configuration or owner that returns to an earlier value refuses an earlier version or receipt. |

The synthetic consumer tests in model_effort_composition_test.go verify that
clear/same-value effort changes invalidate combined CAS even when requested and
resolved values return to their original state, and that the ordinary helper
reads the caller's uncommitted pair and rolls back with it. They do not test
the unreleased real adapter, legacy authorization route, Start insertion or
UI. The service stays inactive. The remaining handoff is concrete adapter/caller
code, not another request for signatures or full UI release.

Chat registers one target dispatcher. Only explicit `target:scope` has a
handler; malformed text commands and future targets never become agent input.
Readback goes to the authenticated person's DM. HTTP uses the existing signed
session, Origin/Host and recent web-proof gates. These optional in-process and
dashboard routes add no control-socket message or event format. Old/absent
implementations return unsupported; no Start/Send/config fallback exists.

The Settings component is independent and not mounted in #1175's owned
SettingsAdministration hunk. It reads without saving, requires explicit field
actions, preserves omitted fields, and keeps committed receipts separate from
current readback. A network-uncertain retry retains the exact request/key;
stale writes require a fresh read and explicit edit. Its catalog additions
and generated build do not waive the desktop composition gate.

Codex compatibility is deliberately narrow: ordinary support uses only the
retained Linux/0.163.0 Luna-low workspace-write/never launch and exact response;
other ordinary configurations/pairs remain unknown. Confined validation
delegates to the existing catalog admission function without widening it.
Existing-session application remains unknown. Other adapters without the
optional validator remain unknown. Wider ordinary support and execution-target
observations require evidence through the authorized lane, not assumptions
from an operator report or from a confined capture.

The exact supported/unknown target tuples, source propagation gap, smallest
missing observation interface and dispatch boundaries are recorded in
[model-selection-observations.md](model-selection-observations.md). A scalar
local observation cannot stand in for heterogeneous eligible targets.

Precedence for future ordinary starts is explicit field, valid stored ordinary
override, matching configured scope, selected adapter section, legacy instance
field only for the default agent, then adapter-native default. Shared
`Core.ModelOf` also serves supervisors: ordinary stored overrides must be
applied at an ordinary-only seam. Existing sessions and supervisor defaults
are unchanged. Readback distinguishes requested/stored/inherited/resolved
next-start values; none is represented as verified active-session state.

## Handoffs and gates

#1232 can prepare adapter selection/application evidence and durable intent
modules against the types above. #1229 can prepare supervisor preference
storage/resolution against the same types. Neither target is enabled here.
Before their writes are exposed they consume this authority path and their
own reviewed identity, privacy, confinement and safe-application contracts.
No shared filename releases another owner's hunks or waives existing holds.

Each implementation retains independent Codex implementation review, separate
authority/privacy review and mandatory real-Claude review through the authorized
reviewer lane. Focused synthetic tests, exact final ready-head full CI,
own-diff/current-main verification, normal authorized merge, actual-main full
green CI including macOS, and issue closure are required. No local full/tmux
tests, provider/live-service execution, production/config/credentials/host
actions, deployment, release or tags are part of this work.

Initial checkpoint verification: focused `TestSelection*` and
`TestModelAuthority*` tests pass in the agent and core packages; `go vet ./...`
and `gofmt -l .` pass. Compiling negative controls remove the current-owner
predicate (member and spoofed-owner writes then fail the tests) and explicit
pair preservation (model substitution and effort downgrade then fail). The
guards are restored and the focused tests pass again. No live process or
provider evidence is claimed by these synthetic tests.

Further checkpoint verification is recorded in
[model-defaults-1230.md](../evidence/model-defaults-1230.md). Independent reviews,
real-Claude final-head review, ready-head full CI, integration and actual-main
gates remain outstanding; a draft checkpoint is not Done.
