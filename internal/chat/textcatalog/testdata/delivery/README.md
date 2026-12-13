# Delivery source inventory and examples

This is a data-only cut of #1792. `inventory.json` identifies the inspected
merged-main SHA, source file/symbol, original Go literals and expressions,
and consumer for all eight catalog entries. No existing key is reused inside
this family; the `exclusions` list names the existing adjacent keys. In
particular, `thread.closed` stays a separate row composed by `closedText`.

`examples.json` contains authored expected display output, not captured agent
or service payloads. The standard-library-only test checks these bytes against
an independent baseline built from source literals verified in the producer's
AST. It also checks the original expressions, including optional branches.
It does not import runtime producers, use the catalog loader or depend on
another family's tests/assets.

Every row has ordinary, empty, Japanese and template-like parameter examples.
Values are already formatted, opaque strings, inserted once without escaping
or interpretation. Distinct field sentinels catch parameter swaps. Empty
values test substitution even for variants that the current producer selects
only for nonempty values. Separate branch checks retain `input_failed`'s
optional single newline and `supervisorNow`'s optional colon/link; no empty
text/link changes the producer's choice. English punctuation, trailing
newlines in delivered text, and link bytes remain exact.

These assets do not enable localization, change delivery or reply routing,
translate reasons, look up links, or change the existing private-chat/login
boundaries. Runtime integration and acceptance remain with #1736.
