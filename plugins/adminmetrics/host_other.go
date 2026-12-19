//go:build !linux

package adminmetrics

// No core worker probe is reused. Each host metric is explicitly unsupported;
// the grant-based running-thread count remains independent of host support.
func PlatformHost(string) HostReader { return func() RawHost { return RawHost{Unsupported: true} } }
