# Reflink workspace checkouts

Workspace creation probes block cloning once per staging-directory
identity. An unsupported filesystem, an empty repository, or a configured Git
checkout filter/hook keeps the ordinary clone path. Linux uses FICLONE; macOS uses clonefile on supported
volumes.

On a supported filesystem, `state/workspace-bases/` holds one current checkout
per mirror. New clones hardlink Git objects as before, then reflink the base's
working tree and index when their commits match. Regular files retain their
modes; symlinks are recreated without following them. A failed copy remains
outside `workspaces/`, and publication still uses the exclusive rename and
original device/inode placement callback.

A base is never reset. When the start commit or checkout configuration changes,
the complete existing removal proof must succeed before the old base is moved
into ordinary `trash/`. The instance's normal retention and purge apply. An
unprovable base stays in place and workspace creation uses ordinary cloning,
without accumulating more bases. A dirty base also stays untouched. The proof has a short child deadline so
it leaves time for an ordinary clone when a remote is slow.

Only the main daemon supplies the normal trash/purge policy for base retirement.
Workers retain their single base; when it becomes stale they use ordinary clones.
They do not create unjournaled retired bases in worker trash.

Reuse checks the effective checkout configuration, environment and the contents
of global/system attributes files. It also verifies a checksum of the base's
working tree (including modes, links and directories) and index. These reads
cost time, but avoid writing the entire working tree for each new workspace.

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
