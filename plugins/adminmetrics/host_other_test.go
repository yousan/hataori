//go:build !linux

package adminmetrics

import "testing"

func TestPlatformHasExplicitUnsupportedHostMetrics(t *testing.T) {
	if !PlatformHost("unused synthetic path")().Unsupported {
		t.Fatal("unsupported platform returned numeric observations")
	}
}
