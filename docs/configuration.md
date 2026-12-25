# Configuration reference

This is everything hataori reads to configure itself: the instance root, the config file, the files the config points to, environment variables and command-line flags.
It is written from the code. When the two disagree, the code is right and this file is a bug.

## Worker protocol status

The separately versioned [worker protocol](worker-protocol.md) connects the
main to resident Linux workers through system SSH. The shipped machine,
placement, workspace and away fields are documented below. Local-only operation
remains the default. Follow [First Linux worker](first-worker.md) for compatible
manual installation and an existing worker-local agent login. Actual macOS
worker runtime support remains gated by #969; CI is separate evidence.

## The instance root

One instance is one directory, its root. hataori reads and writes only under it.

```
<root>/
  config/
    hataori.json      the config file (you or `hataori init` write it)
    <token file>      the Discord bot token (you or `hataori init` write it)
  state/              created by hataori: database, lock, sessions, control socket,
                      the dashboard's session key and passkeys
  workspaces/         created by hataori: one clone per thread
  confined/           created by hataori: one directory per scope with a supervisor
  mirrors/            created by hataori: bare mirrors and retained recovery generations
  trash/              created by hataori: removed workspaces, kept for the retention
```

- The root is given by `--root DIR`, or by the environment variable `HATAORI_ROOT` when `--root` is not given. Every command except `init`, `help`, `version`, `host` and `hook` needs one, and says so when neither gives it. `hataori help` lists the commands.
- `hataori init` makes a first config by asking, in `~/hataori-instance` when no root is given. It never overwrites a config or a token file. `hataori init --check` checks the config, the token, the bot's permissions, the repositories and the agents (installed, opened once, logged in), and changes nothing in the instance (ssh may note a host key, where your own ssh configuration has it do so unasked); its exit status is 1 when there is something to fix. `hataori init -h` lists the flags that answer a question beforehand. The bot token has no flag: it is typed, or read from `HATAORI_DISCORD_TOKEN` or from the file `--token-file` names. Only `init` reads that variable.
- `hataori run` creates `state/`, `workspaces/` and `mirrors/` (mode 0700) if they are missing, and holds a lock in `state/`. A second daemon on the same root refuses to start.

- A supervisor's thread (`scopes[].supervisor`) has no clone: its working directory is its scope's directory in `confined/`, outside `workspaces/`, which every supervisor thread of the scope works in, one after another. A scope's first supervisor thread gets a new, empty one, named from the scope's key: `scope-<key>` for a key of lowercase letters, digits, `-` and `_`, `scopex-<the key in hex>` for any other, and `scopeh-<its SHA-256 in hex>` for a key over 100 bytes. A scope whose supervisor thread existed before hataori kept a directory per scope keeps that thread's directory, `confined/<number>/`, with everything in it. hataori makes the directory empty only when it makes it; one that is there is used as it is, never emptied, moved or written to by hataori. Nothing in hataori removes it, `hataori remove` of any of the scope's supervisor threads included: the removal is refused.
- A thread's working directory is `workspaces/<number>/`, by the thread's number. A thread started before thread numbers keeps the directory it was made in, `workspaces/<client>/<scope>/<thread>/`; hataori reads each thread's directory from its database and never moves one.
- Two instances with different roots on one host are independent. Give each its own config and its own bot; do not share or link one instance's `config/` into another.

