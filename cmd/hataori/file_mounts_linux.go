package main

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
)

var errMountinfo = errors.New("a mountinfo line cannot be read")

// fileMounts lists this process's mounts from /proc/self/mountinfo.
func fileMounts() ([]fileMount, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseMountinfo(f)
}

// parseMountinfo reads mountinfo lines (proc(5)): the filesystem is its
// major:minor, and root is the directory of it shown at the mount point,
// so a bind mount of a directory names that directory. A filesystem that
// can show another one's directories (FUSE, network and VM shares) is not
// proved: its dev is "".
func parseMountinfo(r io.Reader) ([]fileMount, error) {
	var mounts []fileMount
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		sep := -1
		for i, f := range fields {
			if f == "-" {
				sep = i
				break
			}
		}
		if len(fields) < 5 || sep < 6 || sep+1 >= len(fields) {
			return nil, errMountinfo
		}
		m := fileMount{dev: fields[2], root: unescapeMount(fields[3]), point: unescapeMount(fields[4])}
		if proxyFS(fields[sep+1]) {
			m.dev = ""
		}
		mounts = append(mounts, m)
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	return mounts, nil
}

// proxyFS reports whether a filesystem of type t can show directories of
// another filesystem under its own device. An overlay shows its lower and
// upper directories, which could be private ones.
func proxyFS(t string) bool {
	if strings.HasPrefix(t, "fuse") || strings.HasPrefix(t, "nfs") {
		return true
	}
	switch t {
	case "cifs", "smb3", "smbfs", "9p", "virtiofs", "afs", "ceph", "glusterfs", "overlay", "aufs":
		return true
	}
	return false
}

// unescapeMount undoes mountinfo's octal escapes (\040 for a space).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
