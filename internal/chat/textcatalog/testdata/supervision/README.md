# Supervision source inventory and examples

`inventory.json` records merged-main SHA, repository path, function and actual
Go string literals for every row. `examples.json` is a set of authored expected
outputs of display wrappers, not a capture of an agent or service response.
The independent test reads producer AST literals and checks the source
expressions and English compositions without importing runtime code.

Availability covers unavailable with/without detail and available-again.
Since #1966 `supervisorAvailability` renders these entries from the catalog in
the language of the event's scope. Its inventory literals stay as the recorded
pre-catalog English oracle, and the test checks that the producer names the
catalog IDs instead.
Suppressed duplicate, non-own-thread, limit, unrelated and successful-without-
prior-outage events produce no wrapper and add no catalog row.
Wait examples cover empty/single/multiple lists and thread labels with/without
visible links. Links and list values arrive already formatted; the catalog
neither looks up nor exposes hidden links. Digest examples cover singular and
plural headings with timestamped held content and exact blank lines.
Quiet-hours examples cover once/repeated names and their combined list. Count
selection stays at its producer, including its existing `times <= 1` branch.
Every parameter also receives Unicode, newline, template-like and action-like
values, inserted literally once in both languages. Explicit exclusions are in
`inventory.json`. No new runtime or native-service proof is claimed.
