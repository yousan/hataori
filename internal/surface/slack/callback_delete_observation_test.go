package slack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// The captured person deletion: the reply edited in 00015 is deleted.
const callbackDeleteCaptureFile = "00018-envelope.json"

// Adversarial markers added to the captured previous_message. They stand in
// for deleted content the capture did not carry: attachments, links, previews.
const (
	callbackDeleteAttachmentMarker = "synthetic-deleted-attachment-2846"
	callbackDeleteURLMarker        = "synthetic-deleted-url-2846"
	callbackDeletePreviewMarker    = "synthetic-deleted-preview-2846"
)

func callbackDeleteCapture(t *testing.T) []byte {
	t.Helper()
	return callbackMessageCapture(t, callbackDeleteCaptureFile)
}

// callbackDeleteWant reads the expected enclosing identities independently
// of the decoders; the address repeats the recorded values.
func callbackDeleteWant(t *testing.T, frame []byte) callbackDeleteObservation {
	t.Helper()
	enclosing := callbackMessageFacts(t, frame)
	return callbackDeleteObservation{
		AckID: enclosing.AckID, EventID: enclosing.EventID, TeamID: enclosing.TeamID,
		Address: messageAddressFacts{
			Workspace: messageAddressWorkspace, Channel: messageAddressCapturedChannel,
			ID:   messageAddressReplyTS,
			Root: messageAddressCapturedRoot(messageAddressWorkspace, messageAddressCapturedChannel),
			Kind: inboundDelete, ChannelType: "group",
		},
	}
}

