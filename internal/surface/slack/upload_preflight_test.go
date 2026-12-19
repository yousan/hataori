package slack

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These are normalized policy inputs, not captured Slack payloads.
func TestUploadPreflight(t *testing.T) {
	for _, tt := range []struct {
		name  string
		sizes []int64
		count int
		bytes int64
		want  uploadRefusal
	}{
		{"empty zero limits", nil, 0, 0, 0},
		{"zero count refuses file", []int64{0}, 0, 0, uploadTooManyFiles},
		{"exact count and bytes", []int64{0, 4}, 2, 4, 0},
		{"count over", []int64{0, 0, 0}, 2, 4, uploadTooManyFiles},
		{"first bytes over", []int64{5, 0}, 2, 4, uploadFileTooLarge},
		{"later bytes over", []int64{0, 5}, 2, 4, uploadFileTooLarge},
		{"zero bytes unbounded", []int64{math.MaxInt64}, 1, 0, 0},
		{"max boundary", []int64{math.MaxInt64}, 1, math.MaxInt64, 0},
		{"no aggregate overflow", []int64{math.MaxInt64, math.MaxInt64}, 2, math.MaxInt64, 0},
		{"max minus one", []int64{math.MaxInt64}, 1, math.MaxInt64 - 1, uploadFileTooLarge},
		{"unknown size", []int64{-1}, 1, 4, uploadUnknownSize},
		{"unknown unbounded", []int64{-1}, 1, 0, uploadUnknownSize},
		{"minimum size", []int64{math.MinInt64}, 1, 0, uploadUnknownSize},
		{"later unknown", []int64{0, -2}, 2, 4, uploadUnknownSize},
		{"negative count empty", nil, -1, 0, uploadInvalidLimits},
		{"negative byte limit empty", nil, 0, -1, uploadInvalidLimits},
		{"minimum byte limit", []int64{0}, 1, math.MinInt64, uploadInvalidLimits},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := append([]int64(nil), tt.sizes...)
			err := preflightUpload(tt.sizes, surface.Limits{MaxFiles: tt.count, MaxFileBytes: tt.bytes})
			if !reflect.DeepEqual(before, tt.sizes) {
				t.Fatal("changed supplied sizes")
			}
			if tt.want == 0 {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var refusal *uploadLimitError
			if !errors.As(err, &refusal) || refusal.Condition != tt.want {
				t.Fatalf("got %v, want condition %v", err, tt.want)
			}
			for condition, text := range map[uploadRefusal]string{
				uploadInvalidLimits: "invalid upload limits", uploadTooManyFiles: "MaxFiles",
				uploadUnknownSize: "known nonnegative", uploadFileTooLarge: "MaxFileBytes",
			} {
				if tt.want == condition && !strings.Contains(err.Error(), text) {
					t.Fatalf("missing condition in %q", err)
				}
			}
		})
	}
}
