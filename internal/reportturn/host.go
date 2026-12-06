package reportturn

import (
	"time"

	"github.com/yousan/hataori/internal/host"
)

// RunHost is the internal report-summary-host command. Its deadline lives in
// the owned host, so losing the requester cannot leave an idle agent running.
// Ordinary session hosts are unchanged.
func RunHost(dir string) error { return runHost(dir, 2*time.Minute) }

func runHost(dir string, lifetime time.Duration) error {
	done := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		timer := time.NewTimer(lifetime)
		defer timer.Stop()
		select {
		case <-done:
			return
		case <-timer.C:
			// dir is this process's own host state, guarded by host.Run's
			// exclusive lock. A refused duplicate Run returns before expiry.
			host.Stop(dir, time.Second, 2*time.Second)
		}
	}()
	err := host.Run(dir)
	close(done)
	<-watchDone
	return err
}
