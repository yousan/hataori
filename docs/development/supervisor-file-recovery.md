# Supervisor file replacement recovery

`Files` writes and edits replace whole files. Existing destinations are exchanged
atomically with the new file on Linux and macOS; there is no unlinking rename
fallback on unsupported platforms or filesystems. New destinations still use an
exclusive hard link and refuse collisions.

The displaced inode stays beside the destination under a unique hidden
`.files-replaced-<random>` name. It retains its original permissions and content,
including an editor's save between the final version check and the exchange.
The recovery name is synced before exchange, the directory is synced afterwards,
and the displaced regular file is synced before success. A detected content or
permission conflict reports an error explaining that displaced content is kept;
the new whole file may already be at the requested path. Do not interpret this
error as a rollback or blindly retry it.

These retained files are not temporary files. Neither restart recovery nor later
writes delete them, even when their content matches a known version. An editor
may still hold the old inode open and write to it after the operation returns.
That later write remains reachable through its retained name; it cannot be
reported by an operation that has already returned. A concurrent rename of the
parent directory can move the retained file with that directory.

For recovery, inspect the hidden files beside the affected destination using
ordinary filesystem tools, compare their contents with the current file, and
copy the needed text to a separate file before reconciling edits. Files API
listing/reading/writing continues to exclude hidden names. There is no automatic
restore or retention cleanup policy. Only the person managing these files can
decide when a retained inode has no remaining work or open editor to preserve.

Each replacement adds one retained file and the full size of the new content to
the existing directory limits (500 files and 20 MB outside `docs/`). A smaller
replacement therefore also requires space; an unchanged request is still a
no-op. This bounds automatic growth without discarding recoverable work. An
uncertain exchange failure can retain the proposed content instead of a
predecessor; that recovery name is also left alone.
