//go:build darwin && cgo

package supervisor

import (
	"os"
	"os/exec"
	"path/filepath"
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
    if (strcmp(argv[1], "empty") != 0) {
        uuid_t uuid;
        acl_entry_t entry;
        acl_permset_t perms;
        if (mbr_uid_to_uuid(getuid(), uuid) != 0 ||
            acl_create_entry(&acl, &entry) != 0 ||
            acl_set_tag_type(entry, strcmp(argv[1], "deny") == 0 ?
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
	if out, err := exec.Command("cc", "-Wall", "-Werror", source, "-o", tool).CombinedOutput(); err != nil {
		t.Fatalf("compile OS ACL fixture: %v: %s", err, out)
	}
	return tool
}

func snapshotDarwinSetFixture(t *testing.T, tool string, f *os.File, acl string) {
	t.Helper()
	cmd := exec.Command(tool, acl)
	cmd.ExtraFiles = []*os.File{f}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("set OS ACL fixture: %v: %s", err, out)
	}
}

func snapshotDarwinObject(t *testing.T, directory bool) *os.File {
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
	t.Cleanup(func() { f.Close() })
	return f
}

func TestSnapshotDarwinPrivateACL(t *testing.T) {
	tool := snapshotDarwinFixtureTool(t)
	for _, directory := range []bool{false, true} {
		name := "file"
		if directory {
			name = "directory"
		}
		t.Run(name, func(t *testing.T) {
			for _, acl := range []string{"absent", "empty", "deny", "allow", "inherit"} {
				if acl == "inherit" && !directory {
					continue
				}
				t.Run(acl, func(t *testing.T) {
					f := snapshotDarwinObject(t, directory)
					if acl != "absent" {
						snapshotDarwinSetFixture(t, tool, f, acl)
					}
					err := snapshotDarwinPrivate(f, directory)
					refuse := acl == "allow" || acl == "inherit"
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
				snapshotDarwinSetFixture(t, tool, f, "allow")
			}
			if err := os.Rename(f.Name(), f.Name()+"-pinned"); err != nil {
				t.Fatal(err)
			}
			replacement, err := os.OpenFile(f.Name(), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			defer replacement.Close()
			if !originalAllows {
				snapshotDarwinSetFixture(t, tool, replacement, "allow")
			}
			if err := snapshotDarwinPrivate(f, false); (err != nil) != originalAllows {
				t.Fatalf("pinned check followed replacement: %v", err)
			}
			if err := snapshotDarwinPrivate(replacement, false); (err == nil) != originalAllows {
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
		if err := f.Chmod(0o644); err != nil {
			t.Fatal(err)
		}
		if snapshotDarwinPrivate(f, directory) != errSnapshot {
			t.Fatal("public mode accepted")
		}
		f.Close()
		if snapshotDarwinPrivate(f, directory) != errSnapshot {
			t.Fatal("unverifiable closed descriptor accepted")
		}
	}
	if snapshotDarwinPrivate(nil, false) != errSnapshot {
		t.Fatal("nil descriptor accepted")
	}
	f, err := os.Open("/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if snapshotDarwinPrivate(f, false) != errSnapshot {
		t.Fatal("device accepted")
	}
}

func TestSnapshotDarwinPrivateKernelFacts(t *testing.T) {
	f := snapshotDarwinObject(t, true)
	var st unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(int(f.Fd()), &st) != nil || unix.Fstatfs(int(f.Fd()), &fs) != nil {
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
}
