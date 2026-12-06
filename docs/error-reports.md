# Error report drafts

Run `hataori report THREAD --root DIR` (or set `HATAORI_ROOT`) to print a
Markdown draft for a currently failed thread, followed by a prefilled issue
link. The command works without a running daemon. It opens the existing state
database read-only: no configuration, migration, agent launch, login probe or
network request is needed. A missing/non-failed thread, or one without a
recorded failure for its current session, prints "nothing to report" and
exits non-zero. Unreadable state produces a generic error without echoing paths.

The draft is limited to the hataori version, OS and architecture, adapter
name and known CLI version, failed operation and state transition, scrubbed
failure reason, and UTC date. Conversation text, prompts, titles, repository
URLs, paths, environment variables, attachments, chat identifiers, host names
and credentials must never enter it.

The version is the reporting binary's `hataori version`, with build metadata
restricted to a release number, `dev`, or a bounded ASCII branch label followed
by exactly 12 lowercase hexadecimal commit characters. Other source commit
metadata still requires a verified shape. Unrecognized custom labels are
`unknown`. Branch labels enter the public issue prefill: review them for private
project or client names before opening the issue link or sharing the draft. OS and architecture
are those of the reporting binary. The date comes from the recorded failure,
converted to UTC with no time of day. Operation and state use fixed vocabularies;
a creating failure following a wake is a resume. A turn/input failure that
leaves the session idle or asleep is not a failed session and is not reported.

Adapter identity comes through `agent.ReportDescriber`, not through a command
path or instance nickname. Live offers and their requested summaries use the
last successful existing version read on the daemon's configured adapter, as
observed at draft time; the CLI may have changed since the failure. They do not
run a new version probe. That local observation is suppressed for sessions
recorded on another machine or with unknown placement. Backups without
placement metadata remain readable with an unknown CLI version. Worker-side observations
are not transferred into the daemon. Offline drafts use a fresh adapter and
remain `unknown` when no version was read. On a single-machine setup without
placement probes, a start failure can still be `unknown`, particularly for an
adapter whose version has only been read after a login relay. An unavailable
adapter is `unknown`. Observations grant no launch authority.

The reason scrubber is intentionally lossy. It replaces paths, home-directory
forms, URLs, e-mail addresses, IP addresses, host names, long numeric IDs and
token-like strings with fixed markers. It then recognizes complete known diagnostic forms and emits fixed summaries,
replacing all other free text with `<redacted>` and the kinds of syntax removed. This
second step also removes short secrets, single-label hosts, encoded paths and
quoted conversation which pattern matching alone cannot identify. Even a bare
public host name may be removed. Terminal `detail`, prompts and conversation
events are excluded entirely. The scrubbed reason is limited to 2000 characters
including `<truncated>`. The final issue URL is limited to 8000 encoded bytes;
if needed, the reason is shortened first with the same marker. Metadata remains.

The URL targets the project's issue creation form. Hataori does not open it or
send anything to GitHub. The person reads the draft, optionally opens the link,
reviews the prefilled issue and chooses whether to submit it. An optional [agent-written summary](report-summary.md) requires an explicit
request and uses the owner's configured agent and quota. Ordinary drafts never
start an agent; nothing submits an issue automatically.
