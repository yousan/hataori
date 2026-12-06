package wire

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

func TestScopeFilesNeverSilentlyBecomeTextOnlyOnOldDaemon(t *testing.T) {
	for _, version := range []string{"4.0", "4.5", "4.6", "4.7", "4.8", "4.9"} {
		t.Run(version, func(t *testing.T) {
			var written bytes.Buffer
			c := &Client{daemon: version, peer: newPeer(&written, nil)}
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			in := control.Input{Text: "use the files", ScopeFiles: []string{"notes/brief.md"}}
			_, err := c.Start(ctx, control.StartRequest{Machine: "local", Research: true, Input: in})
			if err == nil || !strings.Contains(err.Error(), "4.10") || written.Len() != 0 {
				t.Fatalf("file start reached old daemon: %v bytes=%d", err, written.Len())
			}
			if err := c.Send(ctx, 7, "key", in, control.Refuse); err == nil || !strings.Contains(err.Error(), "4.10") || written.Len() != 0 {
				t.Fatalf("file send reached old daemon: %v bytes=%d", err, written.Len())
			}
		})
	}
}
