//go:build darwin && cgo

package supervisor

import (
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// Go does not support import C in test files. Compile this small fixture
// program on the hosted Mac and pass it only a disposable object's descriptor.
// It creates actual ACLs through libc, never parses chmod/ls output.
const snapshotDarwinACLFixture = `
#include <sys/types.h>
#include <sys/acl.h>
#include <membership.h>
#include <unistd.h>
#include <string.h>
int main(int argc, char **argv) {
    if (argc != 2) return 1;
    acl_t acl = acl_init(1);
    if (acl == NULL) return 2;
    int entries = strcmp(argv[1], "empty") == 0 ? 0 :
        (strcmp(argv[1], "deny-allow") == 0 ? 2 : 1);
    for (int i = 0; i < entries; i++) {
        uuid_t uuid;
        acl_entry_t entry;
        acl_permset_t perms;
        if (mbr_uid_to_uuid(getuid(), uuid) != 0 ||
            acl_create_entry(&acl, &entry) != 0 ||
            acl_set_tag_type(entry, strcmp(argv[1], "deny") == 0 ||
                (strcmp(argv[1], "deny-allow") == 0 && i == 0) ?
                ACL_EXTENDED_DENY : ACL_EXTENDED_ALLOW) != 0 ||
            acl_set_qualifier(entry, uuid) != 0 ||
            acl_get_permset(entry, &perms) != 0 ||
            acl_add_perm(perms, ACL_READ_DATA) != 0) return 3;
        if (strcmp(argv[1], "inherit") == 0) {
            acl_flagset_t flags;
            if (acl_get_flagset_np(entry, &flags) != 0 ||
                acl_add_flag_np(flags, ACL_ENTRY_DIRECTORY_INHERIT) != 0 ||
                acl_add_flag_np(flags, ACL_ENTRY_ONLY_INHERIT) != 0) return 4;
        }
    }
    int result = acl_set_fd(3, acl);
    acl_free(acl);
    return result == 0 ? 0 : 5;
}
`

func snapshotDarwinFixtureTool(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "fixture.c")
	if err := os.WriteFile(source, []byte(snapshotDarwinACLFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(dir, "fixture")
	if out, err := osexec.Command("cc", "-Wall", "-Werror", source, "-o", tool).CombinedOutput(); err != nil {
		t.Fatalf("compile OS ACL fixture: %v: %s", err, out)
	}
	return tool
}

func snapshotDarwinSetFixture(t *testing.T, tool string, f *os.File, acl string) {
	t.Helper()
	cmd := osexec.Command(tool, acl)
	cmd.ExtraFiles = []*os.File{f}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("set OS ACL fixture: %v: %s", err, out)
	}
}

func snapshotDarwinObject(t *testing.T, directory bool) *snapshotDarwinFile {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private")
	var f *os.File
	var err error
	if directory {
		if err = os.Mkdir(path, 0o700); err == nil {
			f, err = os.Open(path)
		}
	} else {
		f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	parent, err := os.Open(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	opened, err := snapshotDarwinOpen(parent, filepath.Base(path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { opened.file.Close() })
	return opened
}

func TestSnapshotDarwinPrivateACL(t *testing.T) {
	tool := snapshotDarwinFixtureTool(t)
	for _, directory := range []bool{false, true} {
		name := "file"
		if directory {
			name = "directory"
		}
		t.Run(name, func(t *testing.T) {
			for _, acl := range []string{"absent", "empty", "deny", "allow", "inherit", "deny-allow"} {
				if acl == "inherit" && !directory {
					continue
				}
				t.Run(acl, func(t *testing.T) {
					f := snapshotDarwinObject(t, directory)
					if acl != "absent" {
						snapshotDarwinSetFixture(t, tool, f.file, acl)
					}
					err := snapshotDarwinPrivate(f, directory)
					refuse := acl == "allow" || acl == "inherit" || acl == "deny-allow"
					if refuse && err != errSnapshot || !refuse && err != nil {
						t.Fatalf("ACL %s: %v (refuse=%v)", acl, err, refuse)
					}
				})
			}
		})
	}
}

func TestSnapshotDarwinPrivateDescriptor(t *testing.T) {
	tool := snapshotDarwinFixtureTool(t)
	for _, originalAllows := range []bool{false, true} {
		t.Run(map[bool]string{false: "private-original", true: "allow-original"}[originalAllows], func(t *testing.T) {
			f := snapshotDarwinObject(t, false)
			if originalAllows {
				snapshotDarwinSetFixture(t, tool, f.file, "allow")
			}
			if err := os.Rename(f.file.Name(), f.file.Name()+"-pinned"); err != nil {
				t.Fatal(err)
			}
			replacement, err := os.OpenFile(f.file.Name(), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			defer replacement.Close()
			parent, err := os.Open(filepath.Dir(f.file.Name()))
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			openedReplacement, err := snapshotDarwinOpen(parent, filepath.Base(f.file.Name()))
			if err != nil {
				t.Fatal(err)
			}
			defer openedReplacement.file.Close()
			if !originalAllows {
				snapshotDarwinSetFixture(t, tool, replacement, "allow")
			}
			if err := snapshotDarwinPrivate(f, false); (err != nil) != originalAllows {
				t.Fatalf("pinned check followed replacement: %v", err)
			}
			if err := snapshotDarwinPrivate(openedReplacement, false); (err == nil) != originalAllows {
				t.Fatalf("replacement did not differ: %v", err)
			}
		})
	}
}

func TestSnapshotDarwinPrivateRefusals(t *testing.T) {
	for _, directory := range []bool{false, true} {
		f := snapshotDarwinObject(t, directory)
		if snapshotDarwinPrivate(f, !directory) != errSnapshot {
			t.Fatal("wrong object type accepted")
		}
		if err := f.file.Chmod(0o644); err != nil {
			t.Fatal(err)
		}
		if snapshotDarwinPrivate(f, directory) != errSnapshot {
			t.Fatal("public mode accepted")
		}
		if err := f.file.Chmod(0o600); err != nil {
			t.Fatal(err)
		}
		f.file.Close()
		if snapshotDarwinPrivate(f, directory) != errSnapshot {
			t.Fatal("unverifiable closed descriptor accepted")
		}
	}
	if snapshotDarwinPrivate(nil, false) != errSnapshot {
		t.Fatal("nil descriptor accepted")
	}
	dev, err := os.Open("/dev")
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	f, err := snapshotDarwinOpen(dev, "null")
	if err != nil {
		t.Fatal(err)
	}
	defer f.file.Close()
	if snapshotDarwinPrivate(f, false) != errSnapshot {
		t.Fatal("device accepted")
	}
}

func TestSnapshotDarwinPrivateKernelFacts(t *testing.T) {
	f := snapshotDarwinObject(t, true)
	var st unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(int(f.file.Fd()), &st) != nil || unix.Fstatfs(int(f.file.Fd()), &fs) != nil {
		t.Fatal("cannot inspect disposable directory")
	}
	uid := uint32(os.Geteuid())
	if !snapshotDarwinPrivateFacts(st, fs, true, uid) {
		t.Fatal("positive control refused")
	}
	// Normalized kernel facts test guards without changing mount ownership or
	// requiring root to change a fixture's owner. These are not OS ACL evidence.
	wrongOwner := st
	wrongOwner.Uid = uid + 1
	if snapshotDarwinPrivateFacts(wrongOwner, fs, true, uid) {
		t.Fatal("wrong owner accepted")
	}
	ignored := fs
	ignored.Flags |= unix.MNT_IGNORE_OWNERSHIP
	if snapshotDarwinPrivateFacts(st, ignored, true, uid) {
		t.Fatal("ignored ownership accepted")
	}
	nonlocal := fs
	nonlocal.Flags &^= unix.MNT_LOCAL
	if snapshotDarwinPrivateFacts(st, nonlocal, true, uid) {
		t.Fatal("nonlocal filesystem accepted")
	}
	for _, name := range []string{"nfs", "smbfs", "fusefs", "unknown", ""} {
		unknown := fs
		clear(unknown.Fstypename[:])
		copy(unknown.Fstypename[:], name)
		if snapshotDarwinPrivateFacts(st, unknown, true, uid) {
			t.Fatalf("unverified access model %q accepted", name)
		}
	}
}

func TestSnapshotDarwinACLAccessModel(t *testing.T) {
	for _, extended := range []int64{-1, 0, 1, 2} {
		for _, opaque := range []int64{-1, 0, 1, 2} {
			want := extended == 1 && opaque == 0
			if snapshotDarwinACLAccessModel(extended, opaque) != want {
				t.Fatalf("extended=%d opaque=%d: want supported=%v", extended, opaque, want)
			}
		}
	}
}

func TestSnapshotDarwinACLUnverifiable(t *testing.T) {
	// Compile the production C checker itself with an injected statx callback.
	// This tests libc failure and incomplete output on a valid private FD,
	// without shipping fixture callbacks in the daemon or inventing OS output.
	raw, err := os.ReadFile("snapshot_acl_darwin.go")
	if err != nil {
		t.Fatal(err)
	}
	_, preamble, ok := strings.Cut(string(raw), "/*")
	if !ok {
		t.Fatal("C preamble missing")
	}
	preamble, _, ok = strings.Cut(preamble, "*/")
	if !ok {
		t.Fatal("C preamble incomplete")
	}
	fixture := preamble + `
#include <string.h>
static const char *fixture_mode;
static int fixture_statx(int fd, struct stat *info, filesec_t security) {
    if (strcmp(fixture_mode, "incomplete") == 0) return 0;
    if (fstat(fd, info) != 0) return -1;
    if (strcmp(fixture_mode, "public") == 0) info->st_mode |= 044;
    if (strcmp(fixture_mode, "wrong-owner") == 0) info->st_uid++;
    if (strcmp(fixture_mode, "wrong-type") == 0) info->st_mode = S_IFDIR | 0700;
    if (filesec_set_property(security, FILESEC_OWNER, &info->st_uid) != 0 ||
        filesec_set_property(security, FILESEC_MODE, &info->st_mode) != 0) return -1;
    if (strcmp(fixture_mode, "failed") == 0) { errno = EIO; return -1; }
    return 0;
}

int main(int argc, char **argv) {
    if (argc != 2) return 1;
    fixture_mode = argv[1];
    int result = snapshot_acl_check_with(3, geteuid(), S_IFREG, fixture_statx);
    return ((result == 0) == (strcmp(fixture_mode, "populated") == 0)) ? 0 : 2;
}
`
	dir := t.TempDir()
	source := filepath.Join(dir, "unverifiable.c")
	if err := os.WriteFile(source, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(dir, "unverifiable")
	if out, err := osexec.Command("cc", "-Wall", "-Werror", "-Wno-unused-function", source, "-o", tool).CombinedOutput(); err != nil {
		t.Fatalf("compile production C checker: %v: %s", err, out)
	}
	f := snapshotDarwinObject(t, false)
	if err := snapshotDarwinPrivate(f, false); err != nil {
		t.Fatalf("private FD positive control: %v", err)
	}
	for _, mode := range []string{"populated", "failed", "incomplete", "public", "wrong-owner", "wrong-type"} {
		snapshotDarwinSetFixture(t, tool, f.file, mode)
	}
}

func TestSnapshotDarwinPrivateResourceFork(t *testing.T) {
	f := snapshotDarwinObject(t, false)
	if snapshotDarwinPrivate(f, false) != nil {
		t.Fatal("data fork positive control refused")
	}
	fork, err := os.OpenFile(f.file.Name()+"/..namedfork/rsrc", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer fork.Close()
	if snapshotDarwinPrivate(&snapshotDarwinFile{file: fork}, false) != errSnapshot {
		t.Fatal("resource fork without its own security observation accepted")
	}
	parent, err := os.Open(filepath.Dir(f.file.Name()))
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	for _, name := range []string{"private/..namedfork/rsrc", "", ".", "..", "a\x00b"} {
		if opened, err := snapshotDarwinOpen(parent, name); err != errSnapshot || opened != nil {
			t.Fatalf("invalid data-fork provenance accepted: %q", name)
		}
	}
	if opened, err := snapshotDarwinOpen(f.file, "rsrc"); err != errSnapshot || opened != nil {
		t.Fatal("non-directory parent accepted")
	}
}

func TestSnapshotDarwinOpenPinned(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "parent")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "private"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("private", filepath.Join(path, "link")); err != nil {
		t.Fatal(err)
	}
	parent, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	if opened, err := snapshotDarwinOpen(parent, "link"); err != errSnapshot || opened != nil {
		t.Fatal("symlink accepted as data-fork provenance")
	}
	if err := os.Rename(path, filepath.Join(root, "pinned")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "private"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(path, "private"), 0o644); err != nil {
		t.Fatal(err)
	}
	replacementParent, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer replacementParent.Close()
	replacement, err := snapshotDarwinOpen(replacementParent, "private")
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.file.Close()
	if snapshotDarwinPrivate(replacement, false) != errSnapshot {
		t.Fatal("replacement positive control did not refuse")
	}
	opened, err := snapshotDarwinOpen(parent, "private")
	if err != nil {
		t.Fatal(err)
	}
	defer opened.file.Close()
	if snapshotDarwinPrivate(opened, false) != nil {
		t.Fatal("open followed the replacement parent path")
	}
}
