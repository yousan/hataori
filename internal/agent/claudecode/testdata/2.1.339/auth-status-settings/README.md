# Login kind chosen by a directory's settings

Captured on 2026-12-08 from Claude Code 2.1.339 on Linux for #2046, with an
empty temporary configuration directory (`CLAUDE_CONFIG_DIR`), an empty
`HOME` and an otherwise empty environment except `PATH`. No provider request
or account login was made. `projectsDirectory` and `configDirectory` were
removed; other fields are unchanged.

The working directory held `.claude/settings.local.json` with
`{"env":{"CLAUDE_CODE_USE_BEDROCK":"1"}}`.

- `project-bedrock.json`: `claude auth status` there. The local settings'
  `env` block chose Bedrock (exit status 0).
- `user-sources.json`: `claude --setting-sources user auth status` there.
  The file was ignored: logged out, `firstParty` (exit status 1), the same
  as in an empty directory.
