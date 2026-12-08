//go:build linux && !android

package supervisor

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSnapshotLinuxAccessModel(t *testing.T) {
	for _, fs := range []snapshotLinuxMount{{"ext2", unix.EXT4_SUPER_MAGIC}, {"ext3", unix.EXT4_SUPER_MAGIC}, {"ext4", unix.EXT4_SUPER_MAGIC}, {"tmpfs", unix.TMPFS_MAGIC}} {
		if got := snapshotLinuxAccessModel(fs); got != snapshotPOSIXModeACL {
			t.Fatalf("reviewed local model %+v refused: %d", fs, got)
		}
	}
	// Kernel-normalized type is independent of a remote server's statfs magic.
	for _, kind := range []string{"9p", "nfs", "nfs4", "cifs", "smb3", "fuse", "overlay", "xfs", "btrfs", "", "unknown"} {
		for _, magic := range []uint64{unix.EXT4_SUPER_MAGIC, unix.TMPFS_MAGIC, unix.NFS_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC, unix.FUSE_SUPER_MAGIC, unix.V9FS_MAGIC, 0, 0x12345678} {
			if got := snapshotLinuxAccessModel(snapshotLinuxMount{kind, magic}); got != 0 {
				t.Fatalf("unverified model %q/%#x accepted: %d", kind, magic, got)
			}
		}
	}
	for _, fs := range []snapshotLinuxMount{{"ext4", unix.TMPFS_MAGIC}, {"tmpfs", unix.EXT4_SUPER_MAGIC}, {"ext4", 0}, {"tmpfs", 0}} {
		if snapshotLinuxAccessModel(fs) != 0 {
			t.Fatalf("mismatched kernel facts accepted: %+v", fs)
		}
	}
}

