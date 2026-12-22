# IDE-style Settings evidence

Issue #1226. Both revisions use the disposable same-origin fixture in
`TestDashboardSettingsOverview/ja`, with synthetic accounts, channels, threads,
usage and trusted-file records. No production data, configuration, daemon,
terminal or provider is used. Images are 1280 × 800 at device scale 1.

The before images use main `72fae50d9237a0a0cf4b9ba22281e5b94086731a`'s
committed page, with a temporary capture-only addition that selects each theme
through its existing control. The after images use this PR's rebuilt page composed with accepted main
`d138826eb7b79171738dbc369c84d9c0665479ac`, after #1174 and #1227 integration.
The channel-name selector/editor retain their existing state and authorization;
only their label/value presentation is adapted.
Both show Japanese Personal appearance with the same selected synthetic thread.

| Theme | Before | After |
| --- | --- | --- |
| Light | ![Before, light](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/settings-ide/before/settings-ide-ja-light.png) | ![After, light](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/settings-ide/after/settings-ide-ja-light.png) |
| Dark | ![Before, dark](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/settings-ide/before/settings-ide-ja-dark.png) | ![After, dark](https://raw.githubusercontent.com/yousan/hataori/45c40821f1098d8dfd29c06e3a083a22fbd42997/docs/evidence/settings-ide/after/settings-ide-ja-dark.png) |

Reproduce the after images with pinned Node from `web/.nvmrc`, then:

```sh
cd web
npm ci --ignore-scripts
npm run check
npm run build
cd ..
GOMAXPROCS=4 HATAORI_CHANNEL_SCREENSHOTS=/tmp/settings-ide-shots \
  go test -p 1 -count=1 -run '^TestDashboardSettingsOverview/ja$' ./cmd/hataori
```

The browser regression also checks label alignment across categories, thin row
separators, native language radio names and real reload, inline category icons,
tab/Enter navigation, the active application underline, fixed select widths,
system palette fallback, narrow stacked rows and unchanged scoped actions.
Pointing the new test at the before build with `HATAORI_SETTINGS_PAGE` fails at
`borderless groups and common aligned setting rows`; the same test passes on
the new build. Existing supported concurrency and own-account actions remain;
this issue introduces no setting or operation.
