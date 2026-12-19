package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// socketAckRecorderKeys are the members a recorder adds to a socket-send
// record about when and how it sent the ACK. They were never on the wire.
var socketAckRecorderKeys = map[string]bool{
	"sequence":                        true,
	"elapsed_seconds":                 true,
	"source":                          true,
	"delivery":                        true,
	"clock":                           true,
	"send_start_clock":                true,
	"send_started_monotonic_seconds":  true,
	"send_finished_monotonic_seconds": true,
	"since_first_seconds":             true,
	"schedule_lateness_upper_seconds": true,
}

// socketAckRecorded returns the envelope ID of a socket-send record after
// removing recorder metadata, and fails if anything else is left: the recorded
// ACK must itself be the envelope_id alone.
func socketAckRecorded(t *testing.T, data []byte, name string) string {
	t.Helper()
	fields, ok := socketObject(data)
	if !ok {
		t.Fatalf("%s: not one JSON object", name)
	}
	var source string
	if json.Unmarshal(fields["source"], &source) != nil || source != "socket-send" {
		t.Fatalf("%s: not a recorded ACK", name)
	}
	for key := range fields {
		if socketAckRecorderKeys[key] {
			delete(fields, key)
		}
	}
	id, present, ok := socketString(fields, "envelope_id")
	if len(fields) != 1 || !present || !ok || id == "" {
		t.Fatalf("%s: recorded ACK has members %v beyond envelope_id", name, socketAckKeys(fields))
	}
	return id
}

func socketAckKeys(fields map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// checkSocketAckFrame reports why frame is not the ACK for a delivery whose
// own ACK ID is ackID and whose recorded ACK sent recordedID.
func checkSocketAckFrame(frame []byte, ackID, recordedID string) error {
	fields, ok := socketObject(frame)
	if !ok {
		return errors.New("frame is not one JSON object with unique keys")
	}
	if keys := socketAckKeys(fields); len(keys) != 1 || keys[0] != "envelope_id" {
		return fmt.Errorf("frame has members %v, want only envelope_id", keys)
	}
	id, _, ok := socketString(fields, "envelope_id")
	if !ok {
		return errors.New("envelope_id is not a string")
	}
	if id != ackID {
		return fmt.Errorf("envelope_id %q is not the delivery's ACK ID %q", id, ackID)
	}
	if id != recordedID {
		return fmt.Errorf("envelope_id %q differs from the recorded ACK %q", id, recordedID)
	}
	return nil
}

func encodeSocketCaptureAck(t *testing.T, name string) (socketEnvelope, []byte) {
	t.Helper()
	env := decodeSocketCapture(t, name)
	frame, err := encodeSocketAck(env)
	if err != nil || frame == nil {
		t.Fatalf("%s: no ACK frame (%v)", name, err)
	}
	return env, frame
}

func readSocketAckRecord(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(socketCaptures, name))
	if err != nil {
		t.Fatal(err)
	}
	return socketAckRecorded(t, data, name)
}

// Every ACK any recording sent is the encoding of a delivery received in the
// same run, and that delivery's own ACK ID is what it carries.
func TestSocketAckReplaysEveryRecordedAck(t *testing.T) {
	runs, err := filepath.Glob(socketCaptures + "*")
	if err != nil {
		t.Fatal(err)
	}
	var acks, deliveries int
	for _, run := range runs {
		files, err := filepath.Glob(filepath.Join(run, "*.json"))
		if err != nil {
			t.Fatal(err)
		}
		byAck := map[string][]byte{}
		var sent []string
		var sentNames []string
		for _, path := range files {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var record struct {
				Source string `json:"source"`
			}
			if err := json.Unmarshal(data, &record); err != nil {
				t.Fatal(err)
			}
			name := strings.TrimPrefix(filepath.ToSlash(path), socketCaptures)
			switch record.Source {
			case "socket-receive":
				env := decodeSocketCapture(t, name)
				frame, err := encodeSocketAck(env)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if env.Kind == socketEnvelopeHello {
					if frame != nil {
						t.Fatalf("%s: hello got an ACK frame", name)
					}
					continue
				}
				deliveries++
				if previous, seen := byAck[env.AckID]; seen && !bytes.Equal(previous, frame) {
					t.Fatalf("%s: one ACK ID encodes two frames", name)
				}
				byAck[env.AckID] = frame
			case "socket-send":
				sent = append(sent, socketAckRecorded(t, data, name))
				sentNames = append(sentNames, name)
			}
		}
		for i, recorded := range sent {
			frame, found := byAck[recorded]
			if !found {
				t.Errorf("%s: recorded ACK matches no delivery in its run", sentNames[i])
				continue
			}
			if err := checkSocketAckFrame(frame, recorded, recorded); err != nil {
				t.Errorf("%s: %v", sentNames[i], err)
			}
			acks++
		}
	}
	if acks == 0 || deliveries == 0 {
		t.Fatalf("replayed %d ACKs over %d deliveries", acks, deliveries)
	}
}

// socketAckPair is one received delivery and the ACK recorded for it.
type socketAckPair struct{ frame, ack string }

