# Acceptance procedure: taking in and releasing a real tmux window

This is the procedure for the live acceptance of #1305: a Claude Code session that a person started in a tmux pane is listed, explicitly taken in, receives one chat order and one supervisor order, reports one prompt typed at the terminal, and is released; then a taken-in pane is closed and the thread resumes the same conversation without losing the fixture's work.

This document is the procedure and a blank evidence record only. Nothing in it has been run against a real bot, provider or tmux session. Executing it, and recording the results, belongs to #1305, in an environment the operator supplies.

## Source revision

Every config key, command, flag, event field and test named here was checked against `main` at commit `a5f1fcd3c08934f34bc528b2b728464b3a694f26`. Before a run, compare the tested commit with this one. If they differ, recheck the [sources](#sources) for changed names or behaviour (for example `git diff a5f1fcd3..<tested commit> -- docs/configuration.md docs/protocol.md docs/design/overview.md cmd/hataori/main.go`) and record the result in the evidence record.

## What this proves, and what it does not

- The fake-agent tests `TestTakeInAWindowAndReleaseIt` and `TestTakeInSendsNothingToTheShell` (`cmd/hataori/e2e_takein_test.go`), and `TestTakenInWindowClosesAndTheThreadGoesOn` and `TestTakenInWindowKilled` (`cmd/hataori/e2e_window_closes_test.go`), run the same steps with a fake agent and a fake chat surface. They are the reference for the steps and their expected results. They are not live proof, and no row of the evidence record may cite them as a live result.
- This procedure does not complete #1305, change its acceptance criteria, or waive its independent reviews, protocol rules, CI gates or the merge gate ([docs/testing.md](../testing.md#the-merge-gate)).
- It covers the Linux tmux holder for a window a person started ([design, section 4.8](../design/overview.md#48-taking-in-a-session-a-person-started)). It does not cover cmux, iTerm2, `holder: "tmux"` for sessions hataori starts, or macOS.

## Stop conditions

Stop the run, record the step as `FAIL` or `NOT RUN` with the reason, and go to [cleanup](#cleanup) when any of these holds:

- Any fixture below was not supplied by the operator for this run, or cannot be told apart from something that is not disposable.
- A step would need a provider login, a logout, a token, a new account, a payment or a change of the provider's authorization. The operator logs the fixture's configuration directory in before the run; the procedure never runs `claude auth login`, `claude auth logout` or `claude setup-token`.
- A command would touch the user's own Claude Code configuration (`~/.claude`, `~/.claude.json`), a production hataori instance, its config or its data, or any tmux session other than the fixture's.
- A step's observed result differs from the expected one in a way that could lose work in the fixture directory (for example, a file or commit is missing). Record it; do not repair it during the run.

## Fixtures (operator-supplied)

All of these are supplied by the operator, used for this run only, and named by a label in the evidence record. The record never holds raw chat ids, tokens, host names or absolute paths of the operator's machine: use the labels, and keep the mapping outside the repository.

| Label | What it is |
|---|---|
| `ROOT` | A new, empty hataori instance root, not the root of any instance that serves anyone. |
| `BOT`, `SERVER`, `CHAN` | An isolated test bot, on a chat server used only for tests, and one channel there. The bot's token is in a file under `ROOT/config/`, mode 600. |
| `CFG` | A Claude Code configuration directory used only for this run, logged in by the operator with an account authorized for included-usage tests. |
| `DIR` | A new git repository, outside `ROOT`, with one commit that exists nowhere else (no remote) and one untracked file. |
| `TSESS` | A tmux session of a new name on the operator's default tmux server, such as `hataori-acceptance-<date>`. It must not start with `hataori-<instance>-`, the prefix of sessions hataori starts with `holder: "tmux"`. |
| `SPARE` | A second window of `TSESS` that runs `sleep` only, so that closing the agent's pane does not end `TSESS`. |

The default tmux server is required: the daemon lists the panes of the user's default tmux server, and drops a report from a window that is not among them.

## Setup

### S1. Versions and revision

```sh
hataori version
tmux -V
tmux display-message -p '#{version}'   # the running server's version; must be 3.2 or later
claude --version
git -C <source checkout> rev-parse HEAD
```

Expected: the running tmux server is 3.2 or later (an older one refuses a take-in, naming its version). Record all four versions and the tested commit.

### S2. The instance config

Write `ROOT/config/hataori.json`, mode 600 (the daemon refuses any group or other bit). The keys below are those of [docs/configuration.md](../configuration.md); angle brackets are the operator's values and stay out of the record.

```json
{
  "owner": "<owner name>",
  "people": [
    {"name": "<owner name>", "ids": ["discord:<owner's user id on SERVER>"]},
    {"name": "supervisor", "ids": ["supervisor:<CHAN id>"]}
  ],
  "trigger": "!hataori",
  "idle": "30m",
  "host_terminals": true,
  "scopes": [
    {
      "key": "<CHAN id>",
      "client": "discord",
      "enabled": true,
      "people": ["supervisor"],
      "supervisor": {"autonomy": "act"}
    }
  ],
  "drivers": {
    "discord": {"bot_id": "<BOT user id>", "token_file": "discord-token"}
  },
  "adapters": {
    "claude-code": {}
  },
  "dashboard": {}
}
```

- `host_terminals: true` lists the host's terminals for the owner and makes the daemon take the plugin's reports ([top-level keys](../configuration.md#top-level-keys)). `host_input` stays off: nothing in this procedure types into a pane through the dashboard.
- The person `supervisor`, with the id `supervisor:<CHAN id>` and listed in the scope's `people`, is what lets the supervisor's tools send at all; without it the daemon logs one line at start and step A5's `send_to_thread` is refused under every `autonomy` ([`scopes[].supervisor`](../configuration.md#scopessupervisor), "Its tools need a person").
- `supervisor.autonomy: "act"` lets the supervisor's `send_to_thread` go to the thread without a proposal ([`scopes[].supervisor`](../configuration.md#scopessupervisor)). With the default `"propose"`, the supervisor order of step A5 needs a person's approval first; record which value was used.
- `dashboard: {}` serves the loopback listener on `127.0.0.1:7466`; `hataori signin --root ROOT` prints a sign-in link for it.
- `adapters.claude-code` may name `command` when `claude` is not on `PATH` ([`adapters.claude-code`](../configuration.md#adaptersclaude-code)).

### S3. Start the daemon

```sh
CLAUDE_CONFIG_DIR=CFG hataori run --root ROOT 2> <log file outside the repository>
```

The daemon passes its own `CLAUDE_CONFIG_DIR` to every Claude Code session it launches (`baseEnv` in `internal/agent/claudecode/adapter.go`): the supervisor's, and in A8 the resumed one. Setting `CLAUDE_CONFIG_DIR=CFG` here keeps them on the fixture's configuration and login, not the operator's own.

Expected: the daemon starts and its Discord client connects; its log has no line saying the supervisor's tools need a person; `hataori threads --root ROOT` lists only the scope's supervisor thread on standard output and no "not connected" line on standard error.

### S4. The plugin, into `CFG` only

```sh
hataori plugin --root ROOT
```

Expected: it writes `ROOT/claude-plugin/` and prints exactly two commands, `claude plugin marketplace add <ROOT/claude-plugin>` and `claude plugin install <plugin>@hataori-<instance tag>`. It changes no file under `CFG` or `~/.claude` (record a checksum of `CFG/settings.json`, if present, before and after).

Run the two printed commands with `CLAUDE_CONFIG_DIR=CFG` set, and with nothing else changed:

```sh
CLAUDE_CONFIG_DIR=CFG claude plugin marketplace add <ROOT/claude-plugin>
CLAUDE_CONFIG_DIR=CFG claude plugin install <plugin>@hataori-<instance tag>
```

Expected: `CFG/settings.json` now lists the marketplace (`extraKnownMarketplaces`) and the plugin (`enabledPlugins`). `~/.claude/settings.json` has the same checksum as before.

### S5. The person's window

```sh
tmux new-session -d -s TSESS -c DIR
tmux new-window -d -t TSESS 'sleep 86400'          # SPARE
tmux send-keys -t TSESS:0 -l 'CLAUDE_CONFIG_DIR=CFG claude --model haiku'
tmux send-keys -t TSESS:0 Enter
```

Answer the folder-trust dialog for `DIR` by hand in the pane, if it is shown. Then record the window's identity:

```sh
tmux display-message -p -t TSESS:0 \
  'tmux:#{socket_path},#{pid},#{pane_id} #{pane_pid} #{pane_tty} #{pane_current_command} #{pane_current_path} #{window_id} #{pane_width}x#{pane_height}'
ps -t <pane_tty without /dev/> -o pid=,ppid=,stat=,comm=
git -C DIR rev-parse HEAD
git -C DIR status --porcelain --ignored
```

The first field is the window reference that `hataori take` expects: `tmux:<socket path>,<server pid>,<pane id>` (`window.Report.Window` in `internal/window/window.go`). The Claude Code process is the pane's foreground process; its pid is the agent pid recorded below.

## Actions

Each action lists what to do, what to observe and which evidence to keep. Fill in the matching row of the [evidence record](#evidence-record).

### A1. Listed, not taken in

Sign in to the dashboard (`hataori signin --root ROOT`) and open the host terminals list.

Expected: the pane of `TSESS:0` is listed, with the session id, the directory `DIR`, the last hook event and its time as reported by the plugin ([design, section 4.8](../design/overview.md#48-taking-in-a-session-a-person-started), "The list"). No thread exists for it: `hataori threads --root ROOT` lists only the scope's supervisor thread, and the event log (`hataori events --root ROOT`) has no event of the pane's session.

Evidence: a screenshot of the row with the session id and directory replaced by their labels; the output of `hataori threads`.

### A2. Explicit take-in

```sh
hataori take 'tmux:<socket path>,<server pid>,<pane id>' --scope '<CHAN id>' --root ROOT
```

Expected:

- Before anything changes, standard error says that from the window's next hook on the rules of the scope answer its permission requests, and that today they are allowed automatically.
- Standard output is one JSON object, `{"thread": N, "scope": ..., "window": ...}`, and the bot opens one chat thread in `CHAN`.
- `hataori thread N --root ROOT` shows state `idle`, and its title is the name of the window's directory (`filepath.Base` of `DIR`, `internal/core/takein.go`).
- A second `hataori take` of the same window is refused and makes no second thread.
- The pane still shows the same Claude Code screen; `#{pane_pid}` and the agent pid are unchanged.

Evidence: the command's standard error and output; `hataori thread N`; the refusal of the second take.

### A3. A refused take-in (optional, recommended)

In a second pane of `TSESS`, start a shell and do not start Claude Code, or suspend the agent (Ctrl-Z) so that the shell is in the foreground, and try `hataori take <that pane's window reference> --scope <CHAN id> --root ROOT`.

Expected: it is refused and nothing changes: no thread, no chat thread, and nothing typed into the pane ([design, section 4.8](../design/overview.md#48-taking-in-a-session-a-person-started), "Taking a window in", step 1). Resume the agent (`fg`) before going on, if it was suspended.

### A4. One chat order

As the owner, post in the thread's chat thread: `Reply with the single word ALPHA-<run id> and nothing else.`

Expected:

- The text appears in the pane once, as one paste, and Claude Code runs one turn.
- The event log has one `input` event with the message's `link`, one `turn_started` with `by` `caller`, and exactly one `turn_ended` for that turn ([protocol](../protocol.md#event-turn_started)).
- The bot posts the final answer in the chat thread once.

Evidence: the sanitized events of the turn; a screenshot of the chat thread.

### A5. One supervisor order

In the scope's supervisor thread, ask the supervisor to send thread `N` the message `Reply with the single word BRAVO-<run id> and nothing else.` (its `send_to_thread` tool). With `autonomy` `"propose"`, approve the proposal.

Expected: one `input` event in thread `N` with `from` `supervisor:<scope>` and no `link` (with a proposal: `via` `proposal`), one turn, and its final answer posted once in thread `N`'s chat thread.

Evidence: the sanitized events of the turn and of the supervisor's send; a screenshot of both chat threads.

### A6. Terminal-originated input, once

Type into the pane by hand: `Reply with the single word CHARLIE-<run id> and nothing else.` and Enter.

Expected: one `turn_started` with `by` `terminal`, followed by an `input` event with `via` `terminal`; the chat thread gets the answer once, after the line "(typed at the terminal)". No second turn and no second post follow within a minute.

Evidence: the sanitized events; a screenshot of the post.

### A7. Release

Wait until `hataori thread N --root ROOT` shows `idle`, then:

```sh
hataori release N --root ROOT
```

Expected:

- It prints `{"thread": N, "scope": ..., "state": "asleep"}`, and the thread is `asleep`.
- Window identity: the `display-message` line of S5 prints the same reference, `#{pane_pid}`, terminal, window id and size; the agent pid is the same process, still the pane's foreground process (`ps` as in S5).
- Directory identity: `git -C DIR rev-parse HEAD` and `git -C DIR status --porcelain --ignored` print the same as in S5, apart from changes Claude Code itself made during A4 to A6, which are recorded.
- The window's hooks only report again: a prompt typed in the pane now runs in the pane, the dashboard row shows its report, and thread `N` gets no new `turn_started` and no post.

Evidence: the before and after outputs side by side; the events after the release.

### A8. Closed-pane recovery

Use a new window with a new Claude Code session, not the window released in A7: at this revision every take-in makes a new thread (`internal/core/takein.go`), and taking in again a session that a released thread knows is not part of this procedure.

```sh
tmux new-window -d -t TSESS -c DIR
tmux send-keys -t <the new window> -l 'CLAUDE_CONFIG_DIR=CFG claude --model haiku'
tmux send-keys -t <the new window> Enter
tmux display-message -p -t <the new window> 'tmux:#{socket_path},#{pid},#{pane_id} #{pane_pid} #{pane_tty}'
```

Wait until the dashboard lists its reported session id (record it as `SID2`), then take it in as in A2 and wait for `idle`. Note the thread number `M`. Record `git -C DIR log --oneline`, `git -C DIR status --porcelain --ignored` and a checksum of the untracked file. Post in `M`'s chat thread: `Remember the word DELTA-<run id>. Reply OK.` Wait for the reply `OK` in the chat thread and for `M` to be `idle` again (`hataori threads --root ROOT`), so the pane is closed on a finished turn and not while the message is still being delivered.

Then close the agent's pane, leaving `SPARE`:

```sh
tmux kill-pane -t <pane id>
```

Expected:

- The thread goes asleep: the event log has a `state` event to `asleep` with reason `window closed` ([protocol](../protocol.md#event-state)), whether Claude Code's `SessionEnd` hook reported it or the holder found the window gone.
- `TSESS` and `SPARE` still exist.
- `DIR` holds the commit of S5 (`git -C DIR log --oneline` shows it, and no remote has it) and the untracked file, byte for byte.

Then post in thread `M`'s chat thread: `What word did I ask you to remember?`

Expected:

- The thread resumes under hataori's own host, in `DIR`, with `CFG` as its configuration directory: the new `claude` process's arguments include `--resume SID2` (`ps -o args= -p <pid>`), its working directory is `DIR` (`readlink /proc/<pid>/cwd`), and its environment names `CFG` (`tr '\0' '\n' < /proc/<pid>/environ | grep '^CLAUDE_CONFIG_DIR='`; read no other variable).
- The event log has no `session_replaced` event for thread `M`: the same native conversation was resumed.
- The answer, posted once, names `DELTA-<run id>`.
- `DIR` still holds the commit and the untracked file.

Evidence: the sanitized `state` event; `git -C DIR log --oneline`, `git -C DIR status --porcelain --ignored` and a checksum of the untracked file before and after; the resumed process's arguments with the session id replaced by its label; a screenshot of the answer.

## Cleanup

Clean up only what this run made, and only after the evidence is saved. Give every `hataori` command `--root ROOT`: without it a set `HATAORI_ROOT` would point the command at another instance.

1. `hataori stop N --root ROOT` and `hataori stop M --root ROOT` if either runs a turn, then `hataori close N --root ROOT` and `hataori close M --root ROOT`. Closing ends the agent process hataori runs; `DIR` stays.
2. Stop the daemon with SIGINT (Ctrl-C in its terminal).
3. `tmux kill-session -t TSESS`. Never `tmux kill-server`: the default server holds the operator's own sessions.
4. Remove the plugin from `CFG` only, with `CLAUDE_CONFIG_DIR=CFG claude plugin uninstall <plugin>@hataori-<instance tag>` and `CLAUDE_CONFIG_DIR=CFG claude plugin marketplace remove hataori-<instance tag>`, or discard `CFG` as a whole if the operator made it for this run. Do not log `CFG` out.
5. `DIR` and `ROOT` are the operator's to discard. Before removing `DIR`, check by hand that nothing in it is needed: it holds a commit that exists nowhere else by design.

## Evidence record

Copy this table into the #1305 evidence PR or comment, and fill it in during the run. Every row starts as `NOT RUN`. A row becomes `PASS` only on the live result observed in that run; a fake test, an earlier run or another platform is never a `PASS` here.

**Run**

| Field | Value |
|---|---|
| Tested commit | |
| Differences from `a5f1fcd3` rechecked (S1) | |
| `hataori version` | |
| `tmux -V` / server `#{version}` | |
| `claude --version` | |
| OS and architecture | |
| Fixture labels used (`ROOT`, `BOT`, `SERVER`, `CHAN`, `CFG`, `DIR`, `TSESS`, `SPARE`) | |
| `supervisor.autonomy` used | |
| Window reference (labelled) | |
| Agent pid, pane pid, terminal before take-in | |
| `DIR` head commit and status before take-in | |
| Date and operator | |

**Results**

| Step | Command or action | Expected result | Actual result | Status | Sanitized transcript location |
|---|---|---|---|---|---|
| S1 | Versions and revision | tmux server 3.2 or later; versions recorded | | NOT RUN | |
| S2 | Instance config | Daemon accepts it | | NOT RUN | |
| S3 | `hataori run` | Discord client connected | | NOT RUN | |
| S4 | `hataori plugin`; install into `CFG` | Two commands printed; only `CFG/settings.json` changed | | NOT RUN | |
| S5 | Person's window | Claude Code in the foreground of the pane | | NOT RUN | |
| A1 | Dashboard host terminals | Pane listed with reported session; no thread, no event | | NOT RUN | |
| A2 | `hataori take` | Notice first; one thread, idle; second take refused | | NOT RUN | |
| A3 | `hataori take` of a pane not running the agent | Refused; nothing changed | | NOT RUN | |
| A4 | Chat order | One input with link, one turn, answer posted once | | NOT RUN | |
| A5 | Supervisor order | One input from `supervisor:<scope>`, one turn, answer posted once | | NOT RUN | |
| A6 | Prompt typed in the pane | One `by: terminal` turn, posted once after "(typed at the terminal)" | | NOT RUN | |
| A7 | `hataori release` | Asleep; window, processes and directory as before; hooks only list | | NOT RUN | |
| A8a | New window taken in as `M`; `tmux kill-pane` of it | `asleep`, reason `window closed`; `TSESS` stays; commit and untracked file kept | | NOT RUN | |
| A8b | Message after the close | `--resume` of the same session in `DIR` with `CFG`; no `session_replaced`; remembered word; work kept | | NOT RUN | |
| C | Cleanup | Only this run's threads, session, plugin entries removed | | NOT RUN | |

Sanitize every transcript before it leaves the host: replace chat ids, user names, tokens, host names, absolute paths and session ids with their labels, and keep no prompt text beyond the marker words above.

## Sources

Checked at `a5f1fcd3c08934f34bc528b2b728464b3a694f26`:

- [design, section 4.3](../design/overview.md#43-the-session-host-and-terminal-holders) (the tmux holder for a window a person started), [section 4.8](../design/overview.md#48-taking-in-a-session-a-person-started) (the plugin, the list, taking in, letting go, the window closing) and [Appendix E](../design/overview.md#terminal-holders-and-sessions-people-started) (the criteria for taking in a tmux window).
- [docs/configuration.md](../configuration.md): `host_terminals`, `host_input`, `scopes[]`, `scopes[].supervisor.autonomy`, `adapters.claude-code`, `dashboard`, and [commands and flags](../configuration.md#commands-and-flags).
- `cmd/hataori/main.go`: `hataori take WINDOW --scope SCOPE [--key KEY]`, `hataori release NUMBER`, and the notice `take` prints first; `cmd/hataori/plugin.go` and `internal/agent/claudecode/plugin.go`: `hataori plugin` and the two commands it prints.
- `internal/window/window.go`: the window reference `tmux:<socket path>,<server pid>,<pane id>`.
- [docs/protocol.md](../protocol.md): events `state` (reason `window closed`), `turn_started` (`by`), `input` (`link`, `from`, `via`) and `session_replaced`; operations `TakeIn` and `Release`.
- `internal/supervisor/layer.md`: the supervisor's `send_to_thread`.
- The fake-agent references named under [What this proves](#what-this-proves-and-what-it-does-not).
