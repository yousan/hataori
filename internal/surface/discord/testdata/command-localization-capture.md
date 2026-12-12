# Command localization collection

Issue #2319 prepares tooling for #1734. No live collection has been performed.
Japanese registration/readback wire payloads, command-picker behavior and runtime
localization equality remain **unverified**. This deliverable does not complete
or activate #1734 or its parents. Existing owner decisions and review gates stay.

The collector reuses `capture.py`'s REST helper, Raw directory initialization and
fixed `TEST_COMMANDS` names, option types, ordering and required flags. Its
English/Japanese descriptions are normalized outgoing test specifications, not
service captures. The catalog projection from #2290 is still separate: testing
all actual runtime descriptions/commands belongs to #1734's integration.

## Offline plan and tests

From this directory, use placeholder application/guild IDs to inspect a plan:

```sh
python3 capture_command_localizations.py plan \
  --application 1000000000000000004 --guild 1000000000000000001
python3 -m unittest discover -s . -p 'test_capture_command_localizations.py'
```

The plan reads no token and opens no network connection. It shows only outgoing
requests and pending observations; it is not evidence that Discord accepted them.
The offline tests replay existing `v10/commands` response captures unchanged;
missing localization dictionaries in those captures must remain missing.

## Later authorized collection

Live execution requires separate authorization and an **isolated test application
and guild**, with no production commands or other writers. Stop any other command
registrar for that test app first. Select both IDs explicitly; the collector
checks `/applications/@me` against the selected application before any mutation.
It only writes the selected guild's commands, never global commands. Bulk writes
retain existing commands and their IDs; an unknown previous command field causes
refusal before mutation rather than silently dropping it. Back up command
permissions independently if the isolated app has any; this tool does not change
them or prove restoration of service-assigned versions/IDs or permissions.

Only after authorization, set `HATAORI_DISCORD_TOKEN_FILE` to a private token file
for that test bot and run the following with the selected test IDs and a **new**
private evidence directory outside the checkout:

```sh
python3 capture_command_localizations.py collect \
  --application "$TEST_APPLICATION" --guild "$TEST_GUILD" \
  --isolated-test-app-and-guild --output "$NEW_RAW_DIRECTORY"
```

Never commit raw evidence or the token file. An existing output directory,
including an empty directory or symlink, is refused. The previous full registration
and the exact outgoing restoration body are saved and flushed before mutation.
Read requests use `?with_localizations=true`, as specified in the
[official application-command API](https://github.com/discord/discord-api-docs/blob/main/developers/interactions/application-commands.mdx).
The test command has Japanese description dictionaries at command and option
levels; names and arguments stay fixed. Two readbacks expose what the service
returned without fabricating omitted dictionaries or claiming runtime equality.

While the collector waits, inspect the command picker in the selected test guild
with the client language set to English, then Japanese. Record the command and
both option descriptions, fixed names/order, client version and whether the
picker refreshed. Enter observations at the prompts; explicitly say `unobserved`
when a check cannot be done. Do not invoke the command: this collector opens no
gateway and does not handle interactions. Picker notes are human observations,
separate from the raw REST evidence and never automatic acceptance proof.

## Restoration and interruption recovery

Normal exit, failed registration/readback/recording and handled Ctrl-C/SIGTERM
attempt the saved restoration PUT, then GET with full localizations. Inspect
`rest-commands-restore.json`, `rest-commands-restored.json` and `outcome.json`:
HTTP success alone does not prove restored definitions. The collector compares
writable fields (including original IDs), excluding service metadata/version.
A failed or mismatching restoration exits unsuccessfully. Keep the evidence and
resolve restoration before another collection. A network error may mean a PUT
was applied even without a response; restoration is attempted in that case too.

SIGKILL, power loss, a second interruption or a stuck network operation cannot
be handled reliably. In that case, keep all raw files unchanged. With the same
authorized isolated app/guild and no other writer, inspect `restore-request.json`
and `rest-commands-before.json`, confirm their IDs against the intended test
app/guild, and manually PUT the saved `body` to its saved `path` using the test
bot credential. GET that same path with `?with_localizations=true` into a **new**
recovery directory and compare all writable definitions and IDs. Do not rerun
`collect` as recovery: it would snapshot the already modified registration.
Never overwrite the original evidence. If restoration cannot be confirmed, stop
and record that uncertainty; do not report service acceptance or successful
cleanup. Service-assigned versions cannot be restored exactly.

## Scrubbing and remaining integration

Run `scrub.py NEW_SCRUBBED_DIRECTORY RAW_DIRECTORY` into a fresh directory. It
maps IDs consistently and preserves `hataori-test*` names. Manually inspect all
files, especially free-form picker notes and previous command descriptions, for
private names, tokens, URLs and deployment paths that the scrubber does not know.
Only reviewed scrubbed real REST captures belong in a new `v10/` capture set;
plans, restoration requests and notes must not be described as service output.
Run `TestCapturesAreScrubbed` after adding real fixtures. Keep older captures.

#1734 still needs real localized registration and full-dictionary readbacks,
English/Japanese picker observations, coverage of every runtime command/option,
and capture-backed runtime equality tests: identical dictionaries must avoid a
PUT, while changed command/option localizations must trigger registration.
Missing/null/empty dictionaries, locale-key order and unchanged names, required
flags and arguments need explicit treatment based on real captures. Client
locale must never choose ordinary chat-message language. None of those live or
runtime results is claimed by this tooling PR.
