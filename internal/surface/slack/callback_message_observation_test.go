package slack

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func callbackMessageCapture(t *testing.T, file string) []byte {
	t.Helper()
	return eventCallbackCapture(t, "person-2026-11-28/"+file)
}

// Read expected enclosing identities independently, without the callback decoder.
func callbackMessageFacts(t *testing.T, frame []byte) eventCallbackFacts {
	t.Helper()
	var wire struct {
		AckID   string `json:"envelope_id"`
		Payload struct {
			EventID string          `json:"event_id"`
			TeamID  string          `json:"team_id"`
			Event   json.RawMessage `json:"event"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(frame, &wire); err != nil {
		t.Fatal(err)
	}
	return eventCallbackFacts{AckID: wire.AckID, EventID: wire.Payload.EventID,
		TeamID: wire.Payload.TeamID, Event: wire.Payload.Event}
}

// Replace only the captured event bytes. Raw replacement also permits malformed
// synthetic events, which must be refused by the enclosing decoder.
func callbackMessageWithEvent(t *testing.T, frame, event []byte) []byte {
	t.Helper()
	original := callbackMessageFacts(t, frame).Event
	if bytes.Count(frame, original) != 1 {
		t.Fatal("captured event must occur exactly once")
	}
	return bytes.Replace(frame, original, event, 1)
}

func callbackMessageExpect(t *testing.T, frame []byte, want callbackMessageObservation) {
	t.Helper()
	got, err := observeCallbackMessageWire(messageAddressWorkspace, frame)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("callback observation = %#v, %v; want %#v", got, err, want)
	}
}

func callbackMessageReject(t *testing.T, workspace string, frame []byte) {
	t.Helper()
	got, err := observeCallbackMessageWire(workspace, frame)
	if got != nil || err == nil {
		t.Fatalf("refusal must return nil: %#v, %v", got, err)
	}
	// Whitelist exact diagnostics: no payload, expected workspace, IDs or raw
	// decoder errors may appear, including on partially decoded callbacks.
	for _, fixed := range []error{
		errEventCallbackWorkspace, errEventCallbackMalformed, errEventCallbackKind,
		errSocketEnvelopeMalformed, errSocketEnvelopeIdentity, errSocketEnvelopeUnsupported,
		errMessageContentMalformed, errMessageContentUnsupported,
		errMessageAddressInput, errMessageAddressMalformed, errMessageAddressUnsupported, errMessageAddressIdentity,
		errMessageEditMalformed, errMessageEditUnsupported, errAuthorFieldsMalformed, errAuthorFieldsConflict,
	} {
		if err == fixed && err.Error() == fixed.Error() {
			return
		}
	}
	t.Fatalf("unexpected diagnostic: %v", err)
}

func TestCallbackMessageObservationCaptured(t *testing.T) {
	for _, tc := range messageObservationCapturedCases() {
		t.Run(tc.name, func(t *testing.T) {
			frame := callbackMessageCapture(t, tc.file)
			callbackMessageExpect(t, frame, callbackNewMessageObservation{
				Callback: callbackMessageFacts(t, frame), Message: tc.want,
			})
			callbackMessageReject(t, "synthetic-other-workspace", frame)
		})
	}
	frame := callbackMessageCapture(t, messageEditCapture)
	callbackMessageExpect(t, frame, callbackMessageEditObservation{
		Callback: callbackMessageFacts(t, frame), Edit: messageEditCapturedWant(),
	})
	callbackMessageReject(t, "synthetic-other-workspace", frame)
}

// These capture-derived mutations distinguish the current edit's author from
// the previous message, outer event and root, keep absent fields absent, and
// check once-decoded text and exact timestamps through the composition.
func TestCallbackMessageObservationEditSources(t *testing.T) {
	for _, tc := range messageEditExpectCases() {
		t.Run(tc.name, func(t *testing.T) {
			frame := callbackMessageWithEvent(t, callbackMessageCapture(t, messageEditCapture), tc.event(t))
			callbackMessageExpect(t, frame, callbackMessageEditObservation{
				Callback: callbackMessageFacts(t, frame), Edit: tc.want(),
			})
		})
	}
}

func TestCallbackMessageObservationNewMessageSources(t *testing.T) {
	frame := callbackMessageCapture(t, "00023-envelope.json")
	want := messageObservationCapturedCases()[2].want
	const id, root = "1000000180.2672690000001", "01000000000.5277290"
	event := messageAddressMutate(t, callbackMessageFacts(t, frame).Event, func(ev map[string]any) {
		delete(ev, "user") // The embedded root still has its bot author.
		ev["ts"], ev["thread_ts"] = id, root
		messageAddressObject(ev, "root")["ts"] = root
		messageAddressObject(ev, "root")["thread_ts"] = root
		ev["text"] = "&amp;lt; &lt;@U0000000023&gt;"
		ev["team"] = "synthetic-author-team"
	})
	frame = callbackMessageWithEvent(t, frame, event)
	want.Author.User = authorWireField{}
	want.Content.Text = "&lt; <@U0000000023>"
	want.Content.Address.ID = id
	want.Content.Address.Root = &inboundThreadRoot{Workspace: messageAddressWorkspace,
		Channel: messageAddressCapturedChannel, ID: root}
	callbackMessageExpect(t, frame, callbackNewMessageObservation{
		Callback: callbackMessageFacts(t, frame), Message: want,
	})
}

func TestCallbackMessageObservationEnclosingRefusals(t *testing.T) {
	base := callbackMessageCapture(t, "00012-envelope.json")
	callbackMessageReject(t, "", base)
	for _, data := range [][]byte{nil, base[:len(base)-1], append(bytes.Clone(base), []byte(` {}`)...), []byte(`null`)} {
		callbackMessageReject(t, messageAddressWorkspace, data)
	}
	for _, layer := range []string{"frame", "payload"} {
		keys := []string{"type", "envelope_id", "payload"}
		if layer == "payload" {
			keys = []string{"type", "event_id", "team_id", "context_team_id", "event"}
		}
		for _, key := range keys {
			for _, change := range []string{"missing", "null", "invalid", "duplicate", "alias"} {
				if key == "context_team_id" && change == "missing" {
					continue // This field is optional.
				}
				t.Run(layer+"/"+key+"/"+change, func(t *testing.T) {
					frame := eventCallbackObject(t, base)
					fields := frame
					if layer == "payload" {
						fields = eventCallbackObject(t, frame["payload"])
					}
					var raw []byte
					switch change {
					case "missing":
						delete(fields, key)
					case "null":
						fields[key] = json.RawMessage(`null`)
					case "invalid":
						fields[key] = eventCallbackJSON(t, "synthetic-secret-conflict")
						if key == "envelope_id" || key == "event_id" {
							fields[key] = eventCallbackJSON(t, "")
						}
					case "alias":
						fields[strings.ToUpper(key)] = fields[key]
					case "duplicate":
						encoded := eventCallbackJSON(t, fields)
						raw = append([]byte(`{"`+key+`":`+string(fields[key])+`,`), encoded[1:]...)
					}
					if raw == nil {
						raw = eventCallbackJSON(t, fields)
					}
					if layer == "payload" {
						frame["payload"] = raw
						raw = eventCallbackJSON(t, frame)
					}
					callbackMessageReject(t, messageAddressWorkspace, raw)
				})
			}
		}
	}
	for _, file := range []string{"00005-envelope.json", "00031-envelope.json"} {
		callbackMessageReject(t, messageAddressWorkspace, callbackMessageCapture(t, file))
	}
}

func TestCallbackMessageObservationContentRefusals(t *testing.T) {
	for _, tc := range messageObservationRefusalCases() {
		if tc.in != nil {
			continue // The composition accepts only an independent workspace.
		}
		t.Run("new/"+tc.name, func(t *testing.T) {
			_, event := messageObservationRefusalInput(t, tc)
			file := tc.file
			if file == "" {
				file = "00012-envelope.json"
			}
			callbackMessageReject(t, messageAddressWorkspace,
				callbackMessageWithEvent(t, callbackMessageCapture(t, file), event))
		})
	}
	for _, tc := range messageEditRefusalCases() {
		if tc.in != nil {
			continue
		}
		t.Run("edit/"+tc.name, func(t *testing.T) {
			_, event := messageEditRefusalInput(t, tc)
			callbackMessageReject(t, messageAddressWorkspace,
				callbackMessageWithEvent(t, callbackMessageCapture(t, messageEditCapture), event))
		})
	}
	// Captured deletes and unsupported bot/webhook shapes yield no identities
	// or content even though their enclosing callbacks are valid.
	for _, file := range []string{"00018-envelope.json", "00040-envelope.json", "00044-envelope.json", "00048-envelope.json"} {
		callbackMessageReject(t, messageAddressWorkspace, callbackMessageCapture(t, file))
	}
}

func TestCallbackMessageObservationOwnsEventAndDoesNotBorrowAnotherFrame(t *testing.T) {
	first := callbackMessageCapture(t, "00009-envelope.json")
	second := callbackMessageCapture(t, "00023-envelope.json")
	got, err := observeCallbackMessageWire(messageAddressWorkspace, first)
	if err != nil {
		t.Fatal(err)
	}
	for i := range first {
		first[i] = ' '
	}
	want := callbackMessageCapture(t, "00009-envelope.json")
	if !reflect.DeepEqual(got, callbackNewMessageObservation{
		Callback: callbackMessageFacts(t, want), Message: messageObservationCapturedCases()[0].want,
	}) {
		t.Fatal("observation aliases the caller's frame")
	}
	callbackMessageExpect(t, second, callbackNewMessageObservation{
		Callback: callbackMessageFacts(t, second), Message: messageObservationCapturedCases()[2].want,
	})
	callbackMessageReject(t, "synthetic-other-workspace", second)
	callbackMessageExpect(t, want, callbackNewMessageObservation{
		Callback: callbackMessageFacts(t, want), Message: messageObservationCapturedCases()[0].want,
	})
}
