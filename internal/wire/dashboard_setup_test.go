package wire

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

func TestDashboardSetupNeverSendsToAnOlderDaemon(t *testing.T) {
	// A memory peer already connected to 4.1: no socket or service is used.
	var written bytes.Buffer
	c := &Client{daemon: "4.1", peer: newPeer(&written, nil)}
	for _, action := range []string{"help", "plan", "apply", "status", "resume", "cancel"} {
		_, err := c.DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action, Key: "request-fixture", Reference: "intent-fixture", Version: "version-fixture"})
		if err == nil || !strings.Contains(err.Error(), "4.2") || written.Len() != 0 {
			t.Fatalf("%s sent to an older daemon or hid the version requirement", action)
		}
	}
}

func TestDashboardMemberRequestNeverSendsTo42(t *testing.T) {
	var written bytes.Buffer
	c := &Client{daemon: "4.2", peer: newPeer(&written, nil)}
	for _, action := range []string{"request", "request-status", "request-resume"} {
		if _, e := c.DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action}); e == nil || !strings.Contains(e.Error(), "4.3") || written.Len() != 0 {
			t.Fatal("member request reached an older owner-only daemon")
		}
	}
}

func TestDashboardDecisionsNeverSendTo43(t *testing.T) {
	var written bytes.Buffer
	c := &Client{daemon: "4.3", peer: newPeer(&written, nil)}
	for _, action := range []string{"request-review", "approve", "deny", "revoke"} {
		if _, e := c.DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: action}); e == nil || !strings.Contains(e.Error(), "4.4") || written.Len() != 0 {
			t.Fatal("decision sent to a notification-only daemon")
		}
	}
}
