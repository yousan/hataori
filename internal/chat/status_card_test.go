package chat

import (
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface/fake"
)

func TestTurnStatusCardStartsBeforeQuietGap(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	f.showing(t)
	waitFor(t, "the turn status card at turn start", func() bool {
		for _, c := range f.driver.Calls(f.conv(id)) {
			if c.Op == fake.OpPost && strings.Contains(c.Message.Text, "Steps:") && len(c.Message.Choices) == 1 && c.Message.Choices[0].Label == "Stop" {
				if !c.Message.Quiet || len(c.Message.Notify) != 0 {
					t.Fatal("status card pinged")
				}
				return true
			}
		}
		return false
	})
}
