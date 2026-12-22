# Channel selector interaction evidence

For #1168, child 1 of #1167. Every screenshot uses the recording API fixture
in `cmd/hataori/dashboard_channel_filter_test.go`: synthetic channels, people,
threads and times only. No deployed screen or real service/agent capture is
represented. “Before” means all channels shown with the selector collapsed;
“after” means the same fixture with a favorite selected and a thread tab open.

| View | English | Japanese |
| --- | --- | --- |
| All channels, light theme | [Before](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/channel-selector/before-en.png) | [Before](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/channel-selector/before-ja.png) |
| Favorites, dark theme; attention and tab retained | [After](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/channel-selector/after-en.png) | [After](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/channel-selector/after-ja.png) |
| Narrow empty selection; attention retained | [Narrow](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/channel-selector/narrow-en.png) | [Narrow](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/channel-selector/narrow-ja.png) |

## Verification

- Node 24.22.1, `npm ci --ignore-scripts`, `npm run check -- --test-concurrency=1`
  and `npm run build` in `web/`. The build is committed under
  `internal/dashboard/page/`; no package/dependency changes.
- Model checks exercise name search, multi-select, all/served/favorites presets,
  explicit empty choices, group/archive order, immutable caller data, preserved
  fallback coverage, person/listener isolation, malformed storage, reset and
  reconciliation of stale keys. The namespace is an opaque SHA-256 digest of
  the existing person/listener context, not a readable person name or an
  authentication proof. Unavailable browser hashing keeps preferences in memory.
- Serial `TestDashboardChannelSelector` browser scenarios in English and
  Japanese use the committed page. They exercise keyboard checkbox changes,
  channel/thread search independently, selected/open tab preservation, existing
  input from a hidden channel's tab, favorite restoration, another person's
  defaults/reset, unknown identity, storage refusal, revoked channels and empty
  narrow views, and a late identity response after signout. Requests are recorded: the selector sends no preference queries
  or mutations. The single mutation is the explicitly exercised existing Send
  action, retaining its original thread/key/text payload.
- `TestChannelPresentationCannotChangeMemberAuthority` exercises actual
  dashboard/scoped-core authorization in-process. Presentation parameters do not
  expose another scope or enable member send/stop/attachment/operation requests.
  Existing scoped-session and scope-removal regressions also pass.
- Five negative controls run in disposable source copies/builds: removing channel
  projection fails the archive/order projection test; sharing the preference
  key between identities fails the identity-isolation/reset test; restoring a
  readable person-name key fails the persisted-name assertion; removing the
  late `readMe` response guard fails the wide-screen signout regression; removing
  narrow input projection fails the attention/order/filter regression. The
  last case restores wide mode before observing the identity bar and waits for
  rendering after the delayed response. Original sources/assets are untouched
  while the mutated page is built and served from a disposable directory. The real
  source stays unchanged and its checks pass.

Only focused serial Linux tests run locally. Full applicable ready final-head
and exact actual-merge-main CI remain independent gates. The tests start no
daemon, worker, tmux session or external service and access no real configuration
or credentials. Browser and in-process server fixtures are disposable. These
screenshots establish synthetic interaction evidence, not deployment or actual
screen acceptance. Operator rollout and verification remain separate stages.

## Hunk ownership

Baseline main: `8a81b7b26108aa8b538497383ebbe13c3170b5a1`.

- #1108, `f28fe9fa396d582356d3754a797081e769ad84d9`, retains #968's machine
  status in `Tree.Row`/`Node` and state counts, `App.typingFor`/`switchFor`,
  attachment-loss effects, `NarrowList` machine/state classification and
  `Details` time integration. `Narrow.tsx` is byte-identical to main. This child changes
  none of those expressions or functions.
- #1133, `fcfd034bebfdab7127d9ec585249655fa8bc60d6`, retains #1072's desktop
  setup keys, `main.tsx` bootstrap, attachment/operation/native transport and all
  desktop/backend implementation. Those source files are unchanged here.
- #1013, `287e555c7f09b4975a893fe66f9f974ab38cfcd8`, retains #892's served
  channel label expression in `Tree.channel`; it is unchanged here.

New implementation is in `channelFilter`, `useChannelFilter`, `ChannelSelector`,
`ChannelNarrowList` and an isolated stylesheet. Existing integration is limited to `App`'s
server-confirmed identity result and presentation props, `Tree` props/model
projection/fallback filtering/selector/empty condition, and EN/JA catalog keys
beside the tree keys. The new narrow wrapper projects list input and retains
attention access without changing the existing list's predicates/rendering. The existing
global stylesheet, loader, subscriptions, action/authority/transport modules and
backend production code are untouched. Assets are rebuilt from main plus this
child's source, with no donor branch imported. Existing claims and review/CI
requirements are preserved. Later children #1169 and #1170 remain unimplemented.