A mirror blocked by a Git lock is recovered into a new generation without deleting the lock or moving the old mirror. Previous generations and completed generations left by an interrupted publication are kept indefinitely at their original paths; retained objects may exist only there. This can increase storage use. There is no automatic generation cleanup. See [the mirror recovery design](design/overview.md#63-workspaces-and-mirrors).

## The config file

The config file is `<root>/config/hataori.json`. It is read once when the daemon starts; change it and restart the daemon.

- It must be a regular file that only its owner can read: a mode with any group or other bit set is refused (`chmod 600`).
- It is one JSON object. Unknown keys are refused, a `null` value is refused, and anything after the object is refused.
- Spaces around string values are ignored, except canonical machine keys and agent/machine references, which must be written exactly.
- Every error names the key it is about.

A complete example for one Discord channel and Claude Code, with the owner, one more person and a webhook that posts orders:

```json
{
  "owner": "ada",
  "people": [
    {"name": "ada",      "ids": ["discord:<ada's Discord user id>"]},
    {"name": "grace",    "ids": ["discord:<grace's Discord user id>"]},
    {"name": "dispatch", "ids": ["discord:<the webhook's id>"]}
  ],
  "trigger": "!hataori",
  "idle": "30m",
  "terminal_size": {"cols": 160, "rows": 60},
  "scopes": [
    {"key": "<channel id>", "client": "discord", "enabled": true, "people": ["grace", "dispatch"]}
  ],
  "drivers": {
    "discord": {"bot_id": "<the bot's user id>", "token_file": "discord-token"}
  },
  "adapters": {
    "claude-code": {}
  }
}
```

### Top-level keys

| Key | Type | Default | Meaning |
|---|---|---|---|
| `owner` | string | required | The name of the person, under `people`, who owns the instance. The owner may start threads in every enabled scope and post into every thread, and gets login and unverified confined-CLI alerts by direct message. A version alert names the agent and installed/verified versions. Each pair shares an incident across threads and daemon restarts until a confined CLI version check succeeds; recurrence is then reported again. Failed delivery is retried without blocking later incidents on reachable services. Services without an owner identity are skipped. See [keeping the verified Codex CLI installed](notes/codex-supervisor-1088/README.md#keeping-the-verified-cli-installed). In the old form (no `people`), the owner's id itself; see [People](#people). |
| `people` | array | none | The people hataori knows, one object each (below). Without this key the config is read in the old form. |
| `language` | string | `"en"` | Default chat catalog language: `"en"` or `"ja"`. Empty inherits `"en"`. A person's private messages may override it with `people[].language`, and a scope's shared messages with `scopes[].language`; other shared messages use this instance default. |
| `trigger` | string | required | The word that starts a thread. A message in an enabled channel that starts with this word, followed by a space or a line break, is an order (see [Orders](#orders)). |
| `idle` | duration | required | How long a session may sit without a turn before its agent process is stopped. The next message resumes the same conversation. A positive Go duration, such as `"30m"` or `"2h"`. |
| `max_resident_agents` | integer | `0` (unlimited) | Above this instance-wide count, sleep the longest-idle eligible agents first, without waiting for `idle`. Must be non-negative. Running turns, open requests, terminals prepared in the last `idle` period, attached or recently detached terminals, unreported pending input and background tasks that still hold a session awake are protected, so the count may remain above the cap. Windows taken in from people are excluded. Sleep preserves the session and its next message resumes it. |
| `agent` | string | the only adapter | The agent of new threads whose order and scope name none: a name under `adapters`. Required when `adapters` names more than one; refused at start when it names an adapter `adapters` does not configure. |
| `agent_updates` | object | policy defaults below | Operator policy for managed agent CLI updates. This binary parses the policy but does not yet install or update agent CLIs; managed selection refuses explicitly. See [Agent update policy](#agent-update-policy). |
| `model` | string | empty | The model of a thread of the default agent (`agent`) whose order, scope and adapter section name none. Empty leaves it to the agent's own default. |
| `effort` | string | empty | The effort of a thread of the default agent (`agent`) whose order, scope and adapter section name none. Empty leaves it to the agent's own default. |
| `context_bytes` | integer | `8192` | When the agent no longer has a thread's conversation and a new session replaces it, the thread's earlier inputs and final answers are given to the new session, cut to this many bytes. Must be greater than 0. |
| `progress_log_mode` | string | `"final-only"` | Publish detailed activity in `streaming`, `final-only`, or `off` mode; see [Detailed activity files](#detailed-activity-files). |
| `progress_logs` | boolean | omitted | Legacy setting: `true` means `final-only`, `false` means `off`. Cannot be combined with `progress_log_mode` at the same level. |
| `login_relay` | boolean | `true` | When turns fail because the agent is logged out, the owner gets one direct message about it. With `true`, hataori also runs the agent's login command, sends the owner the sign-in link, and passes the code the owner replies with back to it, or, for a login that takes no code back (Codex), shows the code to enter on the page. `false` keeps the alert and switches the relay off. |
| `machines` | array | implicit `local` | Machine configuration, identity and deterministic admission (below). |
| `scopes` | array | empty | The channels hataori serves, one object each (below). A channel that is not listed, or not enabled, starts nothing. When a scope is taken out, its threads stay: the owner still reads, stops, closes and removes them, with the `hataori` command and in the dashboard, and nothing starts in them until the scope is back. |
| `repositories` | array | empty | Per-repository environment variables for local sessions: each entry has a repository `url` and an `env` object of names to string values. The URL matches the order's repository address exactly. For example, `{"url":"https://github.com/example/project.git","env":{"GOFLAGS":"-trimpath"}}` gives that repository's local sessions `GOFLAGS=-trimpath` (see [Environment variables](#environment-variables)). Claude Code and Codex, the two adapters this binary has, refuse every name, so with either configured a nonempty `env` stops the daemon from starting; the list is for adapters that accept repository variables. |
| `drivers` | object | empty | One section per chat surface, by name. This binary has one: `discord` (below). A name it does not have is refused at start. |
| `forges` | object | empty | One section per forge, by name. This binary has one: `github` (below). A name this binary does not have is refused at start. |
| `adapters` | object | empty | One section per coding agent, by name. This binary has two: `claude-code` and `codex` (below). One or more adapters must be named; with more than one, `agent` names the default. |
| `terminal_size` | object | absent | The size of the terminal an agent session runs in, for an agent that runs in one (Claude Code): `{"cols": 160, "rows": 60}`, which suits a wide dashboard pane. Give both keys: `cols` from 40 to 500 and `rows` from 10 to 200; anything else is refused at start. Each session the daemon starts or resumes takes it, so a change applies to a thread's next session; a running session keeps its size, except that while its owner types into it from the dashboard it takes the pane's size, within these bounds, and keeps it afterwards (design, section 7.2). Without this key a session's terminal is 80 columns by 24 rows. |
| `host_terminals` | boolean | `false` | With `true`, the owner may list the terminals on the host that hataori does not own (tmux panes and other terminals) and read the screens of the panes of the default tmux server, for display only, through the control API's `HostTerminals` and `HostScreen`. hataori never sends these terminals anything, unless `host_input` is on. With `true`, the daemon also takes the reports of hataori's Claude Code plugin, on a socket in `state/windows/` that only the instance's OS user can open (when that path is too long for a Unix socket, in a directory `/tmp/hataori-windows-<hash>` of the root's path, which must also be that user's alone; if it is not, the daemon logs a warning and lists the panes without these reports): a tmux pane in which a Claude Code session a person started runs then shows that session's id, directory and last hook event. `hataori plugin` writes the plugin into `claude-plugin/` under the root and prints the two `claude plugin` commands that install it; it writes nothing into Claude Code's configuration. The reports are kept in memory only and hold no text of the session. With `false`, both are refused for everyone, and the plugin's hooks find no daemon and do nothing. |
| `host_input` | boolean | `false` | With `true`, the owner may type into a tmux pane on the host that hataori does not own, through the control API's `OperateHost` (design, section 7.2). It needs `host_terminals`: `true` without it is refused at start, naming both keys. hataori's own session terminals, and a pane in which one of hataori's processes runs, are never typed into. Keys go by `tmux send-keys`, and text through a tmux buffer of the operation's own, never on a command line; no tmux client is attached, so no window changes size. Each start and end is logged with the person and the pane; what is typed is not. At start the daemon deletes the tmux buffers an earlier run of the same instance left; when tmux answers that with an error, the daemon does not start. The dashboard's tab of a pane switches to typing on the loopback listener at once, and on the web listener only after a passkey check made for it, or, for a person with no passkey, within five minutes of signing in with a link, after the daemon's start and after the person last removed a passkey. With `false`, `OperateHost` is refused for everyone, and the dashboard's operate connection refuses at once. |
| `host_input_idle` | duration | `"5m"` | How long an operation of a host pane lasts without a key before it ends: a whole number of seconds, at least one, such as `"90s"`. |
| `holder` | string | `"host"` | What holds the terminal of the agents hataori starts in one ([design, section 4.3](design/overview.md#43-the-session-host-and-terminal-holders)). `"host"` is hataori's own session host. With `"tmux"`, each such session runs in a window of a tmux session of hataori's own name on the user's default tmux server (`hataori-<instance>-<session>`), which the person can switch to; what they type there is reported as typed at the terminal. The tmux server must be 3.2 or later: on an older one a session's start is refused, naming the version. hataori's own host still relays the session's hook calls, and starts first. The agent is started by `respawn-pane` with `hataori exec`, which reads the agent's arguments and environment from the session's state directory, so no value of the environment is on a command line; its raw output goes through `pipe-pane -O` to `hataori pipe`, which keeps the bounded log of the agent's terminal. Stopping the session ends the agent's process group as the own host does, records how it ended from `#{pane_dead_status}`, and removes the agent's pane; windows and splits a person opened beside it stay, and so does the tmux session then. An agent on pipes, such as Codex, always runs under hataori's own host. Any other value is refused at start. |
| `dashboard` | object | absent | The web dashboard (below). Without this section the daemon serves none. |
| `cleanup` | object | absent | How workspaces are removed (below). Without this section no ignored file is disposable and trash is kept for seven days. |
| `plugins` | array | empty | The plugins of the instance, one object each (below). Each is checked against its manifest when the daemon starts, and an error stops the start. Then hataori runs them ([plugins.md, How a plugin runs](plugins.md#how-a-plugin-runs)). |

A new thread uses the order's `agent:`, then the scope's `agent`, then the top-level `agent`. It keeps that agent when waking, resuming after a restart, or starting a new session after the agent cannot resume, even after a config change. Removing its adapter section leaves the thread unable to start.

Model and effort are chosen in this order: the order's `model:` / `effort:`, the scope's when the thread runs the scope's agent, the agent's adapter section, the top-level key for the default agent, then the agent's own default.

Names in `drivers`, `adapters` and `scopes[].client` start with a lowercase letter and contain only lowercase letters, digits and `-`.

### Agent update policy

These settings prepare managed CLI updates. This binary does not yet download,
install or promote agent CLIs. `installation: "managed"` refuses at startup,
even with automatic updates disabled, until the safe managed launch path is
available. It never silently starts the external command instead. Delivery and
confinement requirements are in the [managed update design](design/agent-updates.md).

| Key | Type | Default | Meaning |
|---|---|---|---|
| `agent_updates.enabled` | boolean | `true` | Global permission for Hataori automatic update work; `false` overrides every adapter's `auto_update`. It does not opt an external installation into management. |
| `agent_updates.check_interval` | duration string | `"24h"` | Planned automatic check cadence, from `"1h"` through `"168h"` inclusive. Empty, invalid or out-of-range values refuse. |
| `adapters.<name>.installation` | string | `"external"` | `external` keeps the operator's PATH, custom or pinned command. `managed` is reserved for explicit adoption of immutable version slots and currently refuses as unsupported. It cannot be combined with an explicit `command`, including an empty one. |
| `adapters.<name>.auto_update` | boolean | `true` | Per-adapter permission. `false` disables automatic updates without changing installation mode. `true` cannot override global disable or adopt an external installation. |

Write the adapter policy keys exactly as shown; case variants are refused.
When adding these keys, remove duplicate keys and ambiguous case variants of
existing adapter settings (for example, both `command` and `Command`); they are
refused so extracting policy cannot change which external setting the adapter
reads.
All existing installations remain external by default. To disable future
Hataori automatic update work globally, set `"agent_updates": {"enabled": false}`.
To disable it for one adapter, add `"auto_update": false` to that adapter's
section. These settings do not disable vendor self-updaters for external
installations. Existing instructions for separately pinned verified executables
still apply.

As with the rest of this file, changes take effect when the daemon restarts;
editing the file alone is not a live switch. There is no chat, agent, plugin or
dashboard operation to change this policy. The later coordinator must cancel
queued/in-flight work on shutdown and recheck the new policy before any work
or promotion on restart. Already started staging may finish only as unselected
data; disable preserves selected versions and running sessions. Those lifecycle
guarantees are tracked implementation requirements, not functionality in this
configuration-only step.

### `machines[]`

The machine-core foundation (#958) validates machine configuration at startup
and records stable machine bindings in SQLite. Without `machines`, the implicit
`local` machine keeps the existing behavior. An entry with `key: "local"` may
configure its allowed agents and admission limits; it cannot have `ssh` or
`root`. Other entries describe worker installations:

```json
"machines": [
  {"key": "local"},
  {
    "key": "build",
    "ssh": "worker-alias",
    "root": "/srv/hataori-worker",
    "agents": ["codex"],
    "max_resident": 8,
    "max_starting": 2,
    "max_load": 0.9,
    "min_free_memory_bytes": 1073741824,
    "min_free_disk_bytes": 5368709120
  }
]
```

| Key | Type | Default | Meaning |
|---|---|---|---|
| `key` | string | required | Stable, unique machine identity: starts with `a`–`z`, then only `a`–`z`, digits and `-`. Case changes and surrounding whitespace are refused. `local` is reserved for the main machine. |
| `installation` | string | absent | Explicit worker installation ID from `worker init`, required for first contact. The verified handshake pins it durably. A different ID after pinning is refused; removing/re-adding a machine does not replace it. Never set on `local`. |
| `ssh` | string | required for workers | System OpenSSH destination (`[user@]host` or an SSH configuration alias), without whitespace, options, slashes or port syntax. Configure the port through OpenSSH. Absent for `local`. The main connects through system OpenSSH to the registered private resident socket. |
| `root` | string | required for workers | Canonical absolute POSIX directory on the worker, other than `/`; no `..`, redundant separators or control characters. Never opened or resolved as a path on the main. Absent for `local`. |
| `agents` | array of strings | all configured adapters | Allowed agent names from `adapters`; unknown or duplicate names are refused. An explicit empty array permits no ordinary starts on the machine. |
| `max_resident` | positive integer | unset | Resident slot admission limit, counting idle/waiting/running agents. Enforced before placement and immediately before resident launch. |
| `max_starting` | positive integer | unset | Concurrent starting/reserved slot limit. Enforced before placement and immediately before resident launch. Zero is refused; omit for no limit. |
| `max_load` | positive finite number | unset | Maximum one-minute load divided by logical CPUs for admitting work. Enforced before placement and immediately before resident launch. |
| `min_free_memory_bytes` | nonnegative integer | `0` | Required free memory for admitting work. Enforced before placement and immediately before resident launch. |
| `min_free_disk_bytes` | nonnegative integer | `0` | Required free disk room for admitting work. Enforced before placement and immediately before resident launch. |

`scopes[].machines` restricts ordinary new threads: omitted permits all configured
machines, `[]` permits none, and a list permits only its named machines. Unknown,
duplicate or noncanonical references are refused. Ordinary placement requires
ready, identity-verified, reconciled machines, fresh installed/logged-in agent
health and known resource measurements. Reserved starts and live idle/waiting
agents count as residents; unknown away hosts retain room until positive end
proof. Order: largest remaining-slot fraction, lowest normalized load, most
free memory, then machine key. Zero slot limits are unlimited. An explicit
`Start.machine` or `/new machine` refuses with its reason when ineligible;
automatic no-capacity starts wait durably and dispatch oldest first. A chosen
machine never changes for sleep/wake, replacement, removal or reopen.

The implicit single `local` with no resource/slot limits preserves existing
single-machine behavior on roots that never enabled placement. Configuring
another machine or a local limit durably enables admission and current-grant
recovery checks. Removing the last worker or limit does not disable those
checks for already accepted work. A mode-read failure refuses startup. Unknown resource telemetry refuses new admission (including the
currently unsupported Darwin worker memory/load measurements); this is not a
claim of macOS worker runtime support.

Supervisors, conversations with them and look-ups stay local in their existing
shared directories, independently of these ordinary-work restrictions. Machine
configuration adds no person or scope permissions.

The schema migration assigns every existing thread and login/usage record to
`local`. It changes no workspace, session spec, recorded path, host identity or
file, and never moves a directory. A thread awaiting its first future placement
may have no machine yet; once set, its machine cannot change. Pending starts and
reservations have durable records under the same thread number and operation
key; they do not launch anything themselves.

Removing a worker from configuration leaves its identity and threads recorded,
unavailable for new reservations. Reusing its key with another SSH destination
or root is refused at startup, including after removal/re-add. A verified worker
handshake will pin an installation identity; a different installation is refused
as well. Restore the original binding to reconnect; this foundation has no
command to discard or adopt old bindings. No directory is deleted by config
removal. A configured worker is not thereby reachable, healthy or reconciled.

Health records are machine-keyed; unknown resource values remain unknown.
Login outages and usage snapshots are keyed by machine, agent and configuration
directory, so identical path spellings on two machines stay distinct. The current
`Limits` API retains its local-only view: the newest local snapshot per agent,
without summing account allowances. Remote login relay is unavailable; a remote
outage cannot start a login command on the main.

Isolation fixtures cover placement gates/order, durable waiting, reservations,
bound worker execution and workspace identity guards. CI on Linux and macOS
checks the code and fixtures; it does not establish real macOS worker runtime
support. Durable away handling and the [first-worker guide](first-worker.md)
describe the shipped recovery and combined integration path. Remote login,
automatic upgrades, dashboard machine views and full macOS worker conformance are later steps of #956. Configuration installs or restarts no
service and increases no provider quota. A worker requires a compatible
installation, configured repository grants and an existing agent login. The
installation is either manual or the explicit, verified `hataori worker
install|upgrade` with `run-selected` ([worker resident](worker-resident.md#verified-installation-and-upgrades));
the main never installs or upgrades a worker. A worker protocol major mismatch
is shown away with both versions.

### `scopes[]`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `machines` | array of strings | all configured machines | Allowed machines for ordinary new threads; `[]` allows none. Confined threads remain local. See [Machines](#machines). |
| `key` | string | required | The scope's id. For Discord, the channel id. Each key may be listed once. |
| `client` | string | required | The driver that owns the scope: `"discord"`. It must also be configured under `drivers`. |
| `name` | string | empty | What the dashboard calls the scope. Without it, the dashboard shows the channel's name as the chat service shows it (for Discord, `#name`, looked up each time the driver connects), else the key. |
| `progress_log_mode` | string | inherited | Override detailed activity publication for this source scope and its authorized links. |
| `progress_logs` | boolean | inherited | Legacy scope override: `true` selects `final-only`, `false` selects `off`. Cannot be combined with the mode at the same level. |
| `enabled` | boolean | `false` | Whether orders and worker calls in this scope start threads. |
| `calls` | string | `"worker"` with `repo`, otherwise `"conversation"` | Where a channel call goes: `"worker"` starts ordinary work on the calling message; `"conversation"` starts a supervisor conversation. Existing worker threads and calls inside other chat threads keep their routing. |
| `repo` | string | empty | Default repository for a channel call under `calls: "worker"`, in the same address form as an order's `repo:`. An address refused by an order is refused at daemon startup, naming this key. A leading `repo:` in the call overrides it; leading `agent:`, `model:` and `effort:` options work as in an order. Without a default or override, a worker call is refused like an order without `repo:`. |
| `agent` | string | the default agent | The agent of new threads started here whose order names none: a name under `adapters`. Refused at start when it names an adapter `adapters` does not configure. |
| `model` | string | empty | The model of threads started here that run the scope's agent and whose order names none. |
| `effort` | string | empty | The effort of threads started here that run the scope's agent and whose order names none. |
| `fallback` | object | absent | The agent that this scope's worker threads are to move to when their own agent's usage window is used up: `agent` (required, a name under `adapters`), and optionally its `model` and `effort`, strings in the same form as the scope's. It is read and checked at load: a missing `agent`, one that `adapters` does not configure, an unknown key and a value of the wrong type are refused, naming the exact `scopes[index].fallback` key. When a turn of one of this scope's ordinary worker threads fails with `limit`, the thread moves to this agent once it is idle: a new session on the fallback agent, in the same workspace, whose first input is a handoff with the thread's original order, the input that failed, the replies it last posted, the branch its workspace has checked out, that branch's head commit and, when a configured forge serves the repository, the branch's open pull request whose head branch is in that repository itself (a pull request from a fork is not named). A fact that cannot be told is left out. The thread posts one line about the move. The thread stays on the fallback until it ends: it never moves back, and a later `limit` failure on the fallback leaves it as any thread without a fallback (no second move, no second line). The move is made as whoever started the thread, not as the owner, so a thread moves only where its starter could have started it: a thread that a person other than the owner started does not move onto an agent whose login is the owner's personal subscription, nor when its starter is no person of the instance any more, nor when the approver of the proposal that started it may not use that login; it stays as it is until its next turn fails with `limit`. A thread that already runs on the fallback's agent, a confined thread and a supervisor's thread do not move; the supervisor's own fallback is `scopes[].supervisor.fallback`. A thread whose `limit` failure the daemon had not acted on when it stopped moves when the daemon starts again, if that failure is less than 24 hours old; an older one, such as one from before `fallback` was set, does not move until its next turn fails with `limit`. Without `fallback`, a `limit` failure is handled as before. |
| `people` | array of strings | empty | Names of the people, under `people`, who may start threads here and post into them besides the owner. Empty strings are ignored. |
| `show_in` | array of strings | empty | Other channels where this scope's threads may be shown, each as `<client>:<channel>`, such as `"discord:<channel id>"` (for another client, its name under `drivers`). A person allowed in this scope attaches a thread there with `/attach` (see "Showing a thread in another channel"). Without an entry, an attach in that channel makes no link, shows nothing there and writes one log line. The scope's own channel is never listed. Once the daemon runs without an entry, nothing more of the scope's threads is posted in that channel: what waited to be posted there is dropped, and one log line at start names the links. The links stay, and with the entry back the threads are shown there again. Their output resumes after the latest stored event when the links are settled at that start; output from the revoked period is not replayed, even for a scope owned by another client. Other links keep their pending output. A turn activity file or subagent summary that covers events before restoration is withheld from the restored link; subsequent turns and subagents are shown normally. |
| `trust_files` | array of strings | empty | For the Claude Code hooks warning, exact entries `".claude/skills"`, `".claude/agents"` and `".claude/commands"` also trust those directories: every directory and settings file named in a recognized warning must be listed. Paths are compared exactly after the configuration loader's existing trimming of surrounding whitespace. Prefixes, descendants and path variants do not match. This directory-hook check also applies to confined sessions and starts without project settings. The home-folder variant is always refused. Unknown dialogs receive no key. Directory-hook refusals name each untrusted declaration and offer configuration guidance rather than the file-only buttons described below. Files that the folder-trust dialog of a new workspace may say trusting the folder loads, as it writes them, such as `".claude/settings.json"`, `".claude/settings.local.json"` or `".mcp.json"`. hataori answers the dialog yes for this scope's threads only when the list holds every file the dialog names: a repository whose project settings run commands then runs them. Without an entry, such a thread fails at any start that shows that dialog (the first in a new workspace) as `blocked at start`, and the chat thread gets a "This thread could not start" message, which the dashboard also shows. It says in plain words why hataori stopped: it does not answer that dialog for a person when it names files, since trusting the folder lets the repository's settings run commands without asking, and it stops for any such file without judging the repository. It quotes the dialog as Claude Code drew it, with the files it names, and says what to do next: on a chat service with buttons it offers "Start without this repository's settings" (every launch of the thread leaves the project's and the local settings files out, so their hooks never run; anyone who may start a thread here may choose it), "Trust and start" (the owner only: it trusts exactly the files named for this scope's threads on that repository, kept in the instance's database, not in this file, and taken with this list at every later launch; `hataori trusts` and the dashboard list them, and `hataori untrust NUMBER` withdraws one) and "Do not start" (the thread is closed); it also names this list with its scope, which is all it says without buttons. The dialog that names no file is answered as before, and a supervisor's session, which ignores those files, gets it answered whatever it names (design, section 3.5). Since Claude Code 2.1.353 the dialog names no files: hataori's launch looks in the workspace itself for what the dialog used to name (`.claude/settings.json`, `.claude/settings.local.json`, `.mcp.json` in the workspace or a folder above, and `.claude/skills`, `.claude/agents` or `.claude/commands` when a file in them may declare hooks, or when it cannot tell), and the same rules apply to what it found. A thread on another machine is not looked at there yet: with those versions its start is blocked at the dialog. Each launch takes the list from the config the daemon loaded. |
| `posters` | array of strings | empty | The old form only: ids, on this scope's client, of who may post here besides the owner. For Discord, user ids, or the id of a webhook for posts made through that webhook. Refused in a config with `people`. |
| `supervisor` | object | absent | The scope's supervisor (below). Without it the scope has none, and nothing changes. |
| `archive_when_asleep` | boolean | `false` | Whether the chat thread of each of this scope's threads is archived when the thread goes asleep or is closed, so that a long-running instance's chat client and the dashboard's tree, which mirrors it, show the threads that are awake. It applies on a chat service that can archive threads (Discord); on one that cannot, the threads stay open. Archiving never locks the chat thread and deletes nothing. A new message in it un-archives it, as the chat service does for any message, and resumes the thread as before, also when it was written while hataori was down. A thread woken from the dashboard or by `hataori attach` has its chat thread un-archived first. Only a chat thread that hataori opened for the thread is archived: one that was there before, as when `/attach` was used in it, is left as it is, also when the thread is closed or removed. Of the chat threads linked before hataori recorded who opened them, the thread's first one counts as opened by hataori and no other does; one that it had archived and that does not count stays archived until something is written in it or the thread is reopened. A reopen un-archives all of a thread's chat threads. An archive that fails is logged once, and nothing else changes. Only threads that go asleep or close after the option is on are archived. |
| `language` | string | empty (inherit) | Catalog language for messages shared in this scope's threads: `"en"` or `"ja"`. Empty or omitted inherits the top-level `language`, else `"en"`. Private messages to a person never follow it: they use `people[].language` or the top-level `language`. Surrounding whitespace is ignored; unsupported values, wrong types and null fail loading with the exact `scopes[index].language` key, without echoing its value. Today these messages follow it: the reply to a message in a closed thread, with its line that names the supervisor's current thread when the closed one was an earlier supervisor thread, and the line under the owner's that says reopening sends the message on; the Reopen button's label, the lines that say a thread was reopened, the lines that say its agent starts a new conversation (the earlier one is gone, or a choice started the thread again), and the refusals that answer a press of the Reopen button; the buttons and the what-to-do-next text of a start blocked on the repository's settings, and the line that says which was chosen; the line under a question that ended (answered or withdrawn); the supervisor's availability lines (unavailable, and available again); the replies that say a plugin stopped a message (not sent to the agent) or a start (nothing was started); the line that says how a supervisor proposal was decided, with the reason an approved one failed; and the replies of `/attach`, and its line that a thread is shown here too, in the language of the channel they are posted in (a channel that is no scope uses the top-level `language`); the replies of `/status` (a thread's status, a channel's list of threads, and its refusals "This is no hataori thread." and "This channel has no hataori threads of its own."), in the language of the channel they are posted in; and the replies of `/agent` (the thread's agent, model and effort, with the wording for the agent's default, and the refusal outside a worker thread), in the language of the channel they are posted in; the agent, model and effort are shown as they are; and the replies of `/stop` (with a known thread state in the language; an unknown one as it is) and the reply of `/new` that a thread was started, in the language of the channel the command is used in; the line that pings the sender when a turn ends (done, failed, or waiting for an answer), in the language of that thread's scope; and the marker before the final answer of a turn a person typed at the agent's terminal, in the language of that thread's scope; and the notice that a file the agent handed over was not posted, in the language of that thread's scope; and the Approve and Refuse buttons of a confirmation, and the line shown where the chat service has no buttons, in the language of the scope the confirmation is shown in; and the heading of an interrupt confirmation and the line that says how it was decided, in the language of that thread's scope; and the heading of a supervisor proposal's confirmation, with what the proposal would do and its settings (the repository, the numbers, the setting values and the outside-text line are shown as they are), in the language of that thread's scope; and the line of a turn that failed or that a person stopped (the provider's detail under it is shown as it is), in the language of that thread's scope. Other shared messages do not follow it until #1734 and its sibling issues land: they keep their English text. |

A channel call that starts work has its own mention removed and uses the same authorization, logs, options and refusal rules as a trigger-word order. It runs the scope's worker agent without starting a supervisor conversation, even when the scope has no supervisor. The supervisor continues watching in the background when configured. Calls inside an existing non-worker chat thread still start or continue a supervisor conversation under either `calls` value; its `supervisor.conversations` gate still applies there.

A trigger whose message already has a chat thread uses that thread. When the
service identifies the configured client as its creator, including recovery of
a lost thread-open reply, it counts as opened by hataori. Otherwise it is left
unarchived by lifecycle changes, and messages written there before the trigger
message are not agent input; what is written from the trigger message on and
handled once the thread is linked is, also when hataori handles the trigger
late. A link made by `/attach` counts from the daemon's clock when it is made,
so keep the host's clock synchronized. Drivers that cannot determine the
creator report unknown ownership and receive the same conservative behavior. Cached trigger results
retain this decision across restarts; old cached results without creator
evidence default to unknown. This adds no configuration key.

### Worker turn status cards

Every worker turn posts one quiet status card immediately. It shows the latest plan as done, in-progress and pending checklist items (Claude Code TodoWrite hook inputs or Codex `turn/plan/updated`), then the current tool and step elapsed time, the step count, and the turn elapsed time. Without a plan, that section is omitted. Bash shows only the first two command words; Read/Edit/Write/MultiEdit show the workspace-relative path; other tools show their name.

Cards follow the source scope's detailed-activity policy in every authorized link. With `progress_log_mode: "off"` (including legacy `progress_logs: false`), the plan is omitted and the current step shows only the tool name, without command or path details. Step counts, elapsed time, Stop and configured-dashboard navigation remain available. In `final-only` and `streaming`, cards show available plan and step details while the turn runs.

When the dashboard has a configured URL, the card links to this thread's live terminal. It is an ordinary navigation link, with the dashboard's existing sign-in and thread permissions. The Stop button moves to the card and keeps the same authorization and turn binding. Edits coalesce at five-second intervals, skip unchanged renders, retain the newest state through temporary failures and rate limits, and do not block progress or the final answer. Cards are decoration and may be dropped when delivery is behind. There is no quiet-gap progress line or 90-second threshold. At turn end the card becomes one line: done, failed, stopped or waiting for an answer, with step count and elapsed time, and no button.

Discord progress prose has a `-# ` prefix on each line outside fenced code blocks and stays quiet. Code fences and their contents are unchanged. Final answers remain new replies with their existing sender ping behavior. No new configuration key is needed for cards.

### Detailed activity files

Ordinary Codex and Claude Code coding-worker turns publish available user-visible tool arguments, commands,
results/errors and lifecycle identifiers in an ordered UTF-8 `progress.txt`.
Publication defaults to `final-only`. Set `"progress_log_mode": "streaming"`
for incremental files, or `"progress_log_mode": "off"` for none. The global
policy is inherited by each scope; either `scopes[].progress_log_mode` or its
legacy boolean overrides that policy. Existing `progress_logs: true` selects
`final-only`; `false` selects `off`. Setting both keys at the same level is
rejected, even if equivalent. Unknown modes, wrong types and `null` are refused.

Configuration is read once at daemon start, without hot reload. The selected
policy applies to subsequently processed events, including an open turn on
restart: streaming resumes its authorized unpublished suffix and preserves
accepted chunk identities. Changing modes never withdraws already queued or
sent files, or removes text-protected events. Unlinking stops new publication;
existing outbox link/revocation rules still govern queued delivery. A blocked
question ends this publication window without a terminal activity attachment.
A subsequent turn starts its own sequence. Instance shutdown cancels the one
shared timer and subscriptions; durable outbox rows and turn positions recover
on restart. No user files are removed.

Confined supervisor, conversation and lookup threads publish no automatic
activity files or failure notices. Their existing quiet/needed/digest gates
take precedence in every mode, including explicit streaming. Supporting
detailed confined reports is deferred.
Normal replies, questions,
results, lamps and Stop keep their existing behavior.

In `final-only`, files are attached only at completed, failed or stopped
outcomes with available detail. In `streaming`, new detail is batched at most
once per 60 seconds per linked turn, with no empty batches or per-tool messages.
Each incremental filename identifies its turn, update sequence and event range.
Completion, failure and stop flush any new tail (without waiting 60 seconds),
then publish the clearly labeled final consolidated `progress.txt`. Incremental
files contain only new visible detail; the final copy covers the bounded full
turn. Lifecycle names alone do not produce a purported detailed log. Off
suppresses both incremental and final files, preserving ordinary chat.

Each entry is bounded to 16 KiB. Incremental file bytes total at most 256 KiB
per turn, separately from the existing full-turn 256 KiB final copy. Each batch
or final copy respects service byte/file limits and splits into at most eight
UTF-8 files and eight messages, with explicit truncation markers. Only one
incremental batch can remain outstanding per open turn; terminal processing
may add one tail batch and one consolidated copy. The accumulator retains only
bounded unpublished detail. Ticks consume it without reading the transcript;
restart recovery seeks from the accepted outbox checkpoint, or the current
turn start if none exists. Earlier turns are never reconstructed for streaming.

Attachments use immutable retained files and existing outbox delivery keys,
retry/refusal and link checks. A chunk checkpoint is accepted atomically with
its outbox rows, not with a successful network upload. Later activity files
wait for earlier files to settle; failed optional uploads allow ordinary replies
past them. Each activity upload attempt has a ten-second context deadline,
and the existing bounded decoration retry policy applies. Uploads do not run
in the coding machine. An impossibly small service limit or local failure
cannot fail the coding turn; the existing final-file failure notice remains.
Retained copies stay in daemon chat storage like other outgoing files; this
setting adds no event-store retention cleanup or disk quota.

Only the authorized, already linked conversations of the source thread receive
files. They are generated from that turn/session's text-authorized events;
reconstruction resumes at the retained turn-start event position rather than
rereading prior turns. Restart recovery restores that position through the
existing event-reader catch-up before reconstructing the attachment.
No provider transcript, credential file, environment or agent-supplied path is
opened for this feature. Hidden model messages and unknown provider envelope
fields are excluded. Known authentication tools, cross-session content readers and sensitive operations are
omitted; sensitive JSON members and recognizable credential strings are
redacted. These filters are conservative and may suppress legitimate details.
Arbitrary tool output can still contain sensitive content that a pattern
cannot recognize; use the opt-out for conversations where publishing visible
tool output is inappropriate. A disposable Discord delivery check remains an
operator acceptance step; fake/capture replay tests do not establish live
service acceptance.

### `scopes[].supervisor`

A supervisor is one more thread of the scope, started by the daemon (design, section 7.1). Its agent has no shell, file tools only in its scope's directory, and as its only other tools the control API of its own scope and read-only reads of its repositories on a forge, through `hataori mcp`. The section may be empty (`{}`).

| Key | Type | Default | Meaning |
|---|---|---|---|
| `agent` | string | the default agent (`agent`) | The configured adapter that runs it, independently of ordinary workers. The scope's `agent` does not apply. Claude Code and the verified Linux Codex launch support confinement; unsupported adapters fail before an agent process starts. Codex requires CLI 0.163.0, a verified model (`gpt-6-luna` or `gpt-6-astra`) and its supported effort, bubblewrap and existing file-based ChatGPT CLI authentication; other versions/models/platforms and unsupported efforts are refused. See [Astra model support](notes/codex-supervisor-1198/README.md) and [provider switching](notes/codex-supervisor-1088/README.md). |
| `model` | string | the scope's model | Its model, belonging to the selected supervisor adapter. Without the key the model order uses the scope's `model` only when its worker adapter matches the selected adapter, then the selected adapter section, then top-level only for the instance default, then the CLI default. Codex requires the verified model explicitly or in its adapter defaults. A change takes effect as *When a change takes effect* below says. |
| `effort` | string | `"high"` | Its effort. Without the key it is `high`, whatever effort the scope, the adapter section or the top-level key gives other threads. A change takes effect as *When a change takes effect* below says. |
| `fallback` | object | absent (disabled) | An explicitly configured alternative for its own thread: `{"agent":"<adapter>","model":"<model>","effort":"high"}`. `agent` is required, must be configured and must differ from the main supervisor adapter. Its model uses that adapter's model order when omitted; effort defaults to `high`. Startup refuses an adapter/model/effort that cannot establish confinement support. See *Usage-window fallback* below. |
| `instructions` | string | empty | The config's instructions: given at each start of its session, a resume included, at the end of the config's layer of its instructions (below, *Its instructions*). A change takes effect as *When a change takes effect* below says. |
| `quiet` | duration | `"30s"` | The quiet period: after the first turn end that wakes the supervisor, how long the waker waits, folding what comes until then into one message. |
| `wake_every` | duration | `"0"` | With a duration such as `"10m"`, a routine worker turn end wakes the supervisor at most once per this time: one that completed with nothing left running in the background, in a turn the supervisor started, or one the agent continued by itself after the supervisor's, with no person's message or answer since that turn and no question left open. Such turn ends open no quiet period; they go with the next wake that anything else starts (a turn end with a question, a failure or a limit stop, a person's message, a due reminder), or make one wake together once this time has passed since the first of them (a thread's later routine turn ends do not move it), or since the last wake if that came later. They are kept across a daemon restart and given once. `"0"` wakes for each turn end as for any. [Conversations with the supervisor](#conversations-with-the-supervisor) are not affected. |
| `output_max` | integer | `1024` | The most bytes of each thread's output in a wake message, keeping the end. |
| `threads_max` | integer | `20` | The most threads a wake message shows; the others are counted in one line. |
| `turns_per_hour` | integer | `12` | Its budget: the most turns its thread runs in a clock hour, with the turns wakes start in its conversations, before it is no longer woken, but for a thread it started for a person (below, *Its budget*). `0` turns the limit off. |
| `sends_per_hour` | integer | `20` | Its budget: the most sends and starts it makes in a clock hour, from its own thread and its conversations together, a reminder it sets counting as one and a cancel as none. Past it they are refused, and it is no longer woken. A proposal (`autonomy` `"propose"`) counts once, when it is made; what it runs once approved is not counted again. `0` turns the limit off. |
| `tokens_per_day` | integer | `2000000` | Its budget: the most tokens the turns of its own thread, its conversations and its look-ups use together in a day, a token read from the cache counting a tenth (below, *Its budget*). `0` turns the limit off. |
| `quiet_hours_share` | number | absent (off) | Optional fraction from `0` to `1` of `tokens_per_day` available to automatic wakes during `quiet_hours`. Requires `quiet_hours` and positive `tokens_per_day`. `0` holds all automatic wakes during that span. A person’s direct message is never held. |
| `window_pace` | boolean | `false` | Pace the scope against the usage window of the supervisor's agent account (below, *Its provider window pace*). With `false` nothing of it applies. |
| `window_margin` | number, 0–100 | `5` | With `window_pace`: how many percentage points a window's use may be ahead of the share of it that has passed before the supervisor's starts and sends are refused. |
| `window_stop` | number, 0–100 | `95` | With `window_pace`: the used percentage of a window above which the supervisor is no longer woken either. |
| `loop_cycles` | integer | `3` | Its loop guard: after this many rounds with the supervisor and no person's message in between, a thread no longer wakes it. A round is a send or an answer of the supervisor that starts a turn in the thread, that turn's end, and the wake that tells it of it. `0` turns the guard off. |
| `reminders_max` | integer | `10` | The most reminders of the scope that may be open (below, *Its reminders*). One more is refused. With `0` it sets none. |
| `conversations` | boolean | `true` | Whether conversations with the supervisor start in the scope (below, *Its conversations*). With `false` none starts; those that exist go on, and its own thread, its wakes and its reminders are as with `true`. |
| `conversations_at_once` | integer | `3` | The most conversations with the supervisor of the scope that run a turn at a time; at least `1`. A message over it waits (below, *Its conversations*). Its own thread and worker threads do not count and are not held back. |
| `repos` | array of strings | empty | The repositories it works on, each written as an order's `repo:` names it, such as `"https://github.com/<owner>/<name>"`; an address an order would refuse is refused at start. Its `start_thread` starts a thread only in one of them (below, *Its starts*). Without the key it starts no thread. On Discord, the posts and edits of the scope's confined threads ask for no link previews and show every address as code, except `https://<host>/<owner>/<name>` of one of these repositories that has a forge name and an address with no port, and its issues, pull requests, commits and check runs, by number or hash, with no query or fragment. |
| `autonomy` | string | `"propose"` | What it does on its own: `"watch"`, `"propose"` or `"act"` (below, "Its autonomy"). Any other value is refused at start. A config without the key gets `"propose"`: a scope whose supervisor should go on sending and starting on its own, as before the key existed, needs `"act"`. |
| `report` | string | `"every"` | Which of a wake's final answers its thread posts (below, *What a wake posts*). `"every"`: each one that is not `(quiet)`. `"needed"`: only one that names a person with `@<name>`; the others stay in the thread's events, which the dashboard and `hataori thread` show. `"digest"`: one that names a person at once, and the others together, as one message, once per `report_every`. A turn that a person started is posted whatever this says. |
| `report_every` | duration | `"1h"` | Under `"digest"`, how long after the first answer it holds a digest is posted, with every answer held until then. The held answers are kept in the store, so a restart neither loses nor repeats them. |
| `mention` | string | `"named"` | `"named"`: `@<name>` of a person of the scope mentions them (below, *Who it mentions*). `"never"`: no post of its thread mentions anyone, the pings of a failed turn or of a question included; `@<name>` stays text. |
| `quiet_hours` | object | absent | `{"from": "HH:MM", "to": "HH:MM", "zone": "<time zone name>"}`, `zone` optional (the daemon's time zone): a daily span during which no post of its thread mentions anyone, the pings included. A span across midnight, such as `22:00` to `07:00`, works; `from` equal to `to` is refused. When it ends, one message mentions each person who was named during it, with how many times. Posts go on as `report` says. |
| `trusted_authors` | array of strings | empty | Logins on a forge whose text its forge tools give it although their write access to the repository is unverified (below, *Its forge tools*). A login's case does not matter. An empty entry, or one with a space, a `/` or an `@`, is refused at start. |
| `files` | array of strings | empty | Files on the host that the supervisor reads, such as a design or a project's rules, each an absolute path. Before each launch of its session (start and resume) and before each wake, the daemon copies each into `docs/` of the scope's directory under its base name, readable and not writable (below, "Its docs"). Two entries with the same base name, also when told apart by case only, are refused at start, naming both. Without the key nothing is copied and no `docs/` is made. |

- **Its thread.** When the daemon starts, it opens the supervisor's thread in the scope's own channel, as the owner, with the title "Supervisor of this channel" and a first message that asks the agent to read its index note `notes/index.md` and the notes it names when it needs them, not all of `notes/`, its files and its docs, and to say in one line that it is ready, in the language its files or its instructions ask for. After a restart it finds that thread again and starts no second one. People write to it there like in any thread. A scope that is not enabled gets no supervisor thread.
- **Usage-window fallback.** With `fallback` configured, a `limit` failure of the main supervisor selects it for the next wake. The wake starts a new agent conversation in the same supervisor thread and directory, with the same `notes/`, instruction layers, scope tools, autonomy and budget. A running turn is never replaced. The main is selected again only after a newer usage report establishes that its exhausted windows have reopened; an unknown report or an elapsed reset estimate alone does not establish this. Availability requires a fresh normalized report for the fallback’s local login, with no exhausted window or open login outage. Reopening requires a newer report for the failed main session’s login covering its known exhausted windows; another worker on that login can supply it while the supervisor uses the fallback. Missing, stale or future evidence holds the wake. While the fallback holds the main's limit this way, the limit's one notice says so: it names the expected reset, if reported, but promises no wake at it, as its next wake waits for a usage report that shows the fallback available or the main reopened. Each accepted transition gets one keyed notice in the supervisor thread, retained across restart. The new conversation is not a wake's own: it is given the thread's earlier context and becomes the one the thread resumes, so it carries the thread's outside-text marks, and the outside sources of the messages held during the limit that the wake gives mark it before its agent reads them (*Outside text* below). This does not choose an alternative automatically, affect workers or move the separate conversations people have with the supervisor. Without `fallback`, existing limit handling is unchanged.
- **Its posts.** Its thread is a conversation: the reply is the answer. A person's message there gets its lamps, and no `Done.` ping when the turn completes. A turn that fails, or that ends waiting for an answer, still pings as in any thread: its sender once, and nobody for a turn a person stopped or a post through a webhook, under `mention` `"never"` or during `quiet_hours`. Worker threads ping as before.
- **What a wake posts.** A turn that a wake started, a reminder's included, posts its final answer only, not the text before it, and posts nothing when that final answer, trimmed, is exactly `(quiet)`; the rest of its text stays in the thread's events, which the dashboard and `hataori thread` show. A question it asks and a file it hands over are posted as in any thread, since they need a person. A turn that a person started is posted whole, `(quiet)` or not, unless each message it answers mentions an account and not hataori's own: then a final answer that is exactly `(quiet)` posts nothing, as for a wake, and the text before it waits for that answer. Which of the other final answers are posted, and when, is `report`'s.
- **Who it mentions.** `@<name>` in its posts, where `<name>` is the name of a person who may act in the scope (the owner, or one in its `people`), mentions that person by their ids on the chat service it is posted to. `@<name>` of a person not allowed in the scope, of a name no person has, or right after a letter or digit (as in `x@name`) stays text. Where names overlap, the longest that fits is taken: `@ann.smith` names `ann.smith`, not also `ann`. When the thread is shown in more than one conversation, the person is mentioned in one of them: where the post goes first. Nothing else the supervisor writes mentions anyone; the pings above (a failed turn, a question) are the chat front end's, as in any thread. Worker threads mention nobody this way. Under `mention` `"never"` and during `quiet_hours` nobody is mentioned (see the table).
- **Its keys are checked at start.** A value of `report`, `report_every`, `mention` or `quiet_hours` other than those above stops the daemon at start, with an error that names the key.
- **A new one.** A supervisor's thread that failed, as when its agent could not start, stays failed, also across restarts; the daemon logs it at each start. Close it (`hataori close NUMBER`), and the next start of the daemon opens a new one. The same holds for a supervisor's thread the owner closed for any other reason. Until then, `hataori reopen NUMBER` (or the Reopen button in the old thread) takes it back instead; once a newer supervisor thread is open, a reopen of an older one is refused with a message naming the open one. A message in an earlier supervisor's closed thread is answered with the closed line and a line that names and links the current one. To have no supervisor, remove the section instead.
- **Its directory.** Every supervisor thread of the scope works in the scope's directory (see "The instance root"), which outlives each of them: a new one finds what the ones before it wrote there. `notes/` there is for the supervisor's notes. The daemon logs the directory once, when it first records it for the scope. Removing the section, or every supervisor thread of the scope, leaves the directory as it is; a section added again later uses it again.
- **What it can write.** Its session has no tool of its agent's that writes a file: it reads with the built-in ones, and the daemon lists, reads, writes and edits the files of its directory for it, with hataori's tools `list_files`, `read_file`, `write_file` and `edit_file`. Nothing outside that directory, and no other channel's, is reached with them; a conversation with the supervisor works in the same directory. One call of `read_file` returns at most 64 KB of the file's text, besides a line about the file: a file that fits, read from its start, is returned whole with its version, which a write that replaces it needs, and only then. Otherwise (a larger file, up to 256 KB, or a read from another offset) it returns a part of at most 64 KB from the offset asked, the file's size, and the offset to call `read_file` with for the next part, cut between characters and without the version, so that the supervisor changes such a file with `edit_file` and does not write over what it did not read. Each part also names a fingerprint of the file's whole text, which is not its version: when a later part names another fingerprint than an earlier one, the file changed between the two reads, and the part says to read it again from offset 0.
  - A write makes a new file, or replaces the one whose version (a hash of its content, which a read gives) the session names; an edit replaces a passage that stands in the file exactly once. One that does not fit what is there now changes nothing and answers with the present content and version, so that two sessions that write one file at once lose nothing of each other's. A file is replaced whole or not at all: the new content is written beside it, with the same owner, group, permissions and, on Linux, access list, and renamed over it. So another name of the old file (a hard link) keeps the old content.
  - Refused, with nothing changed: anything in `docs/`, however its name is written; a path with a part that starts with a dot, an absolute one, one with `..`, with a character that does not show, or with more than 16 parts; a symbolic link, as the file or as a directory on the way; anything that is not a regular file; a file that the daemon may not write, so that one you make read-only stays as it is, or whose owner, group, permissions (one with a set-user-ID, set-group-ID or sticky bit) or access list it cannot keep; text that is not UTF-8; a file over 256 KB, one of the user's files (below) over 32 KB; what would bring the directory over 20 MB or 500 files in all, besides `docs/` and what is in a directory that the daemon may not read; any change once the thread is closed. There is no tool that deletes or renames a file: you do that on the host. A list is refused for a directory with more than 2,000 files.
  - The lock on the directory is the daemon's: an editor on the host takes none, and what you save there in the moment in which the daemon replaces the same file can be lost. A file you saved before is not: the session's next write of it does not fit, and gives it your content.
  - What a daemon that was killed left half written, it removes at its next start: its own file, whose name starts with `.hataori-`, and the directories it made for it, as far as they are empty. In a directory that you moved meanwhile it does not look: the log names the file then.
- **Its instructions.** Each start of its session, a resume included, appends to the agent's own instructions three layers, in this order: hataori's layer, built in and the same for every scope: its job as the channel's development manager, its tools and what it cannot do, how wakes, reminders, the budget, approvals and the loop guard work, and how it works (its notes and docs, checking before it calls a thing done, asking people only for what is theirs, `(quiet)`, tuning by conversation); the config's layer, which states the keys of this section the daemon acts on as the loaded config sets them (`autonomy`; `repos`, each by its forge name, or its address without the user and password of a URL; `turns_per_hour`, `sends_per_hour` and `tokens_per_day`; `reminders_max`; `report`, with `report_every` under `"digest"`; `mention`; `quiet_hours` when set), then `instructions`; then the user's files. An earlier layer wins over a later one, and nothing in any of them grants a tool, a repository or more autonomy: the daemon checks those on the supervisor's connection, whatever the instructions say.
  - The user's files are `AGENTS.md` (how to work here: orders, repositories, who deploys, what to check), `SOUL.md` (tone, and how to decide), `USER.md` (the people and their preferences: language, time zone, how much they want to hear) and `IDENTITY.md` (its name), at the top level of the scope's directory, each optional. They are given in that order, each under a heading with its name. Each is read as text: nothing in it is followed, so a line such as `@../other.md` is given as it is and the file it names is not read.
  - A file that is a symbolic link, not a regular file (such as a directory), or larger than 32 KB is not given, and the daemon logs one line naming it and why at that start; the start goes on with the others.
  - The supervisor may write these files: that is how a person in its thread tunes how it responds.
  - Each conversation input is preceded by context naming the files of `notes/` and the user's layer that changed since that session's baseline or last acknowledgement. Wakes name the same files. A new or replacement session silently baselines existing notes before comparing changes; they are available to read, not reported as newly changed. An upgraded session without note history starts tracking notes at its first complete scan; an already running conversation is still told of its current user files once when no record exists. Records are per session, survive a restart and a resume, and successful file reads and writes advance only the session bound to their token, including a call that finishes after its session was replaced. A file within the read limit is compared by its SHA-256; larger or unreadable regular files by their size and modification time. A notice names at most 32 files and 4,096 bytes of names; the rest wait for the next turn. Notes are scanned without following symbolic links. More than 2,000 regular note files, or a directory inspection failure, skips the entire comparison without advancing fingerprints or the baseline and adds a fixed "not compared" diagnostic; the input or wake still proceeds. A later successful scan automatically resumes comparison from the retained record, so edits during an overflow remain detectable. File calls remain available under the existing write limits, including non-growing edits; the agent cannot create more than 500 files through those tools. There is no delete tool: reducing an externally oversized tree is a host operation, not a prerequisite for delivering turns. Hashing uses a reusable streaming buffer, but conversation comparison still runs in the durable input transaction: other writes wait for the scan. At the supported maximum it can read 2,000 × 256 KiB of notes plus four 32 KiB user files; storage latency affects turn admission. `BenchmarkMemoryTransactionMaxTree` measures the full cached fixture, not cold-storage latency or a latency guarantee. Moving the scan out of the conversation transaction is deferred because it requires a separate snapshot/handoff contract at the shared delivery boundary. No change adds no context, and this context never enters the `input` event. An initial launch gets the user files through its instructions. Marked-file identification and release policy remain separate work under #881/#883; this file-change feature does not implement them.
  - After each turn of the supervisor's thread or of a conversation with it, one line in that thread names each of the user's files that the turn wrote, posted once, also across restarts; for a conversation's turn the supervisor's own thread gets such a line too, with the conversation's number. A file edited on the host is named by the next input or wake, and in no such line.
  - Claude Code's session loads none of them by itself: it loads no CLAUDE.md files, and does not look for these.
  - Claude Code's session is given each `@` of a message as `(at)`, a person's, a wake's and a reminder's alike, since an `@` can make Claude Code read what it names. Before the layers its instructions say so in two sentences, and ask for `@` itself in what it writes.
- **Its docs.** `docs/` in its directory is hataori's. The copies there are made at each launch and each wake, so the supervisor reads a listed file as it was then; a change between two wakes reaches it at the next one. A listed path that is missing, not a regular file (a link to one is followed), or larger than 1 MB is skipped with one log line, and the launch or the wake goes on; a copy made of it before stays as it was. The daemon writes over or removes only a file there that it wrote itself and that has not changed since: it keeps each copy's name, size, SHA-256 and inode in its database, keeps a second link of its own to each copy in `docs/`, named `.hataori-` and some letters, so that no other file gets its inode, and moves a copy aside to check it again before it writes over or removes it. A daemon that dies while it copies, or a file it could not put back after it moved it aside (logged), can leave one more `.hataori-` file in `docs/`, which stays there. Any other file there, a file of the same content that someone else put there included, and a copy someone changed, made writable, or whose second link was removed, is left as it is, with one log line, and the listed file of that name is not copied; a copy whose path is no longer listed is removed under the same rule. So copies an operator put in `docs/` by hand stay, and keep the daemon's copies of the same names out: remove them once to let the daemon's copies in. The session may not write into `docs/`, with or without `files`: the daemon refuses that (above, "What it can write"), and its permission hook would too. The scope's `AGENTS.md` there can point at these files.
- **How it is woken.** It never polls. When a thread of the scope, other than its own, ends a turn (completed, blocked on a question, or failed, a usage limit included), the daemon waits for the quiet period and then sends it one message: each such thread once, by number, with its title, how its turn ended, its background tasks and the end of its output since the last message that gave it (or one line saying there is none). A turn that completed while the thread still waits on a request it asked, such as a non-blocking question, says that it waits, with the request's text quoted and cut as its output is. The first message that names a thread, and the first one to a new session of the supervisor, give the end of its last output instead. Turn ends during the quiet period, and while its own turn runs, go into the next message; a message is never sent into its running turn. The daemon keeps its place in the event log, so a restart wakes it once for each turn end, not twice and not never. Turn ends from before the section was added wake nothing. A turn that completes with background tasks still running, such as a watch on CI, is not the end of the thread's work and wakes nothing: the thread's next turn end wakes it, and if the thread starts no turn within an hour, it is woken once for it, with a line saying that the background work has not come back. Such a turn end spends no turn of its budget and no round of its loop guard. A turn end that is blocked on a question or failed wakes it at once, background tasks or not. This is read from the event log, so a restart neither loses nor repeats such a wake.
- **Its agent's usage limit.** When a turn of one of its threads fails because its agent reached its usage limit, it is not woken until the limit's end: the latest reset of the agent's usage windows that are used up, as the agent last reported them, or, when it reported none, one hour after the failure. Its thread gets one line saying until when, once, also across restarts, and so does each other of its threads a person writes in during the stop, as a conversation (when the end had already passed before the daemon read the failure, as after a restart, the line says so and it is woken at once); the chat's own line of the failed turn is not posted there. Turn ends of other threads, reminders and decisions wait, and a person's message in one of its threads starts no turn, also one written after the failed turn ended and before the stop was stored: it is kept, with the lines of its attached files that the agent would have been given. So is a call that starts a conversation, or retries one whose start failed: the conversation's thread is made, or stays failed, but no agent is launched, and its next message or call after the end starts it. The first wake after the end gives all of it at once: the turn ends folded as usual, and each kept message with its thread, its author and when it was written. For the loop guard a kept message counts as of when it was written, as the same message would: one in the supervisor's own thread lets stopped workers whose effective home was the own thread at that position wake it again, and one in an open conversation does the same for the workers whose effective home was that conversation; it resets no worker of another home. Every held-message boundary remains durable after delivery, restarts and later held messages, so a later home change does not erase an earlier applicable reset. A message kept from an open conversation whose agent was started goes into that conversation's own wake instead, so it is answered where it was written; a call that started a conversation during the stop goes in the first wake, as above. A wake that cannot be sent then, because its session is busy, keeps the messages for the next one. If a plugin stops the wake, the messages stay kept without automatic delivery, and each affected thread gets one notice naming their authors and times so the person can write them again. A turn of its that completes before the end ends it at once. A turn end of a worker that reached its limit is not affected.
- **Pacing quiet-hours wakes.** With `quiet_hours_share: 0.25`, reaching 25% of the existing daily token budget during quiet hours holds automatic wakes until the span ends. This uses all tokens counted today, not a separate count of nighttime usage. The daily count keeps the daemon’s time zone; the span uses `quiet_hours.zone`. A hold already reached lasts through midnight and daemon restarts. Pending turn ends and reminders are retained and folded by the existing waker when quiet hours end, subject to any other budget or wake gate still in force. Outside quiet hours the ordinary daily cap applies. The share also holds completion wakes for a person’s delegated question and failed starts, like the daily token cap; it never blocks a person’s direct message or changes send/start permissions. Omitting the key preserves existing behavior. A turn already running can finish and exceed the threshold.
- **Its budget.** Hours and days are those of the daemon's clock, in its time zone. The budget is the scope's, one for all its confined threads: its own thread, its conversations and its look-ups. Their tokens count together in `tokens_per_day`, and their sends, starts and reminders together in `sends_per_hour`, whichever of them makes one: once the scope's limit is reached, the next send, start or reminder from any of them is refused, while a reminder's cancel counts as no send and is still made. `turns_per_hour` counts every turn of its own thread, whoever started it, a person's message included, and the turns that a wake starts in a conversation; a turn that a person's message starts in a conversation is not counted, so that talking with it never leaves its own thread unwoken. A person's message, in its own thread or in a conversation, is never held back by the budget: a used-up budget holds wakes, not people. When a limit is reached, the turn ends wait until the hour or the day is over, then wake it once. One kind does not wait for the hour: the first turn end of a thread it started with `start_thread` during a turn that a person's message started, under `propose` also when the proposal is approved later. That person is waiting for the answer, so it wakes the supervisor after the quiet period although `turns_per_hour` or `sends_per_hour` is used up, in a message of its own without what is held, and counts as a turn. The thread's later turn ends wait as any. `tokens_per_day` holds it too. Tokens are a turn's input, output and cache writes, and a tenth of its cache reads, whatever the agent: a cache read is the cheapest part of a turn, and nearly all of a long one. So the count is less than the thread's tokens today, as the dashboard shows them, which have the cache reads in full. The thread gets one line saying what is used up and until when, once, also across restarts. The counts are read from the event log, so a restart keeps them. Each wake ends with one line, after the open reminders, of what is used of each limit that is on: turns and sends this hour, tokens today. From 75% of the day's tokens on it also says so, when the day ends, and how many open reminders are due before then. After it comes one line for each agent that a thread of the channel used in the last 24 hours and that reported its limits: each usage window's name, how much of it is used in percent, and when it resets, with the report's age when it is older than the agent's interval. It is the account's usage, whoever used it; the supervisor is told to start fewer threads when a window will be used up before it resets, and nothing enforces that unless `window_pace` is on. A person's message has no such lines.
- **Its provider window pace.** With `window_pace`, the daemon reads the usage windows that the supervisor's agent reported for the account its thread's newest session runs on, the same reports as in the wake's usage line, and checks each window that the report gives a length and a reset for. A window is ahead of its pace when the percentage of it that is used is more than the percentage of its length that has passed since it started (its reset minus its length) plus `window_margin`. While one is, the supervisor's `start_thread`, `send_to_thread` and new deferred sends are refused, with the window, its use, the share that has passed, and until when: the time its pace catches up, when it resets, or when the report is too old to go by, whichever is first, after which the call is checked again. Its wakes go on, and its turns run. Above `window_stop` it is not woken either, as by `tokens_per_day`: the turn ends wait until the window resets or its report is too old to go by, and its thread gets one line saying so, once for each window and reset, also when the agent reports again or the daemon restarts. A report older than the agent's interval, one from another account, or none at all holds nothing, and the daemon logs why. The other limits of its budget still apply, a person's message in its thread is never held by it, and what it already sent, queued or was told stays as it is. Workers' own turns are not stopped.
- **Its reminders.** Its tool `set_reminder` asks for a wake at a time, from 5 minutes to 7 days ahead, with a note of at most 1 KB (1024 bytes), and returns the reminder's number; `cancel_reminder` takes an open one back. Anything else is refused with the reason. At its time a reminder goes into the wake being folded, or wakes the supervisor by itself, once, with its note and how late it is: at once when the supervisor is free, after its turn when it runs one, at the hour's or the day's end when its budget is used up, and after the start when the daemon was down. Setting one counts as one send in `sends_per_hour`, cancelling it as none; its wake is a turn like any other. Each wake ends with the scope's open reminders: number, time and note. They belong to the scope: a restart keeps them, and a new supervisor thread gets the open ones. A wake that a plugin stops is lost with its reminders, as with the turn ends it named, and so is the reminder of a wake whose agent could not start or whose turn failed. A scope that names no supervisor for a while keeps its reminders, and the overdue ones wake the next. A reminder does not repeat, and with none set and nothing happening the supervisor is not woken. It may set them in every `autonomy`.
- **Its loop guard.** When the supervisor and a worker keep answering each other, the worker stops waking its home at `loop_cycles`, and the supervisor's own thread gets one line naming it. A person's input or answer in a conversation resets only workers whose effective home was that conversation when the person acted; one in the own thread resets only workers whose effective home was the own thread. Accepted home changes and closure/failure fallback are resolved at the person's event position, so replay after a restart does not apply an old message to a new home. Automatic wakes and startup inputs reset nothing. A person's input or answer directly in a worker, or a turn typed at its terminal, resets that worker regardless of home. Own-thread terminal turns/prompts and decisions of its proposals or interrupt requests retain their existing scope-wide reset behavior; terminal prompts and decisions in conversations do not reset the guard. Other homes' person messages leave stopped workers stopped.
- **Its starts.** A start of its tools names a repository of `repos` by the address listed there, or by the entry's forge name: `<owner>/<name>`, the path of an address with a host (`https`, `http`, `ssh`, `git`, or `[user@]host:path` with a path that does not start with `/`) when that path has two parts, without a trailing `.git`; its case does not matter. A forge name is replaced by the entry's address, which is what is cloned. Any other repository is refused as not allowed, with a message that names the scope, nothing is cloned, and the daemon logs one `control call refused` line without the repository. An entry with no forge name, such as a `file://` address, can be started but not read on a forge. Two entries with the same forge name are refused when the daemon starts, since the forge tools name a repository by it. A scope with no `repos` gets no start from its supervisor, and the daemon logs one line at start saying so. This is checked by the daemon on the supervisor's own connection, whatever its tools send; a start by the owner or by a person of the scope is not limited by it. Under `autonomy` `"propose"` it is checked when the start is proposed, and again, against `repos` as they are then, when a person's approval makes it: a repository the scope no longer lists is not cloned, and the outcome says it was not allowed. `list_threads` and `read_thread` show each thread's repository, without the user and password of a URL, its model and its effort.
- **Its workers' agent.** `start_thread` takes an optional `agent`, the name of an adapter under `adapters`, such as `"claude-code"`: the thread it starts runs that agent instead of the scope's (`scopes[].agent`, then `agent`), with the model and effort that agent's order gives when the call names none. Without `agent` the thread runs the scope's agent, as a thread started by an order without `agent:`. A name that `adapters` does not configure is refused before any thread, chat thread, workspace or clone is made, and the refusal names the agents it may use. Without worker placement, so is one that local's `machines[].agents` does not permit, also under `"propose"`, before any proposal is made; a proposal whose agent is no longer permitted when a person approves it fails as `unknown_agent`. The config's layer of its instructions lists those agents and says which is the default, so that it can start the next worker on another agent when the default's usage window is used up or ahead of its pace; nothing chooses for it. Under `"propose"` the proposal shows the agent, and the approved start runs on it. A model the chosen agent cannot run is not refused here (#1256): name one it runs, or none.
- **Its research threads.** With `research`, `start_thread` starts a thread that is there to read, such as to look something up in a repository: every launch of it leaves the repository's project and local settings out, as "Start without this repository's settings" does, so their hooks and commands never run and no dialog that names only them blocks it. Only the supervisor may start a thread so, and only one of its own; under `"propose"` the proposal says it. The thread is otherwise a worker like any other: that it only reads is what its order says. A thread that exists is never changed by it. An agent that cannot leave those settings out, as Codex, is not started for such a thread: the thread fails, and the supervisor is told.
- **A thread of its that fails to start.** It is woken for it at once, with why and, while a person waits for the thread's first answer, with who asked, and tells that person in its thread what failed and what it does instead. The hourly limits of its budget do not hold that wake; `tokens_per_day` does, and one that no person asked for goes past `turns_per_hour` only up to twice that number. It is told once, also across restarts.
- **Its forge tools.** `list_issues`, `read_issue`, `list_pulls`, `read_pull` and `read_checks` read, read only, the issues (open, closed or all), one issue with its comments, the pull requests, one pull request with its reviews, comments, changed files, merge state, merge commit and the checks of its head, and the checks and commit statuses of a branch, a tag or a commit, of a repository of `repos`, named by its forge name or by its address as listed. The entry must have a forge name, and a forge of `forges` must serve its address (for `github`, an address on `github.com`); any other repository is refused as not allowed, with a message that names the scope, nothing is read, and the daemon logs one `control call refused` line without the repository. When no forge serves some of `repos`, as before `forges` is set, the config's layer of its instructions names them and tells it not to call these tools or `deployed` for them, to say what a thread claims and that it did not check it, and to start a `research` thread when a person needs the check. Its next launch after a forge serves them no longer says so. The daemon makes the request with the forge's token: the token is in no session's environment or MCP config, and in no event or log line. Text that someone without verified write access to the repository wrote (an issue's or a pull request's title and body, a pull request's branch, a comment, a review) is left out of the answer, which names the author and says that the text was withheld, unless `trusted_authors` lists the login; in such a pull request the paths of its changed files and of the comments on them, and the names of its head's checks, are left out too, since its author wrote the files and the workflows that run on them. `read_checks` gives the names of the checks of a branch or a tag, which someone with write access put there, and withholds them, with their addresses, for a commit (4 to 40 hexadecimal digits) and for a pull request's ref (any ref with a part `pull`), since a stranger's pull request may have made that commit; a person with write access is the forge's to verify (for `github`, a matching login, a `write`, `maintain` or `admin` role, a consistent legacy permission and an explicit `push` capability are required). Missing or failed verification leaves write access unverified. Organization membership and collaborator association do not prove write access; unknown or custom roles remain unverified and need `trusted_authors` to show their text. No CI log is read. An answer longer than 16 KB is shortened: an issue or a pull request keeps its identifying lines and its newest comments, leaves out the oldest, and says in one line how many; any other answer is cut to its beginning, with a last line that says so. A forge's content-read refusal or rate limit is a tool error with the forge's reason. A failed auxiliary author-permission lookup instead leaves that author unverified without failing the content read. The tools write nothing: hataori has no code that writes to a forge.
- **Is it in the running instance.** Its `deployed` tool takes a pull request's number, or a commit (7 to 40 hexadecimal digits), of a repository of `repos`, refused as the forge tools refuse one. It answers with the commit the running daemon was built from, as `hataori version` shows it, `modified` when that build had changes not in its commit, and, for the commit or the pull request's merge commit, `in: true` when it is that commit or an ancestor of it and `in: false` when not, as the forge compares the two. An unmerged pull request is answered `merged: false`, and nothing is compared. When the build info records no commit, as for a binary built outside a git checkout or with `-buildvcs=false`, or the forge cannot tell (it does not know one of the commits, as for a build of a commit never pushed), the answer says so and why and has no `in`. It needs a forge that serves the repository, as the forge tools do, and reads, for GitHub, the pull request and one comparison (`/compare/`).
- **Its autonomy.** `autonomy` says how much it does without a person. The daemon reads it when it binds the supervisor's token, at each start of its session and when the daemon starts, so a change takes effect at the daemon's next start, also for a session that keeps running. In every mode it reads the scope's threads, and a request to interrupt a thread is put to a person, who approves or refuses it in the supervisor's thread; under `"watch"` it may not even ask.
  - `"watch"`: it reads only. Its tools to send, to start and to ask to interrupt answer `not allowed`, naming the mode, and reach no thread.
  - `"propose"`: a send or a start of its own runs only once a person approved it. Its tool answers at once with the proposal's number, and the supervisor's thread shows the proposal (the thread, or the repository; the text; the model and the effort) with Approve and Refuse. A person of the scope other than the supervisor's own person decides it there. Approved, the daemon makes the call as the supervisor, marked as its input, once, also when the button is pressed again or after a restart: a send is not given to a thread that is running a turn by then, nor, unless it was proposed as the answer to that question, to one waiting on a question. One line in the thread says what came of it. A send to a thread waiting on a question is proposed as its answer.
  - `"act"`: its sends and starts run at once, as before the key existed.
  - What came of each proposal and each interrupt request (run, refused and by whom, or not run, and why) wakes the supervisor as a turn end does, in its next wake. A person's decision in its own thread counts as a person's message there for the loop guard; one made in a conversation does not.
- **What an approval shows.** Proposals and interrupt requests show the stored text whole and verbatim: Markdown links, spoilers, headings, fences and mentions remain text. The target, model and effort are outside the payload, also shown literally. Long requests use as many posts as needed, with Approve and Refuse only on the last. The original stored bytes are used when approved; the usual checks of the person and target still run at the press, also after a restart.
  - The call is refused before storing a request or posting its event if the text exceeds 32 KiB, is not UTF-8, or contains a control or format character other than a line feed or tab, a Unicode default-ignorable character, a blank letter, a Unicode line/paragraph separator, a private-use character or a noncharacter. The error names the character and its one-based UTF-8 byte position. U+200D and U+FE0F are allowed only within a Unicode-listed emoji sequence (Unicode 18.0, pinned with checksums); an extra selector or joiner is refused. Tag characters are refused even in flag emoji. There is no new configuration key.
- **Its tools need a person.** Its tools act as the id `supervisor:<scope key>`. List that id under a person of its own and that person in the scope's `people`; until then it may read the scope's threads but not start or send, and the daemon logs one line at start saying so. Removing the entry turns it off again.
- **Its token.** Each of its sessions gets a token of its own for the control socket, kept in the session's state directory and in the agent's MCP config there, outside its working directory. The daemon binds it again after a restart, so a supervisor that keeps running keeps its tools. Closing the thread revokes it, also for a connection that is open; a reopened thread's next launch binds it again.
- **Its conversations.** Beside its own thread, the supervisor can have conversations: threads of the kind `conversation`, each shown in the chat thread it was called in, as many as people call. A person who may start a thread in the scope starts one; a call of anyone else, such as a guest, or a bot or a webhook nobody is listed for, makes no thread, no chat thread and no directory, and the daemon logs one `control call refused` line. One call starts one conversation, also across a restart.
  - At most `conversations_at_once` of them run a turn at a time, beside its own thread and its wakes. A person's message to another one, or a call that would start one, waits then, and one line in its chat thread says so and names the threads that run, with a link to each that is shown in the same channel: once per wait, however many messages come. A wake that waits gets no line, and goes behind what people wrote. What waits is kept across a restart and given once: in order within a conversation, and to the conversation that waits longest first. A message that comes while its conversation runs a turn waits for the end of that turn, so it does not reach the agent during the turn. A conversation gives its place up when its turn ends, fails or is stopped, when its agent exits, when it waits for an answer, and when it is closed. The turn of a question that is answered or withdrawn goes on at once, as does a turn that the agent begins by itself or that a person types at its terminal, also when that makes more than `conversations_at_once` run; of these only an answered question's turn puts what waits in that conversation behind others'. Closing a conversation drops what waits in it, with one log line; one that is closed before its first place was never started, and is not reopened. What waits in a conversation that failed is not given, and is dropped once that is closed. What waits in a scope whose `supervisor` section, or that itself, was taken out of the config is kept, and given once it is back.
  - A conversation's session is launched as that of its own thread, at its start and at each resume: in the scope's directory, confined, with the same tools, instructions, `docs/`, model and effort, and a token of its own. A change reaches it as *When a change takes effect* says.
  - What it proposes, and what it asks to interrupt, is stored and shown in the conversation it was asked in, with the buttons, and decided there; nothing of it is shown in another, or in its own thread. Two of its threads may ask to interrupt the same turn: each asks in its own chat thread, and the turn is interrupted once, for the one approved first.
  - Its tools give no supervisor's thread input: a `send_to_thread`, a proposal of one, the answer to a question or a request to interrupt for its own thread or a conversation of it, the one it is made in included, is refused as not allowed, under every `autonomy`, with one `control call refused` log line. People write to each as to any thread.

  - **Outside text.** A conversation given outside text keeps a permanent mark, including its sources. The daemon records the mark with the input, before delivery. Each wake of the own thread has its own mark, independent of the conversation it sets aside, except the wake a usage-window fallback starts its new conversation with: that conversation becomes the thread's, so the wake marks the thread's conversation. A marked conversation's starts, sends and answers to workers require a person's approval under `"act"` too. Its writes to the user's instruction files are refused; with `"act"` configured, all its writes are refused. Its proposals and interrupt requests identify the sources, and its posts may mention only the person it last answered. Marked conversations together may use at most half of `sends_per_hour`; when that limit is disabled (`0`), their allowance uses half of the default (20). No session tool can remove or assign a mark.
  - A worker's home is the confined thread that last gave it accepted input: its start, a send or an approved proposal of either (also the reason sent by an approved interrupt). A deferred instruction changes the home only when dispatched and accepted, not when queued. A person's message in the worker thread leaves its home unchanged. Its turn end and failure to start wake that home, with its output. A conversation resumes its existing agent conversation, including from sleep, and posts its wake's final answer in its own chat thread under the same `(quiet)`, `report` and mention rules as an own-thread wake. If the home is closed, failed or gone, or the worker has no home, the own thread receives the wake. Old turn ends, recorded before homes were tracked, still wake the own thread. Each home has its own durable wake position and pending digest; a busy or question-blocked home, or one waiting for a conversation place, holds back no other's wakes. A conversation reader begins no earlier than its creation; after closure it drains earlier pending work and stops, while later worker events go to the own thread until the home reopens. Existing stored own-thread positions and pending wakes are retained across the upgrade.
  - Outcomes of proposals and interrupt requests made in a conversation still do not wake it here; reminder routing is a separate step. Reminders remain the scope's, whichever of its threads sets one: a reminder wakes its own thread, with its note, and each of its threads lists and cancels them all.
  - The chat front end starts none yet; a message of a bot or a webhook is not to be a call there, also when its id is listed.
- Its session is kept from what it could write in its own directory for its next start: it loads no settings file, neither the project's and the local ones nor the user's own (Claude Code's `--restricted` ignores all three; seen on 2.1.328), only hataori's own settings and managed settings; it shows hataori's status line alone, not the user's; it loads no CLAUDE.md files, keeps no automatic memory and gets no claude.ai connectors; and git finds no repository there (`GIT_DIR=/dev/null`).
- So nothing in the user's own settings reaches its session: not their `env`, hooks, plugins, model or status line. A variable the CLI needs to run, such as a proxy, comes from the daemon's environment through `pass_env` (see the Claude Code section below), which a supervisor's session gets like any other.
- **Its own thread's wakes.** Each wake there, a digest of turn ends or a due reminder, is answered in a new conversation of its session, started for that wake with the same instructions, directory, `docs/` and tools, and given the wake's text alone: it does not read the thread's conversation again, so a wake costs about the same late in the day as early. What it must remember it keeps in `notes/`. hataori's layer tells a wake to start from the wake's text and one index note, `notes/index.md`, which the supervisor keeps up to date and at most 8 KB (the plan, the orders in flight, the open holds, and what each other note holds), and to open another note, or a file of `docs/`, by its name only when the wake needs it, not to list or read every note; a turn that finds no `notes/index.md` builds it once, from `list_files` and the notes it needs, and writes it before it ends: what a wake reads, not the conversation, is what makes it cost more as the notes grow. It posts in the supervisor's thread as before, and its session sleeps when its turn ends. A supervisor that is idle when a wake is due is put to sleep first, unless a person's terminal is attached to it or was within the idle period, or a background task of its last turn runs; the wake is then made later. A supervisor left idle with a question of its own open, one its agent asked without waiting for the answer, cannot be put to sleep until a new turn starts: when nothing else keeps it awake, that wake goes into the conversation the question is in, the thread's own (as a person's message would) or a wake's, and is not taken as the answer. A wake whose agent cannot start is not read, and one line in the supervisor's thread says so; the thread goes on. A person's message in the thread resumes the thread's own conversation, and begins with one line per wake answered since that conversation's last turn (when, which threads, and how its answer began), which the agent gets and the thread's events do not show. A message sent while a wake's turn runs waits until that turn has ended, and is answered in the thread's own conversation; a `Send` from another client is answered `busy` then. Its turns and tokens count in the budget as before.
- **When a change takes effect.** The daemon reads the config when it starts. Every launch of the supervisor's session, a start, a resume and a wake's conversation alike, takes its model, its effort, its instructions (hataori's layer and the config's) and its MCP server from that config, not from what the session was first launched with. When the daemon starts, it compares what the live session was launched with to what a launch would give now. If they differ, it logs one line that names what changed and puts the session to sleep at its first idle moment, as the idle period would: no turn runs, no question or approval of its agent waits for an answer, no background task of its last turn runs, and no terminal is attached or was within the idle period. A running turn is not interrupted. The next message in its thread then resumes the same conversation with the new launch, and the next wake's conversation starts with it. Without a difference the session goes on as it is. A change of any key that the config's layer states, such as `autonomy` or `repos`, counts, and so does a new hataori whose own layer, or whose command of the MCP server, differs; so does a session launched by a hataori that did not record this yet, once. Its files (*Its files*) are not compared: a change to one is named in the next wake instead.
- Its session sleeps and resumes like any other; every start and resume is confined. When a scope no longer names a supervisor, its thread stays, and a message to it fails the resume instead of starting it unconfined.

### `people[]`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `name` | string | required | The person's name, as `owner` and `scopes[].people` write it. Any word without a colon. Each name may be listed once. |
| `ids` | array of strings | empty | The ids by which chat services know the person, each `<client>:<id>`: the driver's name, a colon and the service's own id of the author. For Discord, `discord:<user id>`, or `discord:<webhook id>` for posts made through a webhook. One id may be listed once, under one person. Empty strings are ignored. |
| `automation` | boolean | `false` | Operator assertion that every identity of this person is used only by automation (for example webhook-only accounts). Excludes the person from the subscription startup warning only; never grants access or marks a caller as a verified webhook. Leave false for mixed human/automation identities or unknown provenance. |
| `language` | string | empty (inherit) | Catalog language for this person's private messages: `"en"` or `"ja"`. Empty or omitted inherits the top-level `language`. |

For example, top-level `"language": "ja"` with
`{"name": "ada", "ids": ["discord:1234"], "language": "en"}` selects English
for Ada's private messages and Japanese for shared messages and people without
an override. Preferences stay separate across people, chat services and
instances. No chat-service locale is consulted. Surrounding whitespace is
ignored; unsupported values, wrong types and null fail loading with the exact
`language` or `people[index].language` key, without echoing its value.

Today the owner's language (the owner's `people[].language`, else the
top-level `language`) selects the text of the notice that a launch was refused
because the installed agent CLI is not the verified one, and of the
failure-report offer and its tracker notices. A person who asks for a dashboard
sign-in link or for dashboard setup gets the private replies that say no link
was made, and the setup guidance, in their own language (their
`people[].language`, else the top-level `language`). The messages that
follow a scope's language are listed under `scopes[].language`. Other messages
keep their English text until their producer is converted (#1643). Agent
replies and the dashboard's own language selection are independent. The old
configuration form also accepts the instance default.
Language preferences grant no access, alter no identity or subscription policy,
and do not change login secrecy, private delivery or dashboard authorization.
Selection reads configuration only and logs no catalog text, parameter values,
tokens or private message contents.

Maintain English and Japanese together in each message family under
`internal/chat/textcatalog/data/`; keep IDs and declared parameters aligned and
run that package's validation tests. See the
[catalog schema and maintenance guide](../internal/chat/textcatalog/README.md).

### People

Who may act is written by person. A person has a name and ids, one per account on each chat service; a webhook or another automated poster is a person too, with the webhook's id.

- The owner may act in every scope, using any of their configured ids. With a personal subscription login (including a Team or Enterprise seat), only the owner, webhook posts whose ids belong to a listed person, and configured `supervisor:<scope key>` and `plugin:<id>` callers may act. A human listed in `people` cannot share that subscription. Existing scope and operation grants still apply to automations. With an API key or third-party provider, listed people may act as before.
- Login kind is checked for the actual machine, agent and configuration directory. Missing, unreadable or unknown status counts as a subscription. Automatic placement only considers destinations with positive API-key or third-party evidence for a non-owner human; an older worker that cannot report that evidence fails closed.
- Queued input is checked again before delivery; a failed login probe also refuses delivery, while preserving the accepted payload in the rejected-input archive. Legacy input with no recoverable caller is retained for operator recovery; older webhook inputs without stored webhook provenance are checked as human input.
- Each refused action logs `control call refused`, `reason="subscription login: only the owner may act"`, the person, scope and agent. The person gets one explanation in the scope's channel at most once per person and scope per daemon start. At startup, affected scopes and people are logged, and the owner receives one combined direct message when the restricted set changes. The last set is retained across restarts, together with the durable outbox. A return to an earlier set notifies again; a clear set sends no message. Set `people[].automation` explicitly for webhook-only people: IDs alone do not establish that they are webhooks, and unknown chat identities remain in the warning. This annotation never changes subscription authorization.
- This rule follows [Anthropic Consumer Terms](https://www.anthropic.com/legal/consumer-terms), [Claude Code legal and compliance](https://code.claude.com/docs/en/legal-and-compliance), and [OpenAI Terms of Use](https://openai.com/policies/row-terms-of-use/).
- An author whose id no person lists is a **guest**. A guest's messages never reach the agent: a guest starts no thread, sends no input, answers nothing and stops nothing, and gets no reply. Each refusal writes one log line, `control call refused` with `reason="a guest"`, the client and the id; a person acting outside their scopes gets `reason="the person may not act in the scope"` and their name.
- hataori decides this in one place, its core, for every chat service; a second service needs no list of its own, only its ids under the people.
- Ids are linked to people only here, by whoever edits this file. Nothing said in chat changes who a person is.

**The old form.** A config without `people` is read as before: `owner` is the owner's id, and each scope's `posters` are ids on that scope's client. It is converted when the daemon starts, so it allows the same authors: the owner becomes a person named `owner` with the owner's id on every configured driver, and each poster becomes a person named `<client>/<id>`, allowed in the scopes that list it. The daemon logs one line saying the config uses the old form. To move, add `people`, name the owner by person, and replace each scope's `posters` by `people`:

```json
"owner": "1234",
"scopes": [{"key": "<channel id>", "client": "discord", "enabled": true, "posters": ["5678"]}]
```

becomes

```json
"owner": "ada",
"people": [
  {"name": "ada",      "ids": ["discord:1234"]},
  {"name": "dispatch", "ids": ["discord:5678"]}
],
"scopes": [{"key": "<channel id>", "client": "discord", "enabled": true, "people": ["dispatch"]}]
```

### `drivers.discord`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `bot_id` | string | required | The bot's user id. At start hataori checks that the token belongs to this bot and refuses to run as any other: with another bot's token nothing is read, posted or opened with it, what waits to be posted stays waiting, and the daemon exits with one line that names both bots. |
| `token_file` | string | required | The name of a file in `<root>/config/` that holds the bot token. A plain file name: an absolute path or a path out of `config/` is refused. Spaces and line breaks around the token are ignored; an empty file is refused. |
| `command_prefix` | string | empty | Put before the name of every command the bot registers: with `"stg-"`, the commands are `/stg-new`, `/stg-stop`, `/stg-status`, `/stg-attach` and `/stg-dashboard`. Up to 31 of `a-z`, `0-9`, `-` and `_`; each name with it must still fit Discord's 32 characters. Empty registers `/new` and the others. Changing it replaces the bot's commands at the next start. |

Unknown keys are refused. The token is read from this file only, never from the environment. Keep the file readable by its owner only (`chmod 600`); hataori checks the mode of `hataori.json` but not of the token file.

**When Discord cannot be reached.** The daemon goes on without it, and tries again until it is connected: after 1 second, then twice as long after each failure up to 1 minute. The daemon's own line about it is logged at most once a minute; the Discord library's lines about a gateway that cannot be reached come on top. That holds for every failure but another bot's token, at the start (the check of the token's bot, the registration of the commands) and later, also for one that does not pass by itself, such as a token Discord does not take. While the daemon is not connected, `hataori threads` and the dashboard say so.

**Several instances in one server.** Each instance runs its own bot, and Discord shows every bot's commands in every channel, with the bot's name in small print only, so `/stop` of one instance is easily picked in a channel another one serves. Give each instance but one a `command_prefix`, such as `"stg-"` for a staging instance, so that their commands have different names. A command that does reach an instance outside its scopes (see "Commands") is answered with one line saying so.

To run one channel on Codex, add `agent` and the `codex` section, and name the agent in that scope:

```json
"agent": "claude-code",
"scopes": [{"key": "<channel id>", "client": "discord", "enabled": true, "agent": "codex"}],
"adapters": {"claude-code": {}, "codex": {"effort": "high"}}
```

### `forges.github`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `token_file` | string | required | Name of a file under `config/` containing the token. Absolute names and names outside that directory are refused. |

Example: `"forges": {"github": {"token_file": "github-token"}}`.

Unknown keys are refused. A token file that cannot be read or is refused stops the daemon's start with an error that names the file. The token is read once at start from this file only, never from the environment. Like `hataori.json`, the file must be regular and is refused when group or others may read it; use `chmod 600`. The supervisor's forge reads use this token. Agent sessions run as the same OS user and can read this file, so a token with read access only to the scope's repositories limits the harm.

The adapter reads issue lists and individual issues with comments; pull request lists and individual pull requests with reviews, conversation and review comments, changed files, merge state and head checks; and check runs and commit statuses for a ref; and, for the supervisor's `deployed` tool, a pull request's merge state alone and the comparison of two commits. It sends GET requests only to `https://api.github.com`, follows no redirects, takes at most 100 issues or pull requests per list, at most 300 comments, reviews, review comments, files or check runs per read, and at most 100 commit statuses. When the conversation, the review comments or the reviews of an issue or pull request are more than a read takes, the read keeps the newest of them: it reads the first page, then, in its remaining two requests, the last two pages that GitHub names. It reads no CI log. When the environment names an HTTPS proxy (`HTTPS_PROXY`), requests go through it, tunnelled with CONNECT; TLS still ends at `api.github.com` and is verified, and nothing else is sent to the proxy.

Use a fine-grained personal access token with **Only select repositories** set to the scope's repositories (public repository content can be read without repository access, but this does not establish author write access). Grant these repository permissions **Read-only**: Metadata (present on every fine-grained token), Issues, Pull requests and Commit statuses, and Contents for the comparison of two commits (`GET /repos/{owner}/{repo}/compare/{basehead}`), which the `deployed` tool reads: the same page lists it under Contents, read (read again on 2026-11-23 for it), and this too has not been checked with a real token. GitHub's documentation, [Permissions required for fine-grained personal access tokens](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens), read on 2026-11-23, names no fine-grained permission for listing check runs (`GET /repos/{owner}/{repo}/commits/{ref}/check-runs`), so check runs on a private repository may not be readable with such a token. These permissions come from that documentation and have not been checked with a real fine-grained token.

Author write-access verification also reads `GET /repos/{owner}/{repo}/collaborators/{user}/permission`. The token's account must have push access to the repository for GitHub to allow this lookup; read-only token permissions alone do not establish that account access. When the account lacks push access, authors remain unverified and only authors listed in `trusted_authors` have their text shown. A 404 or another 4xx answer leaves only that author unverified. Any other failure (a 401, 403 or rate limit, a 5xx, a transport error or timeout, an answer that cannot be read) stops further uncached permission lookups within that repository read, and leaves the remaining authors unverified. All permission lookups of one repository read share a 10-second limit; once it passes, the remaining authors stay unverified too. A later read tries again. Keep the token scoped to the required repositories and read permissions.

### Keys of every adapter section

| Key | Type | Default | Meaning |
|---|---|---|---|
| `model` | string | empty | The model of threads that run this agent, when their order names none and their scope's `model` does not apply (see the order above). Empty leaves it to the next default. |
| `effort` | string | empty | The effort of threads that run this agent, when their order names none and their scope's `effort` does not apply (see the order above). Empty leaves it to the next default. |

hataori takes these two keys out before the adapter reads its section.

While `hataori run` starts, it asks each configured agent's command whether it is installed and logged in on this machine. When one is not, the log gets one ERROR line that names the agent and says what to do, and the start goes on: other agents and other machines may still work. An agent that gives no clear answer gets no such line.

### `adapters.claude-code`

The section may be empty (`{}`). The common `model` and `effort` keys are also allowed.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `command` | string | `"claude"`, found on `PATH` | The Claude Code command to run. |
| `hataori` | string | this binary | The hataori binary that Claude Code's hooks run as `<hataori> hook`. |
| `hook_timeout` | duration | `"24h"` | How long a hook that waits for an answer (a question from the agent, a permission request) waits. At least one second. |
| `input_timeout` | duration | `"30s"` | How long input pasted into Claude Code may go unreported by its `UserPromptSubmit` hook before it counts as not delivered, and how long a paste that the agent's window does not take is tried again. At least one second. |
| `pass_env` | array of strings | empty | Names of variables in the daemon's environment to pass to Claude Code besides the fixed list below, for example an API key it logs in with. |

Unknown keys are refused; `model` and `effort` are hataori's (see [Keys of every adapter section](#keys-of-every-adapter-section)).

Open `claude` once in a terminal, as the user that runs hataori, and finish its first-run setup (theme and login) before the first thread. hataori does not answer that setup: a thread that meets it does not start, and its message says so.

### `adapters.codex`

The section may be empty (`{}`). The common `model` and `effort` keys are also allowed.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `command` | string | `"codex"`, found on `PATH` | The Codex command to run. |
| `pass_env` | array of strings | empty | Names of variables in the daemon's environment to pass to Codex besides the fixed list below, for example an API key it logs in with. |
| `sandbox` | string | `"danger-full-access"` | Sandbox for every `thread/start` and `thread/resume`: `read-only`, `workspace-write`, or `danger-full-access`. |
| `approval_policy` | string | `"never"` | Approval policy for every `thread/start` and `thread/resume`: `untrusted`, `on-request`, or `never`. |

Unknown keys are refused; `model` and `effort` are hataori's (see [Keys of every adapter section](#keys-of-every-adapter-section)). The defaults, like Claude Code's today, never ask for approval and allow commands to write anywhere and use the network.

Codex writes session files (rollouts) under `sessions/` and caches under `CODEX_HOME` (`~/.codex` by default), as for any thread. Codex would also record the workspace's trust in `config.toml`; hataori prevents that write by supplying `-c projects={...}` on the command line. Codex treats the workspace as a trusted project and reads the workspace's `.codex/` configuration, as it would after recording the trust itself. hataori never sets `CODEX_HOME`, runs a login, or writes the user's Codex configuration.

### `dashboard`

The web dashboard ([design, section 7.2](design/overview.md#72-dashboard)). It serves the page, the thread list, one thread, the event stream, each session's live terminal and, with `host_terminals` on, the screens of tmux panes, read-only, to a signed-in session. It has up to two listeners, one for each way of reaching it, and each knows who is at the other end in its own way:

- **The loopback listener** (`listen`) serves a browser on the host and one on another machine through a port forwarded over SSH. It is plain HTTP on a loopback address only. Logging in to the host by SSH as the user hataori runs as is the proof: the sign-in link is printed on the host.
- **The web listener** (`web`) serves a phone or a machine without SSH, over HTTPS with a stable name: TLS of its own, or a reverse proxy in front. An address that is neither loopback nor served over HTTPS gets no dashboard: the daemon does not start.

The section may be empty (`{}`): the loopback listener then listens on `127.0.0.1:7466`. Leave `listen` out and give `web` for the web listener alone; give both for both.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `listen` | string | `"127.0.0.1:7466"`, unless `web` is given | The loopback listener's host and port. An address that is not loopback is refused, and the daemon does not start. |
| `web` | object | absent | The web listener (below). |

`web`:

| Key | Type | Default | Meaning |
|---|---|---|---|
| `listen` | string | required | The host and port to listen on. An address that is not loopback needs `tls_cert` and `tls_key`, also behind a proxy. |
| `url` | string | made from `listen` | The address people open, such as `"https://dash.example.com"`: `https`, a host, nothing else. Its sign-in links start with it, and a request whose `Host` or `Origin` is any other address is refused. Required with `proxy`, or when `listen` names every address. |
| `tls_cert` | string | empty | The name of a PEM certificate file in `<root>/config/`. With `tls_key`, the listener serves HTTPS itself. |
| `tls_key` | string | empty | The name of its PEM private key file in `<root>/config/`. |
| `proxy` | string | empty | The IP address of a reverse proxy in front that serves the dashboard over HTTPS at `url`. Connections from any other address are refused. The proxy must pass the `Host` it was asked for. Without `tls_cert` and `tls_key` the proxy must run on this machine, with `listen` on loopback, so that links and sessions never cross the network in the clear. |

One of `tls_cert` and `proxy` is required.

**Local setup without a dashboard.** The current owner can use this bot's
`dashboard` command with action `help` or `plan` (on text surfaces,
`<trigger> dashboard help` or `<trigger> dashboard plan`). Inspect the private
reference, version and loopback address before explicitly using `apply` with
that reference and version. `status` and `resume` without a reference recover
the owner's latest intent. `cancel` requires its reference and version and ends
continuation; it retains any setting already applied. The same owner-only
operations are available through `hataori dashboard-setup --root DIR ACTION
[REFERENCE] [VERSION]`; put `--listen ADDRESS` before `plan` to propose a specific
loopback address. No dashboard or settings page is needed.

Help and plan do not change settings. Apply saves a non-secret local setting
in instance state for the exact source-file version and current owner; the
daemon projects it at the next start without rewriting `config/hataori.json`.
Ask the operator to restart. Any edit of the source file invalidates this
setting, preserving unrelated configuration. Alternatively the operator can
merge the proposed `dashboard.listen` into that file, preserving all other
settings, restart, and resume the same reference. No operation automatically
changes an existing port, web/proxy/public-domain setting or paid service.
Status distinguishes requested, applied/restart-required, conflict and an
actually observed running selected listener. Only ready resume requests a
private personal link; failed DM delivery can be retried with a new resume
command. References and versions are not sign-in credentials. Named non-owner
access and remote setup remain separate features.

**Member access requests.** A named non-owner already allowed in an enabled
scope can use this bot's dashboard command with action `request`, optionally
naming a permitted scope and local/web route. Text syntax is
`<trigger> dashboard request [scope] [local|web]`. This records a distinct
surface identity, scope and intent/version only; sign-in defaults to owner-only.
`request-status` and `request-resume` return private authenticated status; a
reference grants no permission. Without a reference they recover the latest
request in this command's scope. Editing a command preserves its first intent;
a new request with changed intent supersedes the old version. The current owner privately inspects an exact request with `request-review`,
then uses `approve`, `deny` or `revoke` with its reference/version. The local
`dashboard-setup` CLI and the signed-in owner's Dashboard access settings invoke
the same operation. Denied/revoked versions cannot be reactivated by replay.

The owner is contacted on the request's configured chat client, at the first
configured owner identity there. The private notice contains only requester,
distinct identity, requested scope/route and reference/version. It has no link
and names the private decision actions. Notification alone grants nothing.
Notification attempts are limited to one per identity
per ten minutes, one per owner per thirty seconds, and twenty per owner/hour.
Each version permits at most three attempts with at least five minutes times
the attempt count between known-failure retries. These durable windows survive
restart. Status sends nothing; explicit resume retries after `retry_at`.
Unknown delivery, including a crash after admission, is retained as unconfirmed
and never automatically duplicated. An operator must check ambiguous delivery.
Eight active scopes per identity and 256 requests per instance bound capacity;
overflow explicitly reports that the request was not recorded, without
removing an earlier request. Owner/requester DM failures retain private pending
status; rejected requester DMs expose only a generic safe hint. No credential,
signed link, interaction token or raw service error is stored in request state.

An approved member uses `request-resume` for their own short-lived, single-use,
listener-bound link. Approval adds no membership, ownership or host/native/control
capability; the browser sees only the approved scope even if the named person
belongs to others. Status sends no link. The service revalidates exact identity,
grant and scope at mint, exchange and each authenticated request. Existing
streams check again before forwarding data. Committed revocation or observed
removal of scope/identity/owner invalidates pending links and current sessions
across restart. A canceled read cannot cancel the bounded invalidation write.
If storage fails, the running service denies that grant and retries its write
before any reuse, even if configuration is restored. Failed persistence is not
reported as a confirmed durable revocation.
Member sessions cannot register a passkey or use owner terminal input. Missing or
unserved listeners keep the approved request resumable, without a new application.
Changing listener settings or unrelated scopes does not change access approval.

**Signing in.** `hataori signin` on the host prints a link for the loopback listener, and `hataori signin --web` one for the web listener. A link works once, within five minutes, and only on its own listener; the session it opens works only there too, and belongs to the person the link was made for: it shows only the scopes that person may act in, every scope for the owner. By default only the owner may get a link; an explicitly approved member resumes their exact request in chat for their own scoped link; a session ends early when its person may no longer get one. A session lasts seven days on the loopback listener and twelve hours on the web listener, across restarts of the daemon. Sessions are signed with a key the daemon keeps in `state/dashboard-session.key`; removing that file ends every session at the next start.

There is no session cookie: a browser sends a cookie to every port of its host, so another service on the same machine could receive it. The page keeps its session in its own origin's storage and sends it in a header with every request. Sessions made by an earlier version, one that used a cookie or one from before passkeys, are not recognised: sign in again. The page's own files and the sign-in routes (trading a link, and signing in with a passkey) are served without a session; every other route needs one. Only `GET` and `HEAD` are served, except on the passkey routes below, whose other requests must carry an `Origin` that is exactly the listener's address.

A link's token is in the part after `#`, which a browser does not send: the page trades it for the session with a request of its own. So a chat app or a link checker that fetches the link, for a preview, uses nothing up.

**Passkeys on the web listener.** On the web listener, after the first sign-in with a link, the page offers to add a passkey on that device, and from then on its sign-in page offers "Sign in with a passkey", which asks for no name. A passkey is for the web listener's name (`web.url`): a web listener named by an IP address has no passkeys, since browsers take them only for a domain name, and the daemon logs one line saying so. The browser verifies the person (a fingerprint, a face, a PIN) every time.

- A passkey is added only right after a proof made for it: within five minutes of opening a fresh sign-in link on that device, or after checking one of your own passkeys (the page does that when you add one later, and offers only yours). A session alone, however new, adds none, so whoever takes a session cannot keep a way back in. A proof from a passkey stops working when that passkey is removed. On the loopback listener SSH or the host is already the proof, so passkeys are neither added nor used there.
- One person may have 32 passkeys.
- Signing in with a passkey opens a session like a link does, twelve hours, and the session records when the passkey was checked. A passkey of a person who may no longer sign in opens nothing, and the daemon logs that. A passkey belongs to the person's name in the config: it works again if that name may sign in again, so remove a person's passkeys (or the file) when the name goes to someone else.
- Removing a passkey does not end a session already opened with it, as with a link: the session lasts its twelve hours.
- A passkey whose signature counter does not go up, a sign that it was copied, is refused and the refusal is logged. Synced passkeys keep no counter and are not affected.
- "Passkeys" in the status bar lists yours, when each was made and last used, and removes one, on either listener. A removed passkey no longer signs in; to add it back, open a new sign-in link.

The passkeys are kept in `state/dashboard-passkeys.json`, next to the session key, mode 0600, rewritten whole for each change: for each, its credential id, public key, signature counter, person, user handle, and when it was made and last used. It holds no secret, but whoever may write it may add a passkey: a file that other users may open stops the daemon, as the session key does. Removing the file removes every passkey, at the latest at the next start.

The loopback listener refuses a request that came through a reverse proxy (one that carries `Forwarded`, `X-Forwarded-For`, `X-Forwarded-Host`, `X-Forwarded-Proto`, `X-Real-IP` or `Via`): put a proxy in front of the web listener instead.

**On another machine, over SSH, with `hataori connect`.** On your machine (Linux or macOS), run

```sh
hataori connect user@host --root /path/to/the/instance
```

It uses your `ssh`, with your keys, agent and SSH config, and asks for a password or passphrase as `ssh` would, once per connection. It opens one shared SSH connection, runs `hataori signin` on the host through it, listens on a local port on `127.0.0.1` and passes each connection to it through SSH to the dashboard's loopback listener, and opens your browser at the link on `http://127.0.0.1:<local port>`. Then it keeps running and keeps the connection up: when the connection drops, it connects again, and since it holds the local port the whole time, nobody else can take it in between, and an open page goes on by itself. Stop it with Ctrl-C. One `hataori connect` runs per host at a time.

It remembers the host, the root, `--hataori` and the local port, so next time `hataori connect` alone is enough. Run it again while it runs for the same host to have the running one open a fresh sign-in link, for example after the session ended. It writes no SSH key and no SSH config, and keeps the hosts in `hataori/connect.json` in your configuration directory, readable by you only.

| Flag | Meaning |
|---|---|
| `--root DIR` | The instance root on the host; without it, the host's `$HATAORI_ROOT` in a non-interactive SSH session, which is often unset. |
| `--hataori PATH` | The `hataori` binary on the host, when a non-interactive SSH session's `PATH` does not have it. |
| `--port N` | The local port. Without it: the one remembered for the host if it is free, else the dashboard's own number if that is free, else any free port. |

The link is written to no file and no log, and passed to no process but your browser's launcher (`open` on macOS, `xdg-open` on Linux). While that launcher runs, other users of the same machine can read its command line, the link included. The link works once and only for a few minutes. If someone else uses it first, the page tells you the link was already used instead of signing you in: ask for a new one. On a machine you share with people you do not trust, wait for the native window.

The host's sshd must allow forwarding (`AllowTcpForwarding`); `hataori connect` says so when it does not.

**On another machine, over SSH, by hand.** Forward a local port to the loopback listener, with the local address given so that your `GatewayPorts` setting cannot open the port to the network:

```sh
ssh -L 127.0.0.1:7466:127.0.0.1:7466 user@host
```

Then run `hataori signin` there, and open the link it prints on your machine with the host and port changed to the local ones, such as `http://localhost:7466/signin#t=...`. The local port may differ from the daemon's: the loopback listener answers `localhost`, `127.0.0.1` and `[::1]` with any port. Browsers treat `http://localhost` as a secure origin, so no certificate or name is needed. Each local port keeps its own session, so two instances forwarded to two ports stay apart.

**The web listener through a VPN or a tunnel**, as one example. A product that gives this machine an HTTPS address with a stable name inside a private network, such as a mesh VPN's built-in HTTPS proxy, can be the reverse proxy: set `url` to the name it serves and `proxy` to the address it connects from, with `listen` on loopback.

```json
"dashboard": {
  "listen": "127.0.0.1:7466",
  "web": {"listen": "127.0.0.1:7467", "url": "https://dash.vpn.example", "proxy": "127.0.0.1"}
}
```

hataori does not require or detect such a product; any reverse proxy that serves HTTPS and passes the `Host` works the same way.

**The old form.** A section with `url`, `tls_cert`, `tls_key` or `proxy` directly in it, from before the web listener, is read as one listener: with `tls_cert` or `proxy` it is the web listener and there is no loopback listener; otherwise it is the loopback listener, whose links start with `url`. The daemon logs one line saying the config uses the old form. Move those keys into `web` to have both listeners.

### `cleanup`

A workspace is removed only when nothing in it exists nowhere else ([design, section 4.6](design/overview.md#46-cleanup-without-losing-work)), and removal is a rename into `<root>/trash/` on the same file system. The removal is refused, naming the reason, when any of these holds or cannot be told: a modified, staged or untracked file; a file marked assume-unchanged or skip-worktree; an ignored file that no `disposable` pattern matches; anything in the directory of a submodule that is not checked out; a linked worktree, or a directory with the `HEAD` and the `commondir` of a git directory, wherever it is in the workspace (not refs or reflogs of those names), or a repository whose git directory is elsewhere and has a `commondir`; a stopped rebase or am, or a stopped sequence of cherry-picks or reverts, also one that `git reset --hard` left (`git cherry-pick --quit` ends it); a commit reachable from a ref (also one outside `refs/`), `HEAD`, `FETCH_HEAD` or another pseudo-ref, the stash, an autostash or a reflog, or an annotated tag, tree or blob that one of them names (`AUTO_MERGE` names the tree of a merge that was left; an annotated tag that the remote has moved or deleted is on it no more, and `git fetch --tags --force` or `git tag -d` ends that), that no remote has when it is asked at that moment (remote-tracking refs are not trusted; of `FETCH_HEAD`, a line that names a commit and was fetched from the address of a remote that counts and is not local is not checked, since that remote had the commit then, and every other line is); the same in every submodule, also one with no checkout, and in every nested repository; a file or directory of its git directory, of its objects directory or of one its alternates lead to that cannot be opened; alternates that are gone; a pack without its index; more than 10000 entries behind links in its git directory, or more than 8 MiB of reftables; a process using the directory. A remote in `workspaces/`, or under this root or one of `other_roots`, does not count as a remote, nor does a local address that cannot be resolved the way git resolves it (symlinks, `..`, `~/`, a missing `.git`, a `.git` file, a worktree's `commondir`), or that `insteadOf` would rewrite again. A local remote whose `objects/info/alternates`, or a link below its objects directory that git reads through (`pack/`, the fan-out directories), lead into a root or cannot be followed, does not count either.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `disposable` | array of strings | empty | Patterns of ignored files that are not work, such as `"node_modules"` or `"*.pyc"`. A pattern without a slash matches any path segment, so it covers everything under a directory of that name; a pattern with a slash matches the path from the top of the repository, or a leading part of it (`"build/out"` covers everything under `build/out`). Patterns use Go's `path.Match` syntax (`*`, `?`, `[...]`); `**` is not special. |
| `unreadable_ignore` | array of strings | empty | Linux command names from `/proc/<pid>/stat` that the operator guarantees never work in workspaces, such as `"gpg-agent"`. Exact names only, without paths, patterns or surrounding whitespace. Only unreadable files of the current user are exempted; readable files still undergo all usage checks. Ignored on macOS and when running as root. |
| `trash_retention` | duration | `"168h"` | How long a removed workspace stays in `trash/` before it is deleted. A positive Go duration. Only entries the removal put there are ever deleted, by the time in their names; one still on its way in (`pending-…`) and anything else in `trash/` are left alone. The daemon purges when it starts and then every quarter of the retention, at least every second and at most every ten minutes. It logs one line for each entry it deletes; an entry it cannot delete is logged and tried again on the next pass. |
| `other_roots` | array of strings | empty | Absolute paths of the roots of other hataori instances on this host. A remote under one of them does not count. |
| `close_asleep_after` | duration | absent: off | Closes ordinary worker threads asleep for longer than this positive Go duration, such as `"720h"`. No turn, open request, pending input, background task, or attached or recently detached terminal may remain. Supervisor threads are excluded. Runs on daemon startup and every quarter of the age, at least every second and at most every ten minutes. Closing keeps the workspace and uses the same state event and chat line as `hataori close`; a new authorized chat message reopens an age-closed thread and starts a turn. |
| `remove_closed_after` | duration | absent: off | Turns on the automatic removal pass: the workspace of a thread that has been closed for longer than this is removed, with the same proof as `hataori remove`. A positive Go duration, such as `"720h"`. A refused removal leaves the thread closed, writes one `removal_refused` event, and is tried again only after the same duration. |
| `check_timeout` | duration | `"2m"` | How long one removal check may take, every git and `lsof` run included. A positive Go duration. Each check fetches the full history of every ref of every remote, `refs/pull/*` of a hosting service included, into an empty repository ([design, section 4.6](design/overview.md#46-cleanup-without-losing-work)), and this limit has to cover that download. A check that runs out of time is refused with reason `timeout`; when that happens during the fetch, the detail names the remote and its address, without credentials. |

A workspace is removed only when its thread is closed: `hataori close NUMBER` closes it, and `hataori remove NUMBER` removes it (see "Commands and flags" below). Nothing in chat removes a workspace. Closing by asleep age is off unless `close_asleep_after` is set; `remove_closed_after` can then remove its workspace after the closed-age delay, with the usual proof. A message never automatically reopens a thread a person closed. A terminal keeps the thread from age-closing for the configured idle period after detaching. For a tmux relay, whose detach timestamp is unavailable once it ends, that grace runs conservatively from the relay's recorded end.

`hataori reopen NUMBER` takes a closed or removed thread back, in the same chat thread: its next message wakes it. A closed thread resumes its conversation in its directory. A removed thread's directory is taken back from `trash/` while it is there, and its conversation resumes; once the trash pass has deleted it, the directory is cloned again at the same place and a new conversation starts, told that the chat thread holds the earlier exchange. Nothing at the directory's place is ever overwritten: a place that something else took refuses the reopen. In chat, the owner's message in a closed thread gets a Reopen button, which does the same and then sends the message; it does nothing for anyone else. A supervisor's thread is reopened only while no other supervisor thread of its scope is open.

Processes are found with `lsof`, on Linux and on macOS alike; without `lsof`, or with one that does not report what is open, every removal is refused, and so is one of a workspace whose path has a control character.

An unreadable process normally refuses removal even when its reported paths are outside the workspace: its working directory or open files could be inside. The refusal identifies the process, the inspection failure and, on Linux when readable, its command name from procfs. On Linux, a descriptor that closes during the scan, or a process or thread whose procfs entry disappears before it is evaluated, causes the entire process check to restart, for at most three attempts. On the last attempt, a descriptor that vanished is read again from procfs: one that still does not exist holds nothing; one that exists refuses when its target is in the workspace, by path or by identity, or when it cannot be read. Root does not guarantee visibility: a nondumpable process or a container without `CAP_SYS_PTRACE` can prevent inspection.

On Linux, when running as an ordinary user, permission-denied procfs entries have three exceptions. A task whose own state in its `/proc/<pid>/stat` (or `/proc/<pid>/task/<tid>/stat`) is `Z` (zombie) or `X` (dead) does not block removal, whatever its owner, its command, the mode of `workspaces/` or `unreadable_ignore`: such a task has released its files, working directory and mappings. The exception is limited to that task: each live thread of a zombie thread group leader is still checked with its own state and credentials, and a thread that has exited by the last attempt is decided by its thread group leader's state under the same rules. Of live tasks, a process belonging to another user (including root) does not block removal if the instance's `workspaces/` directory is owned by the current user and has mode 0700 at the time of the check. Other modes or an unknown owner still refuse. A process belonging to the current user still refuses unless its command name exactly matches `unreadable_ignore`. Process credentials must be readable. A process belongs to the current user when its real, effective, saved and filesystem UIDs all equal the current user's, and to another user when none of them does, such as another user's setuid-root helper; a process mixing the current user's UID with another refuses, even when its command matches `unreadable_ignore`. Ambiguous or missing metadata still refuses. Thread entries use the thread's own credentials and command; if the thread has exited by the last attempt, its thread group leader's credentials and command decide under the same rules. When the leader has exited too, the whole process has: the record is ignored while procfs itself exists, and still refuses when procfs is missing. No exception suppresses readable working directories or open files found in the workspace. On the last attempt, a process whose procfs entry no longer exists, while procfs itself does, is ignored whatever its owner or the mode of `workspaces/`: it has exited and holds nothing. Its other records, and every other process's, are still checked; with procfs missing, the record still refuses.

These exceptions are bounded assumptions, not proof that an unreadable process has no workspace files: another user may have obtained access earlier, and privileged processes can cross the directory boundary. Configuring `unreadable_ignore` asserts that the named commands never work there; command names can be changed by a process and do not authenticate its executable. Removal still renames into `trash/` first. The trash retention is the recovery margin for uses the process check cannot observe. That includes a child that an exited process forked after `lsof` read it and before it exited: it inherits the working directory and descriptors, and no scan lists it.

On Linux `lsof` is still asked for every process and thread, because selecting a user omits some threads. On macOS it is asked for the current user's processes, or all users' processes when running as root; unreadable entries still refuse there. A thread may have a working directory and open files of its own, and an answer that lists no threads on Linux refuses.

A use is found under the workspace's path and, by device and inode number, under any other path, as through a bind mount. Under another path these are not found: a Unix socket; a deleted file; a file with a hard link outside the workspace; what is renamed, or made and not used before, while the check runs; on a file system where the kernel names another device for a mapping (btrfs, overlayfs), a file that is only mapped; and anything below a file system that gives the workspace's files other numbers (an overlayfs over it, bindfs, a virtual machine's share).

### `plugins[]`

A plugin is a separate program that adds to what hataori does ([design, section 7.3](design/overview.md#73-plugins)). Its manifest, which its author writes, says what it asks for: [plugins.md](plugins.md). Its entry here says where it is and what the operator grants it. The plugin gets what its manifest asks for and its entry grants, and nothing more: an entry that names anything the manifest does not ask for is refused, not ignored.

When the daemon starts, it reads each plugin's manifest, `hataori-plugin.json` in the directory of `path`, and checks it with the entry. It reads no other file of the plugin and runs nothing then. Any error stops the start with one line that names the key, and for an error in a manifest the manifest's key too.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `id` | string | required | The plugin's name, the same as its manifest's `id`. It follows the rule of driver names. Each id may be listed once. |
| `path` | string | required | The absolute path of the plugin's executable; its manifest is in the same directory. For an `external` plugin, which hataori does not start, only the directory is used, for the manifest: the file itself need not exist. |
| `sha256` | string | required unless `external` | The SHA-256 of the executable: 64 hexadecimal digits. Refused with `external`, since hataori does not start that program. |
| `external` | boolean | `false` | The plugin is a program that hataori does not start, which connects to the control socket by itself with the token in `token_file`. |
| `token_file` | string | required with `external` | The file in `<root>/config/` that holds an external plugin's token, relative to `config/`: an absolute path, a path out of `config/` and `config/` itself are refused. Spaces and line breaks around the token are ignored; a file that cannot be read, or is empty, stops the daemon's start with one line naming the key. Refused without `external`: a plugin that hataori starts gets a token at each start. |
| `scopes` | array of strings | required | The scopes the plugin may see and act in, by their keys under `scopes`; at least one. |
| `operations` | array of strings | the manifest's | The control operations it may call: some or all of its manifest's `operations`. |
| `events` | array of strings | the manifest's | The event kinds it may read: some or all of its manifest's `events`. An empty list grants none. |
| `hooks` | array | the manifest's | The hook points it handles, one object each (below): some or all of its manifest's `hooks`. Without this key, every hook point of the manifest with its defaults. |
| `conversation` | boolean | `false` | Whether it may read message text: inputs, the agent's text, posts and thread titles. Only for a manifest that asks for `conversation`; without this grant, what the plugin gets has the text left out. |
| `settings` | object | `{}` | The plugin's own settings. hataori checks only that they are an object and gives them to the plugin as written, `null` values included. The manifest's `config` schema is not applied to them. |
| `dashboard_views` | array of strings | empty | Explicit opt-in view IDs from this plugin's manifest. Omitted or empty grants no dashboard view. An undeclared ID is refused. This neither grants control operations nor changes `conversation`. |

No plugin is given the operations listed in [plugins.md, Operations no plugin is given](plugins.md#operations-no-plugin-is-given): a manifest or an entry that names one is refused with one line naming the key. A plugin calls as the id `plugin:<id>`; to let it `Start`, `Send`, `Answer`, `Stop` or `Link`, list that id under a person and the person in the scope's `people`.

#### `plugins[].hooks[]`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `point` | string | required | A hook point of the manifest's `hooks`, listed once. |
| `timeout` | duration | the manifest's, else `"15s"` | How long the plugin's handler has at this point. A positive Go duration. |
| `on_failure` | string | the point's | `block` or `skip`: whether what passes the point is stopped, or the handler skipped, when the handler fails or times out. `before_agent_run` blocks unless this says otherwise; the other points skip. |

For example, a plugin that reads posts before they are sent, made to block a post when it fails:

```json
"plugins": [
  {
    "id": "secret-scan",
    "path": "/opt/hataori-plugins/secret-scan/secret-scan",
    "sha256": "<the executable's SHA-256>",
    "scopes": ["<channel id>"],
    "hooks": [{"point": "message_sending", "on_failure": "block"}],
    "conversation": true,
    "settings": {"patterns": ["AKIA[0-9A-Z]{16}"]}
  }
]
```

## Environment variables

hataori reads these:

| Variable | Meaning |
|---|---|
| `HATAORI_ROOT` | The instance root when `--root` is not given. |
| `XDG_RUNTIME_DIR` | Used for the control socket when `<root>/state/control.sock` is too long for a Unix socket. Then the system temporary directory is tried. The chosen path is written into `<root>/state/control.sock.path`, where the commands find it. |
| `HATAORI_HOST_SOCKET` | Internal. hataori sets it for Claude Code so that `hataori hook` reaches its session. Do not set it yourself. |
| `HATAORI_MCP_REPORT` | Internal. What `hataori mcp` hands to its session's host once the agent has its tools. Do not set it yourself. |
| `HATAORI_TOKEN` | Internal. The token of a supervisor's session, which hataori puts in that session's MCP config for `hataori mcp`. Do not set it yourself. |

Claude Code does not inherit the daemon's whole environment. It gets only `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`, `LANG`, `LC_ALL`, `LC_CTYPE`, `TZ`, `TMPDIR`, `XDG_RUNTIME_DIR`, `XDG_CONFIG_HOME`, `CLAUDE_CONFIG_DIR`, the variables named in `pass_env`, and `TERM=xterm-256color`.

Codex gets only `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`, `LANG`, `LC_ALL`, `LC_CTYPE`, `TZ`, `TMPDIR`, `XDG_RUNTIME_DIR`, `XDG_CONFIG_HOME`, `CODEX_HOME`, and variables named in `pass_env`, when present.

`repositories[]` adds environment variables to agent sessions launched on the local machine in a workspace cloned from its `url`. The address matches the order's repository exactly, including its scheme, case and any `.git` suffix. A supervisor's session, which has no clone, gets none. Claude Code and Codex refuse every name (see below), so with this binary's adapters a nonempty `env` is refused at start; the rest of this section describes an adapter that accepts repository variables. Each allowed `env` value replaces the same name in the fixed list (a name in `pass_env` is refused, see below); empty strings are passed as empty values, and spaces are preserved. Values are passed literally, without shell expansion. For example:

```json
"repositories": [
  {
    "url": "https://github.com/example/project.git",
    "env": {"GOFLAGS": "-trimpath"}
  }
]
```

For Go builds, `GOFLAGS=-trimpath` removes the workspace directory from build cache keys so separate clones can reuse entries. hataori gives these variables only to agent processes, not to its own Git commands. The config refuses a duplicate `url`, an empty name, a name containing `=` or a NUL, a name starting with the reserved `HATAORI_` prefix, or a value containing a NUL. `url` must be a repository address accepted in an order. The daemon reads this list at startup. After the daemon restarts with a changed config, new and resumed processes use it; a process already running keeps its environment until it next starts. Environment values are not included in the stored agent spec or events; private session launch files necessarily hold the process environment.

Login configuration stays in the daemon's environment so agent sessions and login recovery use the same account directory, and so a repository cannot change the credentials, provider or API endpoint that subscription admission probed. These names are refused in `repositories[].env` with any value, an empty one included; set them in the daemon's environment and pass them with `pass_env`. A refusal names the repository entry and variable without printing its value, before the daemon starts serving, and a launch checks them again. The start check applies every configured adapter's refusals to every repository entry, since any adapter may run a thread on any repository.

- With Claude Code configured: every name. A credential helper in Claude Code's settings (`apiKeyHelper`, the AWS and Google Cloud credential helpers) runs with the session's environment and may read any variable, whether the daemon passes it or not, and hataori does not read those settings. Adding a variable the probe never saw can change the credential as much as replacing one, so hataori cannot tell a safe name from a helper input. A configuration that has Claude Code and a nonempty `repositories[].env` is refused at start. The refusal gives a specific reason for `HOME`, `XDG_CONFIG_HOME`, `CLAUDE_CONFIG_DIR`; `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL`, `ANTHROPIC_CUSTOM_HEADERS`, `ANTHROPIC_PROFILE`, `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID`, `ANTHROPIC_WORKSPACE_ID`, `ANTHROPIC_SMALL_FAST_MODEL_AWS_REGION`, `CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST`, `GOOGLE_APPLICATION_CREDENTIALS`, `GOOGLE_CLOUD_PROJECT`, `GCLOUD_PROJECT`, `CLOUDSDK_CONFIG`, `CLOUD_ML_REGION`, `NODE_EXTRA_CA_CERTS`, `NODE_TLS_REJECT_UNAUTHORIZED`, `CLAUDE_CODE_CERT_STORE`, `SSL_CERT_FILE`, `SSL_CERT_DIR`; and every name starting with `ANTHROPIC_BEDROCK_`, `ANTHROPIC_VERTEX_`, `ANTHROPIC_FOUNDRY_`, `ANTHROPIC_AWS_`, `ANTHROPIC_GOOGLE_CLOUD_`, `CLAUDE_CODE_USE_`, `CLAUDE_CODE_SKIP_`, `CLAUDE_CODE_OAUTH_`, `CLAUDE_CODE_API_KEY_`, `CLAUDE_CODE_CLIENT_`, `VERTEX_REGION_`, `AWS_` or `AZURE_`; and for a name in its `pass_env`.
- With Codex configured: every name. Codex's configuration can bind any variable to a provider's credential (`env_key`) or to a request header (`env_http_headers`), and hataori does not read that configuration, so it cannot tell a safe name from a bound one. A configuration that has Codex and a nonempty `repositories[].env` is refused at start. The refusal gives a specific reason for Codex's own login, provider and endpoint variables (`HOME`, `XDG_CONFIG_HOME`, `CODEX_HOME`, `CODEX_API_KEY`, `CODEX_ACCESS_TOKEN`, `CODEX_CA_CERTIFICATE`, the Google Cloud credential and project variables, `SSL_CERT_FILE`, `SSL_CERT_DIR`, and names starting with `OPENAI_`, `AWS_` or `AZURE_`), for a name in its `pass_env`, and for a name shaped like a credential.

Upgrading changes which configurations start. A daemon that had Claude Code or Codex configured together with any nonempty `repositories[].env` now refuses to start and names the key. Remove those entries, or move the value to the daemon's environment and pass it with `pass_env`; it then reaches every session of that adapter, not only one repository's.

Sessions placed on another machine **do not receive** `repositories[].env`. Their adapter environment comes from that worker's own configuration. When a remote launch matches a nonempty repository environment, the main daemon logs one warning for that launch: `repository environment is not applied on a remote machine`, with the session, thread and machine, without variable names or values. The worker protocol deliberately refuses caller-supplied environment; this feature does not change that authority boundary.

`git` gets the daemon's environment without the variables that would point it at another repository (`GIT_DIR`, `GIT_WORK_TREE`, `GIT_COMMON_DIR`, `GIT_INDEX_FILE`, `GIT_OBJECT_DIRECTORY`, `GIT_ALTERNATE_OBJECT_DIRECTORIES`, `GIT_NAMESPACE`, `GIT_CEILING_DIRECTORIES`), and with `GIT_TERMINAL_PROMPT=0`: a clone that would ask for a password fails instead. Credentials for private repositories must work without a prompt, for example through an SSH key or a credential helper.

## Commands and flags

```
hataori init    [--root DIR] [--check]
hataori run     [--root DIR]
hataori threads [--root DIR]
hataori thread  [--root DIR] NUMBER
hataori events  [--root DIR] [--after N] [--follow]
hataori stop    [--root DIR] NUMBER
hataori attach  [--root DIR] NUMBER
hataori close   [--root DIR] NUMBER
hataori remove  [--root DIR] NUMBER
hataori reopen  [--root DIR] NUMBER
hataori signin  [--root DIR] [--web]
hataori connect [[user@]host] [--root DIR] [--hataori PATH] [--port N]
hataori version
```

| Command | Meaning |
|---|---|
| `init` | Makes a first config by asking, or with `--check` checks the one that is there and changes nothing (see "The instance root" above). |
| `run` | Runs the daemon in the foreground until SIGINT or SIGTERM. Logs go to standard error. Agent sessions keep running when the daemon stops, and the daemon picks them up when it starts again. |
| `threads` | Prints every thread, one JSON object per line: its number (`thread`), its scope, its links (the chat conversations it is shown in), its state, title and repository. For each chat client that is not connected to its chat service, it also prints one line on standard error, with the time since when: no message from that client reaches hataori meanwhile, and the daemon keeps trying to connect it. |
| `thread NUMBER` | Prints one thread and its state, by its number, with or without `#` (`7` or `#7`), and, once it has had a turn, `last_turn`: what its last turn did, while it runs and after it ends, as `tools`, the tool calls the agent reported, its subagents' included, and its tokens split as the agent's report with the turn's highest total gave them, `input`, `cache_read`, `cache_write` and `output`. For a supervisor's wake it shows what the wake read: many tool calls and cache reads mean it read many notes. Exits with 3 when no thread has that number, and with 2 when the argument is not a number. |
| `events` | Prints the event log, one JSON object per line. |
| `stop NUMBER` | Interrupts the running turn of the thread with that number, as `thread` takes it. |
| `attach NUMBER` | Connects this terminal to the terminal of the thread's agent, on the host, for the owner. It shows the current screen, then passes every key to the agent; Ctrl-\ detaches and leaves the agent running. An asleep thread is woken first; a closed thread, and an agent without a terminal, are refused with a message. While attached the thread is not put to sleep, and a daemon restart does not end the attachment. A turn typed there is posted in chat after a line "(typed at the terminal)". Chat input is still delivered while you are attached, into the same input line: a chat message that arrives while you have typed part of a line is mixed with it, so finish or clear the line before you stop typing. The current screen is replayed from the end of the terminal's log and is exact only once the agent draws again. Output is the agent's terminal, not JSON. |
| `trusts` | Prints one line per file the owner trusted from a blocked start in chat: `{"id", "scope", "repo", "file", "by", "at"}`. The config's `trust_files` are not listed. |
| `untrust ID` | Withdraws one file `trusts` lists, by its `id`: the next start whose folder-trust dialog names it is blocked again. A session already running is not changed. Prints `{"id", "trusted": false}`. |
| `close NUMBER` | Ends the agent process of an idle, asleep or failed thread and closes the thread; its workspace stays. A message in a closed thread starts nothing and gets one line saying the thread is closed. A thread with a turn running, a question open, or background tasks left running by its last turn is refused: stop it first. Background tasks hold it only as long as they keep it from being put to sleep: those of a turn that completed until its session has had no event for six hours, after which the thread is put to sleep after the idle period and `close` closes it; those of a turn that failed, met a usage limit or was interrupted otherwise, as by a key at the terminal, only until its session has had no event for an hour. A turn that failed only because its input was not delivered or not taken holds as long as the newest turn before it that did not fail so: six hours after a turn that completed with background tasks. Background tasks of a turn that was stopped do not hold it open. Prints `{"thread", "scope", "state": "closed"}`. |
| `remove NUMBER` | Moves the workspace of a closed thread into `<root>/trash/`, only when nothing in it would be lost (see `cleanup` above), and the thread becomes `removed`. Otherwise it changes nothing, prints the reason on standard error and exits with 1. Prints `{"thread", "scope", "state": "removed"}`. |
| `signin` | Prints `{"link": ...}`: a link that signs the owner in to the dashboard's loopback listener, or with `--web` its web listener, once, within five minutes. Fails when the config has no `dashboard`, or when it has no such listener. |
| `connect` | Runs on your own machine, not on the host: the dashboard of the instance on `host`, over SSH, until stopped (see "On another machine, over SSH, with `hataori connect`" above). Without a host, the one it connected to last. |
| `help` | Lists the commands, on standard output. |
| `version` | Prints the version, and the commit the binary was built from as its build info records it, with `modified` when the source had changes not in that commit, or that it records none (a binary built without version control information). |

| Flag | Default | Meaning |
|---|---|---|
| `--root DIR` | `$HATAORI_ROOT` | The instance root. Required by every command above except `init`, which takes `~/hataori-instance` without it, `help` and `version`. |
| `--after N` | `0` | `events` only: print the events after position `N`. |
| `--follow` | off | `events` only: keep printing new events as they happen. |
| `--web` | off | `signin` only: a link for the dashboard's web listener instead of its loopback listener. |

Flags may come before or after `NUMBER`. Exit codes: 0 success, 1 error (for example, no daemon runs for the root), 2 usage error, 3 no such thread.

`threads`, `thread`, `events`, `stop`, `close`, `remove` and `signin` talk to the running daemon over its control socket, and only the OS user that runs the daemon may use them. The format of what they print is in [protocol.md](protocol.md).

Three more commands are internal, run by hataori itself, and not for people: `hataori host <state-dir>` runs one agent session, `hataori hook [--wait] [--timeout DURATION]` is the command Claude Code's hooks call, and `hataori mcp --scope SCOPE --root DIR` is a supervisor's MCP server, which its agent starts with its token in `HATAORI_TOKEN`.

## Conversations with the supervisor

In an enabled, listed channel with a supervisor and `conversations` enabled,
a person who may act can call the bot to start a conversation. A call in the
channel opens a chat thread on that message; a call in an existing chat thread
answers there. Each chat thread has its own conversation and session.

The keys below belong to `scopes[].supervisor`. With all five omitted, a
channel or an existing chat thread needs a call for each input; a thread
hataori opened for a conversation and the supervisor's own thread need none.

| Key | Default | Where it applies |
|---|---|---|
| `require_mention` | `true` | In the channel, only calls start conversations. With `false`, each message of a person allowed to act can open one. |
| `require_mention_in_threads` | `true` | In a chat thread that hataori did not open, each input needs a call. |
| `require_mention_in_own_threads` | `false` | In the supervisor's own thread or a conversation thread hataori opened, require a call for each input when `true`. |
| `ignore_other_mentions` | `true` | Leave messages addressed only to other people alone in conversations, where no call is needed. With `false`, give them as input; the supervisor may answer `(quiet)`. The own thread always keeps that listening rule. |
| `private_threads` | `false` | Permit verified private chat threads for conversations and links to confined threads when `true`. |

An order in the same message takes precedence. A call in a worker's linked
thread goes to that worker, regardless of these keys. Where a mention is
required, an open question accepts a button, a reply to that current question,
or a call; a plain message and an unrelated reply do not answer it. Ignored
person messages are not saved, logged or passed to plugins. Calls carry only
their own text, without files, earlier messages or the message replied to.

Private chat threads are off by default: a person allowed to act gets one
explanation and other authors get no reply. A driver that cannot determine
privacy is refused even with `private_threads: true`. This option applies to
the source scope, including links displayed elsewhere, and does not enable
private threads in unlisted channels.

**A private conversation is shared with the scope.** Its input can reach shared
notes, posts, workers and the scope's dashboard. It is no more private than
that scope. Other sessions get only its number, kind and state in
`list_threads`; `read_thread`, detailed/event/terminal reads and event streams
do not disclose its title or text to them. Their chat layout omits it, and they
cannot add another publication link for it. The conversation's own session and
the scope's authorized people retain their reads. Waiting-input notices link
a private conversation only inside that same chat thread; elsewhere they
name its number. Unknown privacy is treated the same way for these reads.

A call after a conversation fails to start retries it under the same thread
number. The new call becomes the replacement session's first input; a failed
resume also keeps the earlier discussion. This works through secondary links
and when the retry waits for a conversation slot. A plain message in a failed
conversation gets the existing failure explanation only where hataori opened
the chat thread. In an existing chat thread whose conversation is closed,
only a call gets the closed-thread reply.

## Orders

An order is a message in an enabled channel (not in a thread):

```
<trigger> repo:<url> [agent:<name>] [model:<model>] [effort:<effort>] <prompt>
```

- The options are `name:value` words on the first line, after the trigger word. The prompt is everything after the last option, and may span many lines.
- `repo:` is required. It is a URL with the scheme `https`, `http`, `ssh`, `git` or `file`, or the `user@host:path` form.
- `agent:` is a name under `adapters`, such as `codex`: the thread runs that agent instead of the scope's. An unknown name starts nothing and writes one log line.
- `effort:` is one of `low`, `medium`, `high`, `xhigh`, `max`. Any other value gets a reply saying nothing was started.
- The author must be the owner or one of the scope's `people`. Posts by bot accounts are ignored; posts through a webhook are accepted when the webhook's id belongs to one of the scope's people.

hataori opens a thread on the message, clones the repository into the thread's working directory, starts the agent there and posts its replies into the thread. Later messages in that thread from the owner or one of the scope's people go to the same agent session. A question from the agent is shown with one button per option, or a menu when several may be chosen; pressing one answers it, also after a restart, and the question then loses its buttons. A question with more options than the service shows as buttons is shown with its options numbered. Either way, the next message in the thread answers an open question. A press by anyone but the owner or one of the scope's people, or on a question that is no longer open, answers nothing and writes one log line. The message that started a turn shows a lamp while the turn runs (working) and when it ends (done, error, or waiting for an answer), and its sender is pinged once at the end, in the thread; a post through a webhook gets the lamps and no ping. In a supervisor's thread a turn that completes pings nobody (see `scopes[].supervisor`). A turn a person stopped (with `/stop`, the Stop button or `hataori stop`) is not shown as a failure: the thread gets one line, "Stopped by <name>.", with the name of the person who stopped it (for `hataori stop`, the owner), the message loses its working lamp and gets no other, and nobody is pinged. Its `turn_ended` event still says `failure`, with reason `interrupted`, or `stopped` when the agent did not end the turn in time and its session was stopped. A turn the agent starts by itself lamps the message of the last turn someone started, and pings that sender only when it fails or waits for an answer. A turn typed at the terminal gets neither. A turn that completes while a question of the agent is still open, such as an asynchronous question that did not stop the turn, waits for an answer as well; its lamp goes back to done once no question is open and the session is idle. Each worker turn's status card carries a Stop button: pressing it stops the running turn, as `/stop` does, for the owner or one of the scope's people; the card then says the turn is being stopped, without the button, until the turn ends. A press by anyone else, a second press, and a press of a turn's button after that turn ended stop nothing and write one log line; a button stops only its own turn, also when that turn ends and the next one starts just as it is pressed. The button keeps working after a restart. An order that is refused for any reason other than the effort value starts nothing and writes one log line.

## Commands

```
/new repository:<url> prompt:<prompt> [model:<model>] [effort:<effort>]
/stop
/status
/dashboard
```

The names are these unless the driver registers them with a prefix (`command_prefix` under `drivers.discord`). On a service without commands, the same words follow the trigger: `<trigger> new repo:<url> [agent:<name>] [model:<model>] [effort:<effort>] <prompt>`, `<trigger> stop`, `<trigger> status` and `<trigger> dashboard`.

- `/new` in an enabled channel starts a thread as an order does: the thread is opened in the channel, and the full prompt is its first message. The same command delivered again starts nothing more. `<trigger> new` is the order itself, opened on the message. `/new` has no agent option: its thread runs the scope's agent; use the order or `<trigger> new` with `agent:` for another.
- `/stop` in a hataori thread stops its running turn; the thread then says who stopped it.
- `/status` in a hataori thread shows its state, model and last output; in a channel, the open threads of the channel's own scope with their states. Threads of other scopes attached in the channel are not listed.
- The answers are shown only to the person who used the command; the words after the trigger get a reply.
- A command used in a channel that is no scope's key and in no scope's `show_in`, or in a thread of such a channel, does nothing and is answered, to the person who used it only, with one line saying that this instance does not serve the channel; it writes one log line. This is `/dashboard` and `/attach` too. It happens when several instances share one server and the person picked another instance's command (see `command_prefix` under `drivers.discord`).
- The person must be the owner or one of the scope's `people`, for `/status` too. From anyone else, a command shows nothing and writes one log line.
- `/dashboard` sends a dashboard sign-in link in a direct message to the person who used it, for the web listener when the instance has one. Only the owner gets one; from anyone else it sends nothing anywhere and writes one log line. The link is posted at once: it is in no conversation, no database row and no log, and the log says only that a link was sent and to whom. The conversation the command was used in gets nothing. An instance without a dashboard answers with one line saying so.

## Showing a thread in another channel

A thread can be shown in more than one chat conversation, on one chat service or on several. Each is a link of the thread; every link gets the agent's answers, and input given in any of them goes to the same session.

```
/attach <number>
<trigger> attach <number>
```

- `/attach <number>` in a channel opens a chat thread there, titled like the hataori thread, and links it. Used inside a chat thread, it links that chat thread. Its answer is shown only to the person who used it. `<trigger> attach <number>`, posted in a channel, does the same on a service without commands, and answers nothing.
- The channel must be the scope's own or listed in the scope's `show_in`. The person must be the owner or one of the scope's `people`, as for posting into the thread.
- Attaching a thread where it is shown already changes nothing. A chat thread that shows one hataori thread is not linked to another.
- A refused attach links nothing, opens nothing and writes one log line.

### Files attached to worker input

Ordinary worker threads receive files attached to input from people who may act.
The daemon keeps the copies in `state/sessions/<id>/attachments/`, outside the
checkout. Limits are 8 MB per file, 10 files and 20 MB per message, and 100 MB
per session. PNG, JPEG, GIF, WebP, PDF and UTF-8 text are accepted by content;
archives are not opened. Skipped files are named with a reason in the input.
Only service attachment hosts are fetched, over HTTPS without redirects;
message links, embeds and previews are never fetched. At the session limit,
only unchanged copies already given to the agent may be removed.

Copies are created under generated flat names with exclusive creation, never
through links. The daemon records each copy's hash and filesystem identity;
accepting or writing an input does not make its files eligible for pruning.
Only the adapter's delivery confirmation does. Before pruning, an eligible
entry is isolated and verified again. A copy changed or replaced meanwhile is
preserved, with an exclusive link back when its original name is still free;
uncertain entries remain in `state/sessions/<id>/.attachment-gc-<random>/`.
These preserved directories are not revisited or counted toward the automatic
100 MB attachment-copy limit. A person must inspect and remove them manually;
the daemon never treats them as disposable merely because a retry succeeded.
An already open descriptor can still write to a delivered copy after its final
pruning check; unlinking its isolated name does not close that descriptor.
Untracked or partially saved files are counted but never removed automatically.
Recorded copies whose input never reached the agent, including a refused retry
after session replacement, also remain unprunable and count toward the limit.
They require manual inspection rather than guessing that delivery occurred.
If enough space cannot be reclaimed safely, subsequent files are skipped and
the input still reaches the agent with the reasons. There are no new config
keys. A replacement session of the same thread may receive the existing copy;
its delivery confirmation marks that original copy, without changing ownership.
Public input/answer events carry only the generated copy name; the agent's input
carries its full local path. Remote workers receive a named skip without a fetch:
daemon-local copies are not worker transfers. Confined sessions, earlier messages
and quoted-message files are left for #891.
Attachment annotations are free text. Answer an exact-choice question separately
from attached files so its choice label is not combined with those annotations.


## Worker resident configuration

`hataori worker init|run` uses an explicit separate worker root and never loads
this instance configuration or uses `HATAORI_ROOT`. Its private
`config/worker.json` lists locally installed agent/configuration profiles;
`settings`, optional `config_dir` and `no_project_settings` are local operator
choices. Worker adapters ignore ambient `pass_env` for probes and launches.
See [Worker resident](worker-resident.md) for the exact schema, explicit
installation binding, user-service templates, recovery behavior and limits.
Workspace registration and main routing use the worker workspace capability.
See [First Linux worker](first-worker.md) for the combined setup. macOS worker
support remains unavailable pending #969.

## Worker SSH transport configuration

The worker SSH library maps existing `machines[].ssh`, `machines[].root` and
pinned installation bindings to a shared private Unix forward. The daemon
configures it from those shipped fields; there is no separate transport CLI.
The library requires an explicit private connection run directory, system
OpenSSH and context-aware receiver-owned inventory/recovery callbacks. It uses
operator keys/configuration for authentication, with strict host-key checks,
noninteractive bounded connection attempts, agent/X11 forwarding disabled and
no credential/config writes. It never launches an agent or service through SSH.
See [Worker SSH transport](worker-ssh.md) for the exact API mapping, timing bounds,
readiness/failure categories, tested isolated Linux/macOS scenarios and limits.
Worker workspace operations and placement use this transport; actual macOS worker
runtime support is still gated by #969.

## Worker workspace and transfer configuration

The optional worker-only `workspaces` object in `config/worker.json` contains
`machine` and `main_machine` (canonical physical identities, independent of
installation bindings), `repositories` (opaque IDs to worker-local addresses),
`roots` (canonical
machine/path catalog), `roots_complete`, exact `proof_destinations` declarations
`retention_seconds` (zero disables purge) and `check_timeout_seconds` (the
removal check's limit, two minutes when zero). It never belongs in the main
instance configuration. Empty configuration refuses clone and independent
removal proof; it does not discover or adopt directories.
See [Worker workspaces and session files](worker-workspaces.md) for the schema,
canonical identity/root trust boundary, independent-destination restrictions,
crash/acknowledgment/retention behavior and tested file/journal limits. Transfers
use session handles, 64 KiB chunks and an 8 MiB per-file maximum; retained receipt
capacity can limit later uploads without blocking unrelated operations.
Main routing/placement uses the same registered worker handles; macOS runtime
support remains gated by #969.

## Machine session I/O

Worker protocol 1.2 adds resident reads, retained source handles, codec metadata,
owner attachment and same-directory run rebinding. Public protocol 3.44 adds
`AttachWorker` and the `machine` / `io_paused` summary fields. Local
`Attachment.socket` and `Limits` semantics are unchanged: `Limits` remains the
local agent summary, while worker windows stay separately sourced by machine,
agent and login configuration in storage. They are never summed as quota.
Remote login is optional and is not relayed by this implementation.

Obtain the main's stable registration ID with
`hataori worker main-id --root MAIN_ROOT` after initializing the main. This
reads an existing database only. Initialize a separate worker root with that
ID as described in [worker-resident.md](worker-resident.md), install compatible
binaries manually, and enter the resulting worker ID in `machines[].installation`.
The main uses the configured SSH alias and existing local OpenSSH authentication;
no bot/forge/supervisor credential is copied to the resident.

The combined setup and recovery path is documented in
[First Linux worker](first-worker.md), with isolated acceptance evidence in
[the first-worker gate](notes/first-worker/README.md). The isolated fixture
also verifies [owned SSH cleanup](notes/first-worker/cleanup.md) across main
SIGKILL/restart and failed tests; these checks add no configuration field or
actual OS reboot/macOS worker runtime evidence.
Retained history currently has a 64 MiB per-run budget and at most 128 sources;
exhaustion pauses the session rather than discarding codec reconstruction bytes.
A read step commits a source's complete lines in batches of at most 64 MiB,
drained before later hooks are decoded; a longer backlog commits that prefix
and reads on at the next step. A single line over 64 MiB cannot be read: the
session ends with an `io_error` naming the source and offset. When that line is
a Codex agent's answer to resuming its conversation, a new session with a new
conversation starts in the same workspace instead, as when the agent no longer
has the conversation.
An owner attachment uses its own connection and ends visibly on loss; it never
replays raw keys. Its connection checks only its pinned run; other sessions
can start without invalidating it. One encoded worker input action is limited
to 64 KiB including adapter/paste framing. An oversized accepted input reports
an immediate size error and one visible `not delivered` outcome. Its codec
explicitly retires that input, including steering input during another turn;
restart never retries it. Actual macOS user-session, login/Keychain and sleep/wake support
remains gated by #969; isolated fixture tests are not that runtime evidence.

## Worker absence and held actions

`machine_away_grace` is a positive duration up to `1h`, default `30s`.
A transport failure blocks placement/dispatch immediately, even during this
grace. The first failure time/reason persists across main restarts. Binding or
protocol refusal records away immediately. Availability overlays last known
session state; disconnected turns are not declared ended or currently running.

Accepted worker input, named stops and original-request answers wait durably
on the main in thread order, with one notice per thread/absence. A pending stop
has stopped nothing. Recovery verifies identity/version/inventory, drains
retained output, reconciles original receipts and current waiting hooks, then
rechecks current person/scope/configuration before dispatch. Stale stops and
expired/withdrawn answers refuse visibly. Close/reopen/removal/attachment refuse
while unchecked. Unknown hosts retain their slots; work never moves machines.
Main delivery/start/idle/background/cleanup deadlines exclude absence/catch-up;
worker-side hook deadlines still run. Local-only defaults remain unchanged.

These behaviors are tested with isolated resident/fake-agent fixtures and CI.
They do not establish actual macOS worker sleep/login-session runtime support.

## Error report offers

`report_offers` is an instance-level boolean, default `true`. A failure that
has a report draft offers it privately to the instance owner through a linked
chat front end. Set `"report_offers": false` to disable these notices; the
read-only `hataori report THREAD --root DIR` command still works. With the default empty tracker destination, no report is
submitted automatically. See [owner report offers](report-offers.md) for
recipient, deduplication, delivery and new-front-end requirements.

| Key | Type | Default | Meaning |
| --- | --- | --- | --- |
| `report_dsn` | string | `""` | HTTPS Sentry-compatible DSN, supplied by the operator. Empty means no tracker, no new sending buttons, and no sending. There is no built-in destination. Invalid DSNs stop configuration loading without echoing the value. |
| `report_privacy_note` | string | `""` | Optional notice of up to 500 characters, shown beside the destination host and agent-quota disclosure. For retention and deletion information; never sent in an event. |

A configured destination offers **Summarize and send**, **Summarize and send
(always)** and **Don't send**. No tracker offer state includes a GitHub issue
link. With no destination, the original **Review issue draft** link remains;
`hataori report` still prints the draft and its URL. Always applies to
new groups created after consent; **Stop sending automatically** clears it.
Consent is durable and specific to the owner and exact destination. Changing
the destination requires a fresh choice. `report_offers: false` also disables
tracker choices and automatic sending; the CLI never submits to a tracker.

Events contain only draft title/reason, version/OS/architecture/adapter/CLI
version/operation tags, state/date, a validated fact-derived summary, the existing grouping
fingerprint and a random event ID. They omit private thread/chat/user identities,
links, repositories, paths, raw conversation, configuration and credentials.
Twenty attempts per rolling hour are allowed across the instance. HTTPS sends
have a ten-second timeout and no redirects or retries; uncertain deliveries
remain claimed across restart. See [sending failure reports](error-reports.md#optional-tracker-delivery)
for the complete field list, summary privacy boundary and receipt behavior.

## Optional chat history reads

The Discord driver implements `surface.ThreadLister` and `surface.MessageReader`
(#886). These are driver capabilities and add no configuration keys. A driver
without the corresponding interface cannot perform that read; the fake driver
implements neither.

Thread listing reads one channel's public active or public archived threads per
query. Private threads never appear in those lists. Cursors for active threads
are thread ids; archived cursors are archive timestamps. Treat both as opaque
and reuse them only for the same channel and query kind. Archive continuation
inherits [Discord's timestamp-only before filter](https://docs.discord.com/developers/resources/channel#list-public-archived-threads);
it cannot distinguish equal archive timestamps across a page boundary.
History reads accept
before, after, or the last 1–100 messages, return them chronologically, and keep
pagination moving past omitted system notices. Public thread type is reported
on both paged and single-message reads. The Discord driver refuses private threads and
unsupported conversation types before reading any messages, even when its bot
account can see them. Supplying a private thread id directly does not grant access.
Files and forwarded files are metadata only: no content is fetched. Own posts
retain their conversation and message id so the caller can identify their link;
the driver does not know work-thread numbers.

Discord's type-21 thread-starter notice is omitted as a service notice. For a
thread opened from a message, its opening post remains in the parent channel:
read that individual message there, using the thread id as its message id.

These capabilities grant no caller access and are not exposed by the control
socket or supervisor tools in this step. Authorization and context delivery are
separate work (#888, #889, #894). The control protocol remains unchanged.

Reads use the same identity check and rate limiter as other Discord REST calls.
Service errors retain their status, code and reason; a missing conversation
matches `surface.ErrGone` and a permanent refusal matches `surface.ErrRefused`.
History errors do not instruct consumers to discard their cursors.
Discord silently returns an empty message list without Read Message History;
an empty result is therefore checked with a
single-message read. If a cursor's post was deleted, a different last-message id
is probed once; a permission refusal never triggers that fallback. If no message
can be named or the checks fail, the read returns an error rather than reporting
an empty history. This also conservatively
refuses a truly empty conversation whose history permission cannot be verified.

## Stored scopes for unlisted channels

A stored scope keeps its client, channel, opaque key and creation time in
the database. The key is the channel's exact id, and is never decoded as another
scope or directory. All configured keys are permanently claimed, including keys
with no threads. Retained history and supervisor directories reserve their keys
too. A key collision, an existing directory or an uncertain directory check makes
no scope and logs one line; existing files and threads are untouched.

When an unlisted stored scope's client is still configured, startup restores its
fixed policy: only the instance owner, no repositories or forge, `watch`, its own
shared supervisor directory, 6 turns and 5 sends per hour, 500,000 tokens per day,
and 3 open reminders. Other settings use their normal defaults, including the
instance progress-publication default. It has
conversations but no own supervisor thread. A wake without a home is dropped and
logged once; an old own thread is never used as a fallback. Restoration does not create new scope identities or enable an automatic
scope-creation trigger.

Listing that key in `scopes` applies the configured people, autonomy and other
settings, without changing its key, threads, directory or stored identity. Removing
it restores the fixed policy. `enabled: false` disables the configured scope as
usual. Listing its key for a different client refuses startup and names both
clients. Removing its client leaves its threads under the existing removed-scope
rules until the client is configured again.

Orders and ordinary starts in an unlisted stored scope are refused, including
starts approved from earlier proposals. The host's local command-line connection
retains its ordinary-start permission; dashboard, chat and plugin connections do
not receive it. Bots and webhooks supply no input to an unlisted scope, even if an
id appears in the people configuration. The dashboard labels the stored policy
as not listed (`Scopes.unlisted`, protocol 5.1). An unlisted channel with no
stored scope behaves as before.
