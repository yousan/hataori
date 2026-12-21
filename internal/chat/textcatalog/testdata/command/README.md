# Command catalog inventory

Issue #1728, part of #1644. Inspected source commit:
`43c42e2dd63110de6c31099aa1d82a724ad3c984`.

This family contains data and standard-library-only tests. No runtime consumer,
command registration, locale routing, or shared catalog file changes.

`source-inventory.json` maps every ID to its repository path, function or
constant, inspected SHA, and original Go expression. `also_in` records a shared
reply's other producer. `format_params` records the original fmt argument order;
`bindings` maps a source expression to its already-formatted string parameter.
The tests locate every expression in its named producer and compare English
examples with that producer's literal, concatenation, or `fmt.Sprintf` output.

## Coverage

- `internal/chat/commands.go`: all 17 command/option descriptions returned by
  `Commands`, `notServed`, `newThread`, `stopTurn`, `status`, `threadStatus`, and
  `channelStatus`. Fragments retain their leading spaces and newlines, including
  unavailable/placement status, timestamps, model/effort and truncated lists.
- `internal/chat/attach.go`, `attach`: usage, refusal, error, existing-link and
  successful-link replies, including the notice in a newly opened conversation.
  Since #1998 `attach` renders these entries from this catalog in the language
  of the channel each line is posted in. The recorded expressions stay in its
  source as the English fallback, so the producer check still pins them.
- `internal/chat/agent.go`, `agentStatus` and `notWorker`: the `/agent` status
  reply, its wording for the agent's default, and the refusal outside a worker
  thread (#2221). `agentShow` renders them in the language of the channel the
  reply is posted in; the recorded expressions stay as the English fallback.
- `internal/chat/model.go`, `modelCommandSpec`: the `/model` command and its seven
  option descriptions (#1230), registered beside `Commands`.
- `internal/control/control.go`: all eight `State` values shown by stop/status.
  These are presentation entries only; stored/protocol state tokens stay intact.
- `internal/chat/frontend.go`: shared `/new` refusal envelopes in `refuseEffort`,
  `refuseStopped`, and `start`, reached through `newThread` -> `start`. Since
  #1963 `refuseStopped` renders `command.new.refused` from this catalog in the
  scope's language, so it is no longer recorded as a source producer here; its
  pre-catalog expression stays in `testdata/pluginstop/inventory.json`.

`examples.json` records one exact bilingual example per entry and four composite
status examples. These are synthetic application-owned text examples, not chat
service or agent output captures. There is no final newline unless it is part
of a source fragment. Tests also exercise empty, non-ASCII, quote/control,
model/effort and template-like parameter values in every entry and language.

## Parameter contract

Thread/count numbers arrive formatted in decimal. Dates arrive in the source's
UTC RFC3339 format. `efforts` is the unchanged `control.Efforts` list joined by
`, `: `low, medium, high, xhigh, max`. The invalid-effort reply receives an
already `strconv.Quote`-quoted `effort`. Model names, effort tokens, machine
names, titles, last output and supplied reasons are inserted unchanged. Known
thread state labels can be rendered separately through `command.state.*` before
being supplied to a reply; raw protocol/storage values are never rewritten.
Unknown availability values and reason text remain supplied parameters; this
asset does not invent or interpret machine-state/reason codes.

Both description languages must fit the existing 100-Unicode-character limit
(`internal/surface/discord/commands.go`, `description`/`maxCommandDescription`),
including the rendered effort list. Names, argument names, action tokens and
`/attach <number>` syntax stay unchanged. No buttons are produced by this
family: the Stop/trust labels belong to the lifecycle family. The validator
still rejects button labels exceeding the strictest existing bound: 75 Unicode
characters (`internal/surface/slack/choice_blocks.go`; Discord's bound is 80 in
`internal/surface/discord/direct.go`).

## Intentional exclusions

- Dashboard DM/help/setup/action responses belong to the dashboard family.
  Its command and all option descriptions are included here.
- Start-failure lifecycle notifications, trust choices, progress/Stop buttons,
  `StoppedLine` reason construction, and other thread notifications belong to
  #1727/#1735/#1736. The `/new` refusal envelope is included here, with its
  reason already formatted by the caller.
- Agent/user/plugin output, logs, errors supplied by other layers, prompts,
  repository URLs, machine names, model/effort tokens, command/argument names,
  opaque tokens and CLI examples are not translated or evaluated.
- Silent forbidden/bot/disabled-scope/missing-input paths have no message and
  receive no invented entry. Runtime English behavior and tests are unchanged.

Run just this independent family with:

```sh
GOMAXPROCS=4 go test command_data_test.go
```
