package plugin

// TEMPORARY diagnostic for #1514; removed before the pull request is ready.

import (
	"fmt"
	"testing"

	"golang.org/x/sys/unix"
)

func TestDiagInspect(t *testing.T) {
	pids, err := ownProcesses()
	if err != nil {
		t.Fatal(err)
	}
	tally := map[string]int{}
	for _, pid := range pids {
		size, err := procInfo(procInfoCallPidinfo, pid, procPidListFDs, 0, nil)
		key := "listfds ok"
		if err != nil {
			key = fmt.Sprint("listfds size err ", err)
		} else if _, err := procInfo(procInfoCallPidinfo, pid, procPidListFDs, 0, make([]byte, size)); err != nil {
			key = fmt.Sprint("listfds err ", err)
		}
		env := "env shown"
		if args, err := unix.SysctlRaw("kern.procargs2", pid); err != nil {
			env = fmt.Sprint("procargs2 err ", err)
		} else if e, ok := environ(args); !ok || len(e) == 0 {
			env = "env empty"
		}
		tally[key+" / "+env]++
	}
	t.Logf("own processes %d: %v", len(pids), tally)
	t.Fail()
}
