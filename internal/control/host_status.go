package control

import "time"

// HostStatus is one observation of the daemon's local host. Missing values
// are unknown, never zero substitutes; measured zero remains a valid value.
// Loads are absolute runnable/uninterruptible task counts, not per-CPU ratios.
type HostStatus struct {
	ObservedAt           time.Time `json:"observed_at"`
	Load1                *float64  `json:"load_1m,omitempty"`
	Load5                *float64  `json:"load_5m,omitempty"`
	Load15               *float64  `json:"load_15m,omitempty"`
	CPUs                 *int      `json:"cpus,omitempty"`
	MemoryAvailableBytes *uint64   `json:"memory_available_bytes,omitempty"`
	MemoryTotalBytes     *uint64   `json:"memory_total_bytes,omitempty"`
	DiskAvailableBytes   *uint64   `json:"disk_available_bytes,omitempty"`
}
