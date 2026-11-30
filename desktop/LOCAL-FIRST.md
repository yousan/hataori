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
  symlink; retain portable framework links during copy.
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
required. Opu alone performs the authorized mounted-DMG/copy/fresh GUI launch
and screenshot before a replacement private candidate is returned for trial.
No public tag/Release or production/user-session operation is authorized.

## Explicit Discord connection: remaining implementation

The local-task path does not implement Discord connection by writing arbitrary
owner IDs. The current contextual explanation is not connection acceptance.
The minimum separate steps in this issue are:

1. Add a desktop-only integration component, entered only from Settings. Explain
   the adapter's actual Discord application/bot setup, required gateway intents
   and installation permissions. Collect its bot credential only in that action;
   keep it out of argv, events, logs, draft records and public manifests.
2. Add a desktop integration helper that verifies the bot using the supported
   adapter, then issues a short-lived one-time challenge. Only an authenticated
   Discord gateway event from a non-bot human account proving that challenge can
   produce a candidate human identity. Entering a user ID, bot identity or first
   arrival alone proves nothing. Cancellation expires the pending challenge and
   writes no principal association.
3. Display that verified account in the native component and ask: "Allow this
   account to manage hataori?" Bind confirmation to the exact challenge/account,
   current native frame and unchanged existing owner. Associate the verified ID
   with the existing local owner; never replace a configured owner. Refuse a
   collision or existing association that cannot be reconciled safely.
4. Persist only the confirmed integration in new private desktop-owned metadata;
   retain the base configuration and prior credentials. Add a disjoint daemon
   load hunk before driver construction to merge the confirmed integration with
   its exact recorded owner/configuration binding. A changed binding is a refusal,
   not an owner migration. A joined daemon refresh must retain hosts, drafts,
   workspaces, Stop intent and optional login settings.
5. Test successful verification/confirmation, cancellation before and after
   verification, expired/replayed proof, bot/unverified arrivals, pre-existing
   owner, wrong frame and relaunch using isolated fake adapter captures. Real
   connection remains unaccepted until explicitly exercised; local use never
   depends on any of these steps.

These additions need only new desktop integration files/components, the
desktop action whitelist/main-process handoff, new `desktop.setup.*` strings and
the described daemon load hunk. They do not need changes to the shared App,
AllThreads, Details, existing catalog entries, worker or CSS hunks. The existing
Discord driver/authentication hunks must be checked for exact overlap before
editing; a bounded handoff is needed only if reuse requires changing such a hunk.
