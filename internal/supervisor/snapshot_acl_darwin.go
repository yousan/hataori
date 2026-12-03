//go:build darwin && cgo

package supervisor

/*
#include <sys/types.h>
#include <sys/acl.h>
#include <sys/stat.h>
#include <errno.h>
#include <fcntl.h>
#include <unistd.h>
#include <uuid/uuid.h>

// Reviewed against Apple Libc 71bbe350ab79eef58113991d817ccc6165061a64:
// sys/statx_np.c:155-199 obtains the complete kernel ACL before populating
// OWNER/MODE; its realloc failure can return zero without populating them.
// gen/filesec.c:263-268 adopts ACL_RAW without allocating; :146-153 returns
// an independent ACL copy. See the pinned source links in the pull request.
static int snapshot_acl_check_with(int fd, uid_t uid, mode_t kind,
    int (*statx)(int, struct stat *, filesec_t)) {
    filesec_t security = filesec_init();
    if (security == NULL) return -1;
    struct stat info;
    if (statx(fd, &info, security) != 0) {
        filesec_free(security);
        return -1;
    }
    // Confirm that libc populated the result. In particular, its ACL buffer
    // allocation failure must not be mistaken for a successful absent ACL.
    uid_t owner;
    mode_t mode;
    if (filesec_get_property(security, FILESEC_OWNER, &owner) != 0 ||
        filesec_get_property(security, FILESEC_MODE, &mode) != 0 ||
        owner != info.st_uid || mode != info.st_mode ||
        info.st_uid != uid || (info.st_mode & S_IFMT) != kind ||
        (info.st_mode & 077) != 0) {
        filesec_free(security);
        return -1;
    }
    int present = 0;
    if (filesec_query_property(security, FILESEC_ACL, &present) != 0) {
        filesec_free(security);
        return -1;
    }
    if (!present) {
        filesec_free(security);
        return 0;
    }
    acl_t acl = NULL;
    if (filesec_get_property(security, FILESEC_ACL, &acl) != 0 ||
        acl == NULL || acl == (acl_t)_FILESEC_REMOVE_ACL) {
        filesec_free(security);
        return -1;
    }
    filesec_free(security);
    if (acl_valid(acl) != 0) {
        acl_free(acl);
        return -1;
    }
    acl_entry_t entry;
    int cursor = ACL_FIRST_ENTRY;
    for (;;) {
        errno = 0;
        if (acl_get_entry(acl, cursor, &entry) != 0) {
            int saved = errno;
            acl_free(acl);
            // Darwin uses EINVAL at the end, including an empty valid ACL.
            // developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man3/acl_get_entry.3.html
            return saved == EINVAL ? 0 : -1;
        }
        cursor = ACL_NEXT_ENTRY;
        acl_tag_t tag;
        if (acl_get_tag_type(entry, &tag) != 0 || tag != ACL_EXTENDED_DENY) {
            acl_free(acl);
            return -1;
        }
    }
}

static int snapshot_acl_check(int fd, uid_t uid, mode_t kind) {
    return snapshot_acl_check_with(fd, uid, kind, fstatx_np);
}
*/
import "C"

import (
	"os"

	"golang.org/x/sys/unix"
)

// snapshotDarwinPrivate checks an already-open daemon-owned object. It is
// deliberately unused by snapshotPrivate and live writes. The caller must
// retain control of the object and its metadata; this is a point-in-time check,
// not isolation from hostile code running with the daemon's UID.
// Every allow ACE refuses, including owner-only and inherit-only grants.
// Only local APFS/HFS data forks opened by snapshotDarwinOpen are supported.
// Arbitrary descriptors (including resource forks) have no accepted provenance.
func snapshotDarwinPrivate(f *snapshotDarwinFile, directory bool) error {
	if f == nil || f.file == nil || !f.dataFork {
		return errSnapshot
	}
	conn, err := f.file.SyscallConn()
	if err != nil {
		return errSnapshot
	}
	accepted := false
	// Control pins the descriptor against concurrent Close and descriptor reuse.
	err = conn.Control(func(fd uintptr) {
		var st unix.Stat_t
		var fs unix.Statfs_t
		if unix.Fstat(int(fd), &st) != nil || unix.Fstatfs(int(fd), &fs) != nil ||
			!snapshotDarwinPrivateFacts(st, fs, directory, uint32(os.Geteuid())) {
			return
		}
		// XNU can report no ACL when the filesystem cannot supply one. Require
		// extended security and local authorization, not opaque server access.
		if !snapshotDarwinACLAccessModel(
			int64(C.fpathconf(C.int(fd), C._PC_EXTENDED_SECURITY_NP)),
			int64(C.fpathconf(C.int(fd), C._PC_AUTH_OPAQUE_NP))) {
			return
		}
		kind := C.mode_t(unix.S_IFREG)
		if directory {
			kind = C.mode_t(unix.S_IFDIR)
		}
		if C.snapshot_acl_check(C.int(fd), C.uid_t(os.Geteuid()), kind) == 0 {
			accepted = true
		}
	})
	if err != nil || !accepted {
		return errSnapshot
	}
	return nil
}

func snapshotDarwinACLAccessModel(extended, opaque int64) bool {
	return extended == 1 && opaque == 0
}

func snapshotDarwinPrivateFacts(st unix.Stat_t, fs unix.Statfs_t, directory bool, uid uint32) bool {
	kind := uint16(unix.S_IFREG)
	if directory {
		kind = unix.S_IFDIR
	}
	return st.Mode&unix.S_IFMT == kind && st.Uid == uid && st.Mode&0o077 == 0 &&
		fs.Flags&unix.MNT_IGNORE_OWNERSHIP == 0 && fs.Flags&unix.MNT_LOCAL != 0 &&
		(unix.ByteSliceToString(fs.Fstypename[:]) == "apfs" || unix.ByteSliceToString(fs.Fstypename[:]) == "hfs")
}
