//go:build !linux

package core

import "time"

// subreap does nothing where there is no child subreaper: the monitor
// ends its server by its socket only.
func subreap() error { return nil }

// endChildren does nothing where the monitor adopts no orphans.
func endChildren(time.Duration) error { return nil }
