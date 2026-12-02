# Exact source ownership reconciliation

Base: actual main c6f9d64bfad850b3699f54e591bda38621a0d37b, after #1173.
Before claim, all 34 open-PR changed-file lists were read, followed by current
bodies/latest coordination and these exact patches. No donor branch was
imported. Shared generated asset names are not source ownership boundaries.

| Existing owner/head | Their actual source hunks | This change / preservation |
| --- | --- | --- |
| #1108 / f28fe9fa | App `typingFor`, `switchFor`, readiness/attachment loss and Details time; AllThreads machine state/age/workspace cells; Conversation unavailable/cached-history observation and `Line` blocked state; ThreadPane probing/controls/MachineStatus; StatusBar selected machine state; machine catalog/style additions | App changes Overview composition, Settings data and its existing account-read effect; the established proof observer refreshes presentation after session adoption. AllThreads adds optional column selection/order around existing cells; their expressions remain intact. Conversation changes list grouping, history action and scroll anchors; their unavailable/read-failure tracking and the exact `Line` call remain intact. ThreadPane adds a summary after the existing header. StatusBar moves only passkey/trust mounts to Settings, preserving selected-state and DashboardAccess lines. No machine API/source is imported. |
| #1133 / fcfd034b | Native bootstrap/construction in main/transport/attach/operate; desktop.setup catalog keys | Those sources and catalog insertion point remain unchanged. New settings keys are after existing navigation keys, away from the catalog start. No desktop implementation or native build. |
| #1013 / 287e555c | Tree unlisted scope label, scope API/format, scope catalog keys | Tree/API/format and these keys remain unchanged. No scope/configuration operation. |
| #1054 / 58930a73 | AllThreads changes cell raw-comparison marker; Details/API and workspace catalog note | Changes cell remains byte-identical. No Details/API/workspace or existing catalog-key edit. |
| Onboarding #175 / #1151 (6195ed08), merged #1172 | Mapping/diagnostics/access flow | No onboarding, DashboardAccess, access API, sign-in bootstrap or diagnosis source changes. The original single DashboardAccess mount stays in StatusBar. |

Integration points against the base:

- `App`: imports, standalone Overview node, existing Settings node props, and
  the account-read effect subscribing to the existing proof/session observer.
  Latest-read ordering and cleanup discard obsolete responses; session adoption,
  authorization headers, proof handling and ceremonies themselves are unchanged.
- `Answers`: tag the existing request cache with its thread ID and expose only
  matching requests. Read/retry/subscription and answer operations are unchanged.
- `AllThreads`: optional compact prop, chosen headings, Row ordering adapter;
  state/title/workspace cells retain their existing expressions and actions.
- `StatusBar`: remove two dialog imports/mounts; their single supported dialogs
  now live in account/admin Settings. No change to machine/state/operation code.
- `ThreadPane`: summary import and one render after the original header.
- `Conversation`: list wrapper, history button and scroll-anchor lookup. Original
  Line rendering (including future machine owner's blocked argument) is retained.
- `catalog`: new localized settings/overview/recorded-output/history keys, plus
  the two existing unfinished-tool labels now say no completion was recorded;
  no current execution is inferred from an unmatched historical tool start.
  #1108's conditional Line logic and its added unobserved key remain intact.
- New isolated components/helpers/styles, focused tests and synthetic evidence.
- Embedded page regenerated solely from main plus this source with pinned tools.

Read-only patch application checks pass for App/ThreadPane/catalog/styles and
#1054's cell. Four #1108 patches (AllThreads, Conversation, StatusBar, catalog) have
mechanical surrounding-context conflicts after this composition change; their
actual changed state/cache/Line expressions are preserved. An exact deleted-line
comparison on unambiguous owner lines plus manual source/hunk inspection found
no edited owner expression. This is not a claim that those four full patches
apply unchanged, a handoff of their work, or permission to overwrite them.
Future integration needs the ordinary current-main reconciliation and rebuild;
no reserved authority/machine hunk is consumed by this PR.

Final owner-head reconciliation found all original 34 other heads unchanged.
The newly opened #1179 at 8f014546 changes only six first-worker diagnostic
workflow/payload files; its exact list and claim/body were read and are disjoint.
No diagnostic workflow, provider, onboarding or runtime hunk is modified here.

Review-repair reconciliation: all 36 open PR heads (including this PR) were
freshly read and unchanged against the previous snapshot; main remains c6f9d64b.
No other open PR changes Answers or the new execution/account helpers. The App
account-read effect is outside #1108's machine/attachment/readiness hunks.
Conversation.Line and ThreadPane's terminal probe remain untouched by these
repairs; the expanded history test deliberately checks their original details.
Technical-mode CSS is corrected only in this PR's dashboardOverview.css, leaving
the existing shared table stylesheet unchanged. Exact unambiguous owner-deleted
expressions were compared against this diff again and none was edited.

The subsequent Linux width repair adds one rule for the English agent heading
in this PR's isolated dashboardOverview.css. Japanese heading rules and shared
styles.css remain intact; original NamesAndWidths bounds are unchanged. Its
focused synthetic fixture reuses the existing invented values to reproduce the
actual 17-character/131px failure, then checks real glyphs/ellipsis after the
fix. Current main and all 35 other PR heads were freshly checked and unchanged;
no other owner expression or reserved hunk is consumed.
