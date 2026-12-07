# Provider usage-window pacing

How `window_pace` (#1813) decides. The configuration reference describes what
a person sees; this note gives the exact rules and boundaries.

## The account and its evidence

The account is the one the newest session of the scope's supervisor thread
reported its limits from: the machine, agent and login directory the session
machine recorded with that session's reports. An older session's account is
not used, and neither is a worker's or the dashboard's newest report. The
windows are that account's kept observations in `agent_limits`, each with its
own report time and validity; a fresh sibling window does not renew an omitted
or cached one.

A window counts only when it has a name, a used percentage from 0 to 100, a
length and a reset, and its observation is not from the future, is younger than
its own validity, and lies, as does the current time, inside the window that
starts at its reset minus its length. Anything else holds nothing and is
logged with the reason, without account paths or stored data. Every counted
window of the account is checked on its own; each may hold.

## The decision

With `used` the window's percentage, `elapsed` the percentage of its length
since its start, `margin` and `stop` the settings:

- Ahead of pace, `used > elapsed + margin`: new starts, immediate sends and new
  deferred sends are refused. Equality is allowed. The refusal names the window
  and the time the hold ends on current evidence: the earliest of the pace's
  catch-up (`start + length * (used - margin) / 100`, rounded up), the reset,
  and the observation's expiry. When the hourly sends limit is also used up,
  the later of the two is given.
- Above the hard stop, `used > stop`: the same refusals, and the waker's gate
  holds every automatic wake, the budget's exceptions included, until the
  earliest of the reset and the observation's expiry. Several holds end at the
  latest of their ends.

The time is a recheck, not a promise: a newer report may extend the hold.
When the budget lets an exception through its own, longer hold and this gate
holds it, the waker rechecks at the earlier of the two ends.

## What it does not change

The loop guard and the budget come first, and their limits and notices stay
as they are. A person's message to the supervisor is never held. Reminders,
reads, cancellations, an accepted start or send retried under its key, and an
accepted deferred send are not new work: they go to the API underneath, which
still checks the caller. Running workers are not interrupted.

## The notice

The hard stop's notice goes into the supervisor's thread through the budget's
keyed `Tell`. Its key is made of the scope, the account and each held window's
name and reset, not its percentage or report time, so a new report of the same
window, or a restart, does not post it again. Providers move a window's reset by
a second between reports, so the key uses the reset rounded to half the
window's length (at least a minute, at most an hour), and within one process a
reset within two seconds of the one told keeps that key across a rounding line.
Only a restart that meets such a crossing can post the notice a second time.
