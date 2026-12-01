package host

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func processInfo(pid int) (identity string, ended bool, err error) {
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return "", true, nil
		}
		return "", false, err
	}
	// comm can contain spaces and parentheses. Fields after its final ')'
	// start with state (3); starttime (22) is a kernel boot-relative token.
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return "", false, errors.New("host: malformed process stat")
	}
	f := strings.Fields(string(stat[end+1:]))
	if len(f) < 20 {
		return "", false, errors.New("host: incomplete process stat")
	}
	if f[0] == "Z" || f[0] == "X" {
		return "", true, nil
	}
	ticks, err := strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return "", false, err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || len(bytes.TrimSpace(boot)) == 0 {
		return "", false, errors.New("host: boot identity unavailable")
	}
	return fmt.Sprintf("%s:%d:%d", bytes.TrimSpace(boot), pid, ticks), false, nil
}

func processArgs(pid int) ([]string, error) {
	f, err := os.Open(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, processArgsLimit))
	if err != nil || len(b) == processArgsLimit {
		return nil, errors.New("host: process arguments unavailable or too large")
	}
	return splitArgs(b, -1)
}
