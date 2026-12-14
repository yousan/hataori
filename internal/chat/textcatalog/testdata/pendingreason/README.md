# Pending machine-action reason catalog inventory

Issues #2333 and #2423, part of #1735. This family is the text and formatter
for the one fixed reason of a `machine_action` pending notice. Since protocol
4.18 the producer tags the notice with `machine_unavailable`, and chat renders
it in the scope language while preserving uncoded historical reasons.

## Source inventory

`inventory.json` retains the original English baseline's inspected main commit
`a5f1fcd3c08934f34bc528b2b728464b3a694f26`.

- **Producer**: `internal/core/away.go`, `(*api).hold`, writes the pending
  notice once per thread and absence with the reason
  `The machine is unavailable; accepted actions wait for reconciliation. No pending stop has stopped anything.`
- **Consumer**: `internal/chat/show.go`, `rowsFor`, posts
  `surface.Message{Text: f.pendingNotice(e.Scope, d)}` for a `machine_action`
  event whose state is `pending`. `pendingNotice` preserves the original reason
  for an absent or empty code and renders nonempty codes with `pendingReasonText`.

`TestPendingReasonCatalogData` parses (never runs) every non-test Go file of
`internal/core` and `internal/runner` and collects each map literal with
`"state": "pending"` and a `"reason"`. That set must equal the inventory's
sources, and the English entry must equal the producer's literal byte for byte,
so a new, changed or computed pending reason fails until it is reviewed. The
consumer's `if` and expression must still exist.

## Other families

Only the pending reason is introduced. These families are excluded by name;
the check requires each to exist and to hold none of this family's words:

- `actionreason`: refused held actions (`actionreason.held.*`, #1962 / PR #2276)
  and proposal failures. A pending notice is not a refusal.
- `delivery`: placement and delivery notices (#1792).
- `command`: placement and status wrappers of commands.

## Codes and the generic notice

`pendingReasonText(code, language)` in `internal/chat/pending_reason.go` takes
an explicit code (`pendingReason`), never English text to classify. Its codes
are the inventory's `code` values (`pendingReasonIDs`); the code of an entry is
its ID after `pendingreason.`.

- `machine_unavailable` renders `pendingreason.machine_unavailable`.
- Any other code, the empty one included, renders `pendingreason.unknown`,
  which shows neither the code nor the producer's words and claims nothing has
  stopped or completed.
- An empty language is English; any language but `en` or `ja` is an error.

`fallbacks` lists `pendingreason.unknown`: no producer's words came from it, so
it has no English baseline; its example fixes both languages.

## Facts

The Japanese keeps both facts of the English, each recorded as a fragment pair
under `facts`: accepted actions wait for reconciliation, and a pending stop has
not stopped anything. Removing either fragment from a translation fails the
check.

## Parameters

None. Both entries are fixed `text` sentences, so no machine, person or agent
words can be inserted, and no driver label limit applies.
