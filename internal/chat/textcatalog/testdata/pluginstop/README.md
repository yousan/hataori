# Plugin stop catalog evidence

Inspected main: `939630cc0e6ddc1a199d4940ee61480d0133b619`.

`inventory.json` records the repository function, exact source expression,
original format, ordered opaque parameters and delivery consumer for all three
`StoppedLine` forms, all three refused-input callers, and the unchanged
`command.new.refused` reuse. These are application-owned source baselines,
not captures of plugin or agent output.

`examples.json` keeps independent English source-format results alongside
Japanese examples for empty, Japanese and template-like values. The tests
parse current source without importing chat/control or the catalog loader,
and compare the catalog with independently written source formats. Only the
unknown and failed forms add a final period; the stopped form preserves its
reason verbatim. Wrappers add no punctuation to the reason.

Run independently with:

```sh
go test pluginstop_data_test.go -count=1
```

Negative controls cover missing Japanese, changed English wording/parameters,
duplicate IDs, malformed placeholders, source drift and missing inventory sites.
This asset does not select a language or wire any runtime producer. Parent
#1735 retains its runtime acceptance criteria.
