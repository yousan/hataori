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
	return snapshotStateFilesystemProbe(f, unix.Fstat, unix.Fstatfs)
}

func snapshotStateFilesystemProbe(f *os.File,
	stat func(int, *unix.Stat_t) error,
	statfs func(int, *unix.Statfs_t) error,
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
	// against concurrent Close. No pathname, mount table or subprocess is used.
	err = conn.Control(func(fd uintptr) {
		var st unix.Stat_t
		if stat(int(fd), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
			return
		}
		var fs unix.Statfs_t
		if statfs(int(fd), &fs) != nil {
			return
		}
		model = snapshotLinuxAccessModel(int64(fs.Type))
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
//     fs/ext2/namei.c and fs/ext4/namei.c inode operations use POSIX ACL getters;
//     fs/ext2/super.c and fs/ext4/super.c export this filesystem magic.
//   - tmpfs: mm/shmem.c directory operations use shmem_get_inode_acl and its
//     statfs exports TMPFS_MAGIC. It is volatile; this is only an access model.
//   - fs/namei.c generic_permission/acl_permission_check and
//     fs/posix_acl.c posix_acl_permission/posix_acl_equiv_mode enforce the mask.
//
// Sources: https://git.kernel.org/pub/scm/linux/kernel/git/torvalds/linux.git/tree/?h=v6.12
//
// Remote/server-defined NFS/NFSv4 and SMB/CIFS, userspace FUSE/9p, overlay
// stacks and every other unreviewed/unknown magic refuse. Linux itself and
// missing POSIX ACL xattrs are never substitutes for this allowlist.
func snapshotLinuxAccessModel(magic int64) snapshotAccessModel {
	switch magic {
	case unix.EXT4_SUPER_MAGIC, unix.TMPFS_MAGIC:
		return snapshotPOSIXModeACL
	default:
		return 0
	}
}
