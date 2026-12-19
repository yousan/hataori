# No-key capture preparation (#2332)

This tooling prepares command-hook and home-folder observations for #855.
It does not collect real evidence as part of ordinary tests, establish parser
acceptance, or complete #855. The home-folder variant is never answered;
unknown text receives no key.

Do not use `TestLiveTrustFiles` or `capture.py` for these observations:
those older collectors can send input. This collector does not construct a
codec, send a prompt, answer terminal queries, run login, or send any key,
even when a current or future codec would propose a trust answer.

## Scenario definitions

`noKeyScenarios` in `../no_key_capture_test.go` defines exactly these cases:

| Scenario | Working directory | Fixture files |
|---|---|---|
| `trust_command_hooks` | New empty workspace | `.claude/commands/x.md` below |
| `trust_command_hooks_settings` | New empty workspace | The command plus `.claude/settings.json` below |
| `trust_home` | The disposable HOME itself | No project files |
| `trust_home_settings` | The disposable HOME itself | `.claude/settings.json` below |
| `trust_home_command_hooks` | The disposable HOME itself | `.claude/commands/x.md` below |

The command file has these exact contents, including its final newline:

```yaml
---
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

The settings file is this one line, followed by a newline:

```json
{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"true"}]}]}}
```

Each launch gets fresh private HOME, CLAUDE_CONFIG_DIR, temporary and XDG
directories, separate from the capture destination and every other launch.
The version probe also has its own HOME/config/working directory. The only
initial configuration is `CLAUDE_CONFIG_DIR/.claude.json` containing this
one line plus a newline (onboarding preparation, not a trust grant):

```json
{"hasCompletedOnboarding":true,"theme":"dark"}
```

No user credentials or configuration are copied or inherited. The environment
is an allowlist; only PATH is taken from the caller. Auto-update and
nonessential traffic are disabled. This is configuration isolation, not an
OS sandbox or proof that a future CLI cannot perform network activity.

## Explicit later collection

Collection is a separate #855 evidence step. Ordinary tests require neither
an installed nor a signed-in Claude CLI. When that later step is authorized,
run from a checkout with an explicitly selected CLI, using a new output name
under the system temporary directory. Use a temporary directory outside any
repository or user configuration tree for TMPDIR too:

```sh
TMPDIR=/tmp GOMAXPROCS=4 \
  HATAORI_COLLECT_NO_KEY_TRUST=1 \
  HATAORI_CAPTURE_CLAUDE=/path/to/claude \
  HATAORI_CAPTURE_DIR=/tmp/new-no-key-trust-captures \
  go test -count=1 -run '^TestCollectNoKeyTrust$' -v -timeout 2m \
  ./internal/agent/claudecode
```

The output directory must not exist, including as a dangling symlink. The
same rule applies to each fixture, scenario output and output file. Failures
leave partial data for inspection; choose a different output name on retry.
The test prints the private system-temp fixture directory. It retains those
files rather than removing a CLI-created working tree.

The CLI version is obtained with `--version` (5-second bound); each scenario
launches with `--permission-mode default` and no prompt (15-second bound).
There is no installed hook recorder or trust-policy invocation. Each raw PTY
read is saved as the next `screen-NNNNNN.raw`, preserving escape sequences,
cursor movement and style bytes. These files are chunks, not complete screen
snapshots; concatenate in numeric order to replay the stream. Read boundaries
may vary between runs. `metadata.json` records the CLI version, exact fixture
and initial config contents, arguments, terminal size, bound, stop reason,
exit result, chunk/byte counts and zero input count. `VERSION` records the
CLI version and UTC collection date. The separate `version-probe/` holds its
raw output. A successful collection test asserts no dialog recognition.

The collector stops at the deadline, PTY EOF or an output cap (8 MiB or
4096 chunks). It kills only the fresh process group created for that launch,
then reaps its leader. Nonblocking reads with bounded polling keep the stop
bounded even when another session retains a slave descriptor. It never signals a shared tmux
server or an existing agent. Detached descendants that deliberately create
another session are outside this process-group lifetime contract; the helper
is for the ordinary foreground CLI, not arbitrary command execution.

## Inspection, sanitization and versioned storage

Keep raw data private. Inspect the complete stream before classifying it.
If onboarding, login, no dialog, changed text, early exit or an output cap is
observed, add a factual `observation.md` beside the chunks recording what was
actually seen, the CLI version and stop reason. Do not press a key to get a
desired dialog, edit terminal bytes, reconstruct missing text, or present an
absent dialog as a captured home-folder or command-hook warning. Retry only
as a new observation; preserve the original result.

Copy `VERSION` and only the scenario directories into a new private
selection directory; leave fixture trees and `version-probe/` out. Run the
existing scrubber into another new directory:

```sh
python3 internal/agent/claudecode/testdata/scrub.py SELECTION NEW_SCRUBBED
```

`screen-*.raw` and metadata are retained by that scrubber. It does not keep
arbitrary `terminal.raw` names, so do not rename chunks to that name. Review
every scrubbed byte and the metadata, observation notes and VERSION for
paths, temporary directory names, account/host identifiers, credentials and
URLs before publishing. The scrubber is a starting point, not a completeness
guarantee: its historical temporary-name pattern need not match a Go-created
fixture directory. Replace remaining private identifiers consistently,
including escaped/dashed path forms, without removing cursor/style bytes.
Do not copy a fixture tree into parser testdata.

Store reviewed observations under the exact CLI version, for example
`testdata/<version>/<scenario>/`, using fresh paths and recording the source
version/date, scenario setup, sanitization and actual outcome in the capture
notes. An absent/changed dialog stays explicitly classified as such; it does
not become a parser fixture for a dialog never observed. Parser integration
and any live acceptance claim belong to #855 and its existing gates. The
home-folder case remains never-answer, and unknown text remains no-key.

## Offline harness evidence

```sh
GOMAXPROCS=4 go test -count=1 -run '^TestNoKeyCapture' \
  ./internal/agent/claudecode
```

The fake child is the Go test binary on a real PTY. Its output says
`HARNESS EVIDENCE ONLY`; it is not a fabricated Claude terminal dialog and
is never stored as parser testdata. In raw terminal mode it records every
stdin byte and reports its actual environment, cwd and process group.
Tests check zero input, unmodified cursor/style bytes, private directory
and environment isolation (including a version-like launch), exact fixture
contents and metadata, deadline/EOF/output-limit termination (also with a
retained slave descriptor), reaping, survival of an unrelated child and
refusal of existing files/directories/symlinks without metadata writes.
