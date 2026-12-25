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
replacing all other free text with `<redacted>` and the kinds of syntax removed. A
repository that cannot be cloned is one of those forms when git says so in its own
words: authentication needed or refused, not found, no access, or no ssh. This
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

## Optional tracker delivery


Set `report_dsn` to an HTTPS Sentry DSN to enable tracker choices. The default
is an empty string: no destination, no sending, and the existing offer and
`hataori report` behavior stay unchanged. Hataori has no built-in destination.
The command never sends to a tracker, including with `--summary`.

The notice names the destination host and explains that summarizing sends
only scrubbed failure facts to the owner's configured agent and uses its quota.
`report_privacy_note` optionally adds up to 500 characters of operator-provided
retention/deletion information. The note is shown to the owner, never included
in the tracker event. Treat the DSN as configuration secret; it is never shown
in messages or configuration-validation errors.

With a destination, the owner has three choices:

- **Summarize and send** summarizes the group's first failure and sends once.
- **Summarize and send (always)** does the same and saves consent for new offers
  created after that choice, at this exact destination. Existing pending offers
  are not sent retroactively. New groups say **Sent automatically** and show
  **Stop sending automatically**, which clears that consent. Consent survives
  restart and is scoped to the owner and full destination (including project).
  The authenticated grantor and a canonical digest of all the owner's qualified
  service identities bind the grant. Replacing, adding or removing an owner
  identity requires fresh consent; reordering the same identities does not.
  The same mapping shares consent across front ends. Display, automatic claim
  and send reservation validate provenance. A send whose owner identities
  changed while it was summarized is not sent, and its notice says the
  identities changed. Unverifiable older grants are
  inactive; observing an invalid grant durably retires it, so restoring a prior
  mapping cannot silently revive it. Changing the owner or destination, clearing
  the destination or disabling report offers also retires old grants at startup,
  even without a configured chat front end. Restoring configuration requires
  fresh consent. Existing offers refresh their choices and privacy notice when
  the destination or notice changes.
- **Don't send** records that nothing was sent. Later clicks cannot reverse or
  repeat that group's decision.

Tracker offers never include a GitHub issue link: before a choice, after a
decision, during automatic sending, or after a failure or rate-limit refusal.
With no destination, the original **Review issue draft** link remains unchanged.
The read-only `hataori report` command still prints the draft and its URL.
Every sent notice includes the exact JSON event. Oversized notices retain the
host, quota/privacy notice and delivery status above a complete text attachment.
That private attachment includes the offer's private thread context; it is not
the tracker request and should not be shared as though it were the event.

The event is constructed with an explicit field allowlist:

| Field | Contents |
| --- | --- |
| `message` | Draft title and scrubbed failure reason |
| `tags` | `hataori_version`, `os`, `architecture`, `adapter`, `cli_version`, `operation` from the draft |
| `fingerprint` | The existing offer grouping hash of scrubbed reason, hataori version and adapter |
| `extra` | Draft `state`, UTC `date`, and the existing scrubbed `summary` |
| `event_id` | Random UUID for the tracker protocol; no instance or thread identity |

No thread number/link, chat/user identity, repository, workspace path, raw
conversation, prompt, terminal output, environment, attachment, DSN or privacy
note is added to the event. Tracker summaries have a separate information-flow boundary. The existing
confined agent turn receives only the scrubbed operation, state transition and
reason, not recent events or private thread metadata. It selects operation-first
or cause-first presentation of these facts. The application renders and validates
the complete sentences; free prose cannot contribute words. If the agent returns
anything else, a nonempty summary of this failure's operation, state and cause is
used, explicitly prefixed `Fact summary (agent prose not accepted):`. A valid
choice is rendered from the saved facts that are sent, even when those differ
from the facts the turn was shown (for example, a reason an earlier build
scrubbed). This is a
fact-dependent fallback, not a claim about attempts or remedies absent from the
draft. The summary bounds the displayed cause to 350 characters with an explicit
truncation marker; the event's full draft reason remains unchanged.

Each failure's draft facts are saved when its offer is recorded, so a later
binary or adapter upgrade cannot replace the offered version or other metadata.
Before sending, the original failure position is checked and the saved facts
are used independently of the summary callback. Older offers without a snapshot
recover the first failure's event facts and preserve the group's saved version,
adapter and scrubbed reason. OS, architecture and CLI version are recovered from
the fixed draft header only when that header belongs to the first failure;
otherwise they are `unknown`. These recovered facts are saved before displaying
choices. Tracker offers show that same first-failure draft even when the group
count and latest-thread navigation change. Offers known to be undeliverable are
excluded from automatic sends. Send choices are bound to the displayed failure;
if another front end records an older failure before a choice is processed, the
stale choice neither sends nor enables sharing. The refreshed offer requires a
new choice.
A summary callback cannot replace title, reason, tags or other metadata. The
event encoder also accepts only the canonical fact-derived summaries. The
human-reviewed CLI/no-destination summary still uses its existing readable
scrubber and recent context, without automatic tracker submission. The tracker
naturally observes its network connection; no client address is added as an
event field. There is no SDK collecting additional context.

A durable claim precedes the summary, and a separate durable reservation
precedes the network request. Each 24-hour group runs at most one summary and
one submission; later failures update its count. A crash after either claim
leaves an interrupted or unconfirmed notice, without repeating the operation.
The body is sent through the [Sentry store API](https://develop.sentry.dev/sdk/foundations/envelopes/event-payloads/)
over HTTPS, with a ten-second timeout and no redirects. There are zero automatic
retries, including for server errors: acceptance may have occurred even when a
response is lost. Failures are shown without echoing remote response text.

At most 20 attempts are reserved per instance in any rolling hour, across all
owners, destinations and front ends. Failed or interrupted attempts consume a
slot; a restart does not reset it. The 21st attempt is refused in its notice,
not queued for later. A requested summary may already have used agent quota
before the send limit is checked. Stopping automatic sending while a summary
runs prevents its later send; an already-reserved request may finish. Old
buttons are bound to their displayed destination, and Stop is bound to the
particular consent generation, so stale clicks cannot redirect reports or
revoke a later opt-in.
