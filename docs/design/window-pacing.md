# Provider usage-window pacing

Implementation contract for #1813. Runtime integration is pending the bounded
budget/wake/config handoff; this document does not assert that pacing is wired.

The optional `window_pace` setting defaults to false. `window_margin` defaults
to 5 percentage points and `window_stop` to 95 percent. Pacing adds restrictions;
it does not remove hourly, daily, quiet-hours, permission or approval gates.
Direct person turns keep the existing budget exception. No provider is queried,
account changed, or running worker interrupted.

## Evidence and policy

Use the configured supervisor agent's trusted machine/agent/login-directory
tuple, not the dashboard's newest-directory view and not a worker-selected
account. Read the existing independently aged observations. Never combine one
window's percentage with another window's duration, reset or freshness.

For each complete window, the start is its reported reset minus its reported
duration. Both the observation and the current time must belong to that window.
The observation must not be from the future, and its age must be strictly less
than its own positive validity interval. Missing, stale, invalid and elapsed
evidence contributes no hold and is logged with a reason. A fresh sibling does
not renew an omitted or cached observation. Reset expiry is not evidence of a
new allowance; it simply removes this optional gate under the fail-open rule.

The issue does not choose between simultaneously reported short and weekly
windows. The proposed concrete interpretation is to evaluate every complete,
fresh window of this one account independently, and require all of them to
allow new work. There is no provider-name or weekly-duration heuristic. This
interpretation needs to be explicit in the integration review.

New starts, immediate sends, and new deferred-send reservations are refused
when used percent is strictly greater than elapsed percent plus the margin.
At equality they are allowed by this gate. A hard stop applies strictly above
`window_stop`, including when elapsed pace has caught up. Reminders, reads,
cancellations, already accepted deferred sends and their receipts retain their
existing semantics. Accepted immediate-send receipts must still pass through
the underlying authorized API; a receipt lookup cannot grant authority.

Supervisor wakes continue under the soft pace restriction. Above the hard stop
they wait as under the existing daily budget. A stored, unsent wake is checked
again, preserving its immutable body, key and carried evidence. An accepted
wake's receipt recovery is not new work and must not be held. A hard-stop notice
uses the existing durable keyed notice delivery, with a key stable across fresh
observations of the same account window; refreshing validity must not create
another notification.

## Refusal and recovery time

With usage unchanged, pace catches up at
`start + duration * (used - margin) / 100`. A soft hold ends at the earlier of
that instant, reset, and observation expiry. A hard stop ends at the earlier of
reset and observation expiry. Multiple restrictions combine at the latest of
their individual release times. New observations and existing budget gates may
extend a restriction, so refusal text describes the current-evidence release
time and explicitly requires a recheck rather than promising fresh quota.
Times include a date and seconds so neither midnight nor rounding claims an
earlier release. The fake clock covers the exact equality/expiry boundaries.

## Integration boundaries

The proposed order is the conversation-mark integration, then the quiet-budget
repair and append-only migration, then this change on actual main. Do not copy
either unmerged branch. This change needs no schema or public protocol change.
Only budget composition, new-call admission, stored-unsent wake recheck and
config/daemon construction need shared hooks. Independent evidence, policy and
tests can be reviewed before those hooks are released.

Required validation includes scope/account separation; stale, missing, future
and mismatched-period evidence; exact pace/hard-stop boundaries; false/off
compatibility; refused starts and sends; allowed supervisor wakes below the
hard stop; one hard-stop notice across refresh/restart; stored/accepted wake
recovery; preserved deferred receipts and authority; and a negative control
that fails when the new restriction is disabled. Runtime acceptance, final-head
CI and required independent review remain separate from pure-policy tests.
