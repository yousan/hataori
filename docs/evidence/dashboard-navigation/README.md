# Dashboard application navigation evidence

For #1169, child 2 of #1167, delivered in #1173. This continues the same
dashboard owner after #1168; it does not implement child 3's settings/status
expansion or replace onboarding or desktop work.

All images use the isolated recording fixture in
`cmd/hataori/dashboard_navigation_test.go`: forty synthetic threads, a synthetic
person and channels, and synthetic conversation results. They contain no real
deployment data or screen. Before/after means before and after application view
switches in this same fixture, not a comparison with a deployed version.

| Interaction | English | Japanese |
| --- | --- | --- |
| Work before switching: two panes, unsent draft, channel choice and scroll | [Work](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-navigation/navigation-work-en.png) | [Work](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-navigation/navigation-work-ja.png) |
| After switching to the existing table as Overview | [Overview](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-navigation/navigation-overview-en.png) | [Overview](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-navigation/navigation-overview-ja.png) |
| Settings categories and existing pane choices, after real theme/density changes | [Settings](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-navigation/navigation-settings-en.png) | [Settings](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-navigation/navigation-settings-ja.png) |
| Narrow Settings, after opening an Overview row in Work | [Narrow](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-navigation/navigation-narrow-en.png) | [Narrow](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/dashboard-navigation/navigation-narrow-ja.png) |

## Delivered interactions

- Work / Overview / gear Settings are application navigation, separate from
  thread tabs. The compact tab bar contains opened threads/host panes, not an
  Overview tab. The existing internal empty-slot sentinel remains a Work
  chooser; it no longer renders a table or names a nonexistent tab. The
  filtered open-tab list is memoized against tabs.open so clock renders do not
  reset TabBar's existing manual-scroll/active-reveal effect.
- ApplicationFrame keeps each view mounted at its normal size. Inactive views
  are invisible and inert, including descendants whose existing styles
  explicitly set visibility. Switching views does not recreate a draft,
  terminal, conversation, table or tree, or change their scroll geometry.
- Overview uses one instance of the existing AllThreads table and existing
  Active / All choice. A row opens its thread in Work, including on narrow
  screens. Selection and the other open tabs/panes are retained.
- Settings has its own category navigation and main controls, distinct from
  channels and thread tabs. Theme, density and tree/details visibility call the
  existing browser preference handlers immediately. Existing single security
  dialogs remain in the status bar with their existing server checks. There
  are no unsupported editors, save claims or new account/admin operations.

## Verification

- Pinned Node 24.22.1, `npm ci --ignore-scripts`, serial `npm run check`
  (192 checks) and `npm run build`. No dependency changes. The embedded page is
  committed and a repeat build must reproduce it.
- Focused serial Linux built-page EN/JA navigation plus the complete child-1
  selector regression pass. The navigation test uses native keyboard Enter on
  application entries and an Overview row. It compares exact draft DOM identity
  and value, tree/conversation/table scroll, open/selected tabs, per-thread
  views, split count, unchanged tab-bar height and person-scoped channel
  preferences before and after switches. It exercises real theme/density/pane
  preference callbacks, inactive-view focus/paint, and narrow layouts. With
  Details hidden and only thread panes open, advancing the existing minute
  callbacks proves Overview refreshes all workspace branch values. With 18
  open synthetic threads, a deliberate overflow scroll survives multiple real
  one-second clock ticks; explicit selection and native Home/End still reveal
  their active tabs. This regression fails on the reviewed old head 6a4da57b.
- The recording API rejects every mutation and unexpected query/endpoint.
  Navigation and browser appearance choices send none. Existing scoped-core
  authority, scoped-session/scope-removal and embedded-page/same-origin tests
  also pass; these remain unchanged-boundary evidence, not claims of newly
  implemented authorization.
- Five disposable negative builds fail their intended assertions: excluding
  Overview from the existing workspace refresh condition stops its updates; unmounting
  inactive Work loses the retained draft/scroll; removing the descendant hiding
  rule paints a close icon through Settings; disconnecting the theme handler
  fails the actual browser-preference assertion; restoring the inline filtered
  tabs prop loses manual overflow scroll on unrelated clock renders. Original sources/assets stay
  unchanged and normal tests pass.
- Existing hosted browser tests are updated for the intentional removal of the
  pinned All threads tab. Table content/width, keyboard thread tabs, live state,
  host operations and loopback typing-on-blur checks remain; none are skipped.

Only focused serial Linux synthetic/in-process tests run locally. No daemon,
worker, tmux suite, device, native Mac build or external service is started for
this evidence. No real configuration or credentials are read. Full ready-head
and separate actual-main GitHub CI, plus fresh independent implementation and
privacy/authority reviews, remain completion gates recorded on the PR. These
screenshots do not establish rollout or real-screen verification.

## Exact hunk ownership

Initial baseline main was `a9fef3cf423f848077b3cc513d7055105447e7d6`.
The replacement candidate incorporates current main
`0a0ea48f4aade3dee7330cc295cafca86161bae1` (#1172 diagnostic only), so
its diff against main still contains only this child's changes.

- #1108 `f28fe9fa396d582356d3754a797081e769ad84d9` retains machine Row/Node,
  status/counts, App typingFor/switchFor/readiness/attachment loss and Details
  time, and NarrowList classification. Its Tab machine-state hunks are separate
  from this child's one-line empty-tablist role condition. Tree, Narrow,
  AllThreads, StatusBar, workspaces, transport and authority source are unchanged.
- #1133 `fcfd034bebfdab7127d9ec585249655fa8bc60d6` retains desktop setup keys,
  main bootstrap, native/attachment/operation transport and desktop backend.
- #1013 `287e555c7f09b4975a893fe66f9f974ab38cfcd8` retains the unlisted-scope
  Tree label expression; #1054 `58930a738a9ce66beb47189ed25ecff5d5af4423`
  retains workspace-filter notes and its AllThreads/Details changes.
- Onboarding #1141/#1148/#1149 remains with its existing owner. Its current
  #1151 documentation and merged #1172 hosted clone diagnostic have no shared
  UI source hunk here. This child changes no sign-in, passkey, access/permission or session
  implementation.

New implementation is in ApplicationFrame, DashboardSettings and an isolated
stylesheet. Existing integration is App imports/view state/row routing/frame
wrapping/table relocation, TabBar's empty-role line and EN/JA navigation keys
beside the existing shell text. A fresh filename sweep of all 36 open PRs found shared source only with the
four owners listed above, and no shared test hunks. Six exact owner-source
patch dry-runs, including
the full reserved Narrow patch and the TabBar patch, pass without applying any
patch or importing a donor. Generated assets are rebuilt from this baseline and
this child's source. Existing claims and review/CI contracts remain intact.
