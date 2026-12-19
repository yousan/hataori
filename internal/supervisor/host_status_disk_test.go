//go:build linux || darwin

package supervisor

import (
	"math"
	"testing"
)

func TestHostStatusDiskAvailableBytes(t *testing.T) {
	for _, tc := range []struct {
		available uint64
		size      int64
		want      uint64
		fail      bool
	}{
		{3, 4096, 12288, false}, {0, 4096, 0, false},
		{1, 0, 0, true}, {1, -1, 0, true}, {math.MaxUint64, 4096, 0, true},
	} {
		got, err := hostDiskBytes(tc.available, tc.size)
		if (err != nil) != tc.fail || got != tc.want {
			t.Fatalf("%+v: %d %v", tc, got, err)
		}
	}
}
