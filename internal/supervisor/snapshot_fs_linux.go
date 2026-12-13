//go:build linux && !android

package supervisor

import (
	"os"

	"golang.org/x/sys/unix"
)

// snapshotStateFilesystem observes only the access model of an already-open
// state directory. It is deliberately unused by snapshot preparation/writes.
// It does not read ACL xattrs: ENOTSUP/ENODATA cannot establish this fact.
// Keep the descriptor and its metadata under daemon control after checking;
// this does not isolate hostile code with the same UID or a privileged actor.
func snapshotStateFilesystem(f *os.File) (snapshotAccessModel, error) {
	return snapshotStateFilesystemProbe(f, unix.Fstat, snapshotLinuxMountForFD)
}

func snapshotStateFilesystemProbe(f *os.File,
	stat func(int, *unix.Stat_t) error,
	mount func(int) (snapshotLinuxMount, error),
) (snapshotAccessModel, error) {
	if f == nil {
		return 0, errSnapshot
	}
	conn, err := f.SyscallConn()
	if err != nil {
		return 0, errSnapshot
	}
	var model snapshotAccessModel
	// Control keeps the same descriptor alive across both observations, even
	// against concurrent Close. Only FD and kernel mount identities are used.
	err = conn.Control(func(fd uintptr) {
		var st unix.Stat_t
		if stat(int(fd), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
			return
		}
		fs, err := mount(int(fd))
		if err != nil {
			return
		}
		model = snapshotLinuxAccessModel(fs)
	})
	if err != nil || model == 0 {
		return 0, errSnapshot
	}
	return model, nil
}

// The allowlist is intentionally narrow. These in-kernel local filesystems
// use VFS mode checks and POSIX ACLs, whose named user/group grants are bounded
// by the group-class mask reflected in mode bits. With ACL support disabled,
// the mode checks still apply. This fact certifies neither current mode/ACL
// nor owner, ancestor safety, mount durability or future child mounts.
//
// Reviewed primary Linux v6.12 contracts:
//   - ext family (0xef53: ext2, ext3/ext4, including compatibility mounts):
//     fs/ext2/namei.c and fs/ext4/namei.c directory operations have POSIX ACL
//     getters and no custom permission op (VFS generic_permission applies).
//     fs/ext2/super.c and fs/ext4/super.c establish this superblock magic.
//   - tmpfs: mm/shmem.c directory operations use simple_set_acl, no custom
//     permission op, and cached POSIX ACLs initialized by simple_acl_create.
//     Its superblock uses TMPFS_MAGIC. It is volatile; this is only a model.
//   - fs/namei.c generic_permission/acl_permission_check and
//     fs/posix_acl.c posix_acl_permission enforce the mask; ACL create/chmod
//     and posix_acl_update_mode keep group-class mode bits consistent.
//
// Sources: https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/tree/?h=v6.12
//
// Remote/server-defined NFS/NFSv4 and SMB/CIFS, FUSE and 9p, overlay
// stacks and every other unreviewed type/magic pair refuse. Linux itself and
// missing POSIX ACL xattrs are never substitutes for this allowlist.
func snapshotLinuxAccessModel(fs snapshotLinuxMount) snapshotAccessModel {
	switch fs.kind {
	case "ext2", "ext3", "ext4":
		if fs.magic == unix.EXT4_SUPER_MAGIC {
			return snapshotPOSIXModeACL
		}
	case "tmpfs":
		if fs.magic == unix.TMPFS_MAGIC {
			return snapshotPOSIXModeACL
		}
	}
	return 0
}
