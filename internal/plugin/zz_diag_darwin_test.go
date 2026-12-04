package plugin

// TEMPORARY diagnostic for #1514; removed before the pull request is ready.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestDiagHelper(t *testing.T) {
	if os.Getenv("DIAG_HELPER") == "" {
		t.Skip()
	}
	if p := os.Getenv("DIAG_PIDFILE"); p != "" {
		os.WriteFile(p+".tmp", []byte(strconv.Itoa(os.Getpid())), 0o600)
		os.Rename(p+".tmp", p)
	}
	time.Sleep(60 * time.Second)
}

func diagShow(t *testing.T, name string, pid int, marker string) {
	args, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		t.Logf("%-28s pid %d: procargs2 err %v", name, pid, err)
		return
	}
	env, ok := environ(args)
	q := strconv.Quote(string(args))
	if len(q) > 700 {
		q = q[:700] + "..."
	}
	argc := -1
	if len(args) >= 4 {
		argc = int(int32(binary.NativeEndian.Uint32(args)))
	}
	t.Logf("%-28s pid %d: len %d argc %d environ ok %v envlen %d marker %v raw-contains %v\n    %s",
		name, pid, len(args), argc, ok, len(env), hasEnv(env, marker), bytes.Contains(args, []byte(marker)), q)
	old, err := unix.SysctlRaw("kern.procargs", pid)
	t.Logf("    kern.procargs: len %d err %v contains %v", len(old), err, bytes.Contains(old, []byte(marker)))
	diagFDs(t, pid)
}

// proc_info(PROC_INFO_CALL_PIDINFO, pid, PROC_PIDLISTFDS)
func diagFDs(t *testing.T, pid int) {
	buf := make([]byte, 8*256)
	r1, _, e := unix.Syscall6(unix.SYS_PROC_INFO, 2, uintptr(pid), 1, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if e != 0 {
		t.Logf("    listfds: errno %v", e)
		return
	}
	n := int(r1) / 8
	var paths []string
	for i := 0; i < n; i++ {
		fd := int32(binary.NativeEndian.Uint32(buf[i*8:]))
		typ := binary.NativeEndian.Uint32(buf[i*8+4:])
		if typ != 1 {
			paths = append(paths, fmt.Sprintf("%d:type%d", fd, typ))
			continue
		}
		vb := make([]byte, 2048)
		r1, _, e := unix.Syscall6(unix.SYS_PROC_INFO, 3, uintptr(pid), 2, uintptr(fd), uintptr(unsafe.Pointer(&vb[0])), uintptr(len(vb)))
		if e != 0 {
			paths = append(paths, fmt.Sprintf("%d:err%v", fd, e))
			continue
		}
		p := vb[:r1]
		// path is the last MAXPATHLEN bytes of vnode_fdinfowithpath
		if len(p) >= 1024 {
			s := p[len(p)-1024:]
			if i := bytes.IndexByte(s, 0); i >= 0 {
				s = s[:i]
			}
			paths = append(paths, fmt.Sprintf("%d:%s(size %d)", fd, s, r1))
		}
	}
	t.Logf("    fds (%d): %s", n, strings.Join(paths, " "))
}

func diagWait(t *testing.T, path string) int {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		b, err := os.ReadFile(path)
		if err == nil {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
			if pid > 0 {
				return pid
			}
		}
	}
	t.Fatalf("no pid in %s", path)
	return 0
}

func TestDiagProcargs(t *testing.T) {
	out, _ := exec.Command("sw_vers").CombinedOutput()
	t.Logf("sw_vers: %s", out)
	marker := EnvRun + "=" + testRun(t)
	dir := t.TempDir()
	mark, _ := os.Create(filepath.Join(dir, "marker-file"))
	defer mark.Close()
	t.Setenv("DIAG_SELF", "yes")
	diagShow(t, "self", os.Getpid(), "DIAG_SELF=yes")

	start := func(name string, setsid bool, extra bool, argv ...string) int {
		pidfile := filepath.Join(dir, name+".pid")
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", marker, "DIAG_HELPER=1", "DIAG_PIDFILE=" + pidfile, "P=" + pidfile}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: !setsid, Setsid: setsid}
		if extra {
			cmd.ExtraFiles = []*os.File{mark}
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Process.Kill(); cmd.Wait() })
		if strings.HasSuffix(argv[0], "sleep") {
			return cmd.Process.Pid
		}
		return diagWait(t, pidfile)
	}
	sleep := start("sleep", false, true, "/bin/sleep", "60")
	time.Sleep(200 * time.Millisecond)
	diagShow(t, "child /bin/sleep", sleep, marker)
	helper := start("helper", false, true, os.Args[0], "-test.run=^TestDiagHelper$", "-test.count=1")
	diagShow(t, "child go helper", helper, marker)
	gc := start("grandchild", false, true, "/bin/sh", "-c", `sh -c 'echo $$ > "$P"; exec sleep 60' & wait`)
	diagShow(t, "grandchild sh->sleep", gc, marker)
	ss := start("setsid", true, true, os.Args[0], "-test.run=^TestDiagHelper$", "-test.count=1")
	diagShow(t, "setsid go helper", ss, marker)
	cp := filepath.Join(dir, "mysleep")
	b, _ := os.ReadFile("/bin/sleep")
	os.WriteFile(cp, b, 0o755)
	cps := start("copy", false, true, cp, "60")
	time.Sleep(200 * time.Millisecond)
	diagShow(t, "child copied sleep", cps, marker)

	// Orphan: a helper whose parent exits, so it is reparented to launchd.
	or := start("orphan", false, true, "/bin/sh", "-c", `"$0" -test.run='^TestDiagHelper$' -test.count=1 & sleep 0.1; exit 0`, os.Args[0])
	time.Sleep(300 * time.Millisecond)
	diagShow(t, "orphaned go helper", or, marker)
	if pp, err := unix.SysctlKinfoProc("kern.proc.pid", or); err == nil {
		t.Logf("    orphan ppid %d", pp.Eproc.Ppid)
	}
	psOut, err := exec.Command("ps", "-Eww", "-o", "pid=,command=", "-p", strconv.Itoa(helper)).CombinedOutput()
	t.Logf("ps -E of helper: err %v contains %v", err, bytes.Contains(psOut, []byte(marker)))
	id, _ := exec.Command("id").CombinedOutput()
	csr, _ := exec.Command("csrutil", "status").CombinedOutput()
	t.Logf("id: %s csrutil: %s", id, csr)
	t.Fail() // show the log
}
