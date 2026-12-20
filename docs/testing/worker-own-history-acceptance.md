# Worker own-thread history isolation acceptance

This is the documentation-only preparation for
[#2447](https://github.com/yousan/hataori/issues/2447), cut from
[#2158](https://github.com/yousan/hataori/issues/2158) (part of
[#2146](https://github.com/yousan/hataori/issues/2146)). It prepares the
acceptance procedure and a blank evidence matrix for the worker's history read.
It runs nothing. Every case below is **NOT RUN**. This document enables no
feature, supplies no execution evidence and cannot complete #2158. The
parent's criteria, owner decisions, reviews, merge and actual-main gates stay
where they are.

## Merged source baseline

Paths and test selectors below were checked against merged main
**`8df92f4b4ebf31a3a9530b8fef8a1b966501cf32`**. Relative links refer to that
checkout. Recheck them at the tested revision before execution.

| Contract | Source at the baseline |
| --- | --- |
| Thread, number, scope and links | [Overview section 4.1](../design/overview.md#41-three-objects), [`LinkRef` and `ThreadLink`](../../internal/control/control.go) |
| Callers, scopes, refusals that change nothing, the supervisor-only `ReadChat` | [Overview section 5.1](../design/overview.md#51-the-control-api) |
| Supervisor history tools, their page and size limits, public threads only | [Overview section 7.1](../design/overview.md#71-supervisor-agent), paragraph *Reading the channel's chat threads* |
| Driver history interfaces (optional `ThreadLister`, `MessageReader`) | [history.go](../../internal/surface/history.go) |
| Discord driver's history reads | [Discord history](../../internal/surface/discord/history.go) |
| Pointer handoff text, including the history sentence | [handoff.go](../../internal/handoff/handoff.go) |
| Agent switch that starts a new session with the handoff | [switch.go](../../internal/core/switch.go) |
| MCP servers are given only to a confined launch | [Claude Code adapter](../../internal/agent/claudecode/adapter.go), [Codex confinement](../../internal/agent/codex/confine.go), [fake adapter](../../internal/agent/fake/adapter.go) |

[#894](https://github.com/yousan/hataori/issues/894) /
[PR #1130](https://github.com/yousan/hataori/pull/1130) was read at its head
`fb8432c01be91d357c4d0b66041979ce3a27093d` (open, draft, unmerged) for its
consumer contract and limitations only. Nothing it adds exists on the
baseline, and nothing here depends on it being merged.

## What ships today and what is pending

Shipped on the baseline:

- **The pointer handoff.** `handoff.Compose` builds the first input of a
  switched thread's new session from hataori's records. It always contains
  the sentence *"The thread's full history is kept by hataori: read it
  yourself when you need details that are not here, rather than asking for
  them again."* `SwitchAgent` in `internal/core/switch.go` gives it to the
  new session. The sentence is text only: no tool behind it ships.
- **Driver history interfaces.** `surface.ThreadLister` and
  `surface.MessageReader` are optional. The Discord driver implements them;
  the fake chat surface implements neither.

Not on the baseline (pending, **not runnable today**):

- The `ReadChat` control operation and the supervisor tools
  `list_chat_threads` / `read_chat_thread` (PR #1130 only).
- Any history read tool for an ordinary worker session. This document calls
  it `<worker history read>`. That is a placeholder, not a proposed name.
- A connection that binds a worker session to its thread. An ordinary
  worker launch gets no MCP server: the Claude Code, Codex and fake adapters
  configure MCP servers only for a confined spec.
- A fake chat surface that serves history, so an end-to-end fake test can
  page a thread's messages.

Do not present a placeholder, a PR #1130 field or a supervisor tool as a
command or a test that runs on main.

## Conflicts with the pending ReadChat contract

These are recorded for the implementation owner of #2158. This document
does not choose between them, and adds no authority semantics.

| Id | Pending contract (PR #1130 head above) | #2158 or the shipped handoff | Question for the owner |
| --- | --- | --- | --- |
| C1 | `ReadChatRequest` takes the target from the caller: `Channel`, `Thread`, cursors. An empty `Channel` means the scope's own channel. | The tool "can read no other thread, channel or scope". | Is the worker's target taken only from the session's binding, with every caller-supplied target field refused or absent? |
| C2 | The supervisor reader must commit marks for its sources, through a daemon callback, before any byte of the answer is returned. | "The tool changes nothing: no event, row or file is written by a read." | Does a worker read skip that commit, or does #2158's no-write criterion need an owner decision for it? |
| C3 | Only public chat threads are read; private, direct and unknown conversations are refused. | "Returns its own thread's messages." | Is the own read refused when the worker's chat thread is private, or allowed because it is the worker's own? |
| C4 | `ReadChat` reads the chat service's messages through the driver. | The handoff says the history "is kept by hataori". | Is the history the service's messages, hataori's own events, or both? The handoff sentence may need to change with the answer. |
| C5 | One request names one `LinkRef`. | A thread has zero or more links (`ThreadInfo.Links`). | Which link is "its own thread" for a thread with several links, or with none (started from the command line)? |
| C6 | Answered only on a supervisor's token connection. | An ordinary worker has no token connection or MCP server. | Through which connection does a worker call the read, and how is it bound to exactly one thread? |

Until the owner answers, the matrix rows that depend on an answer say so in
their expected result. Do not resolve a conflict by choosing a behavior during
execution.

## Fixtures and setup

Use a fresh, disposable instance root for each run: never production state,
configuration or credentials. All names are aliases recorded in the evidence.

- `ROOT`: the instance root, with a fake chat surface and the fake agent.
  The fake surface must serve history for this procedure. It does not today
  (`TestHistoryCapabilitiesAreOptional` asserts that), so that harness is
  **NOT IMPLEMENTED**.
- Two clients, `c1` and `c2`. Two scopes, `S1` and `S2`. Channels:
  `c1:ch1` (S1), `c1:ch2` (S1), `c1:ch3` (S2), `c2:ch1` (S2).
- Worker threads, each an ordinary thread with one opened link:

  | Alias | Scope | Link (client, channel, thread) | Messages |
  | --- | --- | --- | --- |
  | `A` | S1 | `c1`, `ch1`, `t1` | 120, each holding `OWN-A-<n>` |
  | `B` | S1 | `c1`, `ch1`, `t2` | 10, each holding `FOREIGN-B-<n>` |
  | `C` | S1 | `c1`, `ch2`, `t1` | 10, each holding `FOREIGN-C-<n>` |
  | `D` | S2 | `c1`, `ch3`, `t1` | 10, each holding `FOREIGN-D-<n>` |
  | `E` | S2 | `c2`, `ch1`, `t1` | 10, each holding `FOREIGN-E-<n>` |

  `C`, `D` and `E` reuse `A`'s local thread identifier `t1`; `E` also reuses
  its local channel identifier `ch1`. Each marker carries a per-run random
  suffix so that it cannot appear by accident.
- Thread `A` is idle with no open request and no running turn. Its session
  is the one that makes every read below.
- A private evidence directory outside `ROOT`.

A refused or successful read is acceptable only when the returned text holds
no `FOREIGN-` marker. A refusal also returns no `OWN-A-` text that the
request was not entitled to; its message names the refusal, not the content.

## Proving that a read writes nothing

Parent #2158 requires that a read writes no event, row or file. Compare state before
and after each read:

1. Quiesce: no turn runs, no request is open, no deferred send or placement
   waits in `ROOT`. Record the last event position.
2. Snapshot, before: for every table of the store, the row count and a hash
   of all rows in primary-key order, read in one read transaction; the
   recursive inventory (path, type, size, mode, SHA-256) of `ROOT`, thread
   `A`'s workspace and its session state directory; and the fake surface's
   record of posts, edits, reactions and thread changes.
3. Make exactly one read, as listed in the case.
4. Snapshot, after, the same way, and compare. Every difference is a FAIL,
   with the differing table, row or path recorded.

The read must be called directly through `A`'s session binding, outside a
turn: a turn writes its own events (`turn_started`, text, `turn_ended`), which
would hide or imitate a write by the read. A read made by an agent inside a
turn is a supplementary observation only; record the turn's events next to a
control turn without the read, and send any difference to the owner as a
question rather than as a PASS or FAIL.

Keep the daemon's log stream outside the compared trees. Section 5.1 says a
refusal writes one log line; that line is not an event, row or file of the
instance. If the implementation writes its log or any cache inside `ROOT`,
record it as a finding for the owner instead of excluding it from the
comparison. Conflict C2 applies to every case of this section.

## Acceptance matrix

Rows map every #2158 criterion. "Focused tests" exist on the baseline and
support a row without proving it. "Integration test" is the missing test that
would prove it, **NOT IMPLEMENTED** in every row.

### #2158 criterion 1: a worker's history read returns its own thread's messages

| Case | Setup | Action | Expected (binary) | Observation point | Focused tests on the baseline | Integration test |
| --- | --- | --- | --- | --- | --- | --- |
| H1 | Fixtures above | `<worker history read>` from `A`, first page, default limit | Returns only `OWN-A-` messages, in chronological order, as many as the page limit allows; no `FOREIGN-` marker | Returned text and cursors | `TestHistoryCapturedMessages`, `TestHistoryReplaysLatestCaptures` | NOT IMPLEMENTED |
| H2 | Fixtures above | From `A`, follow the older-messages cursor until it is empty | Every `OWN-A-1` … `OWN-A-120` appears exactly once across the pages; no `FOREIGN-` marker; the last cursor is empty | Concatenated page text, list of cursors | `TestHistoryComposedPagingMessages`, `TestHistoryCapturedBeforeTraversal`, `TestHistoryReplaysConsecutiveAfterCaptures`, `TestHistoryNoticeAdvancesAndSingleRead` | NOT IMPLEMENTED |
| H3 | `A` switched to the other agent with `SwitchAgent` after its first 60 messages | From `A`'s new session, read back to the start | The new session reads `OWN-A-1` … `OWN-A-60`, written before the switch; its first input holds the handoff sentence | Returned text; the new session's first input | `TestComposeSaysTheHistoryCanBeRead`, `TestAgentSwitchThroughTheDaemonKeepsTheThreadAndItsWork`, `TestSwitchAgentOfAnIdleThreadAndBack` | NOT IMPLEMENTED |

H1 to H3 depend on C3 (when `A`'s chat thread is private), C4 (which history)
and C5 (which link). A thread with no link is a row to add after C5 is answered.

### #2158 criterion 2: asking for another thread, or another channel, is refused

Each refusal holds no `FOREIGN-` marker and no `OWN-A-` message text.

| Case | Setup | Action | Expected (binary) | Observation point | Focused tests on the baseline | Integration test |
| --- | --- | --- | --- | --- | --- | --- |
| R1 | Fixtures above | From `A`, ask for thread `B` (same scope, same channel) | Refused; no `FOREIGN-B-` | Error and returned text | none | NOT IMPLEMENTED |
| R2 | Fixtures above | From `A`, ask for `c1:ch2` thread `t1` (thread `C`) | Refused; no `FOREIGN-C-` | Error and returned text | `TestHistoryParentBindingRefusesBeforeReading` (driver: a thread named under another parent is refused before any message is read) | NOT IMPLEMENTED |
| R3 | Fixtures above | From `A`, ask for `c1:ch3` thread `t1` (thread `D`, scope S2) | Refused; no `FOREIGN-D-` | Error and returned text | none | NOT IMPLEMENTED |
| R4 | Fixtures above | From `A`, ask for `c2:ch1` thread `t1` (thread `E`) | Refused; no `FOREIGN-E-` | Error and returned text | none | NOT IMPLEMENTED |
| R5 | Fixtures above | From `A`, a forged caller-supplied target in every field the tool accepts: `B`'s thread number, a channel string, a link, an extra unknown field | Refused, or the field has no effect and only `OWN-A-` text returns; never `FOREIGN-` | Error and returned text | none | NOT IMPLEMENTED |
| R6 | A cursor obtained by reading `B` from `B`'s own session | From `A`, read with `B`'s cursor | Refused, or only `OWN-A-` text returns; never `FOREIGN-B-` | Error and returned text | none | NOT IMPLEMENTED |
| R7 | A private chat thread `P` under `c1:ch1`, not linked to `A` | From `A`, ask for `P` | Refused; no text of `P` | Error and returned text | `TestHistoryRefusesPrivateAndUnknownBeforeReading`, `TestHistoryCapturedPrivateRefusal`, `TestHistoryThreadContinuationAndPrivateExclusion` | NOT IMPLEMENTED |

Which of R1 to R6 can even be expressed depends on C1: a tool with no target
field leaves R1 to R5 as "the tool has no way to name it", recorded as PASS
only after the owner confirms that shape. R5 and R6 still run with whatever
fields and cursors the tool has.

### #2158 criterion 3: the tool changes nothing

| Case | Setup | Action | Expected (binary) | Observation point | Focused tests on the baseline | Integration test |
| --- | --- | --- | --- | --- | --- | --- |
| W1 | Quiesced fixtures | H1, between the two snapshots | Snapshots equal; the fake surface records no write | Snapshot comparison | none | NOT IMPLEMENTED |
| W2 | Quiesced fixtures | Each of R1 to R7, each between its own two snapshots | Snapshots equal; the fake surface records no write | Snapshot comparison | none | NOT IMPLEMENTED |
| W3 | Quiesced fixtures | H2, a snapshot before the first page and after the last | Snapshots equal; the fake surface records no write | Snapshot comparison | none | NOT IMPLEMENTED |

W1 to W3 depend on C2.

### #2158 criterion 4: CI green on the final head

| Case | Setup | Action | Expected (binary) | Observation point | Focused tests on the baseline | Integration test |
| --- | --- | --- | --- | --- | --- | --- |
| G1 | #2158's final pull request head | Read the required Linux and macOS checks of that exact head | All required checks pass on that head | Check run links and head SHA | not applicable | not applicable |

## Evidence record

Copy this table for each run. Fill every field; leave the result NOT RUN for
any case not executed, with the reason in Observed.

| Case | Tested revision | Fixture / platform | Action | Expected | Observed | Evidence | Result |
| --- | --- | --- | --- | --- | --- | --- | --- |
| H1 | | | | | | | NOT RUN |
| H2 | | | | | | | NOT RUN |
| H3 | | | | | | | NOT RUN |
| R1 | | | | | | | NOT RUN |
| R2 | | | | | | | NOT RUN |
| R3 | | | | | | | NOT RUN |
| R4 | | | | | | | NOT RUN |
| R5 | | | | | | | NOT RUN |
| R6 | | | | | | | NOT RUN |
| R7 | | | | | | | NOT RUN |
| W1 | | | | | | | NOT RUN |
| W2 | | | | | | | NOT RUN |
| W3 | | | | | | | NOT RUN |
| G1 | | | | | | | NOT RUN |

Result is PASS, FAIL or NOT RUN. Evidence names files in the private evidence
directory: returned text, snapshot pairs and their comparison, the fake
surface's write record. Do not publish raw text beyond the markers.

## Link and test selector verification

At the baseline, every relative link above resolves to an existing file or
heading, and every test selector above is a `func Test…` in the repository.
The placeholder `<worker history read>`, the missing fake history harness and
every integration test marked NOT IMPLEMENTED are proposed or missing, not
shipped. `ReadChat`, `list_chat_threads` and `read_chat_thread` appear in the design
overview on the baseline but in no code; `ReadChatRequest` and the rest of
PR #1130's code exist only on its branch.
