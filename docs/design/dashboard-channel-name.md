# Dashboard channel display names

Issue #1174 adds one operation: set or clear the dashboard display name of an
already configured scope. It never renames the chat channel, changes scope
admission/visibility, edits configuration files, or changes worker lifecycle.
Connection and credential editing remain unsupported.

The optional in-process `control.ChannelNameSettings` capability is implemented
by the core's bound API. No control socket message or event is added. Reads
require `OpRead`; writes require the existing owner dashboard action permission
`OpTrust`. Both recheck the current owner, caller scope, operation grant and
dashboard origin binding. Guests, other people, agent/chat identities, plugins,
proposal and text-restricted callers are refused. Scoped browser member grants
and the native desktop transport do not expose this operation.

`GET /api/settings/channel-name?scope=KEY` returns `scope`, `name`, `configured`
and `version`. `POST` to the same route accepts exactly `scope`, `name` and
`version`, with the normal authenticated Host/Origin and recent web action
proof checks. Names are valid UTF-8, at most 256 bytes, with no control characters
or surrounding whitespace. Empty clears the override. Invalid requests return
400, unauthorized calls 403, stale versions 409, unsupported APIs 501, and
storage errors 500 with no storage details.

Compare, write and exact read-back use one store transaction. Every save
increments the durable revision, including a clear or a same-value save, so
an old version cannot become current again after reverting a name. The version
also binds the configured name, client and instance owner. Changing that binding
invalidates a saved override and old versions. A separate source journal records
fresh random generations when a configured name, client, scope existence or
instance owner changes. Removed scopes retain journal tombstones. Returning to
an observed earlier source does not restore its override or version. The journal
commits before label reads, validation and value writes, including failed saves;
an old initialized Core cannot reclaim a superseded generation. Reads check the
cached generation and current source in the same transaction as the value.
Other settings are never copied
into the override. Only the owner dashboard HTTP `/api/scopes` response projects the override
before its existing configured/channel fallback. Public socket `Scopes` and
other people retain their existing labels. The owner sees refreshed labels on
the next dashboard scope read; the editor explicitly asks for a page reload after save.

An optional label read failure keeps the existing configured/chat label in the
dashboard scope list and logs a fixed diagnostic without storage details. The
explicit settings read still returns its error; a failed label store cannot hide
otherwise visible channels or invent a saved value. The optional scope-list
projection shares a one-second context for cached label reads; remaining labels retain
their existing fallback when it expires, rather than repeating a store-lock
wait per scope.

The daemon calls `ObserveChannelNames` after configuration assembly and before
exposing requests or recovering work. Other in-process embedders must do the
same to record intermediate sources that receive no settings request. The
initializer is synchronized and does not access the label-value table. The API
refuses an uninitialized Core; a request cannot acquire startup observation
authority. Its errors disable optional label operations for that Core
and never propagate into ordinary worker recovery. A one-second observation
context bounds database contention; a real second-connection write-lock test
asserts return within two seconds and usable ordinary storage after release.
Defensive post-start source observations use an independent bounded context so
canceling a browser request cannot roll back an already observed transition.
Daemon configuration is immutable after startup, so its scope projection uses
the cached path and aggregate deadline; synthetic source-transition fixtures
exercise the separate observation bound. Journal uncertainty deliberately
disables only the optional editor for that lifetime. In particular, a failed
source rotation must not revive the cached A override if the source returns
from unrecorded B. This latch never gates ordinary worker recovery. Healthy
unchanged-source restarts preserve saved labels.

Unresolved design hold: if the source journal itself cannot record an
intermediate startup, a later restart cannot distinguish that history from no
intermediate startup. Lifetime disablement alone cannot prevent the old label
from returning after the journal recovers. This candidate does not claim that
case is solved. Normal-restart persistence and stale source/owner-return refusal
remain required; neither restart expiry nor a weaker observation guarantee is
accepted. The bounded independent-start design and its missing evidence are
recorded in [channel-name-start-history.md](channel-name-start-history.md).
No startup-fatal sweep is used to conceal the availability tradeoff.

Settings renders an editor only after an explicit authorized read. It never
writes on category/channel selection. Save feedback requires a successful
operation followed by actual read-back of the requested value. Refusal, stale
state or uncertain response removes the editor until a fresh read. All UI
evidence uses an isolated test page with synthetic names and identities.
