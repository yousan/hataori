//go:build linux && !android

package supervisor

import (
	"encoding/binary"
	"testing"

	"golang.org/x/sys/unix"
)

const snapshotTestMountID = uint64(1<<31 + 19)

// Normalized UAPI facts, not service output. Offsets follow mount.h v6.12.
func snapshotMountResultFixture() []byte {
	raw := make([]byte, 512+5)
	binary.NativeEndian.PutUint32(raw[0:4], uint32(len(raw)))
	binary.NativeEndian.PutUint64(raw[8:16], 0x23)
	binary.NativeEndian.PutUint64(raw[24:32], unix.EXT4_SUPER_MAGIC)
	binary.NativeEndian.PutUint64(raw[40:48], snapshotTestMountID)
	copy(raw[512:], "ext4\x00")
	return raw
}

func TestSnapshotLinuxMountResult(t *testing.T) {
	raw := snapshotMountResultFixture()
	if got, err := snapshotLinuxMountResult(raw, snapshotTestMountID); err != nil || got != (snapshotLinuxMount{"ext4", unix.EXT4_SUPER_MAGIC}) {
		t.Fatalf("positive kernel facts refused: %+v %v", got, err)
	}
	for _, tc := range []struct {
		name string
		edit func([]byte) []byte
	}{
		{"short-header", func(b []byte) []byte { return b[:47] }},
		{"short-size", func(b []byte) []byte { binary.NativeEndian.PutUint32(b[:4], 512); return b }},
		{"oversize", func(b []byte) []byte { binary.NativeEndian.PutUint32(b[:4], 9999); return b }},
		{"missing-sb", func(b []byte) []byte { binary.NativeEndian.PutUint64(b[8:16], snapshotStatmountMask&^1); return b }},
		{"missing-mount", func(b []byte) []byte { binary.NativeEndian.PutUint64(b[8:16], snapshotStatmountMask&^2); return b }},
		{"missing-type", func(b []byte) []byte { binary.NativeEndian.PutUint64(b[8:16], snapshotStatmountMask&^0x20); return b }},
		{"wrong-id", func(b []byte) []byte { binary.NativeEndian.PutUint64(b[40:48], snapshotTestMountID+1); return b }},
		{"type-offset", func(b []byte) []byte { binary.NativeEndian.PutUint32(b[36:40], ^uint32(0)); return b }},
		{"no-terminator", func(b []byte) []byte { b[len(b)-1] = 'x'; return b }},
		{"empty-type", func(b []byte) []byte { b[512] = 0; return b }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := tc.edit(snapshotMountResultFixture())
			if got, err := snapshotLinuxMountResult(b, snapshotTestMountID); got != (snapshotLinuxMount{}) || err != errSnapshot {
				t.Fatalf("unverifiable mount accepted: %+v %v", got, err)
			}
		})
	}
}

func TestSnapshotLinuxMountForFD(t *testing.T) {
	for _, name := range []string{"ok", "statx-error", "old-id-mask", "zero-id", "reused-id", "mount-error"} {
		t.Run(name, func(t *testing.T) {
			mountCalled := false
			got, err := snapshotLinuxMountForFDWith(123,
				func(fd int, path string, flags, mask int, sx *unix.Statx_t) error {
					if fd != 123 || path != "" || flags != unix.AT_EMPTY_PATH|unix.AT_NO_AUTOMOUNT || mask != unix.STATX_MNT_ID_UNIQUE {
						t.Fatal("statx observation escaped the supplied descriptor")
					}
					sx.Mask = unix.STATX_MNT_ID_UNIQUE
					sx.Mnt_id = snapshotTestMountID
					switch name {
					case "statx-error":
						return unix.ENOSYS
					case "old-id-mask":
						sx.Mask = unix.STATX_MNT_ID
					case "zero-id":
						sx.Mnt_id = 0
					case "reused-id":
						sx.Mnt_id = 123
					}
					return nil
				},
				func(id uint64) ([]byte, error) {
					mountCalled = true
					if id != snapshotTestMountID {
						t.Fatal("statmount not bound to unique descriptor mount ID")
					}
					if name == "mount-error" {
						return snapshotMountResultFixture(), unix.EPERM
					}
					return snapshotMountResultFixture(), nil
				})
			if name == "ok" {
				if err != nil || got != (snapshotLinuxMount{"ext4", unix.EXT4_SUPER_MAGIC}) || !mountCalled {
					t.Fatalf("positive observation refused: %+v %v", got, err)
				}
			} else if err != errSnapshot || got != (snapshotLinuxMount{}) {
				t.Fatalf("unverifiable observation accepted: %+v %v", got, err)
			}
		})
	}
}
