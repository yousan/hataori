package instance

import (
	"strings"
	"testing"
)

func TestScopeWorkerCallConfig(t *testing.T) {
	for _, fields := range []string{`"repo":"https://example.com/r.git"`, `"calls":"worker","repo":"https://example.com/r.git"`, `"calls":"conversation"`} {
		t.Run(fields, func(t *testing.T) {
			config := strings.Replace(validConfig, `"key": "c1"`, `"key": "c1",`+fields, 1)
			if _, err := ParseConfig([]byte(config)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
