# Outgoing file refusal notices

Issue #1761 (a data-only cut of #1736); the confined-thread notice was added with #2287. `inventory.json` records the inspected
commit, producer path/function, all five outgoing notice expressions, parameter
preparation and explicit exclusions. Only application-owned notice text is
cataloged. These synthetic examples are not agent/service-output captures.

`examples.json` covers each notice with an ordinary filename and opaque input
containing Japanese, quotes, a newline/tab, template-like strings and action-like
tokens. The size-limit examples supply the producer's already formatted size
strings (`1.5 MiB` and `1.0 MiB`); the opaque example deliberately uses arbitrary
strings to prove the catalog never parses, reformats or evaluates those values.
All expected strings omit a final newline, as the producer does.

The standard-library-only family tests read the current `fileRows` source,
collect every `append(notices, ...)` expression, and compare it with the inventory.
They evaluate only the existing concatenation and `fmt.Sprintf` forms using
opaque filename/size values, independently of the templates, to check English
byte compatibility. Both translations must also match the committed examples.
Validation rejects missing translations, changed placeholders, duplicate IDs,
incorrect parameters and nonliteral template actions. No loader or sibling
family is needed; the focused independent check is:

```sh
go test -count=1 internal/chat/textcatalog/file_data_test.go
```

No runtime call site, path/permission decision, size formatter, event, reason
code, delivery state or default language behavior is changed. Language selection
and producer wiring remain in the parent integration work. There are no buttons
in this family, so button-length constraints do not apply.
