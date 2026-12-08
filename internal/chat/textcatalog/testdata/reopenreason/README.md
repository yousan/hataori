# Reopen refusal reason catalog inventory

Issue #1781, part of #1735, with the reason codes of #1961.

`inventory.json` names the inspected commit
`81f96bcbdd115f04309a465b90d447a43bf673df`, the one chat consumer, and every
site that builds a `*control.ReopenRefused` reason: its file, function, the
original Go expression, its string literals, which operand becomes which
catalog parameter, and the code the site sets. Sites are `local` (`internal/core/reopen.go`: `reopen`,
`placeAgain`, `reopenDir`) or `delegated` (`internal/core/workspace_machine.go`:
`reopenOnWorker`, a thread whose workspace is on another machine).

The test parses every non-test Go file under `internal/` and `cmd/` without
executing it. It finds each `ReopenRefused{Reason: ...}` and each first
argument of a call to a function-local `refuse` closure that builds one, and
compares that multiset with the inventory's sites plus exclusions. The
`refuse` closures of `reopen` and `reopenOnWorker` take a built refusal, so
every reason is found in its literal. A new,
changed or removed reason fails until the inventory and examples are reviewed.
Each site's English is reconstructed from its literals, concatenation and
`fmt.Sprintf` (`%s`, `%d`) with the example values, and must equal the example
and the catalog's English byte for byte.

`examples.json` records the exact English and Japanese result for every ID,
including an occupied path with nothing overwritten, another open supervisor
thread, a person's own directory that is gone, and an opaque restore failure
detail. These are synthetic application wording, not service or agent captures.

## Reason codes

Since #1961 every site sets `Code`, the entry's ID without `reopenreason.`, and
`Params`, the entry's parameters by name, besides its English `Reason`. The
test checks that each site's literal sets the inventory's code, exactly the
entry's parameters, each built from the operand the inventory binds to it
(converted to a string where it is not one), and that the chat maps exactly
these codes (`reopenReasonIDs` in `internal/chat/reopen_reason.go`).

Neither goes on the control socket: it returns the refusal as
`reopen_refused` with the English text, unchanged. The chat front end reads the
code from the in-process `*control.ReopenRefused`.

`fallbacks` lists entries no producer's words came from:
`reopenreason.unknown` is shown for a refusal without a known code, or with
parameters other than its entry's, as from another version, so the English
reason is never translated by guessing. Its example checks both languages.

## Consumer and composition

`internal/chat/reopen.go` `pressReopen` posts
`f.reopenRefusedText(t.Scope, refusal)`: `internal/chat/reopen_reason.go`
renders the reason of the code and the wrapper `thread.reopen.refused` (#1727)
in the language of the thread's scope. The test checks the consumer expression
is still there. Each reason here is the one-line fragment after the wrapper's
colon, with no trailing period in either language. With no language set, the
line is byte for byte `"Not reopened: " + refusal.Reason`, as before codes.
The `reopen-refused:` delivery key still uses the English reason, so one press
is answered once, as before.

## Parameters

All are already formatted, substituted once and never translated:

- `state`: the session state string (`r.state`), such as `running`.
- `thread`: the other supervisor thread's number, as `%d` formats it.
- `detail`: an opaque error string (`err.Error()` or `lerr.Error()`) from the
  trash, workspace or worker layer.

## New pairs

| ID | English | Japanese |
|---|---|---|
| `not_closed` | the thread is {{.state}}, not closed | スレッドは {{.state}} の状態で、閉じていません |
| `taken_in_removed` | it was taken in from a person's window and removed: take the window in again | 人のウィンドウから取り込まれ、削除されたスレッドです。ウィンドウをもう一度取り込んでください |
| `lookup` | it answered its one question: a look-up's thread is never reopened | 一つだけの質問に答え終えています。調べもののスレッドは開き直しません |
| `other_supervisor` | thread {{.thread}}, another supervisor thread of this scope, is open: only one is open at a time | このスコープの別のスーパーバイザーのスレッド {{.thread}} が開いています。同時に開けるのは一つだけです |
| `never_started` | its agent was never started | エージェントが一度も起動していません |
| `not_a_directory` | the place of its directory is taken by something that is no directory: nothing was overwritten | ディレクトリの場所に、ディレクトリではないものがあります。何も上書きしていません |
| `changed` | the thread changed meanwhile | その間にスレッドの状態が変わりました |
| `trash_entry_unknown` | which entry in trash is its directory cannot be told: {{.detail}} | ゴミ箱のどの項目がこのディレクトリなのか判別できません: {{.detail}} |
| `restore_failed` | its directory could not be taken back from trash: {{.detail}} | ディレクトリをゴミ箱から復元できませんでした: {{.detail}} |
| `remake_failed` | its directory could not be made again: {{.detail}} | ディレクトリを作り直せませんでした: {{.detail}} |
| `personal_gone` | its directory, a person's own, is gone | ディレクトリ（人が自分で用意したもの）がなくなっています |
| `no_repository` | its directory is gone, and it has no repository to clone again | ディレクトリがなくなっており、もう一度クローンするリポジトリがありません |
| `no_remake` | its directory is gone, and this instance makes no workspace again | ディレクトリがなくなっており、このインスタンスはワークスペースを作り直しません |
| `occupied` | the place of its directory is taken by something else: nothing was overwritten | ディレクトリの場所に別のものがあります。何も上書きしていません |
| `unreadable` | its directory cannot be read: {{.detail}} | ディレクトリを読み取れません: {{.detail}} |
| `worker_not_closed` | the thread is not closed or removed | スレッドは閉じても削除されてもいません |
| `worker_unsupported` | owning machine has no workspace implementation | 所有するマシンにワークスペースの実装がありません |
| `worker_recovery_failed` | workspace recovery on the recorded machine is unavailable: {{.detail}} | 記録されたマシンでワークスペースを復旧できません: {{.detail}} |
| `unknown` | the reason is not one this version can show | この版では表示できない理由です |

IDs are prefixed `reopenreason.`. Reuse: `never_started` serves the local and
the delegated site; `other_supervisor` serves the check before and inside the
reopen transaction; `remake_failed` serves the confined and the clone remake.
The local "is %s, not closed" and the delegated "is not closed or removed" stay
two entries because their English differs.

## Exclusions

`exclusions` is empty: the `refuse` closures take a built refusal, and the
forwards in `reopen` pass the refusal on, so no reason is found outside its
literal. Not inventoried:

- "only the owner may reopen a thread" is an `ErrForbidden` refusal from
  `ReopenThread`'s permission check; the chat consumer posts nothing for it.
- A delegated reopen whose thread changed meanwhile returns `session.ErrRefused`,
  not a `ReopenRefused`; the chat consumer logs it and posts nothing.
- The `Not reopened` wrapper, the Reopen label and success lines belong to #1727.
- Log lines (which now add the code), error wrapping, the `reopen-refused:`
  delivery key and control events are unchanged.

## Validation

Run from the repository root:

```sh
GOMAXPROCS=4 go test ./internal/chat/textcatalog
GOMAXPROCS=4 go test internal/chat/textcatalog/reopenreason_data_test.go
```

The second command proves independence from the loader and sibling assets.
Tests reject missing/duplicate/foreign IDs, missing languages, non-text kinds,
multi-line reasons, missing or duplicate declared parameters, placeholder
mismatch and template functions/control flow. Every parameter is substituted
with empty, Japanese/control-character and template-like values in both
languages and must appear literally once. Drift tests show that a new or
removed producer site, an exclusion without its site, a changed English
baseline, parameter or example, a wrong or missing code, missing parameters,
a parameter built from another operand, or a missing fallback fails.
