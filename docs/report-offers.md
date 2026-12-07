# Owner report offers

Report offers extend the private draft described in [error reports](error-reports.md).
Only the instance owner receives them. A failed thread's number and chat link
are private notice context, never part of the issue draft or prefilled URL.
Opening or filing the issue remains the owner's explicit choice.

The implementation belongs to the shared chat front end. Drivers render the
notice and its issue link; they do not select report contents, recipients or
deduplication policy. An instance can disable offers without disabling the
offline `hataori report` command.

## Delivery and deduplication

`report_offers` defaults to `true`. Setting it to `false` stops both creation
and delivery of offers; it does not affect the offline command. A failure is
identified by its durable state-event position. Only served links newer than
their restored-output boundary qualify. The draft is built from that exact
failure even when the thread has already recovered or retried.

The first linked front end claims a failure across all front ends. The
instance owner's failures with equal scrubbed reason, reporting-binary version
and adapter join the first offer for 24 hours from its creation. Later failures
edit its count, latest thread and draft; the window does not slide. Delivery
uses the first offer's front end. Removing that front end or its recipient
from the owner's configured identities makes it ineligible for new grouping.
A group is also ineligible after a permanent refusal or once a POST has been
attempted without a saved message reference. A later failure then opens a new
offer; it never reposts the earlier failure. Groups waiting for temporary
open/edit backoff remain eligible, as do delivered groups whose count is current.
The attempted-POST rule also applies while the first POST is still in flight,
so a failure arriving before its receipt is saved can open another offer.
After a permanent open refusal, each new failure can try opening its own offer
once; the refused failures themselves are never retried.
A changed owner never receives or updates the former owner's pending notices.

Only scrubbed draft fields enter the group fingerprint. Thread numbers and
chat links are private notice context and never enter the new-issue URL.
Historical event replay does not count or send an offered failure again.

Remote messaging is not an atomic database transaction. Before posting, the
front end records its intent durably. A successful response saves the message
reference, and subsequent delivery edits that message. A permanent refusal stops delivery for that group. Temporary open/edit
failures back off durably from five seconds to one hour. An ambiguous result or a crash between POST and receipt cannot
safely retry after a service's nonce retention expires, so it is retained
without reposting; the offline draft remains available. Failed edits never
block later unrelated offers and never cause replacement DMs for the same
failures. A new failure can start a new offer after a permanent edit refusal.

## Implementing a front end

Use the shared chat `FrontEnd.ReportDraft` callback and event/delivery loops.
The daemon leaves the callback nil when offers are disabled. A new UI can
reuse the same notice and durable offer policy without adding report content
or deduplication logic to a driver.

A surface driver implements `OpenDirect`, `Post` and `Edit`, and `Linker` for
the latest thread link. `surface.Message.Links` contains a label and complete
URL for recipient-chosen navigation, with no action token. The driver renders
links and handles its own service limits. A driver without buttons includes
the complete URL as text. It must not silently truncate or split a URL or
send it to an external shortening service. Outgoing content must not create
mentions or fetch link previews automatically.

The current chat adapter renders a navigation button for URLs of at most 512
characters. Longer URLs are rendered intact as a text link, suppressing link
previews. The complete notice must fit in one editable message (2000 UTF-16
code units for this adapter). An oversized notice names this exact limit and
provides the complete draft and URL as a downloadable text attachment in the
same private message. The driver constructs the attachment from the complete
private notice in memory; it never reads a local file. It includes the private
thread number/link wrapper as well as the scrubbed draft. Review before sharing;
only the draft and prefilled URL exclude that private wrapper. The complete text is neither
truncated nor sent to a shortening service. The explicit summary choice and
quota disclosure remain available. POST and PATCH preserve the same receipt
and shared deduplication policy.

The optional `FrontEnd.ReportSummary` callback adds a surface-neutral choice
that discloses recent-event sharing with the owner's configured agent and
quota use. It runs only after a current-owner selection of the exact delivered
notice. See [report summaries](report-summary.md) for context, confinement,
retention and replay behavior.

## Evidence

Adapter tests replay the existing real, scrubbed DM-opening, message POST and
message PATCH payload fixtures under the adapter's `testdata/`. The response
identity decoder is unchanged. Tests independently inspect outgoing request
bodies at 512 and 513 URL characters, including `style: 5`, the exact URL,
absence of an action token, and preservation of the full fallback text on
both POST and PATCH. Oversized tests inspect the exact limit notice and every
byte of the complete downloadable attachment while replaying the same captured
responses. No synthetic response is represented as a new capture.

When `report_dsn` is configured, tracker choices replace the optional summary
button. Grouping and private-message delivery remain shared front-end policy.
The first failure owns the group's sole summary/send, and later failures only
update its count. See [tracker delivery](error-reports.md#optional-tracker-delivery)
for consent, exact-event receipts and replay behavior. With no destination the
original summary choice, notice and **Review issue draft** link are unchanged,
as is the draft and URL printed by `hataori report`. Tracker offers contain no
GitHub issue link in any state: pending, sent once, declined, automatic, failed
or rate-limited. Their notice, choices (or automatic receipt and Stop choice),
and exact attempted event remain available, including in oversized attachments.

## Chat language

Report offers and requested-summary replies use the configured owner's person
language, then the instance language, then English. The front end resolves that
language at delivery; service locale and thread content do not select it. A
language change refreshes existing offers without changing automatic consent or
repeating a summary or tracker attempt.

The report and tracker catalogs provide the wrappers, choices and result text.
The display copy translates only the generated draft field labels; field values,
reason/summary prose, the stored English draft, issue title/body/URL, tracker
JSON and agent summary prompt are unchanged. Older unrecognized draft layouts
remain opaque. Configured privacy-note text is inserted verbatim in a localized
wrapper. English defaults retain the previous message bytes.

For Japanese oversized messages, the producer supplies finished attachment
notice text through `surface.Message.AttachmentText`; the driver renders it
without language selection and retains the complete message in the attachment.
The download is private and may include private navigation context, so the plain
offer asks the recipient to review it before sharing. Existing English driver
fallbacks remain unchanged. No public event or control protocol changes.
