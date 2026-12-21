package slack

import (
	"context"
	"errors"
	"testing"
)

// pressReplay feeds recorded frames through one ledger, as one driver would
// across connections, and records the ACK frames sent and the sink calls.
type pressReplay struct {
	ledger pressReceiptLedger
	acks   [][]byte
	sinks  int
}

func (r *pressReplay) receive(t *testing.T, workspace string, env socketEnvelope, ackErr error) (pressOutcome, error) {
	t.Helper()
	return receiveInteractivePress(context.Background(), &r.ledger, workspace, env,
		func(_ context.Context, frame []byte) error {
			r.acks = append(r.acks, frame)
			return ackErr
		},
		func() { r.sinks++ })
}

// pressCaptureWorkspace is the workspace the person run was recorded in,
// checked through the interactive workspace decoder rather than assumed.
func pressCaptureWorkspace(t *testing.T, name string) (string, socketEnvelope) {
	t.Helper()
	facts, err := decodeInteractiveWorkspaceWire("T0000000022", interactiveWorkspaceCapture(t, name))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return facts.TeamID, decodeSocketCapture(t, "person-2026-11-28/"+name+"-envelope.json")
}

func TestPressReceiptsCapturedReplays(t *testing.T) {
	for _, c := range []struct {
		name  string
		pairs []socketAckPair
		want  []pressOutcome
	}{
		// 00051 repeats 00037's envelope about three seconds later.
		{"redelivered press", []socketAckPair{{"00037", "00052-ack.json"}, {"00051", "00053-ack.json"}},
			[]pressOutcome{pressDelivered, pressDropped}},
		{"two distinct presses", []socketAckPair{{"00031", "00032-ack.json"}, {"00034", "00035-ack.json"}},
			[]pressOutcome{pressDelivered, pressDelivered}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var r pressReplay
			for i, pair := range c.pairs {
				workspace, env := pressCaptureWorkspace(t, pair.frame)
				got, err := r.receive(t, workspace, env, nil)
				if err != nil || got != c.want[i] {
					t.Fatalf("%s: outcome %v, %v; want %v", pair.frame, got, err, c.want[i])
				}
				if len(r.acks) != i+1 {
					t.Fatalf("%s: %d ACKs sent after %d frames", pair.frame, len(r.acks), i+1)
				}
				recorded := readSocketAckRecord(t, "person-2026-11-28/"+pair.ack)
				if err := checkSocketAckFrame(r.acks[i], env.AckID, recorded); err != nil {
					t.Fatalf("%s: %v", pair.frame, err)
				}
			}
			delivered := 0
			for _, o := range c.want {
				if o == pressDelivered {
					delivered++
				}
			}
			if r.sinks != delivered {
				t.Fatalf("sink called %d times, want %d", r.sinks, delivered)
			}
		})
	}
}

func TestPressReceiptsRefuseIncompleteIdentityAndOtherKinds(t *testing.T) {
	workspace, press := pressCaptureWorkspace(t, "00031")
	blank := map[string]func(*string, *socketActionIdentity){
		"workspace": func(w *string, _ *socketActionIdentity) { *w = "" },
		"trigger":   func(_ *string, a *socketActionIdentity) { a.Trigger = "" },
		"block":     func(_ *string, a *socketActionIdentity) { a.Block = "" },
		"action":    func(_ *string, a *socketActionIdentity) { a.Action = "" },
		"time":      func(_ *string, a *socketActionIdentity) { a.Time = "" },
	}
	for name, change := range blank {
		t.Run(name, func(t *testing.T) {
			var r pressReplay
			w, env := workspace, press
			change(&w, &env.Action)
			if got, err := r.receive(t, w, env, nil); !errors.Is(err, errPressReceiptIdentity) || got != pressRefused {
				t.Fatalf("outcome %v, %v", got, err)
			}
			if r.sinks != 0 || len(r.acks) != 0 {
				t.Fatalf("sink %d, ACKs %d", r.sinks, len(r.acks))
			}
		})
	}
	// An events_api envelope and the hello frame from the same run.
	for _, name := range []string{"person-2026-11-28/00054-envelope.json", "person-2026-11-28/00005-envelope.json"} {
		var r pressReplay
		env := decodeSocketCapture(t, name)
		if got, err := r.receive(t, workspace, env, nil); !errors.Is(err, errPressReceiptKind) || got != pressRefused {
			t.Fatalf("%s: outcome %v, %v", name, got, err)
		}
		if r.sinks != 0 || len(r.acks) != 0 {
			t.Fatalf("%s: sink %d, ACKs %d", name, r.sinks, len(r.acks))
		}
	}
}

func TestPressReceiptsWorkspaceSeparatesPresses(t *testing.T) {
	var r pressReplay
	workspace, first := pressCaptureWorkspace(t, "00037")
	_, again := pressCaptureWorkspace(t, "00051")
	for _, step := range []struct {
		workspace string
		env       socketEnvelope
		want      pressOutcome
	}{
		{workspace, first, pressDelivered},
		{"synthetic-other-workspace", again, pressDelivered},
		{workspace, again, pressDropped},
	} {
		if got, err := r.receive(t, step.workspace, step.env, nil); err != nil || got != step.want {
			t.Fatalf("outcome %v, %v; want %v", got, err, step.want)
		}
	}
	if r.sinks != 2 || len(r.acks) != 3 {
		t.Fatalf("sink %d, ACKs %d", r.sinks, len(r.acks))
	}
}

// A press whose ACK failed is given back, so Slack's redelivery is the one
// delivered. If the redelivery was already turned away while the first copy
// held the press, the first copy delivers it instead.
func TestPressReceiptsFailedAck(t *testing.T) {
	workspace, first := pressCaptureWorkspace(t, "00037")
	_, again := pressCaptureWorkspace(t, "00051")
	failed := errors.New("ACK write failed")

	var r pressReplay
	if got, err := r.receive(t, workspace, first, failed); !errors.Is(err, failed) || got != pressUnacknowledged || r.sinks != 0 {
		t.Fatalf("outcome %v, %v, sink %d", got, err, r.sinks)
	}
	if got, err := r.receive(t, workspace, again, nil); err != nil || got != pressDelivered || r.sinks != 1 {
		t.Fatalf("redelivery outcome %v, %v, sink %d", got, err, r.sinks)
	}

	var l pressReceiptLedger
	sinks := 0
	turnedAway := false
	got, err := receiveInteractivePress(context.Background(), &l, workspace, first,
		func(context.Context, []byte) error {
			// The redelivery arrives on another connection before this ACK fails.
			if _, err := receiveInteractivePress(context.Background(), &l, workspace, again,
				func(context.Context, []byte) error { return nil }, func() { sinks++ }); err != nil {
				t.Fatal(err)
			}
			turnedAway = true
			return failed
		},
		func() { sinks++ })
	if !turnedAway || !errors.Is(err, failed) || got != pressDelivered || sinks != 1 {
		t.Fatalf("outcome %v, %v, sink %d", got, err, sinks)
	}
}
