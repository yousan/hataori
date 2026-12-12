# Incoming attachment reason catalog inventory

Issue #1782, part of #1735. This family is a catalog asset and independent
validation only. Since #2292 every skipped-file branch also sets
`control.InputFile.ReasonCode` to its entry's ID (the `control.Skip*`
constants), which the ledger and the input and answer events keep; the English
reason and agent input are unchanged. Unknown-reason fallback and chat wiring
stay in #1735.

`TestAttachmentReasonDataSourceCodes` checks that each inventoried skipped
reason is paired, in the same assignment, call, return or composite literal,
with the code of its own entry, and that the `control.Skip*` constants name
exactly the catalog's skip entries.

`inventory.json` names the inspected commit
`f5dc798704a92553ac1ce0a26e3f8a3aa938f4c8` and, for every scoped branch, its
repository file, function or variable, original Go format, literal and
occurrence count.

- `entries` map a branch to one catalog ID and name its consumer.
- `exclusions` record branches that get no entry, with the reason: errors that
  never reach chat, compositions whose visible part reuses an entry, and the
  agent-input wrappers, including the delivered-file branch.

`TestAttachmentReasonDataSourceInventory` parses the producer files (never runs
them) and collects every literal assigned to a reason, set as
`control.InputFile.Reason`, passed to `skipped`, returned as `read`'s reason,
written as a ledger `reason='...'`, or used as an error text. That set must equal
the inventory, so a new, changed or removed branch fails until it is reviewed.

`examples.json` gives the exact English and Japanese text of every ID. The
English is the source literal byte for byte: producers pass these reasons on
whole, without formatting or concatenation.

## Outcomes

- **Skipped file** (`attachmentreason.skip.*`): `control.InputFile.Reason`. The
  file is left out and the rest of the input is delivered. Agent input shows it
  as `Attachment "<name>" skipped: <reason>` (`control.FileLines`); the input
  event's `files` carry it (`control.EventFiles`). The wrapper is excluded.
- **Refused input** (`attachmentreason.refused.*`): the whole input was refused.
  `core.proposalOutcome` gives `errInputCopies` as a failed proposal's reason,
  and chat posts `Approved by <who>, but proposal <n> was not sent: <reason>.`
  (or `was not started`). The surrounding line belongs to another family.
- **Delivered file**: a path and no reason, so no entry. Recorded once as an
  exclusion.

The Japanese reasons are fragments like the English ones: no trailing period,
because the consumer puts them inside its own sentence. A skipped reason says
only why that file was left out; neither language claims the input was withheld.

## Parameters

None. Every scoped reason is a fixed literal; the limits (10 files, 8 MB,
20 MB, 100 MB) are part of the literal in the source, not formatted values. The
substitution test still extends each entry with one field and checks that empty,
Japanese, quoted and template-like values are inserted literally, once.

All entries are `text`; the family has no button or description labels, so no
driver label limit applies.
