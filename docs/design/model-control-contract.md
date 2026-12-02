# Model-control implementation contract

Implementation contract for #1230 under #1233. #1175 retains the ordinary
effort store/resolver/UI owner; #1232 owns existing-thread application and
#1229 owns supervisor defaults. This initial checkpoint implements no editor,
default storage, launch change, or existing-session operation.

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
their authenticated human caller factories. No caller is granted it by this
checkpoint.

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

## Persistence handoff still awaited from #1175

The effort owner supplies the exact readback/version/reset DTO, binding tuple,
transaction helper and ordinary-start insertion. #1230 will compose model
selection with that contract rather than create a second effort store or
edit the owned resolver/UI. The integration must compare both field revisions
and validate the resulting pair atomically. Reset retains monotonic history
against ABA, and config/scope/owner/agent changes invalidate old bindings.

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
