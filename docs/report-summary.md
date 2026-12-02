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

The CLI's ordinary draft path remains offline and opens the original database
read-only. `--summary` additionally reads the instance's configuration and
starts the failed session's configured adapter, with its current model/effort
settings. It works without a running daemon. The command discloses the use of
recent events and agent quota before starting. CLI requests are explicit new
requests each time.

The private offer's summary button binds to the current owner, front end,
recipient, exact DM/message and successfully delivered failure position.
A durable claim allows at most one turn for that offer/failure, including
concurrent clicks and replay after restart. An updated offer selects its
latest delivered failure. Pending or refused edits cannot authorize a newer
failure. A failed or uncertain request is not retried automatically; the
owner can explicitly retry with the CLI. Disabling report offers also disables
their summary buttons, but leaves the explicit CLI option available.

The prompt includes at most 20 recent input, answer, text or state events,
up to the selected failure position and from that thread only. Their projected
text is bounded to 8192 bytes. Oversized or invalid events are omitted; event
detail, authors, link metadata and attachments are not read. These events can
contain private conversation text: the opt-in explicitly authorizes sending
that bounded context to the owner's configured agent. Only its scrubbed result
is added to the draft and issue URL.

The separate turn uses a fresh private store and empty working directory,
no resume identifier and no MCP capabilities. Both caller and its dedicated
host enforce a two-minute lifetime; only that request's host is stopped.
Waiting, failed or interrupted turns do not become summaries. Existing adapter
confinement support still applies, including its platform/model restrictions.
No failed-thread workspace or ordinary session is modified.

Scratch state is retained privately under the instance's state directory.
It may contain raw prompt context, agent output and CLI state. It is never
attached to a report and must not be copied into a public issue. The
scrubbed Markdown draft and complete issue URL are offered to the owner, with
private thread context in the surrounding notice.
If they exceed the chat driver's text limit, that driver provides a complete
text download in the same private conversation; no summary is regenerated
and no URL is shortened. Opening a link and submitting an issue are separate
choices made by the owner.
