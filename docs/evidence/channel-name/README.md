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