func TestSnapshotStateFilesystemProbe(t *testing.T) {
	f, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, tc := range []struct {
		name                  string
		mode                  uint32
		fs                    snapshotLinuxMount
		statError, mountError error
		wantAccept            bool
	}{
		{"ext", unix.S_IFDIR | 0o700, snapshotLinuxMount{"ext4", unix.EXT4_SUPER_MAGIC}, nil, nil, true},
		{"tmpfs", unix.S_IFDIR | 0o700, snapshotLinuxMount{"tmpfs", unix.TMPFS_MAGIC}, nil, nil, true},
		{"unknown", unix.S_IFDIR | 0o700, snapshotLinuxMount{}, nil, nil, false},
		{"9p-forged-magic", unix.S_IFDIR | 0o700, snapshotLinuxMount{"9p", unix.EXT4_SUPER_MAGIC}, nil, nil, false},
		{"file", unix.S_IFREG | 0o600, snapshotLinuxMount{"ext4", unix.EXT4_SUPER_MAGIC}, nil, nil, false},
		{"symlink", unix.S_IFLNK | 0o700, snapshotLinuxMount{"ext4", unix.EXT4_SUPER_MAGIC}, nil, nil, false},
		{"fifo", unix.S_IFIFO | 0o600, snapshotLinuxMount{"ext4", unix.EXT4_SUPER_MAGIC}, nil, nil, false},
		{"block", unix.S_IFBLK | 0o600, snapshotLinuxMount{"ext4", unix.EXT4_SUPER_MAGIC}, nil, nil, false},
		{"socket", unix.S_IFSOCK | 0o600, snapshotLinuxMount{"ext4", unix.EXT4_SUPER_MAGIC}, nil, nil, false},
		// Otherwise acceptable facts accompany each error, isolating the guard.
		{"stat-error", unix.S_IFDIR | 0o700, snapshotLinuxMount{"ext4", unix.EXT4_SUPER_MAGIC}, unix.EIO, nil, false},
		{"mount-error", unix.S_IFDIR | 0o700, snapshotLinuxMount{"ext4", unix.EXT4_SUPER_MAGIC}, nil, unix.EIO, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model, err := snapshotStateFilesystemProbe(f, func(fd int, st *unix.Stat_t) error { st.Mode = tc.mode; return tc.statError }, func(fd int) (snapshotLinuxMount, error) { return tc.fs, tc.mountError })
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
	model, err := snapshotStateFilesystemProbe(f, check, func(fd int) (snapshotLinuxMount, error) {
		var st unix.Stat_t
		if err := check(fd, &st); err != nil {
			return snapshotLinuxMount{}, err
		}
		// Normalize capability only; both inode observations above are real.
		return snapshotLinuxMount{"ext4", unix.EXT4_SUPER_MAGIC}, nil
	})
	if model != snapshotPOSIXModeACL || err != nil || seen != 2 {
		t.Fatalf("pinned observations: %d %v count=%d", model, err, seen)
	}
	// Exercise real kernel syscalls. An unavailable statmount/unique mount ID
	// is an explicit refusal, never a skip or a fallback to the host's magic.
	fs, mountErr := snapshotLinuxMountForFD(int(f.Fd()))
	t.Logf("kernel mount identity available=%v; reviewed access model=%v", mountErr == nil, snapshotLinuxAccessModel(fs) != 0)
	model, err = snapshotStateFilesystem(f)
	if mountErr != nil || snapshotLinuxAccessModel(fs) == 0 {
		if model != 0 || err != errSnapshot {
			t.Fatalf("unverified real descriptor accepted: %d %v", model, err)
		}
	} else if model != snapshotPOSIXModeACL || err != nil {
		t.Fatalf("supported real descriptor refused: %d %v", model, err)
	}
}

// This opt-in is a required landing proof, not an automatic feature detector.
// The runner declares the reviewed filesystem of its disposable test directory.
// An unavailable syscall, a decoder that always refuses, or a fabricated ext
// result must fail here. Ordinary tests still cover conservative refusal.
func TestSnapshotStateFilesystemRequiredKernel(t *testing.T) {
	kind := os.Getenv("HATAORI_TEST_SNAPSHOT_FILESYSTEM")
	if kind == "" {
		t.Skip("landing requires HATAORI_TEST_SNAPSHOT_FILESYSTEM=ext4 (or ext2/ext3/tmpfs) on a capable kernel")
	}
	var wantMagic uint64
	switch kind {
	case "ext2", "ext3", "ext4":
		wantMagic = unix.EXT4_SUPER_MAGIC
	case "tmpfs":
		wantMagic = unix.TMPFS_MAGIC
	default:
		t.Fatal("landing proof requires a reviewed local filesystem")
	}
	check := func(f *os.File, wantKind string, magic uint64) {
		t.Helper()
		// Independent OS reference and the runner's declared type are the
		// oracle. fstatfs is test-only and cannot certify remote FS identity.
		var fs unix.Statfs_t
		if err := unix.Fstatfs(int(f.Fd()), &fs); err != nil || uint64(fs.Type) != magic {
			t.Fatalf("independent filesystem reference disagrees with runner: %v", err)
		}
		var sx unix.Statx_t
		if err := unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID_UNIQUE, &sx); err != nil || sx.Mask&unix.STATX_MNT_ID_UNIQUE == 0 {
			t.Fatalf("unique descriptor mount identity required: %v", err)
		}
		got, err := snapshotLinuxMountForFD(int(f.Fd()))
		if err != nil || got != (snapshotLinuxMount{wantKind, magic}) {
			t.Fatalf("required real kernel observation: got=%+v err=%v", got, err)
		}
	}
	f, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	check(f, kind, wantMagic)
	if model, err := snapshotStateFilesystem(f); err != nil || model != snapshotPOSIXModeACL {
		t.Fatalf("required real accepted model: %d %v", model, err)
	}
	// A second, independently recognized unsupported filesystem catches a
	// backend that always fabricates the expected ext/tmpfs facts.
	proc, err := os.Open("/proc")
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()
	check(proc, "proc", unix.PROC_SUPER_MAGIC)
	if model, err := snapshotStateFilesystem(proc); model != 0 || err != errSnapshot {
		t.Fatalf("unsupported real filesystem accepted: %d %v", model, err)
	}
}
