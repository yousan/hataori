# hataori

**Three threads. Three agents. One chat.** Post an order in Discord, and hataori opens a thread, gives Claude Code or Codex its own clone of your repository, and brings the pull request back to the same thread. It runs on your machine, with the logins you already have.

[![Three threads in one Discord channel: two Claude Code agents and one Codex agent work at once, one asks how to round, and each opens a pull request](docs/images/run.webp)](https://yousan.github.io/hataori/)

<sub>A recorded run, sped up: three orders, one question, three pull requests in 85 seconds. The chat is redrawn from the log. [Watch the film](https://yousan.github.io/hataori/) · [日本語](https://yousan.github.io/hataori/ja/) · [Set it up](#getting-started)</sub>

- **One thread, one agent, one clone.** Ten threads are ten working directories. Agents never edit each other's files.
- **Agents ask in the thread.** Answer with a button or a message, from any device that runs Discord.
- **Nothing in between.** Orders go from Discord to your machine. There is no hataori account and no hataori server.

An order runs commands on your machine as your user, and by default agents do not ask first. Keep the channel private, and read [what to know before you give it your machine](https://yousan.github.io/hataori/#safe).

hataori is built by giving orders to hataori: of the 1,426 pull requests merged in its first six weeks, at least 949 came out of its own threads ([how that is counted](https://yousan.github.io/hataori/#cloth)).

## Status

hataori runs coding agents from Discord, with Claude Code and Codex adapters. Linux and macOS are covered by CI.

What works today:

- An order in an enabled Discord channel opens a thread, clones the repository into its own working directory, and runs Claude Code or Codex there. Messages in the thread continue the same session.
- Model and effort per order, with defaults per channel and agent.
- Replies in the thread: progress text, the final answer, one live status card per turn, subagent start and end lines, long replies split, and files the agent hands over.
- Questions in the thread, answered by buttons or a message; message status reactions, completion and attention pings, and a Stop button on the status card. Ordinary agent sessions allow permissions automatically by default.
- Access is checked per channel. With a personal subscription login, only the owner and configured webhook, supervisor and plugin automations may act; API-key and third-party logins also allow the channel's configured people. See [Anthropic Consumer Terms](https://www.anthropic.com/legal/consumer-terms), [Claude Code legal and compliance](https://code.claude.com/docs/en/legal-and-compliance), and [OpenAI Terms of Use](https://openai.com/policies/row-terms-of-use/).
- Agent sessions outlive the daemon: a restart does not stop running turns, and messages posted while the daemon was down are run once each, in order, after it starts.
- Idle sessions sleep and resume on the next message.
- When Claude Code is logged out, the owner gets a direct message and can relay the CLI's login code. Codex uses its existing CLI login; hataori does not run a Codex login.
- Discord commands to start, stop and inspect threads, attach chat to an existing thread, and open the dashboard; incoming attachments are handed to the agent.
- Host commands to inspect threads and events, stop turns, attach to or watch a live terminal, and close or reopen threads, over the local control socket.
- A web dashboard with threads, events and live terminals, including access over SSH with `hataori connect`.
- An optional supervisor for a channel, using Claude Code or the verified Linux Codex launch ([requirements](docs/notes/codex-supervisor-1088/README.md)): it watches turn results, keeps notes and reminders, reads repository issues and pull requests, and proposes or takes actions within configured access and budgets.
- External-process plugins with manifests, scoped grants and hooks.
- Workspace removal from the host, with checks that refuse when work could be lost or safety cannot be established; removed workspaces are kept temporarily for restoration. Optional cleanup applies the same checks to closed threads. Nothing in chat removes a workspace.

Not built yet:

- Slack (next) and Microsoft Teams (planned).
- An installer or release binaries; build from source, or use the macOS artifacts from CI.

## Getting started

### Requirements

- Linux or another Unix. hataori runs agents on pseudo-terminals and talks to them over Unix sockets.
- Go 1.27.4 or later (from [go.mod](go.mod)), to build.
- `git` on `PATH`. Repositories are cloned with prompts switched off, so private ones need credentials that work without a prompt (an SSH key, a credential helper).
- At least one coding agent, installed and logged in as the user that will run hataori. You need only the ones your `hataori.json` configures under `adapters`:
  - For the `claude-code` adapter: Claude Code installed as `claude` on `PATH` (or its absolute path in `adapters.claude-code.command`). Check with `claude auth status`. A Codex-only instance does not need Claude Code.
  - For the `codex` adapter: the Codex CLI on the `PATH` of the user that runs the daemon (or its absolute path in `adapters.codex.command`). Check with `command -v codex`, `codex --version` and `codex login status`.

  hataori uses whatever login the CLI has; it never handles the login itself.
- On WSL: `command -v codex` must print a Linux executable, not a path under `/mnt/` (such as `/mnt/c/...`). A Windows install can come first on `PATH` there and fails when hataori starts it, for example with `node: not found`. Install the Linux Codex CLI inside WSL, or set `adapters.codex.command` to the absolute path of the Linux one.
- A Discord application with a bot user:
  - the **Message Content** privileged intent switched on in the Developer Portal (hataori also uses the Guilds, Guild Messages and Direct Messages intents, which need no switch);
  - invited to your server with these permissions in the channel it serves: View Channel, Read Message History, Create Public Threads, Send Messages in Threads, Attach Files.

### From a clean clone to one channel taking orders

1. Build:

   ```sh
   git clone https://github.com/yousan/hataori.git
   cd hataori
   go build -o hataori ./cmd/hataori
   ```

2. Make an instance root. This example uses `$HOME/hataori-instance`; any directory works.

   ```sh
   export HATAORI_ROOT="$HOME/hataori-instance"
   mkdir -p "$HATAORI_ROOT/config"
   chmod 700 "$HATAORI_ROOT/config"
   ```

3. Put the bot token in a file in `config/`:

   ```sh
   printf '%s\n' '<bot token>' > "$HATAORI_ROOT/config/discord-token"
   chmod 600 "$HATAORI_ROOT/config/discord-token"
   ```

4. Write `$HATAORI_ROOT/config/hataori.json` and `chmod 600` it. With Discord's Developer Mode on, copy the ids from the context menus.

   ```json
   {
     "owner": "<your Discord user id>",
     "trigger": "!hataori",
     "idle": "30m",
     "terminal_size": {"cols": 160, "rows": 60},
     "scopes": [
       {"key": "<channel id>", "client": "discord", "enabled": true,
        "repo": "https://github.com/<owner>/<repo>.git"}
     ],
     "drivers": {
       "discord": {"bot_id": "<the bot's user id>", "token_file": "discord-token"}
     },
     "adapters": {
       "claude-code": {}
     }
   }
   ```

   To let a webhook post orders, add its id to the scope's `posters`. Every option is in [the configuration reference](docs/configuration.md).

   To run Codex only, without Claude Code, configure the `codex` adapter alone and name it in the scope:

   ```json
   {
     "owner": "<your Discord user id>",
     "trigger": "!hataori",
     "idle": "30m",
     "scopes": [
       {"key": "<channel id>", "client": "discord", "enabled": true,
        "repo": "https://github.com/<owner>/<repo>.git", "agent": "codex"}
     ],
     "drivers": {
       "discord": {"bot_id": "<the bot's user id>", "token_file": "discord-token"}
     },
     "adapters": {
       "codex": {}
     }
   }
   ```

   With one adapter it is also the default agent, so the scope's `agent` only makes the choice explicit. `terminal_size` is left out because Codex does not run in a terminal. To set the Codex command, sandbox or approval policy, see [`adapters.codex`](docs/configuration.md#adapterscodex).

5. Run the daemon. It stays in the foreground and logs to standard error; run it under your service manager to keep it up.

   ```sh
   ./hataori run
   ```

6. In the channel, mention the bot to start work:

   ```
   @hataori Read the README and summarise what this project does.
   ```

   With the scope's `repo` set, a call starts a worker in that repository. hataori opens a thread on the message and the agent's replies appear there. Post into the thread to continue. From another terminal, `./hataori threads` lists the threads and `./hataori events --follow` shows the turns as they start and end.

The trigger-word order still works: `!hataori repo:https://github.com/<owner>/<repo>.git <request>`. A call can override the default with `@hataori repo:<other> <request>`; leading `agent:`, `model:` and `effort:` options work as in an order. Set `calls: "conversation"` to keep channel calls as supervisor conversations. Calls in existing non-worker threads still go to the supervisor.

Each worker turn starts a quiet status card. It shows the latest plan, current tool and its elapsed time, the step count and turn duration, and a live-terminal link when a dashboard URL is configured. The Stop button uses the same authorization as stopping the turn elsewhere. Updates are coalesced to at most one edit every five seconds; the finished card is one outcome line without a button. Discord progress prose uses subtext (`-# `) while fenced code stays intact. The final answer remains a new reply that pings its sender.

### The dashboard from your own machine

`hataori connect` runs on your laptop and opens the dashboard of an instance on a server you reach by SSH: `hataori connect user@host --root <the instance root>`. It uses your own `ssh`, keeps the connection up and reconnects by itself, and remembers the host for next time. See [the configuration reference](docs/configuration.md#dashboard).

To get `hataori` on a Mac, either build it with Go (`go install github.com/yousan/hataori/cmd/hataori@latest`, which puts it in `$(go env GOPATH)/bin`), or take the build CI makes for every run: the `hataori-darwin` artifact of a run on `main` in the repository's Actions tab, `hataori-darwin-arm64` for Apple silicon and `hataori-darwin-amd64` for Intel. A downloaded binary needs `chmod +x`, and macOS may refuse to run it until you remove its quarantine mark (`xattr -d com.apple.quarantine hataori-darwin-arm64`).

## Documentation

- [Configuration reference](docs/configuration.md)
- [Design overview](docs/design/overview.md)
- [Control protocol](docs/protocol.md)
- [Testing](docs/testing.md)
- [Working on hataori](AGENTS.md)
- [Story-point estimation](docs/development/story-points.md)
