# Giving scope files to workers

The optional `files` array on `start_thread` and `send_to_thread` names files
relative to the authenticated supervisor's scope directory. For example:

```json
{"repo":"https://example.com/project.git","text":"Compare the mockup with the brief","files":["notes/mockup.png","notes/brief.md"]}
```

Every path is validated before anything is started or sent. Absolute paths,
traversal, `docs/`, symbolic or hard links, directories and special files refuse
the entire request. The ordinary attachment type checks and limits apply:
at most ten files, 8 MiB per file and 20 MiB per input. Errors contain a reason,
without file contents or instance filesystem paths.

A start with files selects local placement, subject to the normal placement
policy. Explicit remote starts and sends to remote or confined targets refuse;
remote attachment transport is not currently implemented. Text-only starts and
sends keep their existing placement behavior.

The daemon retains read-only snapshots in the originating session's attachment
ledger, then creates separate read-only copies in the worker session's attachment
area. The input names each copy's location. Its event contains original relative
names, generated copy names, sizes and SHA-256 hashes, never contents, source
references or instance filesystem directories. Ordinary worker confinement and
operating-system identity remain unchanged; read-only copies use mode 0400.

Under `propose`, the ordinary proposal text includes names, sizes and hashes,
and its private receipt retains the exact snapshots. Approval does not reread
mutable scope paths. Watch mode refuses before preparing copies. Normal caller,
repository, budget, busy and proposal-approval checks still apply.

Reusing an operation key with different files refuses. Identical ordered file
sets reuse the same originating snapshots across operation keys.

Unconfirmed originating snapshots are retained conservatively, including across
restarts and rejected operations, and count against that session's existing
100 MiB attachment cap. They are not automatically pruned or marked as delivered.
If safe storage cannot be prepared or a saved copy changes, the request refuses.
Worker copies continue to use the existing confirmed-delivery retention policy.

Required start copies are prepared before the worker-creation transaction commits.
After rollback, cleanup isolates only files this invocation exclusively created
and removes them only while identity, bytes, links and read-only permissions
remain unchanged. Changed or replaced entries are preserved. A crash before
cleanup may retain unrecorded copies under an uncommitted session number; they
are never automatically overwritten or discarded and can consume that number's
later attachment quota. No worker is launched before commit.

A corrupted retained snapshot is not silently replaced. The same file set
continues to refuse for that originating session, even with a new operation key;
a new originating session can prepare its own snapshots.
