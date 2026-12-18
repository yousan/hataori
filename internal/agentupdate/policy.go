// Package agentupdate defines operator policy for managed agent installations.
// Release discovery and installation belong to adapters.
package agentupdate

import "time"

const (
	DefaultCheckInterval = 24 * time.Hour
	MinCheckInterval     = time.Hour
	MaxCheckInterval     = 7 * 24 * time.Hour
)

// Installation distinguishes operator installations from managed version slots.
type Installation string

const (
	External Installation = "external"
	Managed  Installation = "managed"
)

// Policy is read from operator configuration at daemon startup. Its zero value
// disables automatic work. Enabling it never opts an external installation in.
type Policy struct {
	Enabled       bool
	CheckInterval time.Duration
}

// AdapterPolicy keeps installation selection independent of automatic updates:
// disabling updates must not change the executable selected for new sessions.
type AdapterPolicy struct {
	Installation Installation
	AutoUpdate   bool
}

func DefaultPolicy() Policy {
	return Policy{Enabled: true, CheckInterval: DefaultCheckInterval}
}

func DefaultAdapterPolicy() AdapterPolicy {
	return AdapterPolicy{Installation: External, AutoUpdate: true}
}

// Automatic permits scheduled discovery, download, installation and promotion.
// A coordinator must recheck this policy when admitting work and before promotion;
// a previously permitted attempt is not authority after the policy is disabled.
// Invalid programmatic values fail closed, just like invalid configuration.
func (p Policy) Automatic(a AdapterPolicy) bool {
	return p.Enabled && a.Installation == Managed && a.AutoUpdate &&
		p.CheckInterval >= MinCheckInterval && p.CheckInterval <= MaxCheckInterval
}
