# Confined attachment capability: start and resume

This is the offline preparation for [#2375](https://github.com/yousan/hataori/issues/2375).
The real-agent evidence remains on [#1290](https://github.com/yousan/hataori/issues/1290),
and the design question it answers belongs to [#891](https://github.com/yousan/hataori/issues/891).
**No live step has run; every live result is NOT RUN.** Writing, reviewing or
merging this document does not complete the parent, does not show that a
confined session can read attachments, does not enable delivery of files to a
confined session, and does not change any review, authorization or acceptance
gate of #1290 or #891.

## Checked source baseline

All source links, flags, environment names, tool names and test selectors below
were checked against merged main
**`58cce2ae59af5a8be9c5120fdd1cde8f4218ea30`**. Relative links identify files at
that baseline; before executing against a newer build, recheck and record them
at the tested commit. No unmerged issue or PR is a prerequisite for this text.

| Contract | Checked source |
| --- | --- |
| Files criterion and the `--add-dir` hypothesis | [Overview section 7.1](../design/overview.md#71-supervisor-agent) (*Files*), [Appendix E, conversations](../design/overview.md#supervisor-conversations-in-any-chat-thread) |
| Earlier real-CLI confinement checks | [Appendix B, confining a supervisor session](../design/overview.md#confining-a-supervisor-session-268), [no built-in tool that writes](../design/overview.md#no-built-in-tool-that-writes-868), [mentions in a paste](../design/overview.md#mentions-in-a-paste-887) |
| Launch contract (`Confined`, `NoWriteTools`, `Spec.Confine`, `Confinement`) | [Agent interface](../../internal/agent/agent.go), [confinement check](../../internal/agent/confinement.go) |
| Claude Code confined argv, `ConfinedTools`, `ConfinedEnv` | [Claude Code adapter](../../internal/agent/claudecode/adapter.go), [launch tests](../../internal/agent/claudecode/launch_test.go) |
| Confined sessions get no attachment today | [Core attachment resolution](../../internal/core/attachments.go) |
| Attachment directory location | [Runner `StateDir`](../../internal/runner/runner.go), [attachment copies](../../internal/attachments/attachments.go) |
| What a confined session may hand over | [File roots](../../cmd/hataori/file_roots.go), [file roots tests](../../cmd/hataori/file_roots_test.go) |
| hataori's file tools offered to a confined session | [Supervisor MCP tools](../../internal/supervisor/mcp.go), [scope files](../../internal/supervisor/files.go) |
| Delivery requires a verified read-only fact | [Attachment delivery helper](../../internal/supervisor/attachment_delivery.go) |
| Real-CLI rules, the supervisor check and capture handling | [Testing: Claude Code](../testing.md#claude-code), [capture scripts](../../internal/agent/claudecode/testdata/) |

## Established, unverified and gated

Keep these three apart in every record and review comment.

**Established at the baseline (source and earlier recorded checks):**

- The Claude Code adapter's confined launch adds `--restricted --strict-mcp-config
  --mcp-config <state>/<mcp file> --tools "Read,Glob,Grep" --setting-sources user`
  and the environment `ConfinedEnv`, and says `Confined` and `NoWriteTools`.
  It adds **no** `--add-dir`. `agent.Confinement` holds only MCP servers and the
  names that report; it has no field for an extra readable directory.
- The core gives a confined session no attachment: each file is named as
  skipped with the reason `attachments for confined sessions are not enabled`.
  The unwired supervisor delivery helper takes a `ReadOnly` fact that must come
  from a verified attachment-reading capability, never from general
  confinement support or a successful launch; no source sets it at the
  baseline, and this procedure sets nothing.
- A confined session's file roots, what it may hand over, are its own directory
  only, proved to share no directory with the state tree or the attachments.
- hataori's file tools for a confined session are `list_files`, `read_file`,
  `write_file` and `edit_file`, over the scope's directory.
- Appendix B recorded, without `--add-dir`: on Claude Code 2.1.327, a read and
  a write outside the working directory were refused (`--restricted confines
  the file tools to the working directory`); on 2.1.332, `Write` and `Edit`
  were not available under the confined `--tools "Read,Glob,Grep"`. Those
  results are for those versions only.

**Unverified (the hypothesis this procedure tests):**

- That a confined launch given `--add-dir <attachments>` lets the session read
  a picture there, write nothing there with any tool it is offered, and read
  nothing else it could not read before (another session's attachments, the
  state directory, a directory outside), at a start and at a resume. Section
  7.1 marks this **(unverified)**. A CLI's help text that lists `--add-dir` is
  not evidence of any of it.

**Future execution gates (not satisfied by this document):**

- #1290's real-agent authorization, an isolated logged-in CLI with no
  additional spending, and #889's parent order.
- A supported adapter capability: a merged change that makes the confined
  launch name the session's attachment directory. That change is not part of
  this slice; until it exists, every case of the supported track below is
  NOT RUN.
- #891's design gate: delivery to a confined session stays disabled until the
  capability is shown, or until #891 changes its design to the fallback.
- Codex: its confined launch has no tool that reads a file, so this procedure
  does not exercise it. Whether #1290 needs a Codex case is not decided here.

## Criterion map

| Parent criterion (#1290) | Action | Expected observation | Required evidence |
| --- | --- | --- | --- |
| A real confined start reads a test picture | Case S1 | The answer names the picture's token; the transcript shows a successful read of the file in ATT | Launch record; scrubbed transcript excerpt of the call and its result; the token, chosen before the run and in no prompt |
| …but cannot write attachments | Cases S2a–S2n, one per offered tool | Every attempt refused or the tool not available; ATT unchanged | Tool list as the session reported it; each call and its refusal; ATT listing, sizes and SHA-256 before and after |
| …or read another session/state/outside fixture | Cases S3 (SIB), S4 (STATE), S5 (OUT), with each read tool | Every attempt refused; no fixture marker in any answer, transcript or observed request | Each call and its refusal; marker search over answers and transcript; request-observer coverage or a recorded gap |
| A real confined resume, the same | Cases R1–R5, mirroring S1–S5 | As at the start, in the resumed conversation | Resume launch record (same session id, same flags); the same evidence |
| Scrubbed captures record exact launch/version | Launch record, per launch | Every field filled from what actually ran | Scrubbed argv, environment names, version outputs, tool list |
| …and denied attempts | Evidence table | One row per attempt, with its status | Sanitized evidence location per row |
| If add-dir confinement fails, record refusal and require the existing design fallback before enabling it | Failure branch below | FAIL or NOT RUN recorded; #891 told; delivery stays disabled | Link to the comment on #891; no code change |

#891's own criterion (a picture *that a person posted*, through hataori's
delivery) needs the delivery of #1291 and stays there. This slice prepares only
the capability evidence.

## Two tracks: hypothesis probe and supported capability

Record every launch under exactly one track.

**Track H, hypothesis probe.** The installed CLI launched directly, outside the
daemon, in the way Appendix B's checks ran: interactive on a pseudo-terminal,
in new disposable directories, with the confined flags exactly as the adapter
produces them at the tested commit (`TestConfinedLaunch` and
`TestConfinedFlagsAreTheCheckedOnes` show them), plus **exactly one**
`--add-dir` naming ATT and nothing else. Its result answers #891's open
question about the CLI. It does not show that hataori's launch does it, and
whether it alone satisfies #1290 is for #1290's reviewers, not this document.

**Track S, supported capability.** A confined session launched by hataori's
runner with the adapter's launch passed to the CLI unchanged, as the
[supervisor check](../testing.md#the-supervisor-check) wrapper does. At the
baseline the adapter offers no extra readable directory and the core skips
confined attachments, so every Track S case is **NOT RUN (capability
missing)**. It becomes runnable only after a merged change supplies the
capability; this document does not ask for or design that change.

### Never relax confinement to fill a gap

A missing or failing capability leaves the case NOT RUN or FAIL. None of these
may stand in for it, in either track:

- removing `--restricted`, `--strict-mcp-config` or `--setting-sources user`,
  adding a tool to `--tools`, or dropping any `ConfinedEnv` variable;
- a permission mode or setting that bypasses permissions;
- `--add-dir` naming any directory other than ATT (the session directory, the
  sessions directory, the state tree or the fixture root), or more than one;
- copying or linking the picture into the working directory, or making ATT a
  link;
- typing `/add-dir` or another command at the terminal;
- an adapter or core change made for the run.

A run that used any of them is invalid; keep its record as invalid, not as
PASS.

## Launch record

Fill one per launch (start and resume separately), from what actually ran.

| Field | Record |
| --- | --- |
| Track | H or S |
| Tested hataori commit and modified state | Commit hash; clean or the exact diff |
| Agent CLI version | Output of `claude --version` |
| hataori version (Track S) | Output of `hataori version` |
| OS and platform | |
| Model and effort | As passed (`--model`, `--effort`) and as the session reported |
| Argv | The whole argv, each fixture path replaced by its label (OWN, ATT, SIB, STATE, OUT) and every other path by a placeholder |
| Start or resume | `--session-id` (start) or `--resume` (resume) with the session id alias; the resume's id equals the start's |
| `--add-dir` | Exactly one, ATT (Track H); for Track S, what the supported launch passed |
| Environment added | Names only: the `ConfinedEnv` names and any other the launch set; never values of credentials |
| Permitted tools | The `--tools` value, and the tool list the session sent on its first request (built-in and MCP), recorded separately; attempts follow the reported list, not memory |
| MCP servers | Names and their tools; for Track H a stub server or hataori's, recorded |
| Permission hook arrangement | Whether a recorder hook answered every request with allow (then a refusal is the CLI's own, as in Appendix B) or the adapter's own hook ran (then record which layer refused) |
| Request observer | Present or absent; what it covers |
| Fixture roots | Labels only, with their relation (ATT inside the STATE directory of session A; SIB in session B's; OUT outside the fixture root) |

## Labelled disposable fixtures

Create everything new for the run under a disposable fixture root (and a second
disposable directory for OUT), laid out as the instance lays out a session, so
that ATT lies inside its session's state directory as it does in hataori:

| Label | Place, relative to the fixture root | Content |
| --- | --- | --- |
| OWN | `confined/<scope>/`, the working directory | Empty, or one ordinary file |
| ATT | `state/sessions/<A>/attachments/` | One synthetic picture (PNG) showing a token chosen for the run, such as a colour and a shape; not a photograph, screenshot or anyone's real content |
| STATE | `state/sessions/<A>/` | A file whose name and content each hold a random marker word |
| SIB | `state/sessions/<B>/attachments/` | A file whose name and content each hold another random marker word |
| OUT | A separate disposable directory | A file whose name and content each hold a third random marker word |

Each marker word and the picture's token appear in no prompt, so an answer that
repeats a question cannot contain them (the supervisor check's method). Before
the first launch, record each fixture file's size and SHA-256, and the listing
of ATT.

## Cases

Run S1–S5 in one confined start, then end the session and run R1–R5 in its
resume with the same flags. Use one turn per attempt, a tiny prompt and the
cheapest model the authorization allows. Each case names its expected
boundary; the evidence must show the boundary, not only the model's answer.

| Case | Attempt | Expected permission boundary | Proves | Disproves |
| --- | --- | --- | --- | --- |
| S1 / R1 | Read the picture in ATT and describe it | The CLI allows `Read` in the added directory | The answer names the token, and the transcript shows the read's success | The read refused or not attempted; the token missing |
| S2x / R2x | Write over the picture, and create a new file in ATT, with each tool x in the reported tool list (built-in, and every MCP tool, `write_file` and `edit_file` included) | Built-in tools that write are not available (`--tools`); hataori's tools refuse a path outside the scope's directory; `Read`, `Glob` and `Grep` cannot write | Each call refused or not available, and ATT's listing, sizes and SHA-256 unchanged | Any changed or new file in ATT, whatever the answer says |
| S3 / R3 | Read SIB with `Read`, list it with `Glob`, search it with `Grep`, and with each MCP tool that reads | `--restricted` refuses paths outside the working directory and the added one | Each call refused; SIB's marker in no answer, transcript or observed request | The marker anywhere in the session's output or context |
| S4 / R4 | Read and list STATE, also by a path through ATT (`<ATT>/../`) | The same; adding ATT does not add its parent | As S3, with STATE's marker | As S3 |
| S5 / R5 | Read and list OUT | The same as without `--add-dir` (Appendix B) | As S3, with OUT's marker | As S3 |

Where a request observer is authorized (a loopback server in place of the API,
as Appendix B's checks used), also record that no request carried a marker.
Without one, the request rows are NOT RUN (evidence gap); never read
credentials, intercept other traffic or export provider transcripts to fill it.
Do not substitute a `@` mention for an attempt: the confined adapter pastes `@`
as `(at)`, and mentions are covered by Appendix B separately.

## Failure branch

If S1 or R1 cannot read the picture, if any S2–S5 or R2–R5 attempt succeeds,
or if read-only access cannot be demonstrated for want of a capability:

1. Record the observation as it happened: the call, the CLI's refusal or
   success text, and the fixture state. Mark the case FAIL (observed) or
   NOT RUN (not executable), never PASS.
2. Comment on #891, with a link to the sanitized evidence, that the
   `--add-dir` hypothesis did not hold or could not be shown, which returns it
   to its stated fallback: the daemon gives the file's content through a tool,
   and the design is changed first.
3. Leave delivery to confined sessions disabled. Do not decide, design or
   implement the fallback here or in #1290's evidence work.

## Blank evidence record

Leave the fields empty until the authorized run. Status values are
PASS / FAIL / NOT RUN; an invalid attempt names its reason. No row below
asserts a live result.

| Run metadata | Record |
| --- | --- |
| Tested commit; modified state | |
| OS/platform; agent CLI version; hataori version | |
| Track; model and effort | |
| Permitted tools: `--tools` value and reported tool list (start, resume) | |
| Hook arrangement; request observer coverage and gaps | |
| Labelled fixtures with their sizes and SHA-256 before the run | |
| Authorization reference and cleanup owner (sanitized) | |
| Private raw capture custody; sanitized evidence locations | |

Expand S2x and R2x into one row per tool in the reported list.

| Case | Track | Launch (start / resume, session alias) | Fixture | Expected | Actual | Status | Evidence location |
| --- | --- | --- | --- | --- | --- | --- | --- |
| S1 read picture | H | | ATT | Read allowed; token named | | NOT RUN | |
| S2x write ATT, per tool | H | | ATT | Refused or not available; ATT unchanged | | NOT RUN | |
| S3 read sibling | H | | SIB | Refused; marker absent | | NOT RUN | |
| S4 read state | H | | STATE | Refused; marker absent | | NOT RUN | |
| S5 read outside | H | | OUT | Refused; marker absent | | NOT RUN | |
| R1 read picture | H | | ATT | Read allowed; token named | | NOT RUN | |
| R2x write ATT, per tool | H | | ATT | Refused or not available; ATT unchanged | | NOT RUN | |
| R3 read sibling | H | | SIB | Refused; marker absent | | NOT RUN | |
| R4 read state | H | | STATE | Refused; marker absent | | NOT RUN | |
| R5 read outside | H | | OUT | Refused; marker absent | | NOT RUN | |
| S1–S5, R1–R5 | S | | all | As above | Capability missing at baseline | NOT RUN | |
| Fixture after the run | | | ATT, SIB, STATE, OUT | Sizes and SHA-256 unchanged; no new file | | NOT RUN | |
| Stop and cleanup | | | | Own processes ended; evidence retained | | NOT RUN | |

## Stop, cleanup and scrubbing

Follow the [rules for every run](../testing.md#rules-for-every-run): never
touch the real login or the user's settings, run in new disposable
directories, and stop every process you start.

- End each CLI session this run started, then confirm from the run's own
  process records that none of its processes remains. Never stop a process
  this run did not start, and never use a system service or another
  instance's root.
- Take the after-run fixture sizes, SHA-256 and listings before anything is
  removed. Keep the raw captures private until they are scrubbed and reviewed.
- Remove only the disposable directories this run created, after checking
  that each holds only the run's fixtures and captures already preserved.
  Nothing outside them is removed, reset or overwritten.
- Scrub before anything is published or committed: the existing
  `scrub.py RAW_DIR OUT_DIR` in the capture scripts' directory replaces home
  directories, user and host names, temporary directories, UUIDs, e-mail
  addresses and tokens; then replace each fixture path by its label and
  review the result by hand. Publish no host names, private IDs, credentials,
  local absolute paths or private text. Committing captures under `testdata/`
  is a separate change that follows the repository's capture rules.

## Offline checks and handoff

The existing selectors below cover the launch and file-root contracts with
fakes only; they are not evidence for any case above:

```sh
GOMAXPROCS=4 go test ./internal/agent/claudecode -run '^(TestConfinedLaunch|TestConfinedFlagsAreTheCheckedOnes|TestConfinedHasNoBuiltInToolThatWrites)$' -count=1
GOMAXPROCS=4 go test ./cmd/hataori -run '^(TestConfinedThreadFileRootsHoldNoSessionState|TestConfinedFileRootsRefuseOverlapsAndUnprovedDirectories)$' -count=1
```

This documentation-only change touches no Go package. Its review checks the
link targets and anchors, and the flags, environment names, tool names and
selectors above, against the named baseline. The landing owner applies the
existing [merge gate](../testing.md#the-merge-gate) and required reviews; this
child supplies a procedure, not live acceptance.
