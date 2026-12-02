# Channel display-name operation evidence

Issue #1174. All screenshots come from `TestDashboardChannelNameSettings`, an
isolated loopback test page with made-up accounts, channel names and API data.
They contain no deployment data and do not claim operator rollout.

- `channel-name-before-{en,ja}.png`: an explicit authorized read, before editing.
- `channel-name-after-narrow-{en,ja}.png`: the saved value read back after the
  failure/recovery scenarios, in a 390-pixel viewport with the form scrolled
  into view.

Focused serial Linux validation:

- Core/display-name and real in-process dashboard HTTP regressions cover owner,
  guest/person/scope/operation grants, proposal/text restriction, invalid input,
  missing/stale versions, exact read-back, clear/same-value revision, changed
  configured client/name/owner, unchanged public Scopes and worker policy.
- HTTP checks retain authenticated Host/Origin, scoped-member refusal and recent
  web action proof. Storage failures return errors without storage details.
- Store migration/open regressions preserve existing chat names and prior tables.
  The initial full store run exposed only the new table missing from its schema
  assertion; that assertion was extended without removing any prior table, and
  the failed check plus new upgrade regression pass after repair.
- The EN/JA built-page regression proves no write on opening Settings, explicit
  read/save, actual saved read-back, POST refusal, mismatched and failed GET after
  POST success, and recovery before another edit. It launches no daemon, agent,
  tmux, provider or host discovery.
- Pinned Node 24.22.1: `npm ci --ignore-scripts`, `npm run check` (197 checks,
  zero failures/skips), build and an independent byte-identical second build.
- `gofmt -l .`, serialized repository vet and `git diff --check` pass.

Meaningful negative controls use disposable source overlays/copies and leave
the repository source/assets intact:

1. Removing only current-owner comparison fails the other-person refusal.
2. Removing only the version comparison fails the stale-version assertion.
3. Removing only the UI's exact read-back comparison builds successfully and
   fails the mismatched-read-back browser assertion.

An earlier version-control mutation failed compilation because it left an
unused variable; it is excluded from proof. The initial browser harness omitted
Page.enable and failed before authentication; correcting the harness is not a
product fix. Independent implementation and separate privacy/authority reviews,
mandatory Claude review, full ready-head CI and actual merged-main CI remain
separate completion gates. No local full Go suite or tmux tests were run.

Claude review identified an optional-label availability regression: a label
storage error must not hide the existing channel list. The projection now keeps
the configured/chat fallback and logs a fixed diagnostic; an additional real
HTTP regression drops only the label table and checks the preserved list. The
explicit setting read still fails truthfully. Generated page assets and PNGs
were deliberately omitted from Claude's text-only input, not from the commit;
their committed tree entries and reproducible build resolve that conditional
evidence question. Existing owner dashboard wiring already supplies OpTrust,
Via=dashboard and no chat From identity.

## Source-return retirement WIP

The original hash-only implementation failed focused negative regressions for
configured-name/client/owner A-B-A return, fresh-Core restart, old-Core reads and
stale-save observation. The separate source-generation journal repairs those
observed transitions without reading the optional label-value table at startup
or changing `Recover`.

Focused lifecycle regressions include actual database close/reopen (healthy
same-source persistence and name/owner/removal retirement), stale/invalid/canceled
saves, both older Core generations, lost journal rows, concurrent initialization,
and value/journal-table failures while recovering an ordinary pending fake turn.
The lock test holds a real write lock on a second synthetic SQLite connection,
checks observation returns within two seconds, releases the lock and checks
ordinary storage remains usable. No provider, daemon or host service is used.

This remains incomplete: an intermediate startup that cannot write its source
journal followed by another restart can still revive an older override. Normal
restart persistence and stale source/owner-return refusal remain required; expiry
on every restart and a weaker guarantee are rejected. The independent-start
design has an explicit missing-evidence/availability decision, recorded in the
[bounded design](../../design/channel-name-start-history.md).
Source reviews are provisional until that decision and final
head evidence; draft CI skips are not full validation. The desktop owner was
asked for the exact generated-page source composition and companion-pin ordering
on the existing desktop PR. No desktop, workflow or pin changes are included.

Additional compiling negative controls remove source-generation rotation,
cached-Core generation comparison, cancellation-independent observation, or
value/journal separation; each fails its intended lifecycle assertion. A
disposable recovery-coupling control also fails the ordinary-recovery assertion.
None changes repository source. Focused serial core/dashboard/store tests pass;
the focused concurrent-initialization/old-Core race run, serialized repository
vet, formatting and diff checks pass. A separate synthetic overlay extends the
journal-failure case to a returned A and reproduces the unresolved stale label;
that failing acceptance assertion is evidence of the hold, not a passing gate.

A fresh implementation review additionally identified an optional scope-list
latency regression after initialization: sequential label reads used immediate
write transactions without an aggregate deadline. A real second-connection lock
made the new HTTP regression fail after three seconds before the fix. The
projection now has one one-second budget and keeps every remaining configured
fallback; the regression also checks ordinary storage after releasing its lock.
Warnings are bounded to one per projection request. Malformed-input HTTP tests
require exact 400 responses, and another person's scope-list read explicitly
checks that it never receives the owner's override.

The real Claude review confirmed the unrecorded-start counterexample and noted
that transient lock contention can produce it too. Its suggested automatic retry
cannot be adopted without a startup fence: a new regression proves a failed
older Core must not re-acquire observation authority after a newer Core starts.
Resetting the failure latch in a compiling overlay makes that assertion fail.
The current behavior passes; it preserves fencing but does not solve the missing
history, which remains the design hold.

Conditional source questions were checked: Scope has no separate physical
channel identity beyond its key/client; ShowIn names aliases, not a new owning
channel. Daemon configuration is assembled before the observer and remains
immutable; test source/owner mutations are serial fixtures. Directory.Owner is
nil-safe; daemon Store construction succeeds before Core/observation. The
existing screenshot helper is present at the authored base. Adding this route
to actPaths subjects its POST to changeRoute's existing required-Origin check;
it creates no exemption. These inspections do not replace full CI or resolve the
known durable-start contract.

The exact-head Claude follow-up found another independent ordering issue:
request-driven lazy initialization let an unstarted older Core acquire a journal
generation after a newer Core. The new regression fails with that lazy path.
The API now refuses uninitialized Cores; only explicit startup observation can
initialize them. Fixtures use the real startup order. The scope-lock test now
saves an actual override, proves configured fallback during contention, and
proves the override returns after release; its 2.5-second threshold still fails
the three-second no-fix control. A fixture-edit compilation error was corrected
and is excluded from negative proof. This does not fix unrecorded startup history.
The final lazy-initialization overlay compiles and fails the old-Core refusal.
A second compiling control removes only the post-start rotation-failure latch
and revives cached A after failed B within one Core; that assertion fails too.
Keeping that conservative latch is deliberate and affects only label operations.