// Retries repeat the event ID, a redelivered press repeats its action
// identity, and two distinct presses share an action ID. In each case the ACK
// is the delivery's own recorded envelope ID and never the repeated identity.
func TestSocketAckUsesEachDeliverysOwnRecordedID(t *testing.T) {
	for _, c := range []struct {
		name  string
		pairs []socketAckPair
	}{
		{"event retries", []socketAckPair{
			{"ack-2026-11-28/00007-envelope.json", "ack-2026-11-28/00009-ack.json"},
			{"ack-2026-11-28/00008-envelope.json", "ack-2026-11-28/00010-ack.json"},
			{"ack-2026-11-28/00011-envelope.json", "ack-2026-11-28/00012-ack.json"},
		}},
		{"person event retries", []socketAckPair{
			{"person-2026-11-28/00054-envelope.json", "person-2026-11-28/00057-ack.json"},
			{"person-2026-11-28/00056-envelope.json", "person-2026-11-28/00058-ack.json"},
			{"person-2026-11-28/00059-envelope.json", "person-2026-11-28/00060-ack.json"},
		}},
		{"two distinct presses", []socketAckPair{
			{"person-2026-11-28/00031-envelope.json", "person-2026-11-28/00032-ack.json"},
			{"person-2026-11-28/00034-envelope.json", "person-2026-11-28/00035-ack.json"},
		}},
		{"redelivered press", []socketAckPair{
			{"person-2026-11-28/00037-envelope.json", "person-2026-11-28/00052-ack.json"},
			{"person-2026-11-28/00051-envelope.json", "person-2026-11-28/00053-ack.json"},
		}},
		{"UI-deadline press", []socketAckPair{
			{"ui-deadline-2026-12-02/00009-ui-delivery.json", "ui-deadline-2026-12-02/00010-ui-ack.json"},
		}},
	} {
		var first socketEnvelope
		frames := map[string]bool{}
		for i, pair := range c.pairs {
			env, frame := encodeSocketCaptureAck(t, pair.frame)
			if err := checkSocketAckFrame(frame, env.AckID, readSocketAckRecord(t, pair.ack)); err != nil {
				t.Errorf("%s: %s: %v", c.name, pair.frame, err)
			}
			for _, identity := range []string{env.Event.ID, env.Action.Trigger, env.Action.Block, env.Action.Action, env.Action.Time} {
				if identity != "" && bytes.Contains(frame, []byte(identity)) {
					t.Errorf("%s: %s: ACK carries delivered identity %q", c.name, pair.frame, identity)
				}
			}
			frames[string(frame)] = true
			if i == 0 {
				first = env
				continue
			}
			switch c.name {
			case "event retries", "person event retries":
				if env.Event.ID != first.Event.ID || env.AckID == first.AckID {
					t.Fatalf("%s: %s is not a retry with its own ACK ID", c.name, pair.frame)
				}
			case "two distinct presses":
				if env.Action.Action != first.Action.Action || env.Action == first.Action || env.AckID == first.AckID {
					t.Fatalf("%s: %s is not a distinct press of the same action", c.name, pair.frame)
				}
			case "redelivered press":
				if env.Action != first.Action || env.AckID != first.AckID {
					t.Fatalf("%s: %s is not a redelivery", c.name, pair.frame)
				}
			}
		}
		want := len(c.pairs)
		if c.name == "redelivered press" {
			want = 1 // both deliveries were acknowledged with the same recorded ID
		}
		if len(frames) != want {
			t.Errorf("%s: %d distinct ACK frames, want %d", c.name, len(frames), want)
		}
	}
}

// The negative controls show that the checks above catch the two mistakes a
// socket writer could make: acknowledging an identity of what was delivered
// instead of the delivery, and copying the payload into its response.
func TestSocketAckNegativeControls(t *testing.T) {
	const event = "ack-2026-11-28/00008-envelope.json"
	const click = "person-2026-11-28/00031-envelope.json"
	t.Run("event ID substituted for ACK ID", func(t *testing.T) {
		env := decodeSocketCapture(t, event)
		recorded := readSocketAckRecord(t, "ack-2026-11-28/00010-ack.json")
		wrong := env
		wrong.AckID = env.Event.ID
		frame, err := encodeSocketAck(wrong)
		if err != nil {
			t.Fatal(err)
		}
		if checkSocketAckFrame(frame, env.AckID, recorded) == nil {
			t.Fatal("an ACK naming the event ID passed")
		}
	})
	t.Run("trigger substituted for ACK ID", func(t *testing.T) {
		env := decodeSocketCapture(t, click)
		recorded := readSocketAckRecord(t, "person-2026-11-28/00032-ack.json")
		wrong := env
		wrong.AckID = env.Action.Trigger
		frame, err := encodeSocketAck(wrong)
		if err != nil {
			t.Fatal(err)
		}
		if checkSocketAckFrame(frame, env.AckID, recorded) == nil {
			t.Fatal("an ACK naming the trigger passed")
		}
	})
	t.Run("payload added to ACK", func(t *testing.T) {
		for _, pair := range []socketAckPair{
			{event, "ack-2026-11-28/00010-ack.json"},
			{click, "person-2026-11-28/00032-ack.json"},
		} {
			env, frame := encodeSocketCaptureAck(t, pair.frame)
			recorded := readSocketAckRecord(t, pair.ack)
			if err := checkSocketAckFrame(frame, env.AckID, recorded); err != nil {
				t.Fatalf("%s: the unchanged ACK fails: %v", pair.frame, err)
			}
			withPayload := append(bytes.TrimSuffix(frame, []byte("}")), []byte(`,"payload":`)...)
			withPayload = append(append(withPayload, env.Payload...), '}')
			if !json.Valid(withPayload) {
				t.Fatalf("%s: control frame is not JSON", pair.frame)
			}
			if checkSocketAckFrame(withPayload, env.AckID, recorded) == nil {
				t.Fatalf("%s: an ACK carrying the payload passed", pair.frame)
			}
		}
	})
}

