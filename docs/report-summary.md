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

Before the owner sees the result, the summary passes through its own
scrubber, not the closed-vocabulary one used for the failure reason. It
replaces sensitive syntax with a marker (`<path>`, `<url>`, `<email>`, `<ip>`,
`<host>`, `<id>` for 15 or more digits, `<token>` for long token-like strings,
`<encoded>` for percent- or backslash-escaped text, `<assignment>` for
`KEY=value`) and keeps ordinary prose. It also reduces the text to one line of
printable characters and turns backticks into apostrophes, so the text cannot
close the code block it is shown in. The summary is at most 600 characters,
with an explicit marker when the agent exceeds that bound.

The scrubber is deliberately broad where it can be: any word with a slash
or a backslash (so relative Windows paths such as `src\main.go`, `.\a\b` and
`..\a` are covered, and an apostrophe inside a word, as in `src/o'brien`,
does not end it), any dotted word in any script (`e.g.`, `file.txt`, `v1.2.3`, `café.example`) and any run of two colons
between hex digits (`12:30:45`) is replaced, which can make ordinary prose
harder to read.

The risk that remains is in the words. A person's name, a password written as
a word, a short secret under 24 characters, a repository name or a host name
without a dot has no syntax to recognize and passes through. So do look-alike
forms of the removed syntax, such as full-width characters, `example[.]com`
or HTML-escaped text. In a script written without spaces (Han, Kana, Hangul, Thai and
similar), a dotted word takes the unspaced text around it
(`サーバー例え.テストに接続` becomes one `<host>`, as does an ASCII period
followed by such text, `Done.次へ`). The unspaced text written directly before a
host, with any letters written against it, is removed with it, because a label
may start in that script (`接続先は例え2.jpです` and `münchen例え2.jpです` become
`<host>です`, and `サーバーexample.comに接続` becomes `<host>に接続`); the text
after it is kept. The prompt asks the agent to leave such things
out, but that is a request, not a guarantee. The owner reads the text in the
draft before opening or submitting anything, and removes what should not be
public. The failure reason itself keeps the stricter scrubber.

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
