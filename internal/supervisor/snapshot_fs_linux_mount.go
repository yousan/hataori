//go:build linux && !android

package supervisor

import (
	"bytes"
	"encoding/binary"
	"unsafe"

	"golang.org/x/sys/unix"
)

type snapshotLinuxMount struct {
	kind  string
	magic uint64
}

// These are the published Linux v6.12 include/uapi/linux/mount.h constants
// and layout. x/sys v0.50.0 exposes SYS_STATMOUNT but no wrapper or types.
const snapshotStatmountMask = uint64(0x01 | 0x02 | 0x20) // SB_BASIC, MNT_BASIC, FS_TYPE
const snapshotStatmountHeader = 512

// snapshotLinuxMountForFD requires the non-reused mount ID from this FD.
// statmount returns sb->s_type->name and sb->s_magic from the kernel, unlike
// fstatfs: 9P2000.L can return its server's type as an accepted local magic.
// No fallback to reused mount IDs, pathnames, proc files or magic alone.
// Primary contracts: Linux v6.12 fs/stat.c vfs_statx and fs/namespace.c
// statmount_fs_type/statmount_sb_basic/statmount_mnt_basic.
func snapshotLinuxMountForFD(fd int) (snapshotLinuxMount, error) {
	return snapshotLinuxMountForFDWith(fd, unix.Statx, snapshotLinuxStatmount)
}

func snapshotLinuxMountForFDWith(fd int,
	statx func(int, string, int, int, *unix.Statx_t) error,
	statmount func(uint64) ([]byte, error),
) (snapshotLinuxMount, error) {
	var sx unix.Statx_t
	if statx(fd, "", unix.AT_EMPTY_PATH|unix.AT_NO_AUTOMOUNT, unix.STATX_MNT_ID_UNIQUE, &sx) != nil ||
		sx.Mask&unix.STATX_MNT_ID_UNIQUE == 0 || sx.Mnt_id <= 1<<31 {
		return snapshotLinuxMount{}, errSnapshot
	}
	raw, err := statmount(sx.Mnt_id)
	if err != nil {
		return snapshotLinuxMount{}, errSnapshot
	}
	return snapshotLinuxMountResult(raw, sx.Mnt_id)
}

func snapshotLinuxStatmount(id uint64) ([]byte, error) {
	// mnt_id_req version 0 is 24 bytes and addresses our own mount namespace.
	req := struct {
		size  uint32
		spare uint32
		id    uint64
		mask  uint64
	}{size: 24, id: id, mask: snapshotStatmountMask}
	raw := make([]byte, 1024) // fixed header plus a bounded filesystem name
	_, _, errno := unix.Syscall6(unix.SYS_STATMOUNT, uintptr(unsafe.Pointer(&req)),
		uintptr(unsafe.Pointer(&raw[0])), uintptr(len(raw)), 0, 0, 0)
	if errno != 0 {
		return nil, errSnapshot
	}
	return raw, nil
}

func snapshotLinuxMountResult(raw []byte, id uint64) (snapshotLinuxMount, error) {
	if len(raw) < snapshotStatmountHeader {
		return snapshotLinuxMount{}, errSnapshot
	}
	order := binary.NativeEndian
	size := uint64(order.Uint32(raw[0:4]))
	mask := order.Uint64(raw[8:16])
	// A result lacking either identity or any requested fact cannot certify
	// this descriptor. IDs are checked before any filesystem classification.
	if size <= snapshotStatmountHeader || size > uint64(len(raw)) ||
		mask&snapshotStatmountMask != snapshotStatmountMask || order.Uint64(raw[40:48]) != id {
		return snapshotLinuxMount{}, errSnapshot
	}
	start := uint64(snapshotStatmountHeader) + uint64(order.Uint32(raw[36:40]))
	if start >= size {
		return snapshotLinuxMount{}, errSnapshot
	}
	name := raw[start:size]
	end := bytes.IndexByte(name, 0)
	if end <= 0 || end > 64 {
		return snapshotLinuxMount{}, errSnapshot
	}
	return snapshotLinuxMount{kind: string(name[:end]), magic: order.Uint64(raw[24:32])}, nil
}
