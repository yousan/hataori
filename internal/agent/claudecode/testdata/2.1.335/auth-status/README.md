# Login kind captures

`subscription.json` is the real, personal-field-scrubbed output published in
issue #1436. The CLI version of that capture was not recorded.

The remaining JSON files were captured on 2026-12-03 from Claude Code 2.1.335
using `claude auth status`, an empty temporary configuration directory and
an otherwise empty environment. `api-key.json` used a deliberately invalid
fixture key in ANTHROPIC_API_KEY; the provider captures set only
CLAUDE_CODE_USE_BEDROCK, CLAUDE_CODE_USE_VERTEX or CLAUDE_CODE_USE_FOUNDRY.
No provider request or account login was made. `projectsDirectory` and
`configDirectory` were removed; other fields are unchanged.

Observed permission-bearing values: authMethod `api_key` with apiProvider
`firstParty`; authMethod `third_party` with apiProvider `bedrock`, `vertex`,
or `foundry`. Unknown values are not evidence of an API login.
