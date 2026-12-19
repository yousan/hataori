# Action reason catalog inventory

Issue #1780, part of #1735. Inspected source commit:
`f5dc798704a92553ac1ce0a26e3f8a3aa938f4c8`.

This family contains data and standard-library-only tests. No runtime consumer,
producer, loader, shared configuration, event or protocol changes. Catalog IDs
are private presentation keys, not wire or reason codes: stable reason-code
production and runtime mapping stay in #1735.

## Scope

Fixed chat-visible reasons for an approved proposal that did not run and for a
held machine action that was refused, plus the chat line that shows a refused
held action:

| Producer | Function | Branches | Chat consumer |
|---|---|---|---|
| `internal/core/proposal.go` | `proposalOutcome` | plugin stop, forbidden, disabled, not found, unknown agent/effort, file copies, session refused | `internal/chat/show.go` `proposalDone`, failed fallback |
| `internal/core/deferred_proposal.go` | `answerProposal` | approved deferred proposal whose authority or target changed | `internal/chat/show.go` `proposalDone`, deferred branch |
| `internal/core/away.go` | `heldRefusalReason` | authority/scope disabled, request no longer open, session/run/turn/request changed, generic safe refusal | `internal/chat/held_reason.go` `heldReason` |
| `internal/core/away.go` | `queuedRefusalReason` | answer no longer accepted, queued answer / pending input / initial input withdrawn | `internal/chat/held_reason.go` `heldReason` |
| `internal/chat/held_reason.go` | `heldRefusedNotice` | `machine_action` with state `refused` (posted by `internal/chat/show.go` `rowsFor`) | itself |

`source-inventory.json` names, for every entry, the repository path, function,
exact source statement and reason expression, the branch it is returned in,
and its chat consumers. `bindings` maps a source expression to its already
formatted string parameter; `resolve` maps an error variable to the file that
declares it with `errors.New`. `exclusions` lists every other reason-producing
statement of those functions, with why it has no entry.

The tests collect every `return` of `proposalOutcome`, `heldRefusalReason` and
`heldRefusedNotice`, every assignment to `reason` in `answerProposal`, and every
`Text:` in the `machine_action` case of `rowsFor`, and require them to equal the inventory's
entries plus exclusions, so a new or changed branch fails. They also check that
each named consumer expression still exists.

## Reason codes

Since #1919, `proposalOutcome` gives each failed branch a stable code and its
named parameters besides its English words, and `proposal_answered` carries
them as `reason_code` and `reason_params` (protocol 4.12). The chat front end
maps the code to its entry in `internal/chat/proposal_reason.go`
(`proposalReasonIDs`) and renders it in the thread's language. An inventory
row's `code` is that code: the test checks that the producer's statement
gives it with the bound parameters, that it names the row's entry
(`actionreason.proposal.<code>`), and that the chat maps exactly these codes.

Since #2905, `answerProposal` gives its failed branch the code
`deferred_changed` in the same `proposalReason` literal, and the deferred
`proposal_answered` carries it as `reason_code` (protocol 4.24). It shares
`proposalReasonIDs` with `proposalOutcome`: the test checks that the chat maps
exactly the codes both give. The deferred branch of `proposalDone` renders a
coded reason through `proposalReason` and keeps an uncoded one's words.

Since #1962, `heldRefusalReason` gives each branch a stable code
(`unauthorized`, `not_open`, `changed`, `unsafe`) besides its English words,
and a refused `machine_action` carries it as `reason_code` (protocol 4.16). The
chat maps it in `internal/chat/held_reason.go` (`heldReasonIDs`) to
`actionreason.held.<code>` and renders it, inside
`actionreason.held.refused_notice`, in the thread's scope language. The
literal and the chat map of each coded producer are listed in the test's
`actionreasonCodeFamilies`.

Since #2904, `queuedRefusalReason` gives the refusals of queued input that is
withdrawn or no longer accepted a code the same way (`answer_not_accepted`,
`answer_withdrawn`, `pending_withdrawn`, `initial_withdrawn`); the runner and
`RevalidateInitial` take code and words from `QueuedRefusalReason`, and
`machine_action` carries the code since protocol 4.23. Its codes share
`heldReasonIDs` and the `actionreason.held.` prefix with `heldRefusalReason`:
the chat map must hold exactly the codes of both. A refusal without a code
(one stored before codes) keeps its producer's words unchanged inside the
notice. The notice's English oracle is the fallback
`return` of `heldRefusedNotice`.

`fallbacks` lists entries no producer's words came from:
`actionreason.proposal.unknown` is shown for a failed proposal without a known
code, such as one stored before codes, and `actionreason.held.unknown` for a
refused held action with a non-empty code the chat does not know, so a stored
English reason is never translated by guessing. Its English has no source oracle; its example checks
both languages.

## Examples

`examples.json` has one bilingual example per entry and the four held reasons
inside the refused-action line. English is computed independently from the
producer's literals, concatenation, `fmt.Sprintf` or resolved `errors.New`
literal and must equal the catalog's English byte for byte. These are
application-owned text examples, not chat service or agent captures. The
refused-action line's example reason is a runner reason, which this family
does not translate and passes through unchanged.

## Parameters

`plugin` and `point` are the stopping plugin's name and hook point, unchanged.
`reason` is an already chosen reason: a rendered `actionreason.held.*` entry or
any other producer's text, inserted unchanged. All entries are `text`; no
button or command description is produced, but the validator keeps the
existing driver bounds (75-rune Slack button, 100-rune Discord description).

## Exclusions

- `proposalOutcome` `run`, `busy`, `ended`, `closed` and the retryable `"", ""`:
  no reason text. Their chat sentences, the proposal result wrappers and the
  failed/deferred wrappers that embed these reasons are owned by #1760 / PR #1768.
- `answerProposal` refusal by a person: no reason text.
- `rowsFor` `machine_action` pending text: the `pendingreason` family.
  Remaining runner reasons other than the queued refusals: retained by #1735.
- Logs, raw errors, plugin reasons, agent and user text, proposal
  descriptions and question/approval wrappers are not translated.

Run just this independent family with:

```sh
GOMAXPROCS=4 go test actionreason_data_test.go
```
