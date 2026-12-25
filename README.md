# hataori

Run coding agents in parallel from chat.

One chat thread is one agent session, and one agent session owns one working directory.
Start a thread, and an agent gets its own clone to work in. Start ten threads, and ten agents work side by side without stepping on each other.

Chat surfaces (Discord, Slack, Microsoft Teams) and coding agents (Claude Code, Codex) plug into that core.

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

## Getting started

You need a Discord server where you have the Manage Server permission, a git repository, and Claude Code or Codex, installed and logged in. If you have never opened `claude` on this machine, open it once and finish its setup. On Linux (WSL included) or macOS:

1. Install hataori. [Install](#install) has the other ways.

   ```sh
   curl -fsSL https://yousan.github.io/hataori/install.sh | sh
   ```

2. Set it up. In your repository's directory it suggests that repository.

   ```sh
   hataori init
   ```

   It asks for the bot token ([The Discord bot](#the-discord-bot), steps 1 to 3, says how to get one), the channel, the repository and the coding agent, and looks up the rest. When something is missing, such as a permission of the bot, it says what to do and goes on when you have done it. It only reads from Discord, and writes two files at the very end: `config/hataori.json` and `config/discord-token` in `~/hataori-instance`, or in the directory you name with `--root`.

3. Run the command it prints, `hataori run --root ...`, and leave it running.

4. Write the message it prints in the channel. Type `@` and pick the bot from the list Discord shows; its name typed as plain text calls nobody. hataori opens a thread on it, and the agent answers there.

If something does not work, `hataori init --check --root ...` looks at the same things again, says what to fix, one line each, and changes nothing.

Without a terminal, `hataori init` asks nothing: put the bot token in `$HATAORI_DISCORD_TOKEN` or in a file named with `--token-file`, and give `--channel` and `--repo`.

### Install

On Linux (WSL included) or macOS, on amd64 or arm64:

```sh
curl -fsSL https://yousan.github.io/hataori/install.sh | sh
```

It downloads the latest [release](https://github.com/yousan/hataori/releases), checks its SHA-256 and puts `hataori` in `~/.local/bin`. It needs neither Go nor `sudo`, and edits none of your shell's files: when that directory is not on your `PATH`, it prints the line to add. Run it again to update. To choose the version or the directory:

```sh
curl -fsSL https://yousan.github.io/hataori/install.sh | HATAORI_VERSION=v0.1.0 HATAORI_INSTALL_DIR="$HOME/bin" sh
```

Or build it from source, with Go 1.27.4 or later (from [go.mod](go.mod)):

```sh
git clone https://github.com/yousan/hataori.git
cd hataori
go build -o hataori ./cmd/hataori
```

Then move `hataori` to a directory on your `PATH`, or write `./hataori` in the steps below.

### Requirements

- Linux or another Unix. hataori runs agents on pseudo-terminals and talks to them over Unix sockets.
- `git` on `PATH`. Repositories are cloned with prompts switched off, so private ones need credentials that work without a prompt (an SSH key, a credential helper).
- At least one coding agent, installed and logged in as the user that will run hataori. You need only the ones your `hataori.json` configures under `adapters`:
  - For the `claude-code` adapter: Claude Code installed as `claude` on `PATH` (or its absolute path in `adapters.claude-code.command`). Check with `claude auth status`. Open `claude` once as well and finish its first-run setup: until then no thread can start, even when the login is there. A Codex-only instance does not need Claude Code.
  - For the `codex` adapter: the Codex CLI on the `PATH` of the user that runs the daemon (or its absolute path in `adapters.codex.command`). Check with `command -v codex`, `codex --version` and `codex login status`.

  hataori uses whatever login the CLI has; it never handles the login itself.
- On WSL: `command -v codex` must print a Linux executable, not a path under `/mnt/` (such as `/mnt/c/...`). A Windows install can come first on `PATH` there and fails when hataori starts it, for example with `node: not found`. Install the Linux Codex CLI inside WSL, or set `adapters.codex.command` to the absolute path of the Linux one.
- A Discord bot that is in your server, set up as below.

### The Discord bot

`hataori init` needs steps 1 to 3 from you. It checks steps 4 and 5, and shows the page to open when one is missing.

1. Open the Developer Portal, https://discord.com/developers/applications, and log in with your Discord account. hataori takes requests from the account that owns the bot.
2. Press **New Application**, give it a name, and create it. The bot gets the same name.
3. Open **Bot** in the menu on the left. Under **Token**, press **Reset Token** and copy the token. Discord shows it only once. Whoever has it controls the bot, so do not post it anywhere.
4. On the same page, under **Privileged Gateway Intents**, switch on **Message Content Intent** and press **Save Changes**. The other intents hataori uses need no switch.
5. Add the bot to your server. Open this link with your application's id in it (**General Information**, **Application ID**):

   ```
   https://discord.com/oauth2/authorize?client_id=<application id>&scope=bot+applications.commands&permissions=309237744704
   ```

   The page lists only the servers where you have the **Manage Server** permission. For another server, ask somebody who has it there to open the link. The link asks for the permissions the bot needs in the channel it serves, and no other: View Channel, Read Message History, Create Public Threads, Send Messages in Threads, Attach Files, Add Reactions.
6. To call the bot in the channel, type `@`, begin its name, and pick it from the list that Discord shows.

### Setting it up by hand

This makes what `hataori init` makes. Set up [the bot](#the-discord-bot) first.

1. Make an instance root. This example uses `$HOME/hataori-instance`; any directory works.

   ```sh
   export HATAORI_ROOT="$HOME/hataori-instance"
   mkdir -p "$HATAORI_ROOT/config"
   chmod 700 "$HATAORI_ROOT/config"
   ```

2. Put the bot token in a file in `config/`:

   ```sh
   printf '%s\n' '<bot token>' > "$HATAORI_ROOT/config/discord-token"
   chmod 600 "$HATAORI_ROOT/config/discord-token"
   ```

3. Write `$HATAORI_ROOT/config/hataori.json` and `chmod 600` it. Switch on Developer Mode in Discord's settings, then copy the ids from the context menus of your account, the channel and the bot. `ada` stands for you: any name does, the same in both places.

   ```json
   {
     "owner": "ada",
     "people": [
       {"name": "ada", "ids": ["discord:<your Discord user id>"]}
     ],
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

   To let a webhook post orders, list it under `people` with its id, and add its name to the scope's `people`. Every option is in [the configuration reference](docs/configuration.md).

   To run Codex only, without Claude Code, configure the `codex` adapter alone and name it in the scope:

   ```json
   {
     "owner": "ada",
     "people": [
       {"name": "ada", "ids": ["discord:<your Discord user id>"]}
     ],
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

4. Run the daemon. It stays in the foreground and logs to standard error; run it under your service manager to keep it up.

   ```sh
   hataori run
   ```

5. In the channel, mention the bot to start work:

   ```
   @hataori Read the README and summarise what this project does.
   ```

   With the scope's `repo` set, a call starts a worker in that repository. hataori opens a thread on the message and the agent's replies appear there. Post into the thread to continue. From another terminal, `hataori threads` lists the threads and `hataori events --follow` shows the turns as they start and end.

The trigger-word order still works: `!hataori repo:https://github.com/<owner>/<repo>.git <request>`. A call can override the default with `@hataori repo:<other> <request>`; leading `agent:`, `model:` and `effort:` options work as in an order. Set `calls: "conversation"` to keep channel calls as supervisor conversations. Calls in existing non-worker threads still go to the supervisor.

Each worker turn starts a quiet status card. It shows the latest plan, current tool and its elapsed time, the step count and turn duration, and a live-terminal link when a dashboard URL is configured. The Stop button uses the same authorization as stopping the turn elsewhere. Updates are coalesced to at most one edit every five seconds; the finished card is one outcome line without a button. Discord progress prose uses subtext (`-# `) while fenced code stays intact. The final answer remains a new reply that pings its sender.

### The dashboard from your own machine

`hataori connect` runs on your laptop and opens the dashboard of an instance on a server you reach by SSH: `hataori connect user@host --root <the instance root>`. It uses your own `ssh`, keeps the connection up and reconnects by itself, and remembers the host for next time. See [the configuration reference](docs/configuration.md#dashboard).

Your laptop gets `hataori` with the [installer](#install) too, or with Go (`go install github.com/yousan/hataori/cmd/hataori@latest`, which puts it in `$(go env GOPATH)/bin`). For a Mac there is also the build CI makes for every run: the `hataori-darwin` artifact of a run on `main` in the repository's Actions tab, `hataori-darwin-arm64` for Apple silicon and `hataori-darwin-amd64` for Intel. A downloaded binary needs `chmod +x`, and macOS may refuse to run it until you remove its quarantine mark (`xattr -d com.apple.quarantine hataori-darwin-arm64`).

## Documentation

- [Configuration reference](docs/configuration.md)
- [Design overview](docs/design/overview.md)
- [Control protocol](docs/protocol.md)
- [Testing](docs/testing.md)
- [Working on hataori](AGENTS.md)
- [Story-point estimation](docs/development/story-points.md)
