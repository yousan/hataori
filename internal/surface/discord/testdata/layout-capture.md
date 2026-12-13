# Layout event collection preparation

This is the isolated tooling deliverable for #2315, part of #613. No layout
collection was run for this change. The missing real layout events and the
Discord-client ordering observation remain unrun. This tooling does not satisfy
#613's real collection or layout-parser criteria, change the driver, or activate
the parent's feature. Existing `capture.py`, `scrub.py` and captures stay intact.

## Authorized test setup

Use only an explicitly authorized, isolated test bot and guild with disposable,
consented fixture content. This document does not authorize registration or live
collection. Do not use production credentials, servers, configuration or data.
The reused Gateway requests GUILDS, GUILD_MESSAGES, DIRECT_MESSAGES and the
privileged MESSAGE_CONTENT intent. Use a test bot already authorized and
configured for that intent in its application settings; otherwise the service
can close the connection with code 4014 before collection. Such a disconnect
is an incomplete run, not successful evidence. This tooling does not change
application settings. See the [Gateway intent prerequisites](https://docs.discord.com/developers/events/gateway#privileged-intents).

Prepare a visible test channel, two categories, text/voice/stage channels with
known positions, an active disposable thread, a hidden channel with active
threads, and a separate channel for permission loss. Record the prepared layout
privately. The selected guild's layout events may contain *all* its channels;
the channel argument verifies guild membership, not a narrower capture scope.

From this directory, after authorization and preparation:

```sh
export HATAORI_DISCORD_TOKEN_FILE=/path/to/test-bot-token
python3 capture_layout.py /tmp/layout-raw --guild TEST_GUILD_ID \
  --channel VISIBLE_TEST_CHANNEL_ID --seconds 600
```

Supply real positive decimal test ids. The output directory must be new; it is
created with mode 0700. There are no REST writes, automatic cleanup, deployment
lookups or resource creation. The existing REST helper checks the visible
channel without saving its response. The existing Gateway opens one connection
with `keep=False`: READY, member/presence events and unrelated dispatches are
never automatically written. Only the selected guild's layout event types are
persisted; unknown guild attribution is rejected. GUILD_CREATE is trimmed before
recording to `id`, `unavailable`, `channels` and `threads` (only fields received),
with `trimmed: true` for the existing scrubber. Members, presences, roles and
other top-level guild fields are excluded.

The limit includes REST setup and Gateway connection, not only operator steps.
At the deadline or Ctrl-C, new recording stops and the tool allows at most one
extra second shared by graceful transport shutdown and report writing. Blocking setup runs in a daemon
thread so it cannot keep the standalone CLI process alive. Run this as a
standalone command, not inside a long-lived service. A disconnect ends the run;
there is no reconnect or retry that could silently extend it. A stalled recorder
cannot hold the deadline lock. An already-started write may be incomplete when
the standalone process exits; it is not counted as observed until recording
returns. `report-incomplete` on stderr and a nonzero exit mean the report could
not be confirmed written within the grace period. Treat missing/partial files
as an incomplete run and retry in a new directory. Check `end` in the report;
setup mismatch, transport errors and unexpected disconnections also give a nonzero exit. Exit zero does
not mean the checklist is complete. Review missing evidence after every run.

## Operator checklist

The command prints these steps at startup. Perform each change separately and
wait for its event before proceeding, keeping private notes of the operation
and corresponding sequence/file. Use a new output directory for each run.

| Report step | Action and expected evidence |
|---|---|
| `guild-create` | Connect after preparing the layout; retain the real GUILD_CREATE channels and active threads. An unavailable or incomplete guild frame is saved but leaves this step missing. |
| `guild-obfuscated` | Before connecting, deny VIEW_CHANNEL on a prepared channel. Look for `CHANNEL_OBFUSCATED` (`1 << 17`) in GUILD_CREATE. If the service omits it, leave missing. |
| `channel-create` | Create a disposable channel; receive CHANNEL_CREATE. |
| `channel-rename` | Rename it; receive CHANNEL_UPDATE with a changed `name` while both observed channel objects are unobfuscated. Masked/revealed names do not prove a rename. |
| `channel-move` | Move it to another category; receive CHANNEL_UPDATE with changed `parent_id`. Start with an observed category parent so both sides are known. |
| `channel-position` | Change its position; receive CHANNEL_UPDATE with changed `position`. |
| `channel-obfuscated` | Revoke VIEW_CHANNEL on a previously visible channel; receive CHANNEL_UPDATE changing the obfuscated flag from unset to set. |
| `thread-delete` | Delete the disposable active thread; receive THREAD_DELETE. |
| `thread-list-sync` | Grant access to the prepared hidden channel containing active threads; receive THREAD_LIST_SYNC containing active threads (an empty sync is saved but stays missing). Confirm privately that its channels/threads match that action. |
| `channel-delete` | Delete the disposable channel; receive CHANNEL_DELETE. |
| `guild-unavailable` | Only if a genuine service unavailability occurs, receive GUILD_DELETE with `unavailable: true`. Do not cause an outage or substitute bot removal, which is different evidence. |

`gw-NNN-TYPE.json` records accepted dispatches in callback order. The report
`layout-report.json` is a checklist, **not a service capture**. It lists files
for observed events/field transitions; an unknown previous value cannot prove
an update. Operator notes must confirm the cause of each transition. Generic
THREAD_LIST_SYNC receipt does not prove the permission-grant scenario. Missing
observations stay `missing` with an empty file list. Never construct a payload,
edit a flag, or relabel an event to fill a gap. Multiple real runs may be needed,
and unavailable-guild evidence may remain externally blocked.

## Scrub and check

Keep raw files private. The report has no free-form notes or credentials.
Inspect raw GUILD_CREATE files privately to confirm that only the four allowed
fields remain and that all kept objects belong to the authorized test fixture.
Validate the bundle and run the existing scrubber on it into a new directory
with `scrub_layout.py`, as [layout-scrub.md](layout-scrub.md) describes:

```sh
python3 scrub_layout.py /tmp/layout-scrubbed /tmp/layout-raw
```

Review every scrubbed file for ids, names, permission overwrites, thread owners,
member information in thread events and other personal data. The automatic
leak test is a second check, not a substitute for inspection. Preserve event
fields as received, apart from documented trimming and scrubbing; document any
additional necessary removal explicitly. Before a future capture PR, place
reviewed event JSON under a dedicated `v10/layout/` directory, keep the checklist
separate from service captures, and run from the repository root:

```sh
GOMAXPROCS=4 go test ./internal/surface/discord -run '^TestCapturesAreScrubbed$' -count=1
```

That future PR must record API version, collection date, test setup, each file's
operation, trimming and all missing observations. No such files are supplied
by #2315. Manual fixture cleanup is the authorized operator's responsibility;
this entry point creates or deletes nothing on the service.

## Still required by #613

Real observations of all events above, scrubbed and reviewed, are still needed.
Separately compare the prepared guild in the Discord client: within each
category, check text channels before voice/stage channels, each ordered by
`position` and then id. Record the observed order, client/version/date, matching
capture files and any differences. This tool does not observe the client or
claim that this ordering was verified. Replacing composed driver inputs with
real captures and adapting the driver to differences remain parent work.

## Offline verification

No token or network is needed:

```sh
python3 -B -m unittest -v test_capture_layout.py
# Or, from the repository root (also included in the Go suite):
GOMAXPROCS=4 go test ./internal/surface/discord -run '^TestLayoutCaptureToolOffline$' -count=1
```

Payload checks load committed real `v10` captures. Explicitly labelled composed
controls add privacy sentinels or vary attribution and channel fields; these
are not missing service captures. Injected REST/Gateway/recording callbacks
verify scope, `keep=False`, close, mismatched setup, deadlines (including stalled
REST/connect and stalled recording/report writing), and missing evidence. Removing trimming or scope guards makes
these regressions fail. The existing scrubber is exercised on the trimmed real
guild observation without modifying it.
