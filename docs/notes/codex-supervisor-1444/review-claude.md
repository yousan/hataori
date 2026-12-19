# Independent Claude confinement review

Reviewer: Claude Code 2.1.335, explicitly invoked with
`claude -p --model claude-opus-5-5`; the result's model usage reports
`claude-opus-5-5`. Existing first-party subscription authentication was used;
no API key, fallback provider or fallback model was supplied. Only Read, Grep
and Glob were enabled, with empty MCP configuration and hooks disabled.
No permission denials occurred. The first pass reached its bounded turn limit;
the same review session continued and returned a successful verdict.

Source verdict: **no blocking source or confinement defects identified**.
The reviewer checked the explicit-null catalog admission, authoritative static
model selection, exact old-state recognition without old-catalog execution,
registered-tool absence rather than failed execution, supplied MCP authority,
start/resume injection and the actual outside-read correlation test. Ordinary
worker behavior and scope authority remain unchanged.

Nonblocking observations addressed in the candidate:

- The previous catalog is now independently pinned by its actual main-branch
  SHA-256 in the regression, rather than only reconstructed from current bytes.
- Shell exclusion depends on `shell_tool=false`; the observed feature listing
  still reports unified exec enabled despite its disable flag.
- A resume response can include a local environment. Every hataori-started
  turn supplies empty environments; delayed-execution checks remain required.
- Native MCP resource helpers can contact only supplied servers. Any future
  resources capability needs a new authority review. The real traversal check
  covers `../`; absolute paths and symlinks retain focused daemon regression tests.

The reviewer explicitly withheld final acceptance pending the complete Astra
restricted-catalog and actual lifecycle evidence, final version-constant update,
full final-head Linux/macOS CI, own-only current-main diff and actual-main CI.
At this checkpoint the reviewer inspected selected Luna actual captures but did
not independently attest the five-minute reminder log. A final evidence/delta
review must close those gaps before merge.
