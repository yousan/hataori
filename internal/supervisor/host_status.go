package supervisor

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// hostStatusSource is injected at OS boundaries. Neither the root nor any
// source path is supplied by a tool call or a control request.
type hostStatusSource struct {
	readFile func(string) ([]byte, error)
	disk     func(string) (uint64, error)
	cpus     func() int
}

type hostStatusAPI struct {
	control.API
	scope  string
	thread control.ThreadID
	root   string
	source *hostStatusSource
	store  *store.Store
}

func (a *hostStatusAPI) HostStatus(ctx context.Context) (control.HostStatus, error) {
	// Scopes checks read permission without querying a session's terminal:
	// Threads would call the runner, which can execute a terminal command.
	scopes, err := a.API.Scopes(ctx)
	if err != nil {
		return control.HostStatus{}, err
	}
	if !slices.ContainsFunc(scopes, func(s control.ScopeInfo) bool { return s.Key == a.scope }) {
		return control.HostStatus{}, control.ErrForbidden
	}
	var kind control.ThreadKind
	var state control.State
	err = a.store.DB.QueryRowContext(ctx, `SELECT kind, state FROM threads WHERE id = ? AND scope = ?`, a.thread, a.scope).Scan(&kind, &state)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return control.HostStatus{}, err
	}
	if err != nil || !kind.Confined() || state == control.Closed || state == control.Removed {
		return control.HostStatus{}, control.ErrForbidden
	}
	source := platformHostStatus()
	if a.source != nil {
		source = *a.source
	}
	return collectHostStatus(a.root, time.Now(), source), nil
}

func collectHostStatus(root string, now time.Time, source hostStatusSource) control.HostStatus {
	r := control.HostStatus{ObservedAt: now.UTC()}
	if n := source.cpus(); n > 0 {
		r.CPUs = &n
	}
	if b, err := source.readFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(b))
		for i, dst := range []**float64{&r.Load1, &r.Load5, &r.Load15} {
			if i < len(fields) {
				v, err := strconv.ParseFloat(fields[i], 64)
				if err == nil && v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) {
					*dst = &v
				}
			}
		}
	}
	if b, err := source.readFile("/proc/meminfo"); err == nil {
		r.MemoryAvailableBytes = meminfoBytes(string(b), "MemAvailable:")
		r.MemoryTotalBytes = meminfoBytes(string(b), "MemTotal:")
	}
	if root != "" {
		if n, err := source.disk(root); err == nil {
			r.DiskAvailableBytes = &n
		}
	}
	return r
}

func meminfoBytes(text, key string) *uint64 {
	var result *uint64
	seen := false
	for line := range strings.SplitSeq(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != key {
			continue
		}
		if seen || len(fields) != 3 || fields[2] != "kB" {
			return nil
		}
		seen = true
		n, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil || n > math.MaxUint64/1024 {
			return nil
		}
		n *= 1024
		result = &n
	}
	return result
}

func hostStatusText(r control.HostStatus) string {
	return fmt.Sprintf("Local host (daemon); observation started at %s (UTC, RFC3339).\n"+
		"Load average (absolute tasks): 1 minute %s; 5 minutes %s; 15 minutes %s.\n"+
		"CPUs available to the daemon at startup: %s CPUs.\nMemory available: %s bytes; total: %s bytes.\n"+
		"Disk available at the configured hataori root: %s bytes.\n",
		r.ObservedAt.UTC().Format(time.RFC3339Nano), hostValue(r.Load1), hostValue(r.Load5), hostValue(r.Load15),
		hostValue(r.CPUs), hostValue(r.MemoryAvailableBytes), hostValue(r.MemoryTotalBytes), hostValue(r.DiskAvailableBytes))
}

func hostValue[T int | uint64 | float64](p *T) string {
	if p == nil {
		return "unknown"
	}
	return fmt.Sprint(*p)
}
