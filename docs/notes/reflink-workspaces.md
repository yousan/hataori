# Reflink workspace checkouts

On Linux, workspace creation probes block cloning once per staging-directory
identity. An unsupported filesystem, an empty repository, or a configured Git
checkout filter/hook keeps the ordinary clone path. macOS continues to use the
ordinary clone path.

On a supported filesystem, `state/workspace-bases/` holds one current checkout
per mirror. New clones hardlink Git objects as before, then reflink the base's
working tree and index when their commits match. Regular files retain their
modes; symlinks are recreated without following them. A failed copy remains
outside `workspaces/`, and publication still uses the exclusive rename and
original device/inode placement callback.

A base is never reset or deleted. When the start commit changes, the previous
base is preserved as `state/clones/base-*-previous` and a fresh base is selected.
These retired checkouts are not automatically purged. This preserves any
unexpected local work; operators should account for their space separately.
A dirty base at the current commit uses ordinary cloning without changing it.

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
