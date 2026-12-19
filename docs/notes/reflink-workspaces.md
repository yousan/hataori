# Reflink workspace checkouts

Workspace creation probes block cloning once per staging-directory
identity. An unsupported filesystem, an empty repository, or a configured Git
checkout filter/hook keeps the ordinary clone path. Linux uses FICLONE; macOS uses clonefile on supported
volumes.

On a supported filesystem, `state/workspace-bases/` holds checkouts named by
mirror, start commit and checkout configuration. New clones hardlink Git
objects as before, then reflink the matching base's working tree and index.
Regular files retain their modes; symlinks are recreated without following
them. A failed copy remains outside `workspaces/`, and publication still uses
the exclusive rename and original device/inode placement callback.

A base is never reset, and workspace creation never removes one. A new start
commit or checkout configuration gets a new base next to the old one, so
creation does not wait for a proof. Per mirror at most three bases exist,
counting those awaiting retirement; beyond that, creation uses ordinary
cloning and logs why. A base that fails its checks (dirty, edited, changed
modes) is not used and is left untouched.

The daemon's trash pass (`RetireBases`, run next to the purge) retires the
bases that are no longer the newest per mirror. It renames each out of the
creation path under the mirror lock, then runs the complete existing removal
proof, with its configured check timeout, without the lock. On success the base
goes into ordinary `trash/` with the normal retention and purge. A base that
cannot be proven (unpushed refs, user data, a slow or unauthorized proof) stays
in place as a `retiring-` entry and is tried again on the next pass; a person
decides about it. Each failure is logged by the daemon.

A worker resident runs the same pass on its own root while it serves and is
ready, without holding the lock its requests take. It first purges the bases
it retired earlier, once the worker's `retention_seconds` has passed, then
runs `RetireBases` with the worker's removal proof (its declared independent
destinations). The purge deletes only time-named trash entries, which on a
worker only `RetireBases` makes; a registered workspace's trash
(`worker-<handle>`) still leaves only through the main's acknowledged purge.
A zero retention disables purge, so the pass does not run at all: retired
bases would otherwise pile up in `trash/`, and reflink stops after three bases
per mirror instead. The worker has no log, so a base that cannot be proven
stays as a `retiring-` entry without a message. A worker whose proof is never
authorized (`roots_complete` false, or a repository with no independent proof
destination) keeps its bases as `retiring-` entries for good; they still count
toward the three bases a mirror may keep.

Each base keeps hardlinks to the mirror's pack files as they were when it was
made. After the mirror repacks, the old packs stay on disk until the base is
retired, which changes before/after free-space numbers.

Reuse checks the base's commit and stored configuration first, then the
effective checkout configuration, environment and the contents of
global/system attributes files. It also verifies a checksum of the base's
working tree (including modes, links and directories) and index, only for a base
about to be copied. These reads cost time, but avoid writing the entire working
tree for each new workspace.

## Measuring the saving

The operator measures this after deployment on a filesystem with reflink
support. Production access is not part of the pull request's validation.

1. Use a disposable instance and a fixed repository/start commit. Keep unrelated
   disk activity and cleanup out of the measurement interval.
2. Create one workspace to warm the mirror and base checkout, then record free
   space on that filesystem, for example with `df -B1 <instance-root>` on Linux.
3. Create ten additional workspaces of the same repository without editing them.
   Record free space again. The difference is their combined allocation cost.
4. For comparison, repeat with the previous ordinary-clone implementation, using
   a separate disposable instance on the same filesystem and the same commit,
   and warming its mirror before the first free-space reading.

Record the two free-space deltas, the start commit, and whether a base refresh
occurred. Filesystem metadata and Git indices still consume space. `du` counts
shared blocks once per file, so summing its workspace sizes does not demonstrate
the saving. No particular production result is required to accept the code.
