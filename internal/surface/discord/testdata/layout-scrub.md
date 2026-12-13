# Scrubbing a layout capture bundle

This note is for the layout collector's bundles only (#2331, part of #613). It
does not apply to older capture families, which keep using `scrub.py` as the
[README](README.md) describes. No layout collection was run for this change and
no layout capture is committed by it.

## Sequence

From this directory:

1. Collect into a new private directory with `capture_layout.py`, as
   [layout-capture.md](layout-capture.md) describes. Treat a nonzero exit or
   `report-incomplete` as an incomplete run and collect again into a new directory.
2. Validate and scrub into a new directory:

   ```sh
   python3 scrub_layout.py /tmp/layout-scrubbed /tmp/layout-raw
   ```

3. Review every file in `/tmp/layout-scrubbed/layout/` by hand (see below).
4. Move the reviewed events into `v10/layout/` and, from the repository root, run
   the capture check:

   ```sh
   GOMAXPROCS=4 go test ./internal/surface/discord -run '^TestCapturesAreScrubbed$' -count=1
   ```

## What `scrub_layout.py` checks

Before writing anything, it reads the whole raw directory and refuses the bundle
(exit 1, nothing written) unless all of these hold:

- The directory holds only `gw-NNN-TYPE.json` files, numbered from `001` without
  gaps, and `layout-report.json`. Other files (`created.json`, `rest-*`, notes),
  subdirectories and symbolic links are refused.
- Each event is a readable `{source: "gateway", op: 0, t, s, d}` envelope whose
  `t` is the file name's type and is one of the collector's layout events:
  GUILD_CREATE, CHANNEL_CREATE, CHANNEL_UPDATE, CHANNEL_DELETE, THREAD_DELETE,
  THREAD_LIST_SYNC, GUILD_DELETE.
- GUILD_CREATE has `trimmed: true` **and** its `d` holds only `id`, `unavailable`,
  `channels` and `threads`. The marker alone admits nothing: members, presences,
  roles or any other guild field are refused. Only GUILD_CREATE may carry `trimmed`.
- Every event is attributed to the same guild (`d.id` for guild events,
  `d.guild_id` for the others).
- `layout-report.json` has the collector's checklist shape and steps, and every
  file it lists exists in the bundle with the event type of its step.

The destination must not exist and must not be inside the raw directory. The
raw directory is only read. The validated events, without the checklist, are
handed to the unchanged `scrub.py`, so the output is anonymized by the same
rules as every other capture, and lands in `OUT_DIR/layout/`.

`layout-report.json` is a local collection report, not a service capture. It is
checked and never copied, so it cannot end up beside the gateway captures. Keep
it, with the operator's private notes, outside the repository.

## Manual review

The validation checks shape, not content. Review every scrubbed file for ids,
names, permission overwrites, thread owners, thread members in
THREAD_LIST_SYNC and any other personal data, and confirm that every kept
object belongs to the authorized test fixture. `TestCapturesAreScrubbed` is a
second check, not a substitute.

## Missing event kinds

As of this change, no event has been collected by `capture_layout.py`. The only
real layout event in `v10/` is the older trimmed GUILD_CREATE in
`v10/calls/gw-guild.json`, taken by `capture.py` with roles kept; this tool
refuses that file as a layout bundle event because of those roles. Every
checklist step is still missing as real layout evidence: `guild-create`,
`guild-obfuscated`, `channel-create`, `channel-rename`, `channel-move`,
`channel-position`, `channel-obfuscated`, `thread-delete`, `thread-list-sync`,
`channel-delete` and `guild-unavailable`. The Discord-client ordering
comparison is also unrun. These remain #613's work; this tool does not fill
them, and nobody may construct, edit or relabel an event to do so.

## Offline verification

No token or network is needed:

```sh
python3 -B -m unittest -v test_scrub_layout.py
# Or, from the repository root (also included in the Go suite):
GOMAXPROCS=4 go test ./internal/surface/discord -run '^TestLayoutScrubToolOffline$' -count=1
```

The tests write bundles through the real collector path from committed `v10`
captures. The THREAD_LIST_SYNC envelope around a real thread object is a labelled
orchestration control, and the member/presence sentinels are deliberate
negative mutations; neither is a service capture. Removing the validation makes
the refusal tests fail.