func TestSocketAckHelloNeedsNone(t *testing.T) {
	for _, name := range []string{
		"ack-2026-11-28/00005-envelope.json",
		"person-2026-11-28/00005-envelope.json",
		"ui-deadline-2026-12-02/00004-ui-hello.json",
	} {
		frame, err := encodeSocketAck(decodeSocketCapture(t, name))
		if frame != nil || err != nil {
			t.Errorf("%s: hello encoded %q, %v", name, frame, err)
		}
	}
}

// Secrets planted in the payload never reach the ACK, which is the envelope ID
// alone.
func TestSocketAckCarriesNothingButTheEnvelopeID(t *testing.T) {
	for _, name := range []string{"ack-2026-11-28/00008-envelope.json", "person-2026-11-28/00031-envelope.json"} {
		env, err := decodeSocketEnvelope(mutateSocketBody(t, name, plantSocketSecrets))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Contains(env.Payload, []byte(socketSecretToken)) || !bytes.Contains(env.Payload, []byte(socketSecretURL)) {
			t.Fatalf("%s: secrets were not planted", name)
		}
		frame, err := encodeSocketAck(env)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want, err := json.Marshal(map[string]string{"envelope_id": env.AckID})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(frame, want) {
			t.Errorf("%s: frame %s, want %s", name, frame, want)
		}
		for _, secret := range []string{socketSecretToken, socketSecretURL, socketSecretText, "payload", "response_url", "token"} {
			if bytes.Contains(frame, []byte(secret)) {
				t.Errorf("%s: ACK carries %q", name, secret)
			}
		}
	}
}

// The ACK ID is written exactly as received: not trimmed, not escaped into
// other bytes, not repaired.
func TestSocketAckKeepsTheIDsOwnBytes(t *testing.T) {
	for _, id := range []string{" padded-id\t", "<a&b>", "é-ünïcode", `quote"and\backslash`} {
		frame, err := encodeSocketAck(socketEnvelope{Kind: socketEnvelopeEvent, AckID: id})
		if err != nil {
			t.Fatalf("%q: %v", id, err)
		}
		if err := checkSocketAckFrame(frame, id, id); err != nil {
			t.Errorf("%q: %v", id, err)
		}
	}
	frame, err := encodeSocketAck(socketEnvelope{Kind: socketEnvelopeInteractive, AckID: "<a&b>"})
	if err != nil || string(frame) != `{"envelope_id":"<a&b>"}` {
		t.Errorf("HTML characters rewritten: %s, %v", frame, err)
	}
}

func TestSocketAckRefusesWithoutAFrame(t *testing.T) {
	click := decodeSocketCapture(t, "person-2026-11-28/00031-envelope.json")
	event := decodeSocketCapture(t, "ack-2026-11-28/00008-envelope.json")
	with := func(env socketEnvelope, change func(*socketEnvelope)) socketEnvelope {
		change(&env)
		return env
	}
	for _, c := range []struct {
		name string
		env  socketEnvelope
		want error
	}{
		{"zero kind", with(event, func(e *socketEnvelope) { e.Kind = 0 }), errSocketAckUnsupported},
		{"unknown kind", with(click, func(e *socketEnvelope) { e.Kind = socketEnvelopeInteractive + 1 }), errSocketAckUnsupported},
		{"empty event ACK ID", with(event, func(e *socketEnvelope) { e.AckID = "" }), errSocketAckIdentity},
		{"empty click ACK ID", with(click, func(e *socketEnvelope) { e.AckID = "" }), errSocketAckIdentity},
		{"invalid UTF-8", with(event, func(e *socketEnvelope) { e.AckID = "00000000-\xff-0001" }), errSocketAckIdentity},
		{"truncated rune", with(click, func(e *socketEnvelope) { e.AckID = click.AckID + "\xe2\x82" }), errSocketAckIdentity},
	} {
		frame, err := encodeSocketAck(c.env)
		if frame != nil || !errors.Is(err, c.want) {
			t.Errorf("%s: %q, %v; want no frame, %v", c.name, frame, err, c.want)
		}
		if err != nil && (strings.Contains(err.Error(), "00000000-") || strings.Contains(err.Error(), "opaque-")) {
			t.Errorf("%s: error quotes the envelope", c.name)
		}
	}
}
