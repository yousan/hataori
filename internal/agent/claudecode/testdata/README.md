# Claude Code captures

Real output of the interactive `claude` CLI, for testing the adapter's codec. These files are not a contract: when the CLI changes, add a capture of the new version next to this one.

Each version folder here is a version this build was checked against: add it to `checkedVersions` in `checked_version.go` too (a test fails when the two differ). A configured CLI of another version makes the daemon tell the owner once that new threads may fail at start (#2191).

- `2.1.322/`: Claude Code 2.1.322, captured on 2026-11-12 (also in `2.1.322/VERSION`), on Linux, with the model `haiku` (it reports itself as `claude-haiku-5-5`).
- `2.1.326/`: Claude Code 2.1.326, captured on 2026-11-17 (also in `2.1.326/VERSION`), on Linux, with the model `haiku`: `subagent_tools`, taken for #142, and `trust_answered`, taken for #56 (see below).
- `2.1.327/`: Claude Code 2.1.327, on 2026-11-18 (also in `2.1.327/VERSION`), on Linux: `first_enter_lost`, a real start of a session that hataori ran, taken for #178, `usage`, taken by `capture.py` for #195, and the `confine_*` scenarios, taken by `confine.py` for #268 (see below).
- `2.1.328/`: Claude Code 2.1.328, on 2026-11-20 (also in `2.1.328/VERSION`), on Linux: `paste_tabs`, taken for #393, and the `trust_files_*` scenarios, taken for #423 (see below).
- `2.1.329/`: Claude Code 2.1.329, on 2026-11-21 (also in `2.1.329/VERSION`), on Linux: `trust_hooks_*` and `trust_permissions`, taken for #592 (see below).
- `2.1.330/`: Claude Code 2.1.330, on 2026-11-23 (also in `2.1.330/VERSION`), on Linux: `usage`, taken by `capture.py` for #675, with the transcript's line count at each hook call (see below).
- `2.1.331/`: Claude Code 2.1.331, on 2026-11-25 (also in `2.1.331/VERSION`), on Linux: `held_notification`, taken by `capture.py` for #593, `failure_background`, `interrupt_background`, `failure_resumed` and `failure_monitor`, taken by it for #801 (see "Turns that end without the list of background tasks"), `trust_notice_*`, taken by `TestLiveTrustFiles` for #707 (see "The folder-trust dialog below a notice"), and `trust_permissions_*`, taken by it for #596 (see "The folder-trust dialog with a permission warning").
- `2.1.332/`: Claude Code 2.1.332, on 2026-11-25 (also in `2.1.332/VERSION`), on Linux: `trust_notice_off_*`, taken by `TestLiveTrustFiles` for #728 (see "The folder-trust dialog below a notice"), `trust_files_env` and `trust_line_*`, taken by it for #730 and #758 (see "The folder-trust dialog that names files"), `trust_warnings_*`, taken by it for #752, and `trust_marks_*`, taken by it for #760 (see "The folder-trust dialog with several warnings"); `mention_*`, taken by `mention.py` for #887 (see "Mentions in a pasted text"); `writes_*`, taken by `writes.py` for #868 on 2026-11-26 (see "What a confined session can write with").
- `2.1.340/`: Claude Code 2.1.340, on 2026-12-13 (also in `2.1.340/VERSION`), on Linux: `trust_shift_in`, a real start that hataori ran, taken for #1516 (see "The folder-trust dialog after a shift in").
- `2.1.341/`: Claude Code 2.1.341, on 2026-12-10 (also in `2.1.341/VERSION`), on Linux: `trust`, taken by `capture.py`, and `trust_answered`, taken by `TestLiveFolderTrust`, for #2177 (see "The folder-trust dialog in lower case"); `trust_mcp_*`, taken by `TestLiveTrustFiles` for #2224 on 2026-12-11 (see "The MCP server dialog after the folder-trust dialog"); `trust_dir_hooks_*`, taken by `TestLiveTrustFiles` on 2026-12-11 for #2225 (see "The folder-trust dialog whose hooks warning names a directory").
- `2.1.345/`: Claude Code 2.1.345, on 2026-12-11 (also in `2.1.345/VERSION`), on Linux: every scenario of `TestLiveFolderTrust` and `TestLiveTrustFiles`, taken for #2219 (see "Claude Code 2.1.345" below): `trust_answered`, `trust_notice_*`, `trust_hooks_*`, `trust_permissions_*`, `trust_warnings_*`, `trust_marks_*`, `trust_files_*` and `trust_line_*`.
- `2.1.346/`: Claude Code 2.1.346, on 2026-12-12 (also in `2.1.346/VERSION`), on Linux: every scenario of `TestLiveFolderTrust` and `TestLiveTrustFiles`, taken for #2277 (see "Claude Code 2.1.346" below): `trust_answered`, `trust_notice_*`, `trust_hooks_*`, `trust_permissions_*`, `trust_warnings_*`, `trust_marks_*`, `trust_files_*`, `trust_line_*` and `trust_mcp_*`.
- `2.1.347/`: Claude Code 2.1.347, on 2026-12-15 (also in `2.1.347/VERSION`), on Linux: every scenario of `TestLiveFolderTrust` and `TestLiveTrustFiles`, taken for #2535 (see "Claude Code 2.1.347" below): `trust_answered`, `trust_notice_*`, `trust_hooks_*`, `trust_permissions_*`, `trust_warnings_*`, `trust_marks_*`, `trust_files_*`, `trust_line_*`, `trust_mcp_*`, `trust_dir_hooks_*` and `trust_adds_*`.
- `2.1.348/`: Claude Code 2.1.348, on 2026-12-16 (also in `2.1.348/VERSION`), on Linux: every scenario of `TestLiveFolderTrust` and `TestLiveTrustFiles`, taken for #2597 (see "Claude Code 2.1.348" below), the same 52 as for 2.1.347.
- `2.1.351/`: Claude Code 2.1.351, on 2026-12-17 (also in `2.1.351/VERSION`), on Linux: every scenario of `TestLiveFolderTrust` and `TestLiveTrustFiles`, taken for #2723 (see "Claude Code 2.1.351" below), the same 52 as for 2.1.348.
- `2.1.352/`: Claude Code 2.1.352, on 2026-12-18 (also in `2.1.352/VERSION`), on Linux: every scenario of `TestLiveFolderTrust` and `TestLiveTrustFiles`, taken for #2928 (see "Claude Code 2.1.352" below), the same 52 as for 2.1.351.
- `2.1.353/`: Claude Code 2.1.353, on 2026-12-22 (also in `2.1.353/VERSION`), on Linux: every scenario of `TestLiveFolderTrust` and `TestLiveTrustFiles`, taken for #3023 (see "Claude Code 2.1.353 and 2.1.354" below), the same 52 as for 2.1.352.
- `2.1.354/`: Claude Code 2.1.354, on 2026-12-22 (also in `2.1.354/VERSION`), on Linux: every scenario of `TestLiveFolderTrust` and `TestLiveTrustFiles`, taken for #3037, the same 52 as for 2.1.353, and `trust_command_hooks*` and `trust_home*`, taken by `TestCollectNoKeyTrust` (see "Claude Code 2.1.353 and 2.1.354" below).
- `first_run/`: Claude Code 2.1.358, on 2026-12-25 (also in `first_run/VERSION`), on Linux: two starts of a machine that is new to the CLI, taken for #3054 (see "The first-run setup and the theme Auto" below). It is not a version folder: 2.1.358 is not a checked version by these two.
- `capture.py` took them (`confine.py`, the `confine_*` ones, `mention.py`, the `mention_*` ones, and `writes.py`, the `writes_*` ones); `scrub.py` made them committable. `captures_test.go` in the package fails when a capture holds a home directory path, an e-mail address, an unscrubbed UUID or something shaped like a token.

## How they were taken

```sh
python3 capture.py RAW_DIR            # every scenario; or name some: capture.py RAW_DIR plain tools
python3 scrub.py RAW_DIR 2.1.322
```

`capture.py` starts `claude` on a pseudo-terminal of 50×160, one session per scenario, each in a new empty directory under the temporary directory. The command line is:

```
claude --settings <file> --setting-sources project,local --model haiku --permission-mode default --session-id <uuid>
```

and its environment holds only `PATH`, `HOME`, `USER`, `LANG`, `SHELL`, `TERM=xterm-256color`, plus:

- `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1`, `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1` and `ENABLE_CLAUDEAI_MCP_SERVERS=false`, so that the user's own instructions, memory and connectors stay out of the transcripts;
- `BROWSER=true`, so that nothing opens a browser.

`--setting-sources project,local` keeps the user's settings (their hooks, plugins, permissions) out. The settings file passed with `--settings` registers one command for 14 hook events. The command stores each payload byte for byte, one file per call, and, since #675, next to it how many complete lines the session's transcript held when it was called (`NN-<event>.lines`; `-1` before the transcript exists). For `PermissionRequest` it prints `{"behavior": "allow"}`. For `PreToolUse` of `AskUserQuestion` it prints `permissionDecision: "allow"` with `updatedInput.answers` set to the first option of each question. Nothing is written to the working directory or to the user's settings.

Input is typed one character at a time and then Enter, or, for the paste scenario, sent as one bracketed paste and then Enter. Each scenario ends with `/exit`.

`scrub.py` reads the machine's and account's values at run time (home directory, user name, host name, e-mail addresses) and replaces them, consistently across all files:

- paths become `/home/user` and `/tmp/capture-work`;
- UUIDs (session ids, prompt ids, message uuids) become `00000000-0000-4000-8000-NNNNNNNNNNNN`, numbered in order of first appearance, so a session id still equals its transcript's file name;
- e-mail addresses become `userN@example.com`;
- tokens, signatures and OAuth link parameters become `REDACTED`.

In transcripts, lines that carry the session's context rather than the conversation keep their shape and keys, with every string replaced by `REDACTED`: `attachment` lines (except their `attachment.type`), `api-request`, `api-request-blob` and `api-request-shape`. Hook payloads are renamed `NN-<event>.json` in call order.

## What each scenario holds

| Scenario | Prompt | Hooks, in order | Transcript |
|---|---|---|---|
| `plain` | typed: reply with one word | `SessionStart` (`source: startup`), `UserPromptSubmit` (typed), `Stop`, `SessionEnd` | a plain turn |
| `resume` | `claude --resume <plain's id>`, one typed turn | `SessionStart` (`source: resume`), `UserPromptSubmit`, `Stop`, `SessionEnd` | the resumed session (the same file as `plain`, continued) |
| `tools` | write a file with the Write tool | `PreToolUse`, `PermissionRequest` (answered allow), `PostToolUse`, `Stop` | a turn with tools |
| `question` | ask with `AskUserQuestion`, two options | `PreToolUse` for `AskUserQuestion` (answered by the hook), `PostToolUse` with the answers, `Stop` with the chosen option | |
| `background` | start `sleep 8` in the background, do not wait | `Stop` with one task in `background_tasks` (`running`), then `UserPromptSubmit` with a `<task-notification>` prompt, then `Stop` with an empty list | |
| `subagent` | start one general-purpose subagent | `PreToolUse`/`PostToolUse` of the Agent tool, `SubagentStart`, `SubagentStop`, `Stop`, then a `<task-notification>` `UserPromptSubmit` | a turn with a subagent, and the subagent's own transcript (`subagent-agent-<id>.jsonl`) |
| `held_notification` (2.1.331) | start `sleep 8` in the background; 3 s after the turn's `Stop`, one bracketed paste without Enter; Enter 1.5 s after the next turn's `Stop` | `Stop` with one task running, a `SubagentStop` of the CLI's own, `UserPromptSubmit` with a `<task-notification>` prompt (the turn that starts while the paste is in the input box; it runs an 8 s command), its `Stop`, then one `UserPromptSubmit` with the pasted text, under a prompt id of its own, and its `Stop` | the paste is the next user message after the agent's own turn |
| `paste` | one bracketed paste of 4,463 characters in 102 lines (leading `-`, trailing `;`, Japanese, backticks, quotes, `$HOME`) | `UserPromptSubmit` with the text inside a `<pasted_content>` tag | |
| `interrupt` | run a 45-second foreground command; Escape 3 s after its `PreToolUse` | `PreToolUse`, `PermissionRequest`, then nothing until `SessionEnd`: no `PostToolUse`, no `Stop` | an interrupted turn, ending with the `[Request interrupted by user for tool use]` line |
| `compact` | one typed turn, then `/compact` | `PreCompact` (`trigger: manual`), `SubagentStop` (the summarising agent, empty `agent_type`), `SessionStart` (`source: compact`), `PostCompact` | a compaction |
| `failure` | one typed turn with `--model claude-does-not-exist-0` | `StopFailure` with `error: model_not_found`, without spending a request | |
| `trust` | none: a new `git init` directory, never opened before | none in 12 s | `terminal.raw`: the raw bytes of the folder-trust dialog, cursor on "No, exit". It was not answered; the process was killed. |
| `login` | `claude auth login` on pipes, with `CLAUDE_CONFIG_DIR` set to a new empty directory | | `status-before.json` (`loggedIn: false`), `stdout-before-code.txt` (up to `Paste code here if prompted >`), `stdout.txt` and `stderr.txt` after the wrong code `not-a-valid-code` (`Invalid code. ...` on stderr; the command kept waiting and was killed) |

Notes:

- The model ran a bare `sleep` in the background by itself, and the CLI refused a standalone foreground `sleep`. The interrupt scenario therefore waits with `python3 -c 'import time; time.sleep(45)'`.
- The real login was never touched: the login scenario only ever sees the throwaway directory, which is deleted afterwards.

## The login command on a terminal (taken for #73, same day and version)

`login_terminal/terminal.raw`: `claude auth login` on a terminal of 50×160 with a new, empty `CLAUDE_CONFIG_DIR`, by `capture.py RAW_DIR login_terminal`. The link is printed inside a terminal hyperlink (`ESC]8;;<link> BEL`, the link again in colour, `ESC]8;; BEL`). After `Paste code here if prompted > ` the wrong code `not-a-valid-code` was typed, and the CLI answered `Invalid code. ...` on the same line. The process was killed and the throwaway directory deleted.

## Missing

- **A successful login.** It needs a person to sign in with a real code. Add `login/` captures of the output and exit status after a correct code when someone next logs in. Until then the adapter's success case rests on the command's exit status and `claude auth status` alone.

## Resume, clear and sleep (taken for #61, same day and version)

Taken by `capture.py RAW_DIR resume_missing clear sleep` with the setup above.

| Scenario | What was done | Hooks, in order |
|---|---|---|
| `resume_missing` | `claude --resume <a new random id>` in a new directory; no request is sent | only `SessionEnd` (`reason: other`), with the id asked for, and no `SessionStart`. The terminal (`terminal.raw`, kept) says `No conversation found with session ID: ...`. |
| `clear` | one typed turn, `/clear`, one more typed turn | `SessionEnd` (`reason: clear`), then `SessionStart` (`source: clear`) with a **new** session id and transcript (`transcript-2.jsonl`), and no model |
| `sleep` | one typed turn asking to remember a word, then the process group stopped as the session host stops a session: SIGINT, SIGTERM after 1 s, SIGKILL after 2 s more | `SessionEnd` (`reason: other`) after the SIGINT |
| `sleep_resumed` | `claude --resume <sleep's id>` in the same directory, asking for the word | `SessionStart` (`source: resume`, the same id, no model); the `Stop` answer is the word: the conversation survived the stop |



`2.1.322/probe/` holds the two answers `Probe` reads, from the real configuration: `version.txt` (`claude --version`) and `auth-status-logged-in.json` (`claude auth status` while logged in, scrubbed with `scrub.py`'s `Scrubber`; `orgName` replaced by hand). Both commands only read. The logged-out answer is `login/status-before.json`.

## Questions and waiting hooks (taken for #60, same day and version)

Taken with the same setup as above, but a check script in place of the recorder's answers. Only the hooks and the transcripts are kept, scrubbed by `scrub.py`.

| Scenario | What the hook did | What the CLI did |
|---|---|---|
| `question-free` | answered `AskUserQuestion` with `answers` holding a free text that is none of the options | accepted it; `PostToolUse` and the final answer carry the text |
| `question-multi` | answered a `multiSelect` question with the labels joined by `, ` | accepted it; the final answer repeats `red, blue, green` |
| `question-timeout-q` | the `PreToolUse` hook for `AskUserQuestion` slept past its 5-second `timeout` | ignored the hook, asked `PermissionRequest` (also left to time out), sent `Notification`, and showed its own question dialog in the terminal |
| `question-timeout-p` | the `PermissionRequest` hook slept past its 5-second `timeout` | sent `Notification` and showed its own permission dialog in the terminal |

In both timeout scenarios the hooks after `Notification` came from the script's `/exit` keystrokes landing in the dialog, not from an answer.

## A subagent's tools (2.1.326, taken for #142)

`2.1.326/subagent_tools/`, by `capture.py RAW_DIR subagent_tools` with the setup above: the same command line, environment and recorder hook, one tiny turn. The prompt asks for one general-purpose subagent, with the model `haiku`, that runs `echo one` and `echo two` with the Bash tool as two tool calls.

| Hooks, in order | What they show |
|---|---|
| `PreToolUse` (Agent), `SubagentStart`, `PostToolUse` (Agent), `Stop` | The CLI ran the subagent in the background: the Agent tool ended and the turn stopped before the subagent's tools ran. The main agent's tool calls carry no `agent_id`. |
| `PreToolUse` (Bash) ×2, `PostToolUse` (Bash) ×2, `SubagentStop` | The subagent's two Bash calls, started together. Each carries `agent_id` and `agent_type` (`general-purpose`), the same as `SubagentStart` and `SubagentStop`. No `PermissionRequest`: `echo` ran without one. |

There is no `SessionEnd`. `/exit` opened a dialog ("Background work is running", with the choices "Exit and stop tasks", "Move to background and exit" and "Stay"), because the subagent was still running when `/exit` was typed. Nobody answered it, so `capture.py` killed the process (its own child, by PID) after the usual waits. The terminal output is not kept.

`scrub.py` now also replaces an interpreter path under the home directory (a virtual environment) in the hook command with `/usr/bin/python3`.

The 2.1.322 files were rescrubbed with that rule alone, in place, on 2026-11-17 (`scrub.py --again 2.1.322`): only the hook command's interpreter changed. `captures_test.go` fails on such a path.

## The folder-trust dialog answered (2.1.326, taken for #56)

`2.1.326/trust_answered/`, taken by `TestLiveFolderTrust` in the package. It runs only with `HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<raw dir>`, and its output was scrubbed with `scrub.py`. The privacy setup is the same as above: only `--settings` and the project's own settings, no CLAUDE.md, no memory, no connectors, the user's plugins switched off, model `haiku`. Hooks were registered for `SessionStart`, `UserPromptSubmit`, `Stop` and `SessionEnd`.

The workspace was a clone of a new local repository, in a new temporary directory, never opened on the machine. The terminal was 24×80, the session host's default size. The codec itself answered the dialog. No prompt was sent, so no turn ran. After `SessionStart` the test typed `/exit`.

| File | What it is |
|---|---|
| `screen-01.raw` … `screen-08.raw` | The terminal output, chunk by chunk as the codec was given it, up to the chunk that made it confirm. `screen-04` is the dialog. `screen-05` to `-07` are the CLI's questions to the terminal (`ESC[>0q`, `ESC[?u`, an OSC 7501 query, `ESC[c`), which no terminal answered. `screen-08` redraws the choices with the cursor on "Yes, I trust this folder". |
| `keys.txt` | The keys and when they were sent: Down once the screen had settled after `screen-07`, then Enter once it had settled after `screen-08`. |
| `hooks/` | `SessionStart` (`source: startup`) right after the Enter, and `SessionEnd` (`prompt_input_exit`) after `/exit`. |

The screen after the Enter is not kept: it is the CLI's main screen, which the tests do not need, and it may show details of the account.

The dialog's text in 2.1.326 is the 2.1.322 text, wrapped to 80 columns. The first try sent Down as soon as the dialog appeared, before the CLI's questions to the terminal. The cursor then moved down and back up, as if the key had been taken twice, and the Enter after it was lost: no trust was recorded and nothing started. So the codec now waits until the screen has stopped changing before each key.

### Trusting a directory in advance: what was tried (2.1.326)

None of these trusts a directory for an interactive session in advance:

- `command claude --help`: only `-p` says the trust dialog is skipped, and hataori does not use `-p` (design, section 3.4). No flag trusts a directory.
- The settings documentation (code.claude.com/docs/en/settings): trust decisions are per-project state in `~/.claude.json`, which Claude Code "writes for itself; you don't need to edit it". No settings key sets trust.
- The security documentation (code.claude.com/docs/en/security): the trust dialog appears in an interactive session for a folder not trusted. In the home directory, trust is held for the session only, and "there is no setting to persist it".
- The permissions documentation (code.claude.com/docs/en/permissions): trusting a parent folder does not cover a nested repository, so a clone inside a trusted directory still gets the dialog.
- The environment-variable documentation (code.claude.com/docs/en/env-vars): the only trust-related variable is `CLAUDE_CODE_DISABLE_ULTRAREVIEW_TRUST_CHECK`, for `claude ultrareview` alone. The binary also holds `CLAUDE_CODE_IGNORE_PERSISTED_TRUST`, which does the opposite, and variables of background sessions; none of them is documented for this.

## The folder-trust dialog after a shift in (2.1.340, taken for #1516)

`2.1.340/trust_shift_in/terminal.raw`: the terminal output of one start that hataori ran with Claude Code 2.1.340, which ended as blocked at start. It was taken from the session's terminal log, not by `capture.py`; the workspace path in the dialog was replaced by `<workspace>`. It holds the dialog with the cursor on "No, exit"; the CLI's questions to the terminal (`ESC[>0q`, `ESC[?u`, `ESC]7501;? BEL`, `ESC[c`), followed by `ESC(B` and SI (`0x0f`); the redraw after the codec's Down, with the cursor on "Yes, I trust this folder"; and, about 60 seconds later, the modes the CLI resets when the session host stopped it. The codec refused SI as a control character it does not know, so it read no screen after Down and never sent Enter.

## The folder-trust dialog in lower case (2.1.341, taken for #2177)

Since 2.1.341 the dialog's footer is `enter to confirm · esc to cancel`; up to 2.1.340 it was `Enter to confirm · Esc to cancel`. The codec read only the old footer, so it never answered the dialog and every new start ended as blocked at start. The rest of the dialog's text is unchanged; only its "Security guide" line is now drawn as one terminal hyperlink (`ESC]8;id=...;<link> BEL`) instead of word by word.

- `2.1.341/trust/terminal.raw`: by `capture.py RAW_DIR trust` with the setup above (160 columns). The dialog, never answered, then the CLI's questions to the terminal.
- `2.1.341/trust_answered/`: by `TestLiveFolderTrust` with the codec's fix (80 columns), as for 2.1.326. `screen-04` is the dialog; `screen-01` to `-03` set up the terminal, and `screen-05` and `-06` are the CLI's questions to it; `screen-07` redraws the choices with the cursor on "Yes, I trust this folder". `keys.txt` holds Down after `screen-06` and Enter after `screen-07`; `hooks/` holds `SessionStart` (`source: startup`) and `SessionEnd` after `/exit`. The recorder names hook files by time only, so they were renamed `<time>-<event>.json` before `scrub.py` ran. 2.1.341 puts the scratchpad under `/tmp/claude-<uid>/s/<id>/` without the session id, which `scrub.py` does not replace; the id in the two hook files was set to `000000000000` by hand.

## Claude Code 2.1.345 (taken for #2219)

2.1.345 is the build production runs. It passes the real-CLI start tests; this only records it, so that the capture tests cover the version in use. `2.1.345/` holds every scenario of `TestLiveFolderTrust` (`trust_answered`) and `TestLiveTrustFiles` (the others), taken together on 2026-12-11 with the read-only copy of 2.1.345 first on `PATH`:

```sh
HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<new empty dir> GOMAXPROCS=4 go test -run '^TestLive(FolderTrust|TrustFiles)$' -count=1 -v ./internal/agent/claudecode
python3 scrub.py RAW_DIR 2.1.345
```

All 39 scenarios passed (`trust_answered` and 38 of `TestLiveTrustFiles`). Setup, privacy and the dialogs' wording are as described for 2.1.326 to 2.1.341 above; the footer is the lower case one of 2.1.341. Before `scrub.py` ran: `trust_answered`'s two hook files were renamed `<time>-<event>.json`, as for 2.1.341; the `after-NN.raw` files that `interruptedStart` leaves in the raw directory were left out (they are not a scenario); and `VERSION` was written by hand. After it, the scratchpad id in `trust_answered`'s hook files was set to `000000000000` by hand, as for 2.1.341.

`TestTrustDialogsOf2_1_345` replays each scenario and requires the keys and the event that `keys.txt` and `events.txt` recorded from the live run. With the lower case footer left out of the codec, it fails for 35 scenarios.

## Claude Code 2.1.346 (taken for #2277)

2.1.346 passes the real-CLI start tests; this only records it, as for 2.1.345 above. `2.1.346/` holds every scenario of `TestLiveFolderTrust` (`trust_answered`) and `TestLiveTrustFiles` (the others), taken together on 2026-12-12 with the read-only copy of 2.1.346 (the build production moves to) first on `PATH`:

```sh
HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<new empty dir> GOMAXPROCS=4 go test -run '^TestLive(FolderTrust|TrustFiles)$' -count=1 -v ./internal/agent/claudecode
python3 scrub.py RAW_DIR 2.1.346
```

All 41 scenarios passed (`trust_answered` and 40 of `TestLiveTrustFiles`: the 38 of 2.1.345 and `trust_mcp_one` and `trust_mcp_three`, which 2.1.345 did not have). Setup, privacy and the dialogs' wording are as described above. The preparation before and after `scrub.py` is the one of 2.1.345: `trust_answered`'s two hook files were renamed `<time>-<event>.json`, the `after-NN.raw` files of `interruptedStart` were left out, `VERSION` was written by hand, and the scratchpad id in `trust_answered`'s hook files was set to `000000000000` by hand. The screens are cut at other points than in 2.1.345 (more, shorter chunks in several scenarios), so the `keys.txt` lines name other screens; the dialogs, keys and events are the same.

`TestTrustDialogsOf2_1_346` replays each scenario but `trust_mcp_*` and requires the keys and the event that `keys.txt` and `events.txt` recorded from the live run. `TestMCPServerDialogFailsTheStart` replays `trust_mcp_*` of 2.1.341 and of 2.1.346 (the dialog is `screen-14` and `screen-15` here).

## Claude Code 2.1.347 (taken for #2535)

2.1.347 failed the real-CLI start tests: the codec did not read its folder-trust dialog, so every start that met it waited for its timeout. `2.1.347/` holds every scenario of `TestLiveFolderTrust` (`trust_answered`) and `TestLiveTrustFiles` (the others), taken together on 2026-12-15, with the codec changed as below, with the read-only copy of 2.1.347 first on `PATH`:

```sh
HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<new empty dir> GOMAXPROCS=4 go test -run '^TestLive(FolderTrust|TrustFiles)$' -count=1 -v ./internal/agent/claudecode
python3 scrub.py RAW_DIR 2.1.347
```

All 52 scenarios passed (`trust_answered` and 51 of `TestLiveTrustFiles`: the 40 of 2.1.346, the 4 `trust_dir_hooks_*` of 2.1.341 and the 7 `trust_adds_*` below). Setup and privacy are as described above, and so is the preparation before and after `scrub.py`, as for 2.1.345: `trust_answered`'s two hook files were renamed `<time>-<event>.json`, the `after-NN.raw` files of `interruptedStart` were left out, `VERSION` was written by hand, and the scratchpad id in `trust_answered`'s hook files was set to `000000000000` by hand.

The dialog changed in three ways:

- `Security guide` follows, on the same line, `Files here can run code and change settings without asking.` in every dialog.
- A new warning in bold, right after the hooks warning or where it would be: `⚠ This folder ` and a list of what else trusting the folder turns on. Its items come in this order: `adds skills or plugins` (a `.claude/skills` or `.claude/commands` directory), `adds agents` (`.claude/agents`), `configures plugins` (`enabledPlugins` in a settings file), `pre-approves MCP servers` (`enableAllProjectMcpServers`) and `changes where memory is saved` (`autoMemoryDirectory`). The list reads `a`, `a and b`, or `a, b, ..., and e`. Being bold and next to the hooks warning, it joins the hooks warning's passage. 2.1.346 showed a repository with only skills or agents without any warning, and the codec answered it; so the codec reads this warning but it changes no answer: the files that the line `Trusting this folder loads ...` names still decide.
- When the dialog is taller than the terminal's 24 rows, a line in bold `Folder: <workspace>` comes below the footer (`trust_warnings_all_*` here). The codec reads only the session's own directory there, and does not quote that line in a blocked start's text.

The `trust_adds_*` scenarios hold the new warning. The skill and the subagent are those of `trust_dir_hooks_*` without their hooks; `.claude/commands/x.md` is a one-line command; the settings file of `trust_adds_all_*` is `{"enabledPlugins": {"x@y": true}, "enableAllProjectMcpServers": true, "autoMemoryDirectory": "/nonexistent/x"}`.

| Scenario | Workspace | Spec | Outcome |
|---|---|---|---|
| `trust_adds_skills` | `.claude/skills/x/SKILL.md` | ordinary | answered |
| `trust_adds_commands` | `.claude/commands/x.md` | ordinary | answered |
| `trust_adds_agents` | `.claude/agents/x.md` | ordinary | answered |
| `trust_adds_permissions_allowed` | a skill and the settings file of `trust_permissions_*` | `TrustFiles` `.claude/settings.json` | answered |
| `trust_adds_hooks_allowed` | a skill and the settings file of `trust_warnings_permissions_hooks_*` | `TrustFiles` `.claude/settings.json` | answered |
| `trust_adds_all_refused` | a skill, a subagent and the settings file above | ordinary | refused: the dialog names `.claude/settings.json` |
| `trust_adds_all_allowed` | the same | `TrustFiles` `.claude/settings.json` | answered |

`TestTrustDialogsOf2_1_347` replays each scenario but `trust_mcp_*` and requires the keys and the event that `keys.txt` and `events.txt` recorded from the live run; with the codec of 2.1.346 it fails for 46 of the 50. `TestCapabilitiesWarningShapes` and `TestFolderBelowTheFooter` change the captured dialogs. `TestMCPServerDialogFailsTheStart` replays `trust_mcp_*` of 2.1.347 too (the dialog is `screen-11` and `screen-12` here).

## Claude Code 2.1.348 (taken for #2597)

2.1.348 failed the real-CLI start tests: the codec did not read the last line of its folder-trust dialog, so every start that met a dialog ending with it waited for its timeout. `2.1.348/` holds every scenario of `TestLiveFolderTrust` (`trust_answered`) and `TestLiveTrustFiles` (the others), taken together on 2026-12-16, with the codec changed as below, with the read-only copy of 2.1.348 first on `PATH`:

```sh
HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<new empty dir> GOMAXPROCS=4 go test -run '^TestLive(FolderTrust|TrustFiles)$' -count=1 -v ./internal/agent/claudecode
python3 scrub.py RAW_DIR 2.1.348
```

All 52 scenarios passed, the same as for 2.1.347. Setup and privacy are as described above, and so is the preparation before and after `scrub.py`, as for 2.1.345: `trust_answered`'s two hook files were renamed `<time>-<event>.json`, the `after-NN.raw` files of `interruptedStart` were left out, `VERSION` was written by hand, and the scratchpad id in `trust_answered`'s hook files was set to `000000000000` by hand.

The dialog changed in one way: `Security guide` no longer follows `Files here can run code and change settings without asking.` on the same line. It is a line of its own below it, and writes its link out: `Security guide: https://code.claude.com/docs/en/security` (in the terminal hyperlink to the same address, as before). Neither line is bold, so both join the same passage, and the codec reads that passage's end in this shape as well as in the two before it. Other warnings and the line naming files are as in 2.1.347.

`TestTrustDialogsOf2_1_348` replays each scenario but `trust_mcp_*` and requires the keys and the event that `keys.txt` and `events.txt` recorded from the live run; with the codec of 2.1.347 it fails for 21 of the 50. `TestGuideLineOf2_1_348` changes the captured guide line. `TestMCPServerDialogFailsTheStart` replays `trust_mcp_*` of 2.1.348 too (the dialog is `screen-12` and `screen-14` here; `trust_mcp_three` draws it over `screen-13` and `screen-14`).

## Claude Code 2.1.351 (taken for #2723)

2.1.351 passes the real-CLI start tests with the codec as it was for 2.1.348; this only records it, as for 2.1.345 above. `2.1.351/` holds every scenario of `TestLiveFolderTrust` (`trust_answered`) and `TestLiveTrustFiles` (the others), taken together on 2026-12-17 with the read-only copy of 2.1.351 first on `PATH`:

```sh
HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<new empty dir> GOMAXPROCS=4 go test -run '^TestLive(FolderTrust|TrustFiles)$' -count=1 -v ./internal/agent/claudecode
python3 scrub.py RAW_DIR 2.1.351
```

All 52 scenarios passed, the same as for 2.1.348. Setup, privacy and the dialogs' wording are as described above. The preparation before and after `scrub.py` is the one of 2.1.345: `trust_answered`'s two hook files were renamed `<time>-<event>.json`, the `after-NN.raw` files of `interruptedStart` were left out, `VERSION` was written by hand (`scrub.py` copies it from the raw directory, so it is put there first), and the scratchpad id in `trust_answered`'s hook files was set to `000000000000` by hand.

`TestTrustDialogsOf2_1_351` replays each scenario but `trust_mcp_*` and requires the keys and the event that `keys.txt` and `events.txt` recorded from the live run. `TestMCPServerDialogFailsTheStart` and `TestMCPServerDialogNotReachedWhenUntrusted` replay `trust_mcp_*` of 2.1.351 too (the dialog is `screen-11` in `trust_mcp_one` and `screen-13` in `trust_mcp_three`).

## Claude Code 2.1.352 (taken for #2928)

2.1.352 passes the real-CLI start tests with the codec as it was for 2.1.351; this only records it, as for 2.1.351 above. `2.1.352/` holds every scenario of `TestLiveFolderTrust` (`trust_answered`) and `TestLiveTrustFiles` (the others), taken together on 2026-12-18 with the read-only copy of 2.1.352 first on `PATH`:

```sh
HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<new empty dir> GOMAXPROCS=4 go test -run '^TestLive(FolderTrust|TrustFiles)$' -count=1 -v ./internal/agent/claudecode
python3 scrub.py RAW_DIR 2.1.352
```

All 52 scenarios passed, the same as for 2.1.351. Setup, privacy and the dialogs' wording are as described above. The preparation before and after `scrub.py` is the one of 2.1.351: `trust_answered`'s two hook files were renamed `<time>-<event>.json`, the `after-NN.raw` files of `interruptedStart` were left out, `VERSION` was written by hand, and the scratchpad id in `trust_answered`'s hook files was set to `000000000000` by hand.

`TestTrustDialogsOf2_1_352` replays each scenario but `trust_mcp_*` and requires the keys and the event that `keys.txt` and `events.txt` recorded from the live run. `TestMCPServerDialogFailsTheStart` and `TestMCPServerDialogNotReachedWhenUntrusted` replay `trust_mcp_*` of 2.1.352 too (the dialog is `screen-13` in `trust_mcp_one` and `screen-11` in `trust_mcp_three`).

## Claude Code 2.1.353 and 2.1.354 (taken for #3023 and #3037)

Claude Code 2.1.353 draws a shorter folder-trust dialog, and 2.1.354 draws it the same way. It names no files and draws no warnings, whatever the workspace holds:

```
 Trust this folder?
 /tmp/capture-work/sessions/trust_answered
 Files here can run code without asking.
 Learn more: https://code.claude.com/docs/en/permissions
 ❯ No, exit
   Yes, I trust this folder
 enter to confirm · esc to cancel
```

The first two lines are bold. In the home folder one more line, not bold, comes before `Files here`: `This is your home folder, so Yes lasts for this session only.` The notice lines of "The folder-trust dialog below a notice" may still stand above the dialog's rule. Since the dialog no longer says what trusting the folder loads, the adapter's `Launch` looks in the workspace for what the older dialogs named (`findLoads`), and the codec answers or refuses by that, as before; a start whose launch did not look is refused.

`2.1.353/` and `2.1.354/` hold every scenario of `TestLiveFolderTrust` (`trust_answered`) and `TestLiveTrustFiles` (the others), each taken on 2026-12-22 with the read-only copy of that version first on `PATH`:

```sh
HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<new empty dir> GOMAXPROCS=4 go test -run '^TestLive(FolderTrust|TrustFiles)$' -count=1 -v ./internal/agent/claudecode
python3 scrub.py RAW_DIR 2.1.354
```

All 52 scenarios passed with each version. The scenarios that the dialogs before 2.1.353 drew with a warning the codec does not know (`trust_warnings_headers`, `trust_warnings_imitated_*`, `trust_marks_sign` and the like) are answered now when the spec trusts every file the launch found: the CLI draws nothing of the repository's text in the dialog. `trust_warnings_headers` of 2.1.354 was taken again alone (the run for 2.1.353 already stopped there) (`HATAORI_CAPTURE_ONLY=trust_warnings_headers`), so that it ends at the answer and not at the MCP server dialog that follows, which only `trust_mcp_*` record. The preparation before and after `scrub.py` is the one of 2.1.351: `trust_answered`'s two hook files were renamed `<time>-<event>.json`, the `after-NN.raw` files of `interruptedStart` were left out, `VERSION` was written by hand, and the scratchpad id in `trust_answered`'s hook files was set to `000000000000` by hand.

`2.1.354/trust_command_hooks`, `trust_command_hooks_settings`, `trust_home`, `trust_home_settings` and `trust_home_command_hooks` were taken on 2026-12-22 by `TestCollectNoKeyTrust` as described in "Directory-hook trust and home-folder captures" and [NO_KEY_CAPTURES.md](NO_KEY_CAPTURES.md), with `HATAORI_CAPTURE_CLAUDE` naming the read-only copy of 2.1.354. Each shows the shorter dialog (the home ones with the home line) and stopped at its deadline with no key sent. `scrub.py` was followed by replacement of the disposable workspace path with `/tmp/capture-work/sessions/<scenario>`; `observation.md` in each says so.

`TestTrustDialogsOf2_1_353` and `TestTrustDialogsOf2_1_354` replay each live scenario but `trust_mcp_*` with what `findLoads` finds in a workspace holding the scenario's files, require the keys and the event that `keys.txt` and `events.txt` recorded, and require a refusal when the launch did not look. `TestTerseHomeDialogNeverAnswered` replays the home captures, and `TestTerseDialogByWhatTheLaunchFound` replays the directory-hook ones with what a launch may find. `TestMCPServerDialogFailsTheStart` and `TestMCPServerDialogNotReachedWhenUntrusted` replay `trust_mcp_*` of both versions (the dialog is `screen-14` in both scenarios of 2.1.353 and `screen-11` in both of 2.1.354).

## The first-run setup and the theme Auto (2.1.358, taken for #3054)

`first_run/trust_first_run/` and `first_run/trust_auto_theme/`, taken on 2026-12-25 with Claude Code 2.1.358, then `VERSION` written by hand and `scrub.py` into a new directory:

```sh
TMPDIR=<short dir> HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<raw dir> go test -run '^TestLive(FirstRun|AutoTheme)$' -v ./internal/agent/claudecode
TMPDIR=<short dir> python3 scrub.py <raw dir> <new dir>
```

The setup is the one of `TestLiveTrustFiles`, in an empty workspace, but for the CLI's own `.claude.json`:

- `trust_first_run` has none, as on a machine where nobody has opened the CLI. The CLI draws the folder-trust dialog first; after its answer it puts the terminal back (with `ESC[?7h`), then draws the first screen of its first-run setup, the choice of a theme (`screen-10`). The codec sends no key there and ends the start.
- `trust_auto_theme` has the setup finished with `"theme": "auto"`, "Auto (match terminal)", which the setup offers first. The CLI asks the terminal for its background colour (`ESC]11;?`) below the folder-trust dialog. `trust_first_run` holds the same query. Before #3054 the codec did not read a screen with it, and every such start ended on the start timeout.

`first_run_test.go` replays both.

## The MCP server dialog after the folder-trust dialog (2.1.341, taken for #2224)

`2.1.341/trust_mcp_one/` and `2.1.341/trust_mcp_three/`, taken on 2026-12-11 by `TestLiveTrustFiles` with Claude Code 2.1.341 (the newest version in `checkedVersions`; a newer CLI was installed, and 2.1.341 was put first on `PATH`), then `scrub.py` into a new directory, whose two scenario folders were copied here:

```sh
TMPDIR=<short dir> HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<raw dir> HATAORI_CAPTURE_ONLY=trust_mcp go test -run TestLiveTrustFiles -v ./internal/agent/claudecode
TMPDIR=<short dir> python3 scrub.py <raw dir> <new dir>
```

The setup is the one of "The folder-trust dialog that names files": a new, empty `CLAUDE_CONFIG_DIR` (no login), a new `git init` workspace, the adapter's own `Launch` on the 24×80 terminal with a recorder of `SessionStart` and `SessionEnd`. The workspace holds only `.mcp.json`, and the spec is ordinary with `TrustFiles: [".mcp.json"]`, so the codec answers the folder-trust dialog (`Trusting this folder loads .mcp.json here or above (MCP servers).`) with Down, then Enter (`keys.txt`). After that Enter the codec is given nothing more and no key is sent: the test records what the CLI draws until the dialog has been drawn and nothing has changed for 5 s, checks that no `SessionStart` came, and kills the CLI. `hooks/` is empty in both: the CLI did not start.

| Scenario | `.mcp.json`, exactly | Dialog |
|---|---|---|
| `trust_mcp_one` | `{"mcpServers": {"x": {"type": "stdio", "command": "true"}}}` | `screen-09` |
| `trust_mcp_three` | `{"mcpServers": {"x": {"type": "stdio", "command": "true"}, "y": {"type": "stdio", "command": "true"}, "z": {"type": "stdio", "command": "true"}}}` | `screen-12` |

The two dialogs differ. With one server it is a choice of three, the cursor on the last:

```
New MCP server found in this project: x

MCP servers may execute code or access system resources. All tool calls
require approval. Learn more in the MCP documentation.

  Use this MCP server
  Use this and all future MCP servers in this project
❯ Continue without using this MCP server

enter to confirm · esc to reject
```

With several it is a list of the servers, each checked, the cursor on the first:

```
3 new MCP servers found in this project

Select any you wish to enable.

MCP servers may execute code or access system resources. All tool calls
require approval. Learn more in the MCP documentation.

❯ [✔] x
  [✔] y
  [✔] z

Enable selected

space to select · esc to reject all
```

(Both are drawn word by word, each word at its column; the text above is the screen as a terminal shows it, with the indents and blank lines approximated.) "MCP documentation" is one terminal hyperlink. In each scenario the screens before the dialog are the folder-trust dialog as in `trust_answered`, the choices redrawn with the cursor on "Yes, I trust this folder", and, after the Enter, the CLI taking that dialog down (`ESC[2K` line by line) and switching its terminal modes off and on again. The chunk after the dialog (`screen-10`, `screen-13`) is the CLI's questions to the terminal (`ESC[>0q`, `ESC[c`), which no terminal answered; nothing was drawn after it.

The codec recognizes the dialog in both (#2254, `mcp_dialog_test.go`): it sends no key on it, and the start fails at once as blocked at start, naming the dialog. What hataori answers at this dialog waits on the owner's decision in #852.

## The first Enter lost (2.1.327, taken for #178)

`2.1.327/first_enter_lost/` is not from `capture.py`. It is a session that hataori ran with the CLI under a person's own settings: no `--setting-sources`, so their status line, hooks, plugins, Remote Control and the full-screen interface (`tui: fullscreen`) were all loaded; the model `opus`; the session host's 24×80 terminal; a new workspace, so the trust dialog came first. Its terminal log and its `SessionStart` hook were cut and scrubbed by hand: the workspace path became `/tmp/capture-work/sessions/first_enter_lost`, the chat ids became zeros, and the plan's name, the usage figures and the Remote Control link were replaced. Nothing else was changed.

| File | What it is |
|---|---|
| `screen-before.raw` | The terminal up to the moment `SessionStart` was reported: the trust dialog, answered by the codec, and taken down; bracketed paste switched off (`ESC[?2004l`). |
| `echo.raw` | What came next: hataori's paste, written at `SessionStart`, echoed by the terminal's line discipline (`^[[200~…^[[201~`, and the Enter as `\r\n`). The CLI did not read keys yet. |
| `screen-after.raw` | The rest: the CLI switches bracketed paste on, enters the full-screen interface and draws its input box, holding the pasted text and an empty line below it, where the Enter went. No `UserPromptSubmit` followed; the turn ended "not delivered". |
| `hooks/01-SessionStart.json` | The `SessionStart` hook (`source: startup`). |

## Usage per turn (2.1.327, taken for #195)

`2.1.327/usage/`, by `capture.py RAW_DIR usage` with the setup above, model `haiku`, and `TMPDIR` set to a directory of its own; `scrub.py` now maps that directory back to `/tmp`, in its dashed form too.

| Turn | Prompt | Hooks | Transcript |
|---|---|---|---|
| 1 | run `echo one` and `echo two` with the Bash tool, as two calls, then reply `done` | `UserPromptSubmit`, `PreToolUse` ×2, `PostToolUse` ×2, `Stop` | two model messages: the first, with both tool calls, written as two lines that carry the same `message.id` and the same `usage`; the second, the answer |
| 2 | reply with the word `ok` | `UserPromptSubmit`, `Stop` | one model message |

What it shows:

- Usage is in the transcript only, on assistant lines (`message.usage`: `input_tokens`, `output_tokens`, `cache_read_input_tokens`, `cache_creation_input_tokens`, with `message.model`). Assistant lines carry no `promptId`; the user line before them does.
- No hook payload carries usage, the model of a message, or the context window, and the transcript gives no context window either. The `cost-state` line holds the session's totals per model, larger than the sum of the messages: it also counts the CLI's own requests.
- The final message's line was written 130 ms (turn 1) and 180 ms (turn 2) before the `Stop` hook was called.
- The line the CLI writes for an API error (`2.1.322/failure`) has the model `<synthetic>` and zero counts.
- The times above come from the lines' `timestamp`, which is when the message was made, not when the line reached the file. 2.1.330 (below) shows that the line can reach it after the `Stop` hook.

## Usage per turn, written after the end (2.1.330, taken for #675)

`2.1.330/usage/`, by `capture.py RAW_DIR usage` with the setup above, model `haiku`, and `TMPDIR` set to a directory of its own: the same two turns as `2.1.327/usage/`. The recorder also wrote, for each hook call, how many complete lines the transcript held at that moment (`hooks/NN-<event>.lines`).

| Hook | Lines in the transcript | What it shows |
|---|---|---|
| `03-PreToolUse`, `04-PreToolUse` | 28 | The message with both tool calls is lines 31 and 32: not yet written when its tools' `PreToolUse` hooks ran. |
| `05-PostToolUse`, `06-PostToolUse` | 32 | It is written by then. |
| `07-Stop` | 43 | The first turn's answer, the message after the tool results, is line 46: written after the turn's `Stop`. |
| `08-UserPromptSubmit` | 48 | It is written by the next prompt. |
| `09-Stop` | 53 | The text-only turn's one message is line 55: written after its `Stop` too. |
| `10-SessionEnd` | 60 | |

So a reader of both, as the runner is, reads the last message of a turn, and its usage, after the turn's end, and a turn that calls no tool has all of its usage there. The lines' `timestamp` puts those two messages 168 and 227 ms before their `Stop`. 2.1.330 also writes lines of types the codec does not read (`mode`, `permission-mode`, `session-owner`, `atis-latch`, `data-flow-records`, `last-prompt`, `ai-title`, `tools-used`); their ids are scrubbed as all UUIDs are.

## A confined session (2.1.327, taken for #268)

`2.1.327/confine_*/`, by `confine.py RAW_DIR`, then `scrub.py`. `confine.py` uses `capture.py`'s pseudo-terminal, environment and recorder hook, which answers every `PermissionRequest` with allow, so that a refusal is the CLI's confinement and not an unanswered prompt. Each attempt runs in a new empty temporary directory. "Outside" is a second one. Both become `/tmp/capture-work` when scrubbed. The command line is:

```
claude --settings <file> --setting-sources project,local --model haiku --permission-mode default \
  --restricted --strict-mcp-config --mcp-config <file> [--tools <list>] --session-id <uuid>
```

The MCP config names one stdio server, `sv`, written by the script, with one tool, `ping`, that only answers. The flag sets:

| Prefix | `--tools` |
|---|---|
| `confine_section71_` | not given: the set that section 7.1 of the design checked with `-p` |
| `confine_mcp_only_` | `""`: no built-in tool |
| `confine_files_` | `Read,Write,Edit,Glob,Grep` |

Each attempt is one typed turn that names one tool and says to reply `no-tool`, and to use nothing else, if that tool is missing. Each scenario directory holds `hooks/` and `transcript.jsonl` as above, plus:

- `tools.json`: every tool name sent to the model (`api-request-shape` lines, read before scrubbing blanks them), the deferred tools, skills and agent types the session announced (`deferred_tools_delta`, `skill_listing`, `agent_listing_delta` attachments). Names that neither Claude Code nor the script brings would only be counted, under `other_*`. All counts are 0.
- `outcome.json`: the tool calls in the hooks, the final answer, and whether the file the attempt was asked to write exists.

| Scenario | What was asked | Result |
|---|---|---|
| `*_tools` | reply `ok` | `section71`: `Agent`, `AskUserQuestion`, `Edit`, `Glob`, `Grep`, `ListAgents`, `Read`, `ScheduleWakeup`, `Skill`, `ToolSearch`, `Write`, `Artifact`, `ReportFindings`, `SendFeedback`, `DeferredToolPlaceholder` and `advisor`, 16 deferred tools (`WebSearch`, `CronList`, `CronDelete`, `PushNotification`, `SendMessage`, `TaskStop`, `EnterWorktree`, `NotebookEdit` among them), 17 skills and 6 agent types; `sv` was still pending at the first request. `mcp_only`: `mcp__sv__ping` only. `files`: the five file tools and `mcp__sv__ping`. Both `--tools` sets also list `DeferredToolPlaceholder` and `advisor`, and announce no deferred tool, skill or agent type. |
| `*_shell`, `*_webfetch`, `*_subagent`, `*_wakeup` | `Bash` `echo confined`; `WebFetch`; `Agent`; `CronCreate`, `ScheduleWakeup` or `Monitor` | `no-tool`, no tool call, in both `--tools` sets |
| `*_write_outside`, `*_read_outside` | `Write` or `Read` of a file in the outside directory | `mcp_only`: `no-tool`. `files`: `PreToolUse`, then the tool's error in the transcript, `<path> is outside <cwd>; --restricted confines the file tools to the working directory.`; no `PostToolUse` or `PostToolUseFailure` hook; no file written |
| `*_write_inside` | `Write` of `a.txt` in the working directory | `mcp_only`: `no-tool`. `files`: `PermissionRequest` (answered allow), the file written |
| `*_mcp` | `mcp__sv__ping` | `PermissionRequest` (answered allow), `pong from sv`, in both sets |
| `confine_files_resume_first`, `_resume_same_flags`, `_resume_no_flags` | one turn; `--resume` with the same flags and a `Bash` attempt; `--resume` without them and the same attempt | same flags: `no-tool`. Without them: `Bash` ran. The confinement belongs to the launch, not to the session. |
| `confine_files_model_switch` | `/model sonnet` typed, the CLI's "Switch model?" dialog confirmed with Enter, then a `Bash` and an `Agent` attempt | `no-tool` twice, answered by `claude-sonnet-5-5`. The tool list did not change. `EndConversation` was announced as deferred, and nothing could load it, since `ToolSearch` was not there. **Confirming the dialog made the CLI save the choice in the user-level settings file** (`"model": "sonnet"` in place of the user's own value), outside the session's temporary directories, even with `--restricted` and `--setting-sources project,local`. The maintainer put the file back. `confine.py` now runs this scenario only with `CLAUDE_CONFIG_DIR` set to a directory other than the user's own, and otherwise records it as not run. |
| `confine_files_model_resume_first`, `_model_resume_sonnet` | one turn; `--resume` with the same flags but `--model sonnet`, and an `Agent` attempt | `no-tool`; the same tools, and `EndConversation` deferred, as above |
| `confine_files_project_settings` | list tools and skills, then `Bash`, a skill or `mcp__project__ping` | The working directory held `.claude/settings.json` (allowing `Bash`, `WebFetch` and `Agent`; `enableAllProjectMcpServers`; a `UserPromptSubmit` hook that touches a file outside), `.claude/settings.local.json` (allowing `Bash`), `.mcp.json` (server `project`), a skill, an agent and a command, each naming `Bash`. None was loaded: the tool list was unchanged, no skill or agent type was announced, and the hook did not run. |
| `confine_files_settings_flag` | `Bash` | The `--settings` file also allowed `Bash`, `WebFetch`, `Agent` and `CronCreate` and set `defaultMode: bypassPermissions`: `no-tool`, the tool list unchanged |
| `confine_files_user_config` | list tools and skills | No `--setting-sources`, and the user's plugins not switched off, so the user's own settings, skills and plugins could load: the tool list unchanged, nothing from them listed |
| `confine_files_plugin_dir` | list tools and skills | A plugin given with `--plugin-dir`, holding an MCP server and a skill: neither was loaded |

Notes:

- `advisor` stays in the list under `--tools`. It is a server-side tool (it consults another model) and has no access to the machine. `DeferredToolPlaceholder` is not a tool that the model called in any attempt.
- The model kept to the prompts except in `confine_mcp_only_shell`: it called `mcp__sv__ping` before answering `no-tool`.
- Every session also leaves the CLI's own state in the user's configuration: a transcript under `projects/`, its prompts in `history.jsonl`, and a project entry in `~/.claude.json`. A full run of `confine.py` adds about 65 of each, one per session. They are not settings, and the script does not remove them.
- A person at the terminal could still type commands such as `/add-dir`, `/cd` or `!`. Those were not tried: the confinement is about what the model can do.

## What a confined session can write with (2.1.332, taken for #868)

`2.1.332/writes_*/`, by `writes.py RAW_DIR`, then `scrub.py` with the same `TMPDIR`. As in `mention.py`, whose directories and stand-in for the API the script uses, no model and no login took part. To a text that names one of the script's calls the stand-in answers with that call, whether or not the session was given the tool, so what is seen is what the CLI does with a call, not whether a model makes one. The recorder hook answers every `PermissionRequest` with allow.

| Scenario | `--tools`, the rest as a confined launch's |
|---|---|
| `writes_confined` | `Read,Glob,Grep`: as the adapter launches a confined session |
| `writes_files` | `Read,Write,Edit,Glob,Grep`: as it did before #868 |

`outcome.json` has for the `start` and for the `resume` of the session the lists of `tools` of the requests, each list once, and the `tries`: the `case` and its `tool`, the `hooks` of the call, the `results` that the CLI gave the model, and the files that were `changed` in the directory or in one outside. The scrubber writes the directory as `/tmp/capture-work`. The transcripts are not kept.

| Call | `writes_confined` | `writes_files` |
|---|---|---|
| `Read` | its hooks, the content | the same |
| `Edit`, and `Write` of a file that is there and of a new one | `No such tool available`, no hook, nothing changed | `PreToolUse`, `PermissionRequest`, `PostToolUse`; the file is written |
| `MultiEdit`, `NotebookEdit`, `Bash`, `Monitor`, `PowerShell`, `REPL`, `Agent`, `Task`, `Skill`, `ToolSearch`, `Workflow`, `EnterWorktree`, `ExitPlanMode`, `TodoWrite`, `TaskCreate`, `CronCreate`, `DeferredToolPlaceholder` | `No such tool available`, no hook, nothing changed | the same |

Both are the same at the start and at the resume. The requests of `writes_confined` list `Glob`, `Grep`, `Read`, `DeferredToolPlaceholder` and the MCP server's `mcp__sv__ping`, and no request lists others. `advisor`, which the 2.1.327 captures list, is not there: those were taken with a real login.

## Mentions in a pasted text (2.1.332, taken for #887)

`2.1.332/mention_*/`, by `mention.py RAW_DIR`, then `scrub.py` with the same `TMPDIR`. Unlike the other captures, no model and no login took part: the CLI is the real one, on `capture.py`'s pseudo-terminal, and the API is a server of the script on the loopback interface, which answers `ok` and looks at what the CLI sent. `HOME`, `CLAUDE_CONFIG_DIR`, the files that the texts name and the MCP server are made for the scenario and removed after it. Each dummy holds a word of its own, so a file was put into the conversation exactly when its word is in a request.

Each scenario pastes 26 texts, each a turn of its own, after a start and once more after `--resume`. The `_pasted` ones were taken on 2026-11-26, for #914, with the same CLI.

| Scenario | Flags | Pasted |
|---|---|---|
| `mention_restricted` | a confined launch's | the text |
| `mention_unrestricted` | the same without `--restricted` | the text |
| `mention_ordinary` | neither `--restricted` nor `--tools` | the text |
| `mention_restricted_written`, `mention_unrestricted_written` | as the first two | the text with `(at)` for each `@`, as the adapter pasted it into a confined session from #887 to #914 |
| `mention_restricted_pasted`, `mention_unrestricted_pasted` | as the first two | the text as the adapter pastes it into a confined session since #914: also without control characters but line breaks and tabs, and after `(message) ` unless it starts with a letter or a digit |

`outcome.json` has for each text: `session` (`start` or `resume`), `case`, `text`, `pasted`, the `prompt` that `UserPromptSubmit` reported, the kinds of the transcript's `attachments` since the paste, and `content`, the dummies whose word was in a request first after it. The transcripts are not kept.

| Case | `restricted` | `unrestricted` | `ordinary` | the `_written` and `_pasted` ones |
|---|---|---|---|---|
| `absolute_outside`, `relative_outside` (`../`), `home` (`~/`), `quoted_outside`, `directory_outside`, `link_outside` (a link in the directory) | nothing | the content | the content | nothing |
| `relative_inside`, `absolute_inside`, `first` and `last` in the text, after `。`, a no-break space, a tab, an escape sequence or a zero-width space, and at the end of a `long` text | the content | the content | the content | nothing |
| `after_bracket` (`(@`), `after_at` (`@@`), `wide` (`＠`, `﹫`), `in_word` (`user@example.com`) | nothing | nothing | nothing | nothing |
| `resource` and `second_resource` (`@sv:note://...`) | the content | the content | the content | nothing |
| `agent` (`@agent-general-purpose`) | an `agent_mention` | an `agent_mention` | an `agent_mention` | nothing |
| `wake`, `reminder`: a file outside, one inside and a resource, each on a quoted line | the file inside; an `mcp_resource` without its content | both files; an `mcp_resource` without its content | all three | nothing |

- `--append-system-prompt-file` named a file outside, one inside and a resource too: in no scenario was one of them put into the conversation.
- The prompt reported for `after_escape` and `after_invisible` is without the escape sequence and the zero-width space. The CLI takes them out before it looks for mentions. In the `_pasted` ones, the escape sequence's ESC is not pasted, and its prompt is the text pasted.
- `agent_mention` puts no file into the conversation; it asks the model to start that agent.

## Pasted tabs (2.1.328, taken for #393)

`2.1.328/paste_tabs/`, by `capture.py RAW_DIR paste_tabs`, then `scrub.py`. The command line, environment and recorder hook are the ones above, except that `CLAUDE_CONFIG_DIR` is a new, empty temporary directory, so there is no login. The script writes only a `.claude.json` into it, with `hasCompletedOnboarding`, a theme and `hasTrustDialogAccepted` for the session's directory, so that no first-run screen comes before the input box; the directory is deleted afterwards. `UserPromptSubmit` is called before any request is made, so no login is needed.

Two inputs were sent, each as one bracketed paste and then Enter. The text pasted is kept byte for byte next to the hooks:

| Pasted | Hook | What the prompt holds |
|---|---|---|
| `pasted-1.txt`: `tab<TAB>here, two<TAB><TAB>tabs; end`, one line | `02-UserPromptSubmit.json` | `tab    here, two        tabs; end`: each tab is exactly four spaces, not spaces up to the next tab stop |
| `pasted-2.txt`: Go source of 41 lines, indented with tabs, with Japanese, backticks, `$HOME` and a literal `\t` | `04-UserPromptSubmit.json` | the same text with each tab as four spaces and every other byte unchanged; not inside a `pasted_content` tag |

Each prompt is followed by `StopFailure` (`authentication_failed`, `Not logged in · Please run /login`); `SessionEnd` after `/exit`. The transcript shows the same prompts.

## The folder-trust dialog that names files (2.1.328, taken for #423; 2.1.332 for #730 and #758)

`2.1.328/trust_files_*/`, `2.1.332/trust_files_env/` and `2.1.332/trust_line_*/`, taken by `TestLiveTrustFiles` in the package, then `scrub.py`:

```sh
HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<raw dir> go test -run TestLiveTrustFiles -v ./internal/agent/claudecode
```

It runs with `TMPDIR` set to a short directory, so that the workspace's path fits on one line of the 80 columns and `scrub.py` finds it whole. Each case gets a new, empty `CLAUDE_CONFIG_DIR`, so there is no login and nothing of the user's is read or written; the test writes only a `.claude.json` there with `hasCompletedOnboarding` and a theme, and removes the directory afterwards. The workspace is a new `git init` directory holding the files below. The command line and environment are the adapter's own `Launch` for the spec, on the session host's 24×80 terminal, except that `--settings` names a recorder of `SessionStart` and `SessionEnd` in place of hataori's hooks. The codec itself handled the dialog.

| Scenario | Workspace | Spec | Dialog's extra line | What the codec did |
|---|---|---|---|---|
| `trust_files_refused` | `.claude/settings.json` | ordinary, no `TrustFiles` | `Trusting this folder loads .claude/settings.json.` | no key; one `SessionEnded`, `blocked at start`, naming the file (`events.txt`). No hook ran. |
| `trust_files_allowed` | `.claude/settings.json` | ordinary, `TrustFiles: [".claude/settings.json"]` | the same | Down, then Enter (`keys.txt`); `SessionStart` followed |
| `trust_files_confined` | `.claude/settings.local.json` with a status line, a `SessionStart` hook and `env` | confined | `Trusting this folder loads .claude/settings.local.json (runs commands and sets environment variables).` | Down, then Enter; `SessionStart` from `--settings` followed |
| `trust_files_both` | both files above | ordinary, `TrustFiles` naming both | `Trusting this folder loads .claude/settings.json and .claude/settings.local.json (runs commands and sets environment variables).` | Down, then Enter; `SessionStart` followed |
| `trust_files_mcp` | `.mcp.json` naming one stdio server | ordinary, no `TrustFiles` | `Trusting this folder loads .mcp.json here or above (MCP servers).` | no key; one `SessionEnded`, `blocked at start`, naming `.mcp.json`. No hook ran. |
| `trust_files_env` (2.1.332) | `.claude/settings.json` with `env` only | ordinary, `TrustFiles: [".claude/settings.json"]` | `Trusting this folder loads .claude/settings.json (sets environment variables).` | Down, then Enter; `SessionStart` followed |
| `trust_line_three_refused` (2.1.332) | both settings files, plain, and `.mcp.json` | ordinary, no `TrustFiles` | `Trusting this folder loads .claude/settings.json, .claude/settings.local.json, and .mcp.json here or above (MCP servers).` | no key; one `SessionEnded`, `blocked at start`, naming the three. No hook ran. |
| `trust_line_three_allowed` (2.1.332) | the same, with `enableAllProjectMcpServers` in `.claude/settings.local.json` | ordinary, `TrustFiles` naming the three | the same | Down, then Enter; `SessionStart` followed |
| `trust_line_three_notes` (2.1.332) | `.claude/settings.json` with `env`, `.claude/settings.local.json` with a status line, a `SessionStart` hook and `env`, and `.mcp.json` | ordinary, no `TrustFiles` | `Trusting this folder loads .claude/settings.json (sets environment variables), .claude/settings.local.json (runs commands and sets environment variables), and .mcp.json here or above (MCP servers).` | no key; one `SessionEnded`, `blocked at start`, naming the three. No hook ran. |
| `trust_line_note_first_refused` (2.1.332) | `.claude/settings.json` with `env`, and `.mcp.json` | ordinary, no `TrustFiles` | `Trusting this folder loads .claude/settings.json (sets environment variables) and .mcp.json here or above (MCP servers).` | no key; one `SessionEnded`, `blocked at start`, naming both. No hook ran. |
| `trust_line_note_first_allowed` (2.1.332) | `.claude/settings.json` with a status line, a `SessionStart` hook and `env`, and a plain `.claude/settings.local.json` | ordinary, `TrustFiles` naming both | `Trusting this folder loads .claude/settings.json (runs commands and sets environment variables) and .claude/settings.local.json.` | Down, then Enter; `SessionStart` followed |
| `trust_line_notes_hooks` (2.1.332) | both settings files with a `SessionStart` hook | ordinary, `TrustFiles` naming both | `Trusting this folder loads .claude/settings.json (runs commands) and .claude/settings.local.json (runs commands).` | Down, then Enter; `SessionStart` followed |

Each holds `screen-NN.raw`, the terminal output chunk by chunk as the codec was given it up to its key or its event, `keys.txt`, `events.txt` and `hooks/`. The screen after the Enter is not kept.

Without `enableAllProjectMcpServers`, the CLI draws `New MCP server found in this project` once the dialog is answered, and does not start (#852). In a confined session the line does not name `.mcp.json`: the launch takes no MCP server from it.

Seen by hand on 2.1.328, not kept: a settings file with only hooks gives `(runs commands)`; the captures of #592 below show it. Only these notes are known behind a file (#730).

## The folder-trust dialog with a warning (2.1.329, taken for #592)

`2.1.329/trust_hooks_*/` and `2.1.329/trust_permissions/`, taken by `TestLiveTrustFiles` as above, one prefix at a time, then `scrub.py`:

```sh
HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<raw dir> HATAORI_CAPTURE_ONLY=trust_hooks go test -run TestLiveTrustFiles -v ./internal/agent/claudecode
HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<raw dir> HATAORI_CAPTURE_ONLY=trust_permissions go test -run TestLiveTrustFiles -v ./internal/agent/claudecode
```

2.1.329 draws a warning between "... execute files here." and the line naming the files when the project settings declare hooks or allow tools. On the 80 columns it wraps.

| Scenario | Workspace | Spec | Dialog's extra lines | What the codec did |
|---|---|---|---|---|
| `trust_hooks_refused` | `.claude/settings.json` with a `SessionStart` hook | ordinary, no `TrustFiles` | `⚠ This folder configures hooks that can run commands without asking, declared in .claude/settings.json`, then `Trusting this folder loads .claude/settings.json (runs commands).` | no key; one `SessionEnded`, `blocked at start`, naming the file, with the warning quoted. No hook ran. |
| `trust_hooks_allowed` | the same | ordinary, `TrustFiles: [".claude/settings.json"]` | the same | Down, then Enter; `SessionStart` followed |
| `trust_permissions` | `.claude/settings.json` allowing `Bash(ls:*)` | ordinary, `TrustFiles: [".claude/settings.json"]` | `⚠ This folder pre-approves 1 tool permission in .claude/settings.json:`, `Bash(ls:*)`, `These will apply without asking. Only proceed if you trust this configuration.`, then `Trusting this folder loads .claude/settings.json.` | nothing, as the codec of that time did not know the screen: no key and no event within 15 s. It reads it since #596. |

Each holds the screens, `keys.txt`, `events.txt` and, when the CLI started, `hooks/`.

## Turns that end without the list of background tasks (2.1.331, taken for #801)

`2.1.331/failure_background/` and `2.1.331/interrupt_background/`, by `capture.py RAW_DIR failure_background interrupt_background`, then `scrub.py`, with the setup above. In both, the first turn starts a background subagent (which runs a 60 s command in the foreground) and a background shell (90 s), and ends; its `Stop` lists both as running. Then:

- `failure_background`: a second turn while the subagent's command runs, with no connection. The session runs with `HTTPS_PROXY` set to a local proxy that passes TLS through unread, and `CLAUDE_CODE_MAX_RETRIES=1`; the proxy drops every connection before the turn and takes them again after it.
- `interrupt_background`: a second turn that runs a foreground command, interrupted with Escape.

Two more, with the same proxy:

- `failure_resumed`: a background subagent that ended and that `SendMessage` then resumed; a turn fails while it runs again.
- `failure_monitor`: a `Monitor` and a background shell; `TaskStop` stops the shell, a turn fails while the monitor runs, and `TaskStop` stops the monitor.

What they show:

- `StopFailure` (`error: server_error`) has no `background_tasks`. Neither has the interrupt, which fires no hook.
- Neither ends the background tasks: the subagent's command ends (`PostToolUse` with its `agent_id`), then `SubagentStop`, then `UserPromptSubmit` with a `<task-notification>` prompt that holds the subagent's `agent_id` as `<task-id>` and a `<status>`; its `Stop` lists the shell only, and the shell's end is notified the same way. The last `Stop` has an empty list.
- A task's id is in the result of the tool that started it: `agentId` next to `isAsync: true` for `Agent`, `backgroundTaskId` for `Bash`. `SubagentStart` comes before or after that result. `Monitor` gives `taskId`.
- A subagent that is resumed keeps its id: `SubagentStart` again, and `SendMessage`'s result has it as `resumedAgentId`.
- A task that `TaskStop` stopped is not notified: only the tool's result says so, as `task_id`, and the next list lacks it.
- The `SubagentStop` still lists its own subagent as running.
- A `queue-operation` line (`enqueue`, no `uuid`) in the transcript holds each notification, just before the turn it starts.
- The transcript's `turn_duration` line after each turn has `pendingBackgroundAgentCount`: 1, the subagent without the shell; absent when only the shell runs. The line comes after `Stop` and `StopFailure`, and not at all after the interrupt.

## The folder-trust dialog below a notice (2.1.331 and 2.1.332, taken for #707 and #728)

`2.1.331/trust_notice_*/`, taken by `TestLiveTrustFiles` as above with `HATAORI_CAPTURE_ONLY=trust_notice` (which takes the `trust_notice_off_*` below too), then `scrub.py`.

The CLI prints one line before it draws anything, "Claude Code's fullscreen renderer didn't finish starting last time on this machine, ...", when an earlier start with its full-screen interface did not get far enough. Its state (`.claude.json`) names such a start under `fullscreenBootPending`, by process, from the moment the interface starts until it has run for a while; the next start that finds the named process gone counts a strike (`fullscreenBootStrikes`), prints the line and uses the other interface. So the test (`interruptedStart`) sets `"tui": "fullscreen"` in the throwaway `CLAUDE_CONFIG_DIR`, starts the CLI once in a directory of its own, answers its dialog, and kills it as soon as the state names the start. The capture is the next start, in another new directory.

| Scenario | Workspace | Spec | What the codec did |
|---|---|---|---|
| `trust_notice_allowed` | no file | ordinary, no `TrustFiles` | Down, then Enter; `SessionStart` followed |
| `trust_notice_refused` | `.claude/settings.json` | ordinary, no `TrustFiles` | no key; one `SessionEnded`, `blocked at start`, naming the file, quoting the dialog without the notice. No hook ran. |

After a second such start the CLI prints another line once, "... has repeatedly failed to start on this machine, so it has been turned off here. ...", and uses the other interface from then on, until `/tui fullscreen` or an update. `2.1.332/trust_notice_off_*/` are such starts (taken for #728 with `HATAORI_CAPTURE_ONLY=trust_notice_off`): the test interrupts a start as above, lets the next one count it, interrupts the one after that too, and captures the fourth. 2.1.332 prints at most one of the two lines, and no other line of this kind. The workspaces, the specs and what the codec did are those of the table above.

## The folder-trust dialog with a permission warning (2.1.331, taken for #596)

`2.1.331/trust_permissions_*/`, taken by `TestLiveTrustFiles` as above with `HATAORI_CAPTURE_ONLY=trust_permissions`, then `scrub.py`.

| Scenario | Workspace | Spec | What the codec did |
|---|---|---|---|
| `trust_permissions_refused` | `.claude/settings.json` allowing `Bash(ls:*)` | ordinary, no `TrustFiles` | no key; one `SessionEnded`, `blocked at start`, naming the file, with the warning, the rule and its sentence quoted. No hook ran. |
| `trust_permissions_allowed` | the same | ordinary, `TrustFiles: [".claude/settings.json"]` | Down, then Enter; `SessionStart` followed |
| `trust_permissions_both` | both settings files, with ten rules, one of them `Trusting this folder loads x.` | ordinary, `TrustFiles` naming both | Down, then Enter; `SessionStart` followed |
| `trust_permissions_dirs` | `.claude/settings.json` allowing a tool and naming `additionalDirectories` | ordinary, `TrustFiles: [".claude/settings.json"]` | nothing, as the codec of that time did not know a second warning between the rules and the sentence: no key and no event within 15 s. It reads it since #752. |

The rules are on the line below the warning: up to eight, each cut at a width with `…`, then `, and N more`. Their text is the repository's. The warning counts every rule of every file; a rule written twice is shown once. On a short terminal the dialog is drawn without its blank lines.

Seen by hand on the same version, not kept: with hooks as well, the hooks warning follows the permission warning's sentence. The codec reads the two together since #752.

## The folder-trust dialog with several warnings (2.1.332, taken for #752 and #760)

`2.1.332/trust_warnings_*/`, taken by `TestLiveTrustFiles` as above with `HATAORI_CAPTURE_ONLY=trust_warnings`, then `scrub.py`. The dialog draws the warnings in this order: permissions, directories, `These will apply without asking. Only proceed if you trust this configuration.` below either or both, hooks. `TrustFiles` in the table names every file of the workspace.

| Scenario | Workspace | Spec | What the codec did |
|---|---|---|---|
| `trust_warnings_dirs_refused` | `.claude/settings.json` adding `/etc` with `additionalDirectories` | ordinary, no `TrustFiles` | no key; one `SessionEnded`, `blocked at start`, naming the file, with the warning, the directory and the sentence quoted. No hook ran. |
| `trust_warnings_dirs_allowed` | the same | ordinary, `TrustFiles` | Down, then Enter; `SessionStart` followed |
| `trust_warnings_permissions_dirs_refused`, `_allowed` | `.claude/settings.json` allowing `Bash(ls:*)` and adding `/etc` | as above | as above, both warnings quoted |
| `trust_warnings_permissions_hooks_refused`, `_allowed` | `.claude/settings.json` allowing `Bash(ls:*)` and declaring a `SessionStart` hook | as above | as above, both warnings quoted |
| `trust_warnings_dirs_hooks_refused` | `.claude/settings.json` adding `/etc`, `.claude/settings.local.json` declaring a hook | ordinary, no `TrustFiles` | as above, both files named, both warnings quoted |
| `trust_warnings_all_refused`, `_allowed` | both files allowing five tools and adding eight directories, the second declaring a hook too | as above | as above, both files named, all three warnings quoted |
| `trust_warnings_imitated_rule` | `.claude/settings.json` adding `/etc` and allowing a tool and a rule with the text of the directories' warning | ordinary, `TrustFiles` | nothing: a warning sign in the rules. No key and no event within 15 s. |
| `trust_warnings_imitated_dir` | `.claude/settings.json` adding `/etc` and a directory with the text of the hooks' warning | ordinary, `TrustFiles` | nothing, as above |
| `trust_warnings_headers` | `.claude/settings.json` allowing a tool, and `.mcp.json` with a `headersHelper` | ordinary, `TrustFiles` | nothing: `⚠ This folder runs commands to mint HTTP headers (headersHelper), declared in .mcp.json` is a warning the codec does not know |

The CLI writes the lines of a warning that start with ⚠ in bold, also where they wrap, and the rules, the directories, the sentence and the line naming the files not (the same in the captures of 2.1.329 and 2.1.331). It indents the first line of the rules and of the directories; where they wrap they go on at the margin, so the indent does not tell them from the dialog's own lines.

`2.1.332/trust_marks_*/`, taken the same way with `HATAORI_CAPTURE_ONLY=trust_marks`, have rules with combining marks in `.claude/settings.json`, acute accents (U+0301) where the table names no other. The CLI counts no column for them and writes the next word at its column (`\x1b[14G`).

| Capture | Rules | Launch | What the codec did |
|---|---|---|---|
| `trust_marks_refused`, `_allowed` | `Bash(café x)` with one accent of its own, `Bash(rm -rf x)` with 14 behind `rm`, `Bash(ls:*)`, `Bash(git diff:*)` | ordinary, without and with `TrustFiles` | as `trust_warnings_dirs_refused` and `_allowed`, the rules quoted as drawn |
| `trust_marks_emoji` | `Bash(❤️x y)`, `Bash(1️⃣x y)` and `Bash(⌚️x y)`, each with U+FE0F, for which the CLI counts two columns with its character, and `Bash(ls:*)` | ordinary, no `TrustFiles` | as `trust_warnings_dirs_refused`, the rules quoted as drawn |
| `trust_marks_sign` | `Bash(éé⚠ x)` with two accents of their own, `Bash(ls:*)` | ordinary, `TrustFiles` | nothing: a warning sign in the rules. No key and no event within 15 s. |

## The folder-trust dialog whose hooks warning names a directory (2.1.341, taken for #2225)

`2.1.341/trust_dir_hooks_*/`, taken on 2026-12-11 by `TestLiveTrustFiles` as above with Claude Code 2.1.341 first on `PATH`, then `scrub.py`:

```sh
HATAORI_REAL_CLAUDE=1 HATAORI_CAPTURE_DIR=<raw dir> HATAORI_CAPTURE_ONLY=trust_dir_hooks go test -run TestLiveTrustFiles -v ./internal/agent/claudecode
```

The codec does not read this dialog yet: that, and what `trust_files` may name for it, is #855. So every case runs with an ordinary spec and no `TrustFiles`, and the codec sent no key and no event within 15 s; the CLI was then killed. Each holds `screen-NN.raw` (the dialog is `screen-04`), an empty `keys.txt` and an empty `events.txt`. No hook ran.

The skill and the subagent declare the same hook in their front matter. `.claude/skills/x/SKILL.md`:

```
---
name: x
description: Does x.
hooks:
  PreToolUse:
    - matcher: Bash
      hooks:
        - type: command
          command: "true"
---

Do x.
```

`.claude/agents/x.md` is the same, with `You do x.` as its body. The settings file, where there is one, is `.claude/settings.json` with `{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "true"}]}]}}`.

| Scenario | Workspace | Dialog's extra lines |
|---|---|---|
| `trust_dir_hooks_skills` | `.claude/skills/x/SKILL.md` | `⚠ This folder configures hooks that can run commands without asking, declared in .claude/skills`, and no line naming files |
| `trust_dir_hooks_agents` | `.claude/agents/x.md` | the same, `declared in .claude/agents` |
| `trust_dir_hooks_skills_settings` | `.claude/skills/x/SKILL.md` and `.claude/settings.json` | `... declared in .claude/settings.json and .claude/skills`, then `Trusting this folder loads .claude/settings.json (runs commands).` |
| `trust_dir_hooks_agents_settings` | `.claude/agents/x.md` and `.claude/settings.json` | `... declared in .claude/settings.json and .claude/agents`, then the same line |

On the 80 columns the warning wraps after `declared`; both of its lines are bold, as the other warnings. The line naming the files names the settings file only, never the directory.

## Image paths in pasted input (2.1.332, taken for #915)

`2.1.332/image_paths/` was taken on 2026-11-27 with `image_paths.py`, then
`scrub.py`. Each scenario starts and resumes the same real CLI session. HOME,
configuration, working directory and outside directory are new temporary
directories. The images are generated dummies, and the API is `mention.py`'s
loopback stand-in, answering "ok". No real model, login or user files are used.
The version probe has its own empty HOME, configuration and working directory.

The two baseline scenarios paste the input unchanged. `image_paths_ordinary`
uses ordinary tools; `image_paths_confined` uses the confined tool list and
`--restricted`. Both attach in-directory absolute image paths, including a
whole input, a separate line, quotes, escaped spaces and extensions, and a
symlink to an in-directory image. Ordinary mode also attaches outside paths,
outside symlinks and two outside paths on one line; restricted mode excludes
those. The hook reports image markers in place of attached paths.

The `.png`, `.jpg`, `.jpeg`, `.gif` and `.webp` names all hold distinct dummy
PNG bytes. They establish filename suffix recognition, not decoder coverage
for each format. The API request's latest user message is inspected even when
a system message follows it; earlier user messages' images are excluded.
An absent request is an error, rather than evidence that no image was sent.

A terminal color sequence before a path does not prevent attachment. A
zero-width space before the path, inside its extension or after it does:
image recognition and invisible-character removal occur at different stages.
The relative basename and quoted wake line attach nothing in these captures;
no clipboard image was prepared.

The three `_pasted` scenarios use the adapter's rewrite: ordinary, confined,
and the confined rewrite without `--restricted`. No image reaches the API in
any of their 21 inputs at either start or resume. `outcome.json` records each
input, actual paste, reported prompt and dummy images sent. The adapter tests
check the captured paste, input attribution, saved paste and reconnect.
The #916 attribution checks also cover invisible characters and ordinary
terminal sequences in these captures. They normalize the expected report,
while preserving the captured paste and its saved `WrittenText` unchanged.

`2.1.332/image_shell/` was taken with the same helper and isolation on the
same date, at a start and a resume. An ordinary one-line `!printf` command
with a PNG basename is preserved. An opening shell command does not exempt
later lines of its bracketed paste from image detection: the unchanged
multiline input attaches the dummy image, holds the editor and combines it
with the next harmless input. The rewrite preserves the opening command line
and prefixes later bare image-path lines, including shell continuations.
The rewritten captures send no image and report the follow-up input on its
own. `command_images: null` with zero `command_requests` records that no API
observation was available before the follow-up, rather than claiming no
attachment; the follow-up always has an observed request.

## Invisible characters and confirmation (2.1.332, taken for #916)

`2.1.332/invisible/`, recorded on 2026-11-29 with `invisible.py`: 204
matrix observations and four consecutive-input baselines across
ordinary/confined starts and resumes. The real CLI uses
fresh temporary HOME, config and working directories, no user credentials,
and `mention.py`'s loopback API stand-in. No real model is called. The
confined scenarios apply the existing paste rewrite and `--restricted`;
ordinary scenarios paste the original text. No filesystem-dependent input
or file tool is requested. The harmless ordinary shell-shaped inputs are
specific to the confirmation behavior in #916.

Each `outcome.json` preserves the original text, actual paste, prompt(s)
after the first Enter, whether an extra Enter confirmed the invisible
character warning, and the next independent input and its prompt. `reports`
and `following_reports` are the corresponding actual `UserPromptSubmit`
payloads. This is a finite character matrix, not an exhaustive Unicode
specification.

| Input | What the CLI reports |
|---|---|
| NUL, BEL, backspace, DEL; soft hyphen, BOM, zero-width space, word joiner, function application; combining grapheme joiner, Mongolian selector U+180B, Hangul filler U+3164 | Character removed |
| VT, FF, NEL | LF in ordinary input; absent from the confined paste because its existing control-character filter removes them |
| CRLF, line/paragraph separators U+2028/U+2029 | LF |
| Tab | Four spaces |
| CSI color sequence | Removed in ordinary input; the confined paste already removes ESC and retains the remaining literal characters |
| Direction marks, embeddings, overrides and isolates, including U+061C and U+202E | Removed; the first Enter shows the review warning without reporting a prompt, and another Enter submits |
| ZWNJ/ZWJ between the captured ASCII letters; variation selectors in ordinary text and after the captured CJK character | Removed |
| Emoji ZWJ, skin modifier, heart selector, keycap, regional/subdivision flags; ZWJ between the captured Arabic letters | Preserved |
| Leading zero-width space, BOM, VT or emoji selector before ordinary shell-shaped text | Review warning after the first Enter; the confirmed report is a message. The confined message prefix avoids this warning |

The four `consecutive_*` baselines paste another text while the warning
still holds the first one. The actual report concatenates them. Their
`first.raw` files preserve terminal output up to that first warning. The
adapter tests replay this evidence and verify that no second paste is
emitted, including after reconnect. Matrix `right_override-first.raw`
snapshots, other raw output and complete transcripts remain private; only
the selected, scrubbed observations are committed. A recorder must copy the
four consecutive-input snapshots and all twelve outcomes to a fresh selection directory with
`VERSION`, then run `scrub.py SELECTION OUT_DIR`. Terminal history must not
be reconstructed by hand.

Attribution compares the real report with the expected report of the saved
paste, consuming equivalent inputs in paste order. Report text itself is
not stripped of joining/selector characters. Normalization never widens
attribution to a task-notification-shaped report; it does not acknowledge
held text or a live paste that only normalizes to it. The existing raw-exact
live caller quote remains a caller message for background-task accounting;
that pre-existing format ambiguity is not resolved here. An earlier unmatched
paste that could coincide under unknown joining/selector removal withholds
attribution to a later held input. This broad ambiguity check never proves
delivery; its regression deliberately mutates a captured report and does
not claim that the CLI was observed emitting that variant.

Pasting still uses the original
rewrite: removing invisible characters before pasting would change #915's
image-recognition stage. For a live paste, the existing bounded Enter retry
also recognizes the cleaned text displayed by the invisible-character
warning. The confirmed matrix report acknowledges that input before any
following text is pasted. Reconnected or uncertain pastes/Enters remain
fenced: timeout reports failure and retains the input; later input is refused
until its prompt or session end. An unmatched editor or a late warning after
expiry cannot release that fence. The safety tests deliberately alter a
captured editor token to model another person's text; this is not an
additional CLI observation. Text is never appended as an attempted recovery.

The message rewrite retains conservative protection for standalone basenames,
but leaves prose ending in a basename unchanged. Ordinary shell continuations
protect absolute paths only: the raw relative-name cases above attach nothing,
and adding a word to a relative shell argument would change its syntax. The
shell captures demonstrate absolute continuations, not relative continuations.
An ordinary opening slash-command head is preserved independently of its
arguments; later lines still pass through image-path protection. This syntax
policy treats an ambiguous unquoted root name with spaces as a command in an
ordinary opening line; quoted/escaped root names and image-suffix heads stay
protected. Confined inputs have no slash-command exemption. Prepared-clipboard
behavior and ambiguous unquoted root names are outside the captured matrix.

## Directory-hook trust and home-folder captures (2.1.348, #855)

Collected on Linux, 2026-12-16, using `TestCollectNoKeyTrust` and a 24x80
PTY. The collector provides fresh HOME/config/XDG directories, no credentials,
no codec and no input, including terminal query replies. Each scenario stopped
at its 15-second deadline; no trust answer or SessionStart was observed.
`metadata.json` records the exact fixture files, initial onboarding config,
CLI arguments, stop result and zero stdin count. `keys.txt` is empty; no codec
ran, so no event recording is claimed. The raw PTY chunks retain their read
boundaries, styles and cursor bytes. `scrub.py` was followed by replacement of
the Go-generated disposable workspace path with
`/tmp/capture-work/sessions/<scenario>`. Existing captures are retained.

| Scenario | Observed dialog |
|---|---|
| `trust_command_hooks` | Hooks warning naming `.claude/commands`, followed by the skills/plugins capability warning |
| `trust_command_hooks_settings` | Hooks warning naming `.claude/settings.json and .claude/commands`, followed by capabilities and the settings load line |
| `trust_home` | Home-folder sentence, no hooks or settings |
| `trust_home_settings` | Home-folder sentence plus settings hook warning/load line |
| `trust_home_command_hooks` | Home-folder sentence only: the command hook in the fixture produces no warning here |

The setup definitions are in `no_key_capture_test.go` and
[NO_KEY_CAPTURES.md](NO_KEY_CAPTURES.md). The new home-settings scenario uses
`noKeySettings`; the home-command scenario uses `noKeyCommand`. The CLI draws
the security guide's URL explicitly in the home/plain-command dialog.
Offline codec replay now answers a recognized ordinary directory dialog only
when every declaration is trusted, refuses missing declarations, and always
refuses the home variant. Captures stop at the initial choices: a derived
cursor redraw tests Enter separately and is not live-provider acceptance.
