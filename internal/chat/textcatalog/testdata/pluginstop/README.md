# Plugin stop catalog evidence

Inspected main: `939630cc0e6ddc1a199d4940ee61480d0133b619`.

`inventory.json` records the repository function, exact source expression,
original format, ordered opaque parameters and delivery consumer for all three
`StoppedLine` forms, all three refused-input callers, and the unchanged
`command.new.refused` reuse. These are application-owned source baselines,
not captures of plugin or agent output.

`examples.json` keeps independent English source-format results alongside
Japanese examples for empty, Japanese and template-like values. Since #1963
the chat front end renders these lines from the catalog in the language of
the input's scope (`internal/chat/pluginstop_text.go`), so the inventory no
longer matches current source: it records the pre-catalog producers, and the
tests keep their formats as the English oracle without importing chat/control
or the catalog loader. The chat's own tests check the delivered text against
`examples.json` in both languages. Only the
unknown and failed forms add a final period; the stopped form preserves its
reason verbatim. Wrappers add no punctuation to the reason.

Run independently with:

```sh
go test pluginstop_data_test.go -count=1
```

Negative controls cover missing Japanese, changed English wording/parameters,
duplicate IDs, malformed placeholders, changed inventory formats and missing
inventory sites.
