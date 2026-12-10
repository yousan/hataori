# Thread lifecycle catalog inventory

Issue #1727, part of #1644. This family is a catalog asset and independent
validation only. Runtime localization, selection and delivery remain separate.

`inventory.json` maps every ID to its repository file, constant or function,
and inspected commit `43c42e2dd63110de6c31099aa1d82a724ad3c984`. Each record
includes original string literals and the original Go expression. Tests locate
that expression in the current source and reconstruct its English output from
constants, string concatenation and already formatted values. A producer change
requires reinspection of this inventory and the corresponding examples.
A record whose expression renders its own entry from this catalog
(`catalog.Render`), as `thread.reopen.refused` in `reopenRefusedText` since
#1961 and `thread.stop.refused` in `stopRefusedText` since #2002, has no English to reconstruct: the catalog's English is the text, and
the producer's own tests pin it to the words posted before.
`examples.json` records the exact English and Japanese result for every ID.
These are synthetic application wording examples, not service/agent captures.

A record with `catalog` names the issue since which its producer renders the
entry from this catalog, so the source no longer holds the expression. Such a
record keeps the original expression, with the original constants it read in
`constants`, as the English oracle: tests reconstruct the English example from
them instead of the current source. Since #1964 the trust-button entries
(`thread.button.without`, `.trust`, `.close` and every `thread.trust.*`) are
rendered by `internal/chat/trustbutton.go` in the scope's language; the chat's
own tests check the text it delivers.

## Parameters and composition

- `reason`: an existing reason/error string, already formatted for the surface.
  For `thread.start.failed`, this is the result of `verbatim(sf.reason)`;
  the English space immediately before the newline is intentional.
- `who`: the existing principal string, or the localized
  `thread.trust.unknown_person` when the producer has no principal.
- `files`: the existing comma-and-space-joined trust file list, unchanged.
- `scope` and `repo`: the existing scope and repository strings, unchanged.

Values are substituted once. The tests exercise empty values, Japanese, quotes,
control characters and template-like text for every parameter in both languages.
Neither values nor quoted code/configuration names are translated or evaluated.
The Japanese wording distinguishes completion, failure, waiting for an answer,
ongoing stopping, an accepted stop, and a stop/reopen refusal. Trusting settings,
starting without settings and declining to start remain distinct choices.

The entries preserve producer fragment boundaries:

- `thread.start.nothing_sent` precedes the failed-start text with one space.
  `thread.start.new_thread` follows with a newline when no trust choice exists;
  the missing-failure fallback instead joins these two lines with a space.
- Readable failure details and verbatim quoting retain their existing formatting.
  `thread.start.detail_cut` follows a truncated detail with a newline.
- `thread.trust.config` and `thread.trust.choices` include their leading newline.
  They are alternatives appended to the failed-start text. The complete choice
  description includes localized labels; its `files` parameter occurs twice.
- `reopenedText` joins `thread.reopen.done`, an applicable workspace recovery
  line, and an applicable new-conversation line with spaces.
- `thread.typed_at_terminal` precedes the agent's final answer with a newline.
  `failureDetail` likewise joins a failure line and opaque detail with a newline.

The five `button` entries are static and satisfy both committed drivers:
`internal/surface/slack/choice_blocks.go` permits 75 Unicode code points;
`internal/surface/discord/direct.go` permits 80. Tests enforce the tighter limit
without importing either driver. Action tokens, permissions and events do not
change.

## Validation

Run from the repository root:

```sh
GOMAXPROCS=4 go test ./internal/chat/textcatalog
GOMAXPROCS=4 go test internal/chat/textcatalog/thread_data_test.go
```

The second command proves independence from the loader and sibling assets.
Tests reject missing/duplicate IDs, missing languages, invalid kinds, missing or
duplicate declared parameters, placeholder mismatch, template functions/control
flow and oversized buttons. Golden examples lock wording, punctuation, whitespace
and newlines. Source-expression evaluation compares English against the current
producer without executing runtime code. Removing the file, deleting Japanese
text, changing a placeholder or changing English punctuation fails validation.

## Intentional exclusions

- User messages, agent answers, questions/options, reason codes, failure detail,
  quoted dialogs, file lists and identity strings remain opaque values. No new
  agent/service-output parser or hand-written capture is added.
- `show.go` input-delivery notices (`input_failed`, `input_waiting`), placement,
  machine actions, interrupt approvals and supervisor proposals belong to the
  delivery/availability/supervisor families, outside this bounded lifecycle cut.
- `reopen.go` `supervisorNow` is a supervisor notice, including its optional link.
- Progress, file, subagent and supervisor-availability notices, including those
  in `availability.go`, remain separate. Only the existing Stop action's
  stopping/refusal wording is included here alongside its label.
- Logs, errors used only internally, SQL, control events, trust/action tokens,
  runtime wiring, loader/shared registration and web text remain unchanged.
