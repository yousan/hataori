# Progress and subagent catalog inventory

Issue #1762, part of #1736. Inspected merged main:
`61152b9849ba428579ddceb9acd86283d075bc98` (the scoped producers are unchanged
from the issue's inspected `f128917d6d2bc4b339cd834ce1747aa60bde8c77`).
This is application-owned wording data, not captured agent/service output.
The catalog is not registered or used by runtime call sites in this change.

## Exact source inventory

All paths below are relative to the repository root. All entries have kind
`text`, no trailing newline, and exactly the listed opaque string parameters.
Leading spaces in end-kind fragments are significant.

| ID (prefix `activity.`) | Path / function | Exact English source expression | Parameters |
| --- | --- | --- | --- |
| `progress` | `internal/chat/progress.go` / `progressText` | `"Still working: " + duration(el) + " without output."` | `elapsed` = already formatted `duration(el)` after second truncation |
| `progress_running` | same | previous expression plus `" Running " + tools[len(tools)-1].name + "."` | `elapsed`, `tool` = last running tool's name |
| `subagent_started` | `internal/chat/subagent.go` / `(*reader).subagents` | `"Subagent " + name + " started."` | `name` = `d.Name`, falling back to `d.ID` when empty |
| `subagent_ended` | same file / `endLine` | `fmt.Sprintf("Subagent %s ended%s after %s, %s.", s.name, how, duration(at.Sub(s.since)), calls)` | `name`, `how`, `elapsed`, `calls` |
| `ended_with_turn` | same file / `(*reader).subagents` | `closed(" with its turn")` | none |
| `ended_with_agent` | same | `closed(" with its agent")` | none |
| `tool_call` | same file / `endLine` | `calls = "1 tool call"` when `s.tools == 1` | none |
| `tool_calls` | same | `strconv.Itoa(s.tools) + " tool calls"` otherwise | `count` = already formatted decimal count |
| `attachment_failed` | `internal/chat/activity.go` / `(*FrontEnd).activityRows`, `notice` closure | `"Detailed activity could not be attached."` | none |
| `consolidated` | same / streaming label | `"Final consolidated activity (bounded full turn)."` | none |

`progress_running` is a complete alternate message, so its separating space
and final period cannot be lost during composition. No running tool uses
`progress`; one or several running tools use `progress_running`, with the last
name selected by the unchanged producer. The catalog does not select tools.

For explicit subagent completion, `how` is the empty string. Unblocked turn
completion supplies `ended_with_turn`; Asleep/Closed/Removed/Failed supplies
`ended_with_agent`. Blocked turns, still-running subagents, unknown/already
closed IDs and unrelated state/events produce no new ending. Those routing
branches are not new text. The start-name fallback supplies the same opaque
`name` parameter. No name/ID, elapsed duration, numeric count, raw content or
action token is translated or evaluated.

`how` and `calls` in an end line are already formatted strings: future runtime
integration must supply the selected language's end-kind and tool-count
fragments. The data never chooses an ending or plural rule. In Japanese the
end-kind fragments omit the English leading space; the full sentence owns its
spacing. A direct ending inserts the empty string in either language.

Attachment failure paths (scan error, missing output directory, unusable size
limit, directory/retention failure) share one notice. Non-streaming attachments
have an empty label and need no entry. The consolidated label belongs only to
the streaming branch. These publication conditions remain unchanged.

## Examples and validation

`examples.json` supplies 30 fixed English/Japanese examples: ordinary, empty,
and opaque values for every entry. Opaque values include field/control-flow
syntax, action tokens, Japanese, quotes, markup and newlines/tabs. Expected
output is checked byte-for-byte in both languages. Values are substituted once
by standard-library `text/template`; they are never parsed as templates.
`compositions.json` covers all nine direct/turn/agent and zero/one/multiple
count combinations, including zero and nonzero already formatted elapsed times
and a template/action-like agent name. No formatter is added to this family.
These synthetic examples exercise product wording, not an external parser.

The independent standard-library-only test pins every English body to literals
read from the actual producer functions using Go ASTs. It checks complete and
unique IDs, explicit unique parameter declarations, both languages, exact field
parity, literal-only action syntax and every example. Negative controls reject
missing Japanese, renamed fields, duplicate/missing rows, duplicate/missing
parameter declarations, template control flow and trim actions. Asset mutations
for missing Japanese, changed placeholders and English whitespace must make the
focused examples test fail, then the original asset must pass after restoration.

## Explicit exclusions

- Stop/stopping labels (`stopbutton.go`), owned by #1727 / PR #1754.
- Raw transcript/activity file contents: `turnActivity` headers, event lines,
  activity text/markers; generated `progress.txt`/split filenames and paths;
  `activityParts`, duration formatting (`%dm %02ds`), counters and event data.
- Activity streaming/upload/recovery text in sibling files, file refusal notices
  (#1761), and question/approval, login, report, dashboard and other families.
- Strings appearing only in unmerged #1442, and all reserved producer hunks.
  No wording from an open PR is anticipated.
- Runtime language selection, adapters, loader/registration, events/reason codes,
  delivery/authority state, defaults and parent #1736 integration/acceptance.
- No button entries, native/platform behavior or permission boundaries change;
  no button limit test, new native capture or separate authority review applies.
