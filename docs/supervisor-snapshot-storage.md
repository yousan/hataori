# Supervisor snapshot storage contract

The shipped `fileSnapshots` primitive retains immutable before-content for a
future held write. It is an internal, unwired helper, introduced by
[#1271 / PR #1348](https://github.com/yousan/hataori/pull/1348), not enabled
held-file support. It neither authorizes nor performs a scope write, restore,
release or deletion. This document describes its existing storage assumptions;
it adds no filesystem enforcement or configuration interface.

The integration requirement comes from [design section 7.1, *Text by others*,
rule 3](design/overview.md#71-supervisor-agent). The
[independent authority/data-protection review](https://github.com/yousan/hataori/pull/1348#pullrequestreview-6149006365)
found no blocking defect in the unwired helper, but identified the filesystem
assumption described below, also recorded in the parent's
[integration follow-up note](https://github.com/yousan/hataori/issues/883#issuecomment-7343358256).
That review is not approval of held-write
integration or proof of privacy on every Linux filesystem.

## Private state and the trust boundary

The caller supplies two already-open roots: a trusted private state root and a
source root resolved for the authenticated scope. The state root must be owned
and controlled by the daemon and must never be given to a session. The caller
must establish and preserve that trust, including the authority to reach or
replace its ancestors. Opening a root does not establish who else can access
it. The helper stores snapshots in its `supervisor-snapshots` child directory;
the scope's source directory is not snapshot storage.

On Linux, `snapshotPrivate` checks the opened state root, snapshot directory
and snapshot files for the daemon's effective UID, the expected object type,
no group/other permission bits and no POSIX access ACL reported by the shared
ACL reader. Newly created directories use mode `0700` and scratch files use
`0600`; existing objects are checked rather than repaired. Descriptor-relative
opens use `O_NOFOLLOW`, including every component traversed in the source.
These are ownership, mode and ACL checks under the assumed access model, not
an independent isolation mechanism.

**The supported contract requires effective access to be bounded by the
verified POSIX mode/ACL model.** It does not isolate hostile processes running
under the daemon's own UID. Such code can already exercise that user's file
authority; hiding the state pathname or withholding the root from the
session does not remove that authority. A same-UID isolation requirement needs
a separately reviewed execution/authority boundary. Privileged processes and
the filesystem's administrators are also outside this mode/ACL boundary.

The Linux reader inspects `system.posix_acl_access`. It maps both `ENODATA`
and `ENOTSUP` to an empty POSIX ACL. **`ENOTSUP` is not proof of privacy.** It
does not establish the absence of another access model, inherited or
server-side grants, or access not represented by those mode bits and that
attribute. In particular, NFSv4, SMB/CIFS, FUSE/9p and other unverified access
models must not be assumed private merely because this check succeeds.
Linux `GOOS`, a private-looking mode or an absent POSIX ACL is insufficient
evidence of the filesystem's effective access semantics.

The existing snapshot helper does not identify the backing filesystem or
enforce a supported-filesystem allowlist. Therefore its current success
result is conditional on the caller's trusted storage assumptions, not a
certificate that the filesystem satisfies them. Unsupported-filesystem
verification/refusal remains integration work; this document neither
certifies a filesystem family nor silently adds a runtime restriction.

On non-Linux platforms, preparation and readback currently refuse in
`snapshotPrivate`, before source content is read or snapshot storage is
created. `acl_other.go` cannot verify effective extended ACL privacy, and
mode bits alone do not suffice. Work toward another platform's verifier does
not change this shipped refusal until separately integrated and reviewed.

Implementation: [file_snapshots.go](../internal/supervisor/file_snapshots.go)
(`open`, `snapshotOpenAt`, `snapshotPrivate`, `snapshotSource`),
[acl_linux.go](../internal/supervisor/acl_linux.go),
[acl_other.go](../internal/supervisor/acl_other.go), and
[`accessOf` in files.go](../internal/supervisor/files.go).

## Binding and immutable before-content

A snapshot binds the authenticated scope, the exact validated relative path
and the journal's expected before-version (`placing.was`). A nonempty version
is the lowercase SHA-256 of the original content. The empty version means
explicit absence, distinct from an existing empty file's SHA-256. A missing
parent in the source path also establishes absence without creating source
directories. Other path, object-type or read failures refuse.

The binding determines the published name. The canonical JSON envelope
contains the binding, an absence flag and the original bytes; the returned
reference also carries a digest of the entire envelope. Readback verifies
the caller's expected binding, the reference and the stored envelope,
including its content hash and absence representation. Callers must use the
absence flag rather than infer absence from a zero-length byte slice.

Preparation verifies source content against the expected before-version.
Once a valid snapshot exists for a binding, repeated preparation verifies and
reuses it instead of reading later source content. A fresh hold with the same
binding may reuse those same immutable bytes. Readback after reopening the
state root returns the original bytes, even if the source has since changed.
Corrupt, public, symlinked or mismatched snapshots refuse rather than being
overwritten or replaced with the current source.

The helper's size bound is the existing `FileMax` in
[files.go](../internal/supervisor/files.go); it is not an implementation of
the proposed held-file 32-KB/visible-character or file-count policy. Snapshot
references and envelopes are internal storage details, not a new public
protocol.

Implementation: [file_snapshots.go](../internal/supervisor/file_snapshots.go)
(`snapshotBinding`, `prepare`, `read`, `snapshotVerify`); path validation and
the existing write journal remain in [files.go](../internal/supervisor/files.go).

## Publication, interruption and preservation

Preparation writes a uniquely named `.preparing-` scratch file, verifies its
privacy, writes the complete envelope and syncs the file. It publishes the
complete inode with an exclusive hard link, never replacing an existing
snapshot. It syncs the directory and reads back and verifies the published
bytes before returning a usable reference. A competing publication must
match the expected complete bytes; an existing conflicting object is not
overwritten. These steps assume the filesystem implements the required
link and sync semantics; success is not proof of every backend's durability.

An error returns no usable reference. An interruption can leave no published
snapshot, or a complete snapshot whose caller never received its reference.
Reopening and preparing again verifies any published original. It does not
accept a partial scratch file as a snapshot. The crash tests terminate a
process at preparation boundaries; they do not simulate storage power loss
or establish remote-filesystem durability.

Private scratch files are deliberately preserved, including the scratch
hard link after successful publication. Interrupted preparations may retain
partial or complete sensitive before-content. The helper has no garbage
collector, retention limit or deletion authority. Unrecognized scratch files
are not permission to clean up the directory; preservation and eventual
storage growth remain explicit integration concerns.

## Evidence and remaining integration work

The existing [snapshot tests](../internal/supervisor/file_snapshots_test.go)
cover exact original bytes/reopen (`TestFileSnapshotsOriginal`), explicit
absence (`TestFileSnapshotsAbsent`), binding (`TestFileSnapshotsBinding`),
invalid paths, privacy and corruption (`TestFileSnapshotsRefusals`), process
interruption and injected errors (`TestFileSnapshotsCrash`,
`TestFileSnapshotsFailedBoundary`), concurrent publication
(`TestFileSnapshotsConcurrent`, `TestFileSnapshotsCompetingPublication`), and
unsupported-platform preparation/readback (`TestFileSnapshotsPrivacyPlatform`,
`TestFileSnapshotsReadPrivacyPlatform`). These isolated tests support the
primitive's bounded claims; they are not evidence of same-UID isolation,
every filesystem access model or enabled held-write behavior.

Before held-write integration, the caller must prepare the snapshot before
recording/placing the existing `supervisor_writes` entry, retain its reference
for the entire hold, and still perform the journal's normal version check
before any scope write. A snapshot alone supplies neither the path/hash/thread
record nor the transaction/restart policy that makes a held write safe.

The following remain unresolved by this document and helper:

- Verification and enforcement of supported filesystem access models, and
  effective private-state verification on non-Linux platforms.
- Held-write ordering, durable reference retention, restart recovery and
  scope-wide holding in [#1285](https://github.com/yousan/hataori/issues/1285).
- Snapshot retention, quota and safe deletion, including interrupted scratch.
- Content-bound release and lossless Put back in
  [#1286](https://github.com/yousan/hataori/issues/1286) and
  [#1287](https://github.com/yousan/hataori/issues/1287).
- The conflicting act-mode and ten-file accounting rules tracked by
  [#1284](https://github.com/yousan/hataori/issues/1284), plus the parent's
  visible-character and size-policy integration.

The parent [#883](https://github.com/yousan/hataori/issues/883) and its
#881/#884/#876 dependencies retain their acceptance criteria, recorded owner
decisions, independent/provider/authority/data-protection reviews and
applicable final-head/actual-main gates. This storage contract closes none
of those integration, release or policy decisions.
