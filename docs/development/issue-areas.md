# Issue area labels

Every new issue gets at least one `area:` label when it is opened. Add every
area it touches; keep existing phase labels (`dashboard`, `supervisor`,
`plugins`, `slack`, `codex`, ...) and `sp:` labels.

| Label | Area |
| --- | --- |
| `area:dashboard` | The dashboard: web admin screens, sign-in and settings |
| `area:desktop` | Desktop apps: Electron wrapper, packaging, signing and updates |
| `area:macos` | macOS-specific behaviour, tests or real-Mac checks |
| `area:windows` | Windows-specific behaviour: WSL or native |
| `area:core` | The daemon, runner, session host, terminal holders, store, workspaces and mirrors |
| `area:plugins` | Plugins |
| `area:supervisor` | The supervisor |
| `area:chat` | Chat front ends and their drivers: Discord, Slack |
| `area:agents` | Agent adapters: Claude Code, Codex |
| `area:machines` | One instance using several machines |
| `area:ci` | CI, test infrastructure and flaky tests |

For example, an issue affecting the dashboard on macOS is opened with:

```sh
gh issue create --label area:dashboard --label area:macos
```

Check all open issues after updating these instructions and add any missing
area labels in the same pull request's follow-up:

```sh
gh issue list --state open --limit 10000 --json number,labels \
  --jq '.[] | select(all(.labels[]; (.name | startswith("area:")) | not)) | .number'
```

No output means every listed open issue has an area label. If the result reaches
the limit, increase it so the check includes every open issue.
