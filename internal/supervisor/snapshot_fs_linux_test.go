package supervisor

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSnapshotLinuxAccessModel(t *testing.T) {
	for _, magic := range []int64{unix.EXT4_SUPER_MAGIC, unix.TMPFS_MAGIC} {
		if got := snapshotLinuxAccessModel(magic); got != snapshotPOSIXModeACL {
			t.Fatalf("reviewed local model %#x refused: %d", magic, got)
		}
	}
	// Normalized kernel facts, not captured service output or live mounts.
	for _, tc := range []struct {
		name  string
		magic int64
	}{
		{"nfs-v3-v4", unix.NFS_SUPER_MAGIC},
		{"smb-cifs", unix.CIFS_SUPER_MAGIC},
		{"smb2", 0xfe534d42},
		{"fuse", unix.FUSE_SUPER_MAGIC},
		{"9p", unix.V9FS_MAGIC},
		{"overlay", unix.OVERLAYFS_SUPER_MAGIC},
		{"unreviewed-xfs", unix.XFS_SUPER_MAGIC},
		{"unreviewed-btrfs", unix.BTRFS_SUPER_MAGIC},
		{"zero", 0}, {"negative", -1}, {"unknown", 0x12345678},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := snapshotLinuxAccessModel(tc.magic); got != 0 {
				t.Fatalf("unverified model %#x accepted: %d", tc.magic, got)
			}
		})
	}
}

func TestSnapshotStateFilesystemProbe(t *testing.T) {
	f, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, tc := range []struct {
		name       string
		mode       uint32
		magic      int64
		statError  error
		fsError    error
		wantAccept bool
	}{
		{"ext", unix.S_IFDIR | 0o700, unix.EXT4_SUPER_MAGIC, nil, nil, true},
		{"tmpfs", unix.S_IFDIR | 0o700, unix.TMPFS_MAGIC, nil, nil, true},
		{"unknown", unix.S_IFDIR | 0o700, 0, nil, nil, false},
		{"nfs", unix.S_IFDIR | 0o700, unix.NFS_SUPER_MAGIC, nil, nil, false},
		{"file", unix.S_IFREG | 0o600, unix.EXT4_SUPER_MAGIC, nil, nil, false},
		{"symlink", unix.S_IFLNK | 0o700, unix.EXT4_SUPER_MAGIC, nil, nil, false},
		{"fifo", unix.S_IFIFO | 0o600, unix.EXT4_SUPER_MAGIC, nil, nil, false},
		// Populate otherwise acceptable facts before returning the error, so
		// dropping an error check cannot pass because of a second refusal.
		{"stat-error", unix.S_IFDIR | 0o700, unix.EXT4_SUPER_MAGIC, unix.EIO, nil, false},
		{"statfs-error", unix.S_IFDIR | 0o700, unix.EXT4_SUPER_MAGIC, nil, unix.EIO, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model, err := snapshotStateFilesystemProbe(f,
				func(fd int, st *unix.Stat_t) error {
					st.Mode = tc.mode
					return tc.statError
				},
				func(fd int, fs *unix.Statfs_t) error {
					// All supported magic values fit every Linux Type width.
					fs.Type = 0
					if tc.magic == unix.EXT4_SUPER_MAGIC {
						fs.Type = unix.EXT4_SUPER_MAGIC
					} else if tc.magic == unix.TMPFS_MAGIC {
						fs.Type = unix.TMPFS_MAGIC
					} else if tc.magic == unix.NFS_SUPER_MAGIC {
						fs.Type = unix.NFS_SUPER_MAGIC
					}
					return tc.fsError
				})
			if tc.wantAccept {
				if model != snapshotPOSIXModeACL || err != nil {
					t.Fatalf("positive control refused: %d %v", model, err)
				}
			} else if model != 0 || err != errSnapshot {
				t.Fatalf("unverifiable descriptor accepted: %d %v", model, err)
			}
		})
	}
	f.Close()
	for _, f := range []*os.File{nil, f} {
		if model, err := snapshotStateFilesystem(f); model != 0 || err != errSnapshot {
			t.Fatalf("invalid descriptor accepted: %d %v", model, err)
		}
	}
}

func TestSnapshotStateFilesystemPinned(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var original unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &original); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, filepath.Join(root, "pinned")); err != nil {
		t.Fatal(err)
	}
	// A different type at the diagnostic path makes path re-resolution fail.
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	seen := 0
	check := func(fd int, st *unix.Stat_t) error {
		t.Helper()
		if err := unix.Fstat(fd, st); err != nil {
			t.Fatal(err)
		}
		if st.Dev != original.Dev || st.Ino != original.Ino {
			t.Fatal("observation followed a replacement pathname")
		}
		seen++
		return nil
	}
	model, err := snapshotStateFilesystemProbe(f, check,
		func(fd int, fs *unix.Statfs_t) error {
			var st unix.Stat_t
			if err := check(fd, &st); err != nil {
				return err
			}
			// Normalize only filesystem capability; inode binding is real.
			fs.Type = unix.EXT4_SUPER_MAGIC
			return nil
		})
	if model != snapshotPOSIXModeACL || err != nil || seen != 2 {
		t.Fatalf("pinned observations: model=%d err=%v count=%d", model, err, seen)
	}
	// Exercise the production syscalls without assuming the test host's FS.
	var fs unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &fs); err != nil {
		t.Fatal(err)
	}
	model, err = snapshotStateFilesystem(f)
	if fs.Type == unix.EXT4_SUPER_MAGIC || fs.Type == unix.TMPFS_MAGIC {
		if model != snapshotPOSIXModeACL || err != nil {
			t.Fatalf("supported real descriptor refused: %d %v", model, err)
		}
	} else if model != 0 || err != errSnapshot {
		t.Fatalf("unsupported real descriptor accepted: %d %v", model, err)
	}
}