// callbackDeletePrevious reads the captured deleted message's fields without
// the decoders under test.
func callbackDeletePrevious(t *testing.T, frame []byte) (text, author string) {
	t.Helper()
	var wire struct {
		Payload struct {
			Event struct {
				Subtype  string `json:"subtype"`
				Previous struct {
					Text string `json:"text"`
					User string `json:"user"`
				} `json:"previous_message"`
			} `json:"event"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(frame, &wire); err != nil {
		t.Fatal(err)
	}
	ev := wire.Payload.Event
	if ev.Subtype != "message_deleted" || ev.Previous.Text == "" || ev.Previous.User == "" {
		t.Fatal("capture is not a deletion with a previous message")
	}
	return ev.Previous.Text, ev.Previous.User
}

func callbackDeleteMutate(t *testing.T, frame []byte, change func(ev map[string]any)) []byte {
	t.Helper()
	return callbackMessageWithEvent(t, frame,
		messageAddressMutate(t, callbackMessageFacts(t, frame).Event, change))
}

// callbackDeleteDecode runs the decoder on a private copy and checks that the
// caller's bytes are left as they were.
func callbackDeleteDecode(t *testing.T, workspace string, data []byte) (callbackDeleteObservation, error) {
	t.Helper()
	before := bytes.Clone(data)
	got, err := observeCallbackDeleteWire(workspace, data)
	if !bytes.Equal(data, before) {
		t.Fatal("decoder mutated the caller's frame")
	}
	return got, err
}

func callbackDeleteExpect(t *testing.T, frame []byte, want callbackDeleteObservation) {
	t.Helper()
	got, err := callbackDeleteDecode(t, messageAddressWorkspace, frame)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("deletion observation = %+v (root %+v), %v; want %+v (root %+v)",
			got, got.Address.Root, err, want, want.Address.Root)
	}
}

func callbackDeleteReject(t *testing.T, workspace string, data []byte) {
	t.Helper()
	got, err := callbackDeleteDecode(t, workspace, data)
	if err == nil || !reflect.DeepEqual(got, callbackDeleteObservation{}) {
		t.Fatalf("refusal must return no result: %+v, %v", got, err)
	}
	// Exact fixed diagnostics only: no payload, IDs or raw decoder errors.
	for _, fixed := range []error{
		errCallbackDeleteUnsupported,
		errEventCallbackWorkspace, errEventCallbackMalformed, errEventCallbackKind,
		errSocketEnvelopeMalformed, errSocketEnvelopeIdentity, errSocketEnvelopeUnsupported,
		errMessageContentMalformed,
		errMessageAddressInput, errMessageAddressMalformed, errMessageAddressUnsupported, errMessageAddressIdentity,
	} {
		if err == fixed && err.Error() == fixed.Error() {
			return
		}
	}
	t.Fatalf("unexpected diagnostic: %v", err)
}

// callbackDeleteRepresentation lists every value reachable from v: strings,
// byte slices, numbers and map keys. A func, channel or interface would be a
// capability (an ACK sender, a lookup, a dispatcher) and fails the test.
func callbackDeleteRepresentation(t *testing.T, v reflect.Value) []string {
	t.Helper()
	var out []string
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.String:
			out = append(out, v.String())
		case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
			out = append(out, fmt.Sprint(v.Interface()))
		case reflect.Slice:
			if v.Type().Elem().Kind() == reflect.Uint8 {
				out = append(out, string(v.Bytes()))
				return
			}
			fallthrough
		case reflect.Array:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		case reflect.Pointer:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				walk(v.Field(i))
			}
		case reflect.Map:
			iter := v.MapRange()
			for iter.Next() {
				walk(iter.Key())
				walk(iter.Value())
			}
		default:
			t.Fatalf("returned representation holds a %s", v.Kind())
		}
	}
	walk(v)
	return out
}

// callbackDeleteLeaks returns the markers found anywhere in the representation.
func callbackDeleteLeaks(t *testing.T, value any, markers ...string) []string {
	t.Helper()
	var leaks []string
	for _, s := range callbackDeleteRepresentation(t, reflect.ValueOf(value)) {
		for _, m := range markers {
			if strings.Contains(s, m) {
				leaks = append(leaks, m)
			}
		}
	}
	return leaks
}

// callbackDeleteWithContent adds deleted attachments, links and previews to
// the captured previous_message (adversarial, labelled above).
func callbackDeleteWithContent(t *testing.T, frame []byte) []byte {
	t.Helper()
	return callbackDeleteMutate(t, frame, func(ev map[string]any) {
		prev := messageAddressObject(ev, "previous_message")
		prev["attachments"] = []any{map[string]any{
			"text":      callbackDeleteAttachmentMarker,
			"from_url":  "https://example.invalid/" + callbackDeleteURLMarker,
			"image_url": "https://example.invalid/" + callbackDeletePreviewMarker,
		}}
		prev["files"] = []any{map[string]any{
			"name": callbackDeleteAttachmentMarker, "thumb_360": "https://example.invalid/" + callbackDeletePreviewMarker,
		}}
	})
}

func TestCallbackDeleteObservationCaptured(t *testing.T) {
	frame := callbackDeleteCapture(t)
	callbackDeleteExpect(t, frame, callbackDeleteWant(t, frame))
	callbackDeleteReject(t, "synthetic-other-workspace", frame)
	callbackDeleteReject(t, "", frame)
}

// Regression: retaining the deleted body, author or any attached content
// fails here. The negative control shows the scan finds what the enclosing
// callback facts still hold.
func TestCallbackDeleteObservationKeepsNoDeletedContent(t *testing.T) {
	frame := callbackDeleteCapture(t)
	text, author := callbackDeletePrevious(t, frame)
	frame = callbackDeleteWithContent(t, frame)
	markers := []string{text, author, callbackDeleteAttachmentMarker, callbackDeleteURLMarker, callbackDeletePreviewMarker}
	for _, m := range markers {
		if !bytes.Contains(frame, []byte(m)) {
			t.Fatalf("test frame lacks marker %q", m)
		}
	}
	got, err := callbackDeleteDecode(t, messageAddressWorkspace, frame)
	if err != nil {
		t.Fatal(err)
	}
	if leaks := callbackDeleteLeaks(t, got, markers...); len(leaks) != 0 {
		t.Fatalf("returned representation keeps deleted content: %q", leaks)
	}
	if leaks := callbackDeleteLeaks(t, fmt.Sprintf("%#v %#v", got, got.Address.Root), markers...); len(leaks) != 0 {
		t.Fatalf("formatted representation keeps deleted content: %q", leaks)
	}
	if !reflect.DeepEqual(got, callbackDeleteWant(t, frame)) {
		t.Fatalf("deletion with content = %+v", got)
	}

	// Negative control: the callback facts keep the raw event, and the same
	// scan finds every marker in them.
	enclosing, err := decodeEventCallbackWire(messageAddressWorkspace, frame)
	if err != nil {
		t.Fatal(err)
	}
	if leaks := callbackDeleteLeaks(t, enclosing, markers...); len(leaks) != len(markers) {
		t.Fatalf("control scan found %q of %q", leaks, markers)
	}
}

// The decoder gets nothing it could ACK, look up or dispatch with, and
// returns nothing that could do so.
func TestCallbackDeleteObservationHasNoCapability(t *testing.T) {
	fn := reflect.TypeOf(observeCallbackDeleteWire)
	if fn.NumIn() != 2 || fn.In(0).Kind() != reflect.String || fn.In(1) != reflect.TypeOf([]byte(nil)) {
		t.Fatalf("decoder takes %s; want only a workspace and frame bytes", fn)
	}
	if fn.NumOut() != 2 || fn.Out(0) != reflect.TypeOf(callbackDeleteObservation{}) {
		t.Fatalf("decoder returns %s", fn)
	}
	frame := callbackDeleteCapture(t)
	got, err := callbackDeleteDecode(t, messageAddressWorkspace, frame)
	if err != nil {
		t.Fatal(err)
	}
	callbackDeleteRepresentation(t, reflect.ValueOf(got)) // fails on a func, chan or interface
	again, err := callbackDeleteDecode(t, messageAddressWorkspace, frame)
	if err != nil || !reflect.DeepEqual(got, again) {
		t.Fatal("decoding the same frame twice differs")
	}
}

// Regression: the observation's ACK, event and workspace identities come from
// the frame that carried the deletion, and a bare event is refused.
func TestCallbackDeleteObservationBindsEnclosingCallback(t *testing.T) {
	frame := callbackDeleteCapture(t)
	callbackDeleteReject(t, messageAddressWorkspace, callbackMessageFacts(t, frame).Event)

	// The same deletion carried by another captured callback (the reply in
	// 00012) takes that callback's identities.
	carrier := callbackMessageWithEvent(t, callbackMessageCapture(t, "00012-envelope.json"), callbackMessageFacts(t, frame).Event)
	want := callbackDeleteWant(t, carrier)
	if base := callbackDeleteWant(t, frame); want.AckID == base.AckID || want.EventID == base.EventID {
		t.Fatal("carrier must have different identities")
	}
	callbackDeleteExpect(t, carrier, want)

	// Rebinding the captured frame's own identities changes the observation.
	for _, key := range []string{"envelope_id", "event_id"} {
		t.Run(key, func(t *testing.T) {
			outer := eventCallbackObject(t, frame)
			fields := outer
			if key == "event_id" {
				fields = eventCallbackObject(t, outer["payload"])
			}
			fields[key] = eventCallbackJSON(t, "synthetic-rebound-"+key)
			if key == "event_id" {
				outer["payload"] = eventCallbackJSON(t, fields)
			}
			rebound := eventCallbackJSON(t, outer)
			want := callbackDeleteWant(t, frame)
			if key == "envelope_id" {
				want.AckID = "synthetic-rebound-" + key
			} else {
				want.EventID = "synthetic-rebound-" + key
			}
			callbackDeleteExpect(t, rebound, want)
		})
	}

	// A conflicting context workspace, or a team only inside the event, is refused.
	for name, change := range map[string]func(p map[string]json.RawMessage){
		"context team":  func(p map[string]json.RawMessage) { p["context_team_id"] = eventCallbackJSON(t, "T0000000999") },
		"outer team":    func(p map[string]json.RawMessage) { p["team_id"] = eventCallbackJSON(t, "T0000000999") },
		"no outer team": func(p map[string]json.RawMessage) { delete(p, "team_id") },
	} {
		t.Run(name, func(t *testing.T) {
			outer := eventCallbackObject(t, frame)
			payload := eventCallbackObject(t, outer["payload"])
			change(payload)
			outer["payload"] = eventCallbackJSON(t, payload)
			callbackDeleteReject(t, messageAddressWorkspace, eventCallbackJSON(t, outer))
		})
	}
}

func TestCallbackDeleteObservationRefusesOtherEvents(t *testing.T) {
	// New messages, edits, a hello, interactions and bot/webhook shapes.
	for _, file := range []string{"00005-envelope.json", "00009-envelope.json", "00012-envelope.json",
		"00015-envelope.json", "00023-envelope.json", "00028-envelope.json", "00031-envelope.json",
		"00040-envelope.json", "00044-envelope.json", "00048-envelope.json"} {
		t.Run(file, func(t *testing.T) {
			callbackDeleteReject(t, messageAddressWorkspace, callbackMessageCapture(t, file))
		})
	}
}

func TestCallbackDeleteObservationRefusesAlteredDeletion(t *testing.T) {
	frame := callbackDeleteCapture(t)
	const other = "1000000108.000000"
	for _, tc := range []struct {
		name   string
		change func(ev map[string]any)
	}{
		// Altered deletion.
		{"no subtype", func(ev map[string]any) { delete(ev, "subtype") }},
		{"edit subtype", func(ev map[string]any) { ev["subtype"] = "message_changed" }},
		{"other subtype", func(ev map[string]any) { ev["subtype"] = "channel_join" }},
		{"null subtype", func(ev map[string]any) { ev["subtype"] = nil }},
		{"not a message", func(ev map[string]any) { ev["type"] = "reaction_removed" }},
		{"no deleted ts", func(ev map[string]any) { delete(ev, "deleted_ts") }},
		{"malformed deleted ts", func(ev map[string]any) { ev["deleted_ts"] = "deleted" }},
		{"numeric deleted ts", func(ev map[string]any) { ev["deleted_ts"] = 1000000109.100059 }},
		{"null deleted ts", func(ev map[string]any) { ev["deleted_ts"] = nil }},
		{"malformed event time", func(ev map[string]any) { ev["ts"] = "later" }},
		{"with message", func(ev map[string]any) { ev["message"] = messageAddressObject(ev, "previous_message") }},
		{"null previous message", func(ev map[string]any) { ev["previous_message"] = nil }},
		{"empty channel", func(ev map[string]any) { ev["channel"] = "" }},
		{"no channel", func(ev map[string]any) { delete(ev, "channel") }},
		// Inconsistent target.
		{"delete of another message", func(ev map[string]any) { ev["deleted_ts"] = other }},
		{"previous message is another", func(ev map[string]any) { messageAddressObject(ev, "previous_message")["ts"] = other }},
		{"previous message without ts", func(ev map[string]any) { delete(messageAddressObject(ev, "previous_message"), "ts") }},
		{"previous message in another channel", func(ev map[string]any) {
			messageAddressObject(ev, "previous_message")["channel"] = "C0000000999"
		}},
		{"previous message another spelling", func(ev map[string]any) {
			messageAddressObject(ev, "previous_message")["ts"] = messageAddressReplyTS + "0"
		}},
		{"malformed previous thread", func(ev map[string]any) {
			messageAddressObject(ev, "previous_message")["thread_ts"] = 1000000000.527729
		}},
		{"ambiguous deleted spelling", func(ev map[string]any) { ev["deleted_ts"] = messageAddressReplyTS + "0" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callbackDeleteReject(t, messageAddressWorkspace, callbackDeleteMutate(t, frame, tc.change))
		})
	}

	// Raw edits for shapes a map cannot express. Each repeats a captured
	// value, so only the duplicate or alias itself is wrong.
	event := callbackMessageFacts(t, frame).Event
	for _, tc := range []struct{ name, old, new string }{
		{"subtype alias", `"subtype"`, `"SubType":"message_deleted","subtype"`},
		{"deleted ts alias", `"deleted_ts"`, `"Deleted_TS":"1000000109.100059","deleted_ts"`},
		{"duplicate subtype", `"subtype"`, `"subtype":"message_deleted","subtype"`},
		{"previous message ts alias", `"previous_message": {`, `"previous_message": {"TS":"1000000109.100059",`},
		{"previous message duplicate ts", `"previous_message": {`, `"previous_message": {"ts":"1000000109.100059",`},
		{"previous message thread alias", `"previous_message": {`, `"previous_message": {"Thread_TS":"1000000000.527729",`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if bytes.Count(event, []byte(tc.old)) != 1 {
				t.Fatalf("captured event must hold %s once", tc.old)
			}
			altered := bytes.Replace(event, []byte(tc.old), []byte(tc.new), 1)
			callbackDeleteReject(t, messageAddressWorkspace, callbackMessageWithEvent(t, frame, altered))
		})
	}
}

func TestCallbackDeleteObservationRefusesMalformedCallback(t *testing.T) {
	frame := callbackDeleteCapture(t)
	for name, data := range map[string][]byte{
		"empty":     nil,
		"null":      []byte(`null`),
		"truncated": frame[:len(frame)-1],
		"trailing":  append(bytes.Clone(frame), []byte(` {}`)...),
		"array":     []byte(`[` + string(frame) + `]`),
	} {
		t.Run(name, func(t *testing.T) {
			callbackDeleteReject(t, messageAddressWorkspace, data)
		})
	}
	for name, change := range map[string]func(outer, payload map[string]json.RawMessage){
		"interactive frame": func(o, _ map[string]json.RawMessage) { o["type"] = eventCallbackJSON(t, "interactive") },
		"no envelope id":    func(o, _ map[string]json.RawMessage) { delete(o, "envelope_id") },
		"no event id":       func(_, p map[string]json.RawMessage) { delete(p, "event_id") },
		"other payload":     func(_, p map[string]json.RawMessage) { p["type"] = eventCallbackJSON(t, "url_verification") },
		"event not object":  func(_, p map[string]json.RawMessage) { p["event"] = eventCallbackJSON(t, "message_deleted") },
		"no event":          func(_, p map[string]json.RawMessage) { delete(p, "event") },
		"event alias":       func(_, p map[string]json.RawMessage) { p["Event"] = p["event"] },
	} {
		t.Run(name, func(t *testing.T) {
			outer := eventCallbackObject(t, frame)
			payload := eventCallbackObject(t, outer["payload"])
			change(outer, payload)
			outer["payload"] = eventCallbackJSON(t, payload)
			callbackDeleteReject(t, messageAddressWorkspace, eventCallbackJSON(t, outer))
		})
	}
}

// Overwriting the caller's frame after return cannot change the observation.
func TestCallbackDeleteObservationOwnsResult(t *testing.T) {
	frame := callbackDeleteCapture(t)
	got, err := observeCallbackDeleteWire(messageAddressWorkspace, frame)
	if err != nil {
		t.Fatal(err)
	}
	for i := range frame {
		frame[i] = ' '
	}
	if want := callbackDeleteWant(t, callbackDeleteCapture(t)); !reflect.DeepEqual(got, want) {
		t.Fatalf("observation aliases the caller's frame: %+v, want %+v", got, want)
	}
}
