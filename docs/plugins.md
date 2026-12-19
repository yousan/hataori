# Plugins

A plugin is a separate program, in any language, that adds to what hataori does without changing it ([design, section 7.3](design/overview.md#73-plugins)). It talks to the daemon over the control socket ([protocol.md](protocol.md)). The operator lists it in the instance's config ([configuration.md, `plugins[]`](configuration.md#plugins)); this file is for the plugin's author: how to write one, its manifest, how it runs, and what it is sent.

The daemon checks each plugin's manifest and config entry when it starts, then runs the plugins (below). The core calls the input hook points and the chat front end the outbox point (below, [protocol.md, Requests the daemon sends](protocol.md#requests-the-daemon-sends)).

## Writing a plugin

[`examples/plugins/marker/`](../examples/plugins/marker/) is a complete plugin in Python 3 with its standard library only: one executable and its manifest. It does each step below, and its tests run it against the daemon. The steps, in any language:

1. **The manifest**, `hataori-plugin.json` next to the executable (below): its id, its version, the protocol it speaks, and what it asks for.
2. **Connect** to the Unix socket in `HATAORI_SOCKET` (How a plugin runs, below) and send the hello with the protocol version the plugin speaks and the token in `HATAORI_TOKEN`: `{"version":"3.19","token":"…"}`. The daemon answers with its own hello. One with `error` refuses the connection, and a daemon of another major version refuses too ([protocol.md, Connection](protocol.md#connection)).
3. **Call operations** on that connection: one JSON object per line, numbered by the plugin, answered in any order. For example `{"id":1,"op":"Threads","args":{"filter":{}}}` is answered `{"id":1,"result":[…]}`, and a call the grant lacks is answered with the error code `forbidden`.
4. **Answer the daemon's requests** on the same connection: a line with `op` is a request, numbered by the daemon. Answer each with its `id`: `hook` with a `HookAnswer`, `plugin_started` and `plugin_stopping` with an empty result. Answer a request the plugin does not know with the error code `not_supported`, as the protocol requires; for a hook that is a failure of the handler ([protocol.md, `hook`](protocol.md#request-hook)). Answer each request without waiting for the others: a slow one must not hold up the rest.
5. **Read events on a connection of its own**: a hello, then `{"id":1,"op":"Events","args":{"filter":{},"after":<position>}}`. The daemon answers `{"id":1}`, then sends one line per event, `{"id":1,"event":{…}}`, the stored ones first, then one of kind `caught_up`, then new ones as they are written. Keep the `pos` of each event once it is handled, in `HATAORI_PLUGIN_STATE`, and read after it at the next start, so a restart misses no event. A plugin that stops between handling an event and keeping its position handles it again after a restart; to handle each event exactly once, keep the position with what the plugin did in one write, or let what it did say how far it got, as the example's `record` does. A line with `op` that comes before the stream's first answer is a request the daemon sent before it read `Events`: skip it, unanswered.
6. **Exit when a connection breaks**, or connect again. hataori starts a plugin that exits again after a backoff, with a new token.

What the plugin writes to its standard output and error goes to the daemon's log. Its settings, the config entry's `settings`, are in the file `HATAORI_PLUGIN_SETTINGS`.

### Without `conversation`

A plugin without the `conversation` grant gets no text written by a person or an agent:

- events come without each field that [protocol.md](protocol.md#events) marks as text, such as the `text` of `input`, `answer` and `text` events, the question and choices of `request`, the `before` and `after` of `input`, a `state`'s `detail`, a `file_out`'s `caption`, the `text` of `post_sent` and the `reason` of `post_cancelled` and `post_refused`;
- `Threads` and `Thread` leave out thread titles and names, the last line and `recent` output, and the text and choices of open requests, and `Thread` the reasons of cancelled and refused posts;
- `hook` requests come without `text`, so a handler can stop an input or a post, or add text at `before_prompt_build`, but not read it;
- `Terminal` and `HostScreen` are refused.

It still gets the thread numbers, scopes, links, states, turns, usage and the events' fields that are not text, so it can count, time and gate.

### From OpenClaw

A hataori plugin has OpenClaw's shape: a manifest, then hooks. OpenClaw's hook names keep their meaning where hataori has the same point. An OpenClaw plugin's code runs in the Gateway's process; a hataori plugin is a separate program that talks over the socket, and is checked like any client.

| OpenClaw | hataori | Kind |
|---|---|---|
| `before_agent_run` | the hook point `before_agent_run` | gate |
| `before_prompt_build` | the hook point `before_prompt_build`: text before and after the input | modify |
| `message_sending` | the hook point `message_sending` | modify, gate |
| `message_sent` | the event `post_sent` | observe |
| `session_start` | the event `thread_created` | observe |
| `agent_end` | the event `turn_ended` | observe |
| `after_tool_call` | the event `tool_ended`, the closest | observe |
| `gateway_start` | the request `plugin_started`, told to the plugin itself | observe |
| `gateway_stop` | the request `plugin_stopping` | observe |
| `inbound_claim`, `before_dispatch` | none yet: claim hooks come later | |
| `allowConversationAccess` | the manifest's and the config's `conversation` | |
| `registerChannel`, adapters, chat commands | not in this version | |

Observe hooks are events read from a position, with no separate mechanism: name their kinds in the manifest's `events`. hataori also has events OpenClaw has no hook for, such as `turn_started`, `tool_started` and `request`.

## What a plugin's connection may do

A plugin's connection is bound, by its token, to a caller made from its grant: what the manifest asks for and the config grants, and nothing more. The core refuses any other operation with `forbidden` and one log line naming the operation, the scope and the plugin. Events of kinds it was not granted are left out of `Events`, `ThreadEvents` and `Thread`; positions are the instance's own, so a plugin that reads again after the last position it kept misses no event of its kinds. `Threads` and `Thread` still summarize a thread's state, such as its turns, usage and open requests, whatever kinds were granted. Without the `conversation` grant the text is left out of what it reads, and `Terminal` is refused.

This binds a plugin that connects with its token. It is not confinement: a process of the daemon's OS user, as a plugin is, can change the config and read the state directory, and a connection without a token from that user is the owner's. To confine a plugin, run it as another OS user. A guard catches a plugin that forgot its token: a connection without a token from a process in the process group of a plugin hataori started is refused, with a log line naming the plugin, and so is a `hataori` command the plugin starts. A process can leave its group, and the guard knows only the plugins the daemon started in its current run, so it is against mistakes, not a boundary.

A plugin calls as the id `plugin:<id>`. Its `Start`, `Send`, `Answer`, `Stop` and `Link` are refused like a guest's unless the operator lists that id under a person of the config and that person in the scope's `people` ([configuration.md, `people[]`](configuration.md#people)), as for a supervisor. `AskInterrupt` is refused in this version whatever the grant: a plugin has no thread to ask in.

`DeferredSend` is never granted to plugins, in either manifest or config. Durable
management sends require the daemon's supervisor-only authority and budget path;
an operation name or a forged grant cannot acquire that capability.

### Operations no plugin is given

No plugin gets these operations, whatever its manifest and its config say. A manifest or a config entry that names one in `operations` is refused with one line naming the key; a grant made otherwise still leaves them out.

| Operation | Why |
|---|---|
| `DashboardSetup` | The dashboard's setup. |
| `SignInLink` | The dashboard's sign-in. |
| `HostTerminals` | Reads the terminals on the host. |
| `HostScreen` | Reads a terminal on the host. |
| `HostView` | Reads a terminal on the host. |
| `OperateHost` | Types into a terminal on the host. |
| `HostKeys` | Types keys on an `OperateHost` stream. |
| `End` | Ends an `OperateHost` stream. |
| `AttachTerminal` | A terminal attached to an agent reaches the agent past the core's checks. |
| `AttachWorker` | The same as `AttachTerminal`, on a worker. |
| `Close` | Ends a person's work. |
| `Remove` | Deletes a person's work. |
| `Reopen` | Brings back a person's work. |
| `TakeIn` | Takes in a window a person started. |
| `Release` | Lets such a window go. |
| `Forge` | Reads a forge with the forge's token: only a supervisor's connection does. |
| `Remind` | Sets a reminder: only a supervisor's connection does. |
| `Files` | Reads or writes the files of a supervisor's directory. |
| `Trust` | Trusts the files a start-up dialog named, which lets a repository run commands. |
| `Untrust` | Withdraws that trust. |
| `StartWithoutSettings` | Answers such a dialog otherwise, which a person does from chat. |
| `DeferredSend` | Durable management sends need the daemon's supervisor-only grant (above). |
| `SwitchAgent` | Ends a person's thread's session and starts the next one on another agent. |
| `HostStatus` | The local host's status needs the daemon's supervisor-only grant. |
| `PluginViews` | Owner-only dashboard views. |
| `PluginView` | Owner-only dashboard views. |

## How a plugin runs

hataori starts each plugin that is not `external` as a child process when the daemon starts, once the control socket listens.

- **Before each start**, the manifest's `protocol` must have the daemon's major version and a minor version no higher than the daemon's, and the executable's SHA-256 must be the config's `sha256`. If either does not hold, nothing starts and one log line names both values (both versions, or the expected and the actual hash).
- **The file that runs is the one that was hashed.** hataori reads the executable once into memory, hashes those bytes, and writes them to a new file, under a new name at each start, in a directory of its own, `state/plugin-run/<id>/` (mode 0700). That file is the one it starts. A file put in the executable's place after it was read does not run before the next start, which hashes it again. This guards the configured path, not the daemon's own files: a process of the daemon's own user can change those as it can the config.
- **What runs is that copy**, in the executable's directory as its working directory. A binary gets its configured path as its first argument. A script finds its interpreter through its `#!` line as usual, but the interpreter gets the copy's path, so the script's own path, its directory, and what is found next to it through them (Python's `sys.path[0]` and `__file__`, Node's `require("./x")`, `$(dirname "$0")`) are the copy's. A plugin is therefore one file. A plugin that needs files next to it finds them through its working directory.
- **The environment** has, of the daemon's own environment, only `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`, `LANG`, `LC_ALL`, `LC_CTYPE`, `TZ`, `TMPDIR`, `XDG_RUNTIME_DIR` and `XDG_CONFIG_HOME`, as an agent does. hataori adds:

  | Variable | Value |
  |---|---|
  | `HATAORI_SOCKET` | The control socket's path. |
  | `HATAORI_TOKEN` | The token of this start. Present it in the hello ([protocol.md](protocol.md)); it binds the connection to the plugin's grant. It is revoked when the plugin exits, and a new one is issued at the next start. |
  | `HATAORI_PLUGIN_ID` | The plugin's id. |
  | `HATAORI_PLUGIN_STATE` | Its state directory, `state/plugins/<id>/` (mode 0700), kept across starts and restarts of the daemon. Keep the event position here. |
  | `HATAORI_PLUGIN_SETTINGS` | A file holding the config entry's `settings`, a JSON object, written again at each start. |
  | `HATAORI_PROTOCOL` | The control protocol the daemon speaks, such as `3.12`. |
  | `HATAORI_PLUGIN_RUN` | A random value, new at each start, that marks the processes of this start; keep it in the environment of what the plugin starts, so that a next daemon can tell them (Stopping, below). |

  The plugin also starts with file descriptor 3 open on its run's mark, an empty file that marks the processes of this start too; leave it open in what the plugin starts (Stopping, below).

- **Output.** What the plugin writes to its standard output and standard error goes to the daemon's log, a line at a time. Each line is marked with the plugin's id and cut at 4096 bytes; a longer line is logged as soon as 4096 bytes of it came. The plugin's token is shown as `[token]`.
- **Restarts.** When a plugin exits, its token is revoked and its connections close. It starts again after 1 second, then 2, 4 and so on, up to 1 minute. A plugin that exits 5 times within 10 minutes stays stopped until the daemon restarts, and so does one whose hash or protocol does not hold. The owner then gets one direct message, in the conversation of the login alert, and the log has one line. While it stays stopped, also across restarts of the daemon, the owner is not told again. A run that has lasted 10 minutes ends the outage, while it runs. If the owner cannot be reached, telling is tried again until it succeeds or the daemon stops.
- **Stopping.** When the daemon stops, each plugin it started is first sent `plugin_stopping` (below) and has 10 seconds to answer; then it gets SIGTERM, and after 10 more seconds SIGKILL. Both go to its process group: whatever it started in that group goes with it, and so it does when the plugin exits by itself. What it started outside its group goes too, when its environment still holds the run's `HATAORI_PLUGIN_RUN` or it still holds the run's mark open (below). On Linux the plugin itself, not what it started, is also killed when the daemon dies without stopping it; on macOS it is not. What such a run leaves is killed at the next start of the daemon, before the plugin starts again: each process that runs as the daemon's user, on the same boot, and whose environment holds that run's `HATAORI_PLUGIN_RUN`, a random value recorded before the run started, or that holds that run's mark open for reading. The mark is a file of mode 0 next to the run's record, which no process can open for reading again, so only the run's own processes hold it so: they inherit it as descriptor 3. It is needed on macOS 26, which shows no environment of another process that runs a system executable such as `/bin/sh`. A process that holds neither, or whose environment and open files cannot be read, is never signalled, whatever its process group or pid; so a process the plugin started that cleared its environment and closed descriptor 3 is left. On Linux the process is held by a pidfd from its check to the signal, so a pid given to another process meanwhile is not signalled. macOS has no pidfd: there the process's start time is read again just before the signal, which leaves only the moment between that read and the signal. A run whose processes could not all be looked for keeps its record, and is looked for again at the next start.
- **An `external` plugin** is not started. The token in its `token_file` is bound to its grant when the daemon starts, and the program connects with it by itself. A connection with any other token is refused, and the log does not show the token. Two token files that hold the same token stop the daemon's start, naming both keys.

## The manifest

The manifest is `hataori-plugin.json`, in the same directory as the plugin's executable. hataori reads it when the daemon starts, without running the plugin. It says what the plugin is and what it asks for; the operator's config grants some or all of it, never more.

- It is one JSON object in a regular file of at most 1 MiB.
- Unknown keys are refused, a `null` value is refused (inside `config` it is kept), and spaces around string values are ignored.
- An error stops the daemon's start with one line that names the config entry, the manifest and the key.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `id` | string | required | The plugin's name: a lowercase letter, then lowercase letters, digits and `-`. The config entry's `id` must be the same. |
| `version` | string | required | The plugin's version, as its author writes it. hataori does not interpret it. |
| `protocol` | string | required | The control protocol it speaks, `"<major>.<minor>"`: the major version, and the lowest minor version it needs, such as `"3.0"` ([protocol.md, Versions](protocol.md#versions)). |
| `operations` | array of strings | empty | The control operations it calls, by their names in [protocol.md](protocol.md#operations), such as `Threads` and `Events`. The [operations no plugin is given](#operations-no-plugin-is-given) are refused. |
| `events` | array of strings | empty | The event kinds it reads, by their names in [protocol.md](protocol.md#events), such as `turn_started` and `turn_ended`. These are the observe hooks. |
| `hooks` | array | empty | The hook points it handles, one object each (below), each point once. |
| `conversation` | boolean | `false` | Whether it needs message text: inputs to the agent, the agent's text, outgoing posts and thread titles. Without it, and without the operator's grant, what the plugin gets has the text left out. |
| `config` | object or boolean | none | A JSON Schema for the plugin's settings, for people and tools. hataori keeps it as written and does not check the settings against it; the plugin checks its own settings. |
| `dashboard_views` | array | empty | At most eight owner-only structured-data views (below). Publishing requires an explicit matching config grant; it adds no operation or conversation permission. |

### `dashboard_views[]`

Each view declares `id` (a unique registry name, at most 64 bytes),
`title: {en, ja}` (both nonempty plain labels, at most 256 UTF-8 bytes each),
and `audience: "owner"`. Other audiences and markup/script fields are refused.
Optional `metrics` contains at most 32 `{id, title: {en, ja}}` descriptors,
allowing the dashboard to offer supported metric choices without core-specific
collector code. A descriptor is metadata, never an executable chart or query.
Metric IDs are at most 64 lowercase ASCII letters/digits/underscore/dot/hyphen,
starting with a letter. No descriptor means the empty metric requests a default.
The exact data contract and current implementation stage are in
[plugin-dashboard-views.md](design/plugin-dashboard-views.md).

### `hooks[]`

| Key | Type | Default | Meaning |
|---|---|---|---|
| `point` | string | required | One of the hook points below. |
| `priority` | integer | `0` | Handlers on one point run one after another by priority, higher first, and then in the config's order. |
| `timeout` | duration | `"15s"` | How long its handler has, a positive Go duration such as `"5s"`. The operator's config can change it. |

### Hook points

| Point | Kind | Where | When a handler fails or times out |
|---|---|---|---|
| `before_agent_run` | gate | before input from `Start` or `Send` reaches the agent; may stop it, with a reason the thread shows | the input is blocked |
| `before_prompt_build` | modify | at the same point; may add text before or after the input | the handler is skipped |
| `message_sending` | modify, gate | before a post is sent to the chat; may rewrite its text or cancel it | the handler is skipped |

The operator can change the failure policy per plugin and point (`on_failure` in the config).

### How a hook is called

Since protocol 3.16. At a point, the daemon sends a `hook` request to each plugin whose grant has the point and the thread's scope, one after another: by priority, higher first, then in the config's order. Each gets the text as the one before left it, and answers `continue`, `continue` with a new `text` where the point may change it (`message_sending`), `continue` with text to add in `before` and `after` where the point may add it (`before_prompt_build`, since protocol 3.18), or `stop` with a `reason` where the point may stop it. Without the `conversation` grant the request has no text.

A handler fails, and its policy (`block` or `skip`) applies, when:

- it does not answer within its timeout, 15 seconds unless the manifest or the config says otherwise;
- its plugin is not connected, while it starts, starts again or stays stopped: so by default a `before_agent_run` handler blocks input in its scopes until the plugin is back. An operator who prefers that work goes on sets that plugin's `on_failure` to `skip`;
- its connection closes before it answers;
- it answers with an error, `not_supported` too;
- its answer is one the point does not allow, such as `stop` or `text` at `before_prompt_build`, or, at `message_sending`, a `text` with nothing in it for a post without files. A handler that wants nothing posted answers `stop`.

### The input points

Since protocol 3.18 the core runs `before_agent_run`, then `before_prompt_build`, inside each `Start` and `Send`, before it accepts the input ([protocol.md, `Start`](protocol.md#operation-start)):

- **A stopped input is refused** with the error code `stopped`, which names the plugin and the reason, and nothing of it is kept: no thread, chat thread or workspace for a `Start`, no `input` event for a `Send`. In chat, the trigger of a stopped `Start` gets one reply naming the plugin and the reason, and a stopped message in a thread gets one line, as a reply to it. The core logs the stop once, besides the dispatcher's line for each call; neither has the text or the reason.
- **Text `before_prompt_build` adds** reaches the agent around the input, each part on lines of its own. Each handler sees the input with what the handlers before it added, and adds around that. The `input` event keeps the input as it was given in `text`, which is what the other links of the thread show, and the added text in `before` and `after`, which `hataori events` shows; a session that replaces one that cannot resume gets the earlier inputs with their added text. An answer to an open question runs `before_agent_run` only: it gets no added text, but can be stopped.
- **A supervisor's wake** that a plugin stops is dropped, and the next turn end wakes it with what came since; one blocked by a handler's failure is tried again until the plugin is back.
- **A key accepted before runs no hook**, so a `Start` or `Send` given again, after a restart too, calls no handler twice, and input that was accepted before a restart reaches the agent as it was then, with its added text.
- The caller waits for the handlers: at most their timeouts.

The daemon sends hook requests on the plugin's oldest connection that is still open and is not a stream: open a connection for requests first, and follow events on others. The project's Go client answers them with the handler given to `wire.DialTokenHandler`. When a plugin connects while it had no connection open, the daemon sends it `plugin_started` with its grant; before hataori stops a plugin it starts, it sends `plugin_stopping`, and SIGTERM follows when the plugin answers or after 10 seconds. Each call is logged with the plugin, the point, the thread and the outcome, never with text or a plugin's reason.

### The outbox point

Since protocol 3.19 the chat front end calls `message_sending` before it posts a message of a thread, and before an edit that changes the text a post shows, as the post or its last edit left it ([protocol.md, `hook`](protocol.md#request-hook)). The progress line's edits are hooked like any other; when they are made is not changed. Lamps, deletes and edits that keep the text are not hooked.

- **A rewrite** (`continue` with `text`) is what is posted. The same message in the thread's other links is posted with the same text, and the plugin is called once for it.
- **A cancel** (`stop`) posts nothing in its place. The message stays in the outbox with the plugin and the reason, and the messages behind it go on. `hataori thread <number>` lists it under `cancelled`, and a `post_cancelled` event records it. A reply to a cancelled message is posted without the reply; an edit or a lamp on it is dropped.
- **Stored before the post.** What the handlers made of a message is stored with it before it is posted, so a message posted again, after a restart too, is not hooked again. A daemon that stops while a handler is called calls the handlers again for that message.
- A message of a thread's link is called with the thread's number and scope. A message with no link in a scope's own channel or one of its chat threads, such as the reply to a trigger or to a command, is called with that scope and no thread. A direct message is not hooked.
- **`skip` lets text out.** While a handler whose policy is `skip` fails, or its plugin is not connected, messages go out as they are. That includes an edit that rebuilds a post's text from the event, such as a question's "Answered" line, so text the plugin rewrote in the first post can come back. A plugin that must not let text through sets `on_failure` to `block`.
- **`post_sent`** is the event of a message posted in a link of a thread, written once per message in the transaction that marks it posted. It carries the link, the event and part it shows, the chat service's message id, and the text for a plugin with the `conversation` grant. The daemon writes it only while a plugin of the config is granted the event kind `post_sent`.

## An example

The example plugin's manifest is [`examples/plugins/marker/hataori-plugin.json`](../examples/plugins/marker/hataori-plugin.json). Another, for a plugin that reads posts before they are sent:

```json
{
  "id": "secret-scan",
  "version": "0.3.0",
  "protocol": "3.0",
  "operations": ["Threads"],
  "events": ["thread_created", "turn_ended"],
  "hooks": [{"point": "message_sending", "priority": 100, "timeout": "5s"}],
  "conversation": true,
  "config": {
    "type": "object",
    "properties": {"patterns": {"type": "array", "items": {"type": "string"}}}
  }
}
```
