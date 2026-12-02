package discord

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

func TestButtonAcknowledgementFailureScrubsCredential(t *testing.T) {
	for _, failure := range []string{"connection refused", "service echoes route"} {
		t.Run(failure, func(t *testing.T) {
			in := payload(t, "person/gw-06-INTERACTION_CREATE.json")
			r := newFakeREST(t)
			d := testDriver(t, botID(t), r, nil)
			var logged bytes.Buffer
			d.log = slog.New(slog.NewTextHandler(&logged, nil))
			if failure == "connection refused" {
				r.Close()
			} else {
				// Deliberately echo the captured interaction's route in a
				// synthetic error, exercising an untrusted service message.
				r.serveJSON(t, ackKey(in), 400, map[string]any{"code": 40060, "message": ackKey(in)})
			}
			s := newSink()
			if err := d.dispatch(context.Background(), "INTERACTION_CREATE", bytes.NewReader(raw(t, in)), s); err != nil {
				t.Fatal(err)
			}
			got := logged.String()
			if strings.Contains(got, in["token"].(string)) || strings.Contains(got, "/interactions/") {
				t.Error("button acknowledgement failure logged an interaction credential or route")
			}
			if !strings.Contains(got, "level=WARN") || !strings.Contains(got, "a button press was not acknowledged in time") {
				t.Error("button acknowledgement failure was not logged as a warning")
			}
			if failure == "service echoes route" && !strings.Contains(got, "400 interaction request failed (code 40060)") {
				t.Error("service failure lost its status or code")
			}
			if len(s.choices) != 1 {
				t.Fatal("acknowledgement failure prevented delivery of the choice")
			}
		})
	}
}
