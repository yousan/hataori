# Optional report summaries

An owner may request a separate, bounded agent turn from a private failure
offer or with `hataori report THREAD --summary --root DIR`. Each request uses
the owner's configured agent and quota. Ordinary report drafts never launch
an agent. Nothing files an issue automatically.

The summary receives the scrubbed draft and bounded recent events from the
selected failure's thread. It runs in its own private state and empty working
directory, using the existing adapter confinement contract with no MCP tools.
It never resumes or changes the failed conversation. Unsupported confinement
is refused; there is no unrestricted fallback.

Before the owner sees the result, the summary passes through the same
closed-vocabulary scrubber as the failure reason. Unrecognized prose is
redacted, even when that removes useful narrative. The summary is at most
600 characters, with an explicit marker when the agent exceeds that bound.

Implementation and acceptance evidence are tracked in #1202. This draft
document does not claim that the option is implemented yet.
