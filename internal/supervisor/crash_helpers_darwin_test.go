package supervisor

import (
	"time"

	"github.com/yousan/hataori/internal/proctest"
)

func crashProcessStart(pid int) (string, bool) {
	start, ok := proctest.Start(pid)
	return start.Format(time.RFC3339Nano), ok
}
