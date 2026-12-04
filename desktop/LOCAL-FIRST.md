# Local first use (#1072)

The 2026-11-30 maintainer correction supersedes the setup form and instance
picker. Installation, local work, Discord integration and repository use are
independent choices. No elapsed-time, successful-task or usage-count prompt
asks a local user to register with Discord.

## User flow

The DMG contains only `hataori.app` and the `/Applications` shortcut. Copying
the app installs it. First launch opens the normal task composer: “What would
you like help with?”, with optional “Choose a working folder”. The app provides
its private local identity and storage without asking for names or credentials.
Login launch defaults off and is an explicit setting, separate from Start/Stop.

A default instance left by an earlier build's setup form that was closed
unfinished (#1193) holds nothing of the person's: it has no configuration, no
registered selection and only that setup's known files. First launch moves it
next to itself as `default.unfinished-<UTC date and time>`, never deleting it,
and starts a fresh default. Anything else in the folder, or a folder a running
process holds, stays untouched and is refused. Every startup refusal dialog
names the instance's folder and says why in plain words; when the reason is
what the folder holds, it also says that moving the folder away starts fresh.

A request without a project uses a real, new app-managed local working
directory. An existing-files request uses only the directory the user explicitly
chooses. Neither path needs Git, a remote URL, a synthetic repository, Discord,
or an external account. Opening/cloning a remote repository is a separate
optional action. No ordinary request implicitly creates a remote repository.

The request and its chosen-workspace receipt are retained before execution.
Missing agent/install/login guidance appears only after an execution request.
The draft remains editable and survives restart/cancellation. Discovery checks
trusted executables, including ChatGPT.app's bundled Codex, without invoking
them or reading credentials. Installed does not mean authenticated.

Only Settings → Connect Discord begins integration. Describe the actual bot
setup, permissions and proof required by the supported adapter. A bot identity
is not proof of the human account. Display the independently verified human
account and ask whether that account may manage this instance. An unverified
arrival never becomes owner; the existing owner is preserved. Cancellation
grants nothing and leaves local drafts/tasks untouched. A user may use the app
indefinitely without invoking this action.

## Implementation boundaries

- `desktop/scripts/dmg-source.mjs:stageDmgSource`: add only the Applications
  symlink and the hidden install-window background; retain portable framework
  links during copy.
- Install window (#1331): the DMG shows exactly `hataori.app` and the
  `/Applications` shortcut, with a short “Drag to Applications” instruction and
  an arrow. Finder's layout and picture are hidden, inert data:
  `.background/background.png` (drawn from the app icon's palette by
  `dmg-background.mjs`) and a root `.DS_Store` (`ds-store.mjs`, `dmg-layout.mjs`).
  `package.mjs` builds a writable image, writes the layout once the picture has
  real identifiers, converts to the compressed image and re-mounts it read-only
  to prove the root holds only the enumerated members. `assertDmgRoot` is the
  single list; any other visible or hidden member is refused.
- `cmd/hataori/desktop_setup.go:desktopAgents`: PATH plus fixed GUI installation
  candidates, all checked by the existing installed-executable validator.
- Desktop bootstrap/lifecycle: initialize/reuse only a recognized app-owned
  default root below Electron userData; preserve unrelated roots/configuration,
  existing owner, login registration and persisted Stop. Run an app-owned
  launcher independently of the optional login registration.
- New desktop-only local service and metadata: persistent drafts, idempotent
  requests, workspace-choice receipts and local task links. A local principal
  and local task collection are real internal objects, not Discord identities
  or evidence of an external connection.
- Daemon integration: disjoint setup calls before adapter creation and before
  native listener startup. Register the genuine local scope/owner and a local
  workspace implementation for recorded native tasks. Keep ordinary core
  Start/Send/session/runner semantics; no new public control-protocol field or
  supervisor thread kind is needed. Current `workspace.Maker.Make` always
  clones and rejects an empty repository, so merely hiding the form cannot
  implement local work.
- Local workspace creation/adoption must record and recheck actual device/inode
  identity, preserve existing files, and refuse uncertainty. Selected folders
  are never cloned, initialized, reset, moved or removed. Existing generic Git
  workspace/removal implementations and other owners' hunks stay unchanged.
- A narrow generic Runner spec-preparation hook revalidates the selected folder
  on every launch/relaunch/replacement. Desktop tasks ask for approvals; newly
  detected Codex uses workspace-write/on-request. Existing unrelated configured
  sessions retain their permissions and adapter settings.
- Native main-process IPC: one explicit folder picker and bounded desktop
  actions, bound to the exact native main frame. Renderer text cannot select a
  filesystem path or expand authority. Use opaque selection receipts; no Node,
  generic filesystem, shell, provider or credential API reaches the renderer.
- New native home and contextual settings components replace only the old
  native setup branch in `web/src/main.tsx`. Preserve existing App/worker/UI
  source and use the existing released `desktop.setup.*` catalog namespace.
  Rebuild only the corresponding entry/script reference; preserve main CSS.

## Review and acceptance

Exercise no configuration and no agent; the first real URL-free task; an
existing non-Git folder; missing authentication with retained input; indefinite
Discord-free use; explicit verified integration and cancellation; relaunch with
retained drafts/work; optional login off; persistent Stop and explicit Start.
Use a fake agent only in isolated tests, never as installed product state.

The old fcfd034b native build/manifest PASS does not accept this corrected
source. Fresh independent implementation and authority/privacy reviews, focused
regressions, final-head and actual merge-main full Linux/macOS/security CI remain
required. Under the maintainer's 2026-12-02 decision, real-Mac DMG/GUI acceptance
and the earlier companion-proof route are not merge prerequisites. Remaining
device checks are tracked in #1410 on a merged DMG. The designated operator
alone performs any separately authorized mounted-DMG/copy/fresh GUI launch
before a replacement private candidate is returned for trial.
No public tag/Release or production/user-session operation is authorized.

## Native presentation

The approved visual direction uses one yellow-orange woven knot on indigo for
the app icon and native window. `web/src/desktop-brand.ts` owns its geometry and
palette; the dependency-free icon exporter derives the committed ICNS sizes
from that same source. Packaging supplies that icon without changing the app
identifier, signing, distribution or native permissions.

The first request remains the primary action. Folder selection and remote
repository entry stay optional; Settings alone opens Discord integration.
Native styles are scoped below `desktop-shell` and mounted only with the native
home. Their inline style element is already allowed by the unchanged page CSP;
they do not replace shared dashboard styles or the generated stylesheet entry.
The shared machine/filter/attachment behavior remains with its owner.

Recorded output is prominent but keeps its timestamp and historical warning.
Only actual conversation events show a turn ending; idle state, a loaded app,
installed agents or a previous message never fabricate progress or completion.
The composer and activity view stay mounted while navigation switches views,
retaining drafts, tabs and attached lifetimes. This presentation does not prove
the first real Mac task or installation acceptance.

## Explicit Discord connection

Only Settings → Connect Discord mounts the credential component. It explains
Discord application/bot installation, Message Content Intent and channel
permissions. A bot token and text-channel ID are collected only there, sent
through a dedicated exact-frame IPC and a new helper's stdin. The token is
never an argv/environment value, event field, draft or public manifest.

`internal/surface/discord/desktop_verify.go` checks the actual bot REST identity,
reuses the driver's identity guard, validates an accessible server text channel,
and authenticates the bot again through gateway READY. A random five-minute
challenge accepts only an exact MESSAGE_CREATE from a non-bot, non-system,
non-webhook human in that channel and guild. No typed human ID, bot identity,
first arrival, edited message or unrelated message constitutes proof. The
verification gateway closes and joins before returning the candidate account.

The native main process displays the immutable verified username and ID and
asks whether it may manage hataori. The renderer cannot supply an account or
the consent result. Confirmation is bound to the same challenge, deadline,
exact frame, unchanged base configuration and existing owner. Navigation,
cancellation, expiry and replay refuse the association. An existing owner ID
on that service, or an ID already assigned to another person, cannot be
replaced. Cancelling before or after verification writes no connection/token.
Once native consent accepts a commit, its exact helper outcome is joined;
an uncertain save is not silently retried.

`desktopstate.CommitIntegration` exclusively creates a new private token file
and atomically inserts the confirmed record into the separate desktop database.
No base configuration, prior credential, owner name, draft, task, login setting
or Start/Stop selection is overwritten. Interrupted unreferenced token files
are retained. Relaunch rechecks the exact configuration and token bindings.
The daemon's desktop-only default hook overlays only the confirmed driver,
channel and verified association with the existing local owner.

A separate selection revision asks the existing launcher to refresh a running
daemon only after its old lifetime pipe closes and joins. A persisted Stop
wins a racing refresh and remains stopped. Detached hosts/workspaces are
retained. The UI reports **saved**, not an invented connected state; gateway,
permission or daemon failures remain failures. No integration code runs merely
because a task succeeds, time passes or the app opens without Discord.

Focused isolated cases cover real captured bot/human/webhook payloads through
a fake REST/gateway; success, cancellation before/after proof, expiry, replay,
wrong frame/account, existing owner, changed configuration and retained local
work. These are not live-account or real-Mac acceptance. Final-source reviews,
applicable full CI remain merge gates. Real installation/GUI checks remain
follow-up acceptance evidence in #1410, not a source-merge prerequisite.
