# Tracker consent and delivery catalog inventory

Issue #1779, part of #1732. This family is a catalog asset with independent
validation only. Recipient selection, consent and delivery wiring stay with the
parent; no runtime output changes.

`source-inventory.json` maps every `tracker.` entry to `trackerMessage` in
`internal/chat/report_tracker.go` at the inspected commit, with the original Go
expressions, the operands bound to each parameter, and the consumer. Status rows
name their stored state and outcome. `excluded_literals` lists every other
string literal in the function (SQL, token formats and actions, state keys,
empty comparisons and the newline joiner) with a reason.

`examples.json` records exact English and Japanese results. Parts are catalog
entries or language-independent literals from the producer (the newline joiner
and the configured privacy note). `value_ids` renders a parameterless entry in
the same language as a value (the unknown-host fallback). The examples are
synthetic application wording, not captured service or agent output.

`english-producer.go.txt` and the inventory stay frozen. A status state that
`trackerMessage` gains later is enumerated in `trackerDataPostFreeze` with the
issue that added it, and `post-freeze.json` declares its English and Japanese
wording, outcome and one example independently of the catalog. The validator
compares the catalog with that oracle, takes the English suffix from the frozen
producer, refuses a post-freeze row that names a frozen state or wording, and
requires the inventory and post-freeze rows together to cover every entry once.
Current rows: `owner_changed` (#1993).

## Composition

- `m.Text` = notice [+ newline + privacy note] + `tracker.available` + either
  `tracker.first_failure` [+ newline + `tracker.automatic_pending`] or the status
  [+ `tracker.exact_event`].
- notice = `tracker.destination`, or `tracker.disabled` without a tracker.
- status = `tracker.status.sent` / `tracker.status.sent_automatically` for a sent
  report; otherwise the state's entry followed by `tracker.attempt_destination`.
  An unknown state has no status entry, only the suffix. The English suffix keeps
  its leading space; the Japanese suffix follows `。` without one.
- `host` is the stored or configured host, or `tracker.previous_destination`.
- `m.AttachmentNotice` = notice [+ newline + privacy note] + newline + brief;
  brief = `tracker.available_brief`, `tracker.automatic_pending` or the status.
- Choices: `tracker.send_once`, `tracker.send_always`, `tracker.send_no`;
  `tracker.stop_automatic` is appended while automatic sharing is granted. Labels
  fit Slack's 75 and Discord's 80 code points.

The draft, the privacy note and the tracker event JSON are opaque values: they
keep their exact bytes in both languages. Japanese keeps the outcome: only the
sent entries say 送信しました; sending/unconfirmed say 未確認, and every refused,
limited, failed or stopped status says 何も送信されていません.

## Validation

From the repository root:

```sh
GOMAXPROCS=4 go test ./internal/chat/textcatalog
GOMAXPROCS=4 go test internal/chat/textcatalog/tracker_data_test.go
```

The tests compare the inventory with the producer's expressions, status table and
string literals, so a changed or new message fails until it is reinspected.
