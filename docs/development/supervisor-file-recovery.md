# Supervisor file replacement recovery

This is the proposed behavior in PR #1497, **held for an owner retention-policy
decision**. It is not approval of indefinite retention or automatic deletion.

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
error as a rollback or blindly retry it. An installed replacement still records
its user-file notification or work-report association when that check fails.
Restart settlement also inspects the retained inode when proposal scratch
remains: an editor's later atomic save must not make an exchanged write appear
uninstalled merely because the destination is no longer the scratch's hard link.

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
Before reconciling, stop editing the affected files through every cooperating
editor, preserve needed content separately, and compare the retained inode with
the current file. Also account for hard links, writable mappings and processes
holding older descriptors. A quiet directory, unchanged hash or elapsed grace
period does not prove that these writers are gone. No deletion command or
automatic permission to discard a retained entry is provided here.

Each replacement adds one retained file and the full size of the new content to
the existing directory limits (500 files and 20 MB outside `docs/`). A smaller
replacement therefore also requires space; an unchanged request is still a
no-op. For example, one initial file and 499 replacements exhaust the file-count
limit even if the visible directory still contains only one file. Other files
or large contents reach a limit sooner. This also affects `notes/work.json`:
ordinary `work_record` updates eventually stop. The refusal leaves the current
record unchanged and reports the quota and observed retention count, bytes and
location; it does not silently record a successful update.

When the bounded quota scan observed retained entries before it stopped, the
quota refusal reports those entries and bytes; this is not a complete
inventory. A refusal in a directory where the scan saw none names only the
limit. Recovery names are `.files-replaced-*` beside
the replaced file, including inside `notes/` for work records. Bytes count
non-directory entries, including those below a retained directory, once per
directory entry; hard links may count the same inode more than once. These
limits constrain writes through Files, not external writers' disk usage. An
old open descriptor can append more data later. Unreadable directories and
`docs/` are outside the existing quota walk.

For a read-only inventory, a file manager can show hidden entries recursively
in the affected scope directory without following symlinks, record each
`.files-replaced-*` relative name and entry type, and total its non-directory
entry sizes (including descendants of retained directories). Record unreadable
or changing entries as unknown, not zero; do not use an inventory as deletion
authority. The Files API deliberately does not expose hidden entries.

Old sensitive content persists under its original owner, mode and ACL even when
an edit removes it from the current file. Later chmod or deletion of the current
file does not revoke access to its retained predecessors. Hidden names are not
access control. If this directory is a Git working tree, `git add -A` can include
these files; recovery copies and exports also need deliberate handling.

Two cleanup limits remain unresolved:

- Even a definite exchange failure, such as a removed destination or an
  unsupported filesystem, currently leaves a proposed-content recovery entry.
  A crash after reserving the recovery link but before exchange, or a failed
  pre-exchange directory sync, also leaves that proposal.
  Repeated failures therefore consume quota without installing a replacement.
  The missing-destination test characterizes this known blocker; it is not
  evidence that the leak is fixed. Checking an inode and then unlinking its
  name would introduce another name-replacement race.
- Ordinary scratch cleanup inherited from main also checks identity before
  unlinking. It does not exclude a non-cooperating writer swapping that name
  between those operations. This PR removes its additional success-path unlink
  but does not claim to repair that existing boundary. Retained predecessors
  are never passed to ordinary scratch cleanup. Successful replacements now
  also reach that inherited check/unlink boundary because exchange leaves the
  proposal scratch name present; main's successful rename consumed that name.
  This increases exposure to the unresolved boundary and is not a safety proof.

Recommended owner decision: keep the PR unmerged until a practical retention
and recovery contract is selected. Keeping every predecessor and refusing at
quota preserves late descriptor writes but interrupts normal supervisor work;
it is not an approved default. Safe automatic collection would require an
enforceable writer-release/ownership contract, not a time or content heuristic.
An alternative is explicit, target-specific reconciliation by the file manager
after preserving work and ending all writers, with its authority and recovery
procedure defined before implementation. Neither option has been authorized.
