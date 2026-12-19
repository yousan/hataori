package slack

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestMessageDeleteWireCapturedOriginalIdentity(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, "00018-envelope.json")
	want := messageDeleteFacts{Workspace: messageAddressWorkspace, Channel: messageAddressCapturedChannel,
		ID: messageAddressReplyTS, Root: messageAddressCapturedRoot(messageAddressWorkspace, messageAddressCapturedChannel)}
	for _, channel := range []string{"", messageAddressCapturedChannel} {
		in := messageAddressWireInput{Workspace: workspace, Channel: channel}
		got, err := decodeMessageDeleteWire(in, event)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("captured deletion = %+v, %v; want %+v", got, err, want)
		}
		address, err := decodeMessageAddressWire(in, event)
		if err != nil || got.ID != address.ID || !reflect.DeepEqual(got.Root, address.Root) {
			t.Fatalf("deletion disagrees with address decoder: %+v, %v", address, err)
		}
	}
}

func TestMessageDeleteWireContainsOnlyIdentity(t *testing.T) {
	// An added content/author/raw field fails even if it is empty in this capture.
	for _, tc := range []struct {
		typ  reflect.Type
		keys []string
	}{
		{reflect.TypeOf(messageDeleteFacts{}), []string{"Workspace", "Channel", "ID", "Root"}},
		{reflect.TypeOf(inboundThreadRoot{}), []string{"Workspace", "Channel", "ID"}},
	} {
		if tc.typ.NumField() != len(tc.keys) {
			t.Fatalf("%s retains fields beyond deletion identity", tc.typ)
		}
		for i, key := range tc.keys {
			field := tc.typ.Field(i)
			want := reflect.TypeOf("")
			if key == "Root" {
				want = reflect.TypeOf((*inboundThreadRoot)(nil))
			}
			if field.Name != key || field.Type != want {
				t.Fatalf("%s field %d is not the identity field %s", tc.typ, i, key)
			}
		}
	}
	workspace, event := messageAddressEnvelope(t, "00018-envelope.json")
	got, err := decodeMessageDeleteWire(messageAddressWireInput{Workspace: workspace}, event)
	encoded, marshalErr := json.Marshal(got)
	if err != nil || marshalErr != nil || strings.Contains(string(encoded), "reply edited") || strings.Contains(string(encoded), "U0000000023") {
		t.Fatalf("deletion retained content or failed: %s, %v, %v", encoded, err, marshalErr)
	}
}

// All variants below are synthetic mutations of unchanged scrubbed captures.
func TestMessageDeleteWireSyntheticUnknownRootAndIgnoredContent(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, "00018-envelope.json")
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
		root   *inboundThreadRoot
	}{
		{"absent previous stays unknown", func(ev map[string]any) { delete(ev, "previous_message") }, nil},
		{"parent names itself", func(ev map[string]any) {
			ev["previous_message"].(map[string]any)["thread_ts"] = messageAddressReplyTS
		}, nil},
		{"previous has no thread", func(ev map[string]any) {
			delete(ev["previous_message"].(map[string]any), "thread_ts")
		}, nil},
		{"content and author are not interpreted", func(ev map[string]any) {
			prev := ev["previous_message"].(map[string]any)
			prev["text"], prev["blocks"], prev["user"] = map[string]any{"synthetic": true}, nil, []any{false}
			ev["text"], ev["user"] = "synthetic deleted preview", "synthetic-author"
		}, messageAddressCapturedRoot(workspace, messageAddressCapturedChannel)},
		{"event time is optional", func(ev map[string]any) { delete(ev, "ts") }, messageAddressCapturedRoot(workspace, messageAddressCapturedChannel)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := messageAddressMutate(t, event, tc.mutate)
			got, err := decodeMessageDeleteWire(messageAddressWireInput{Workspace: workspace}, data)
			want := messageDeleteFacts{Workspace: workspace, Channel: messageAddressCapturedChannel, ID: messageAddressReplyTS, Root: tc.root}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("synthetic deletion = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func TestMessageDeleteWireSyntheticRejectsContradictions(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, "00018-envelope.json")
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"missing original ID", func(ev map[string]any) { delete(ev, "deleted_ts") }},
		{"event time cannot replace original ID", func(ev map[string]any) { ev["deleted_ts"] = ev["ts"] }},
		{"different previous ID", func(ev map[string]any) { ev["previous_message"].(map[string]any)["ts"] = messageAddressRootTS }},
		{"equivalent spelling is not original ID", func(ev map[string]any) { ev["deleted_ts"] = messageAddressReplyTS + "0" }},
		{"previous channel conflict", func(ev map[string]any) {
			ev["previous_message"].(map[string]any)["channel"] = "synthetic-other-channel"
		}},
		{"outer root conflict", func(ev map[string]any) { ev["thread_ts"] = messageAddressReplyTS }},
		{"outer embedded root conflict", func(ev map[string]any) { ev["root"] = map[string]any{"ts": messageAddressReplyTS} }},
		{"previous embedded root conflict", func(ev map[string]any) {
			ev["previous_message"].(map[string]any)["root"] = map[string]any{"ts": messageAddressReplyTS}
		}},
		{"root channel conflict", func(ev map[string]any) {
			ev["previous_message"].(map[string]any)["root"] = map[string]any{"ts": messageAddressRootTS, "channel": "synthetic-other-channel"}
		}},
		{"root thread conflict", func(ev map[string]any) {
			ev["root"] = map[string]any{"ts": messageAddressRootTS, "thread_ts": messageAddressReplyTS}
		}},
		{"no previous cannot infer outer root", func(ev map[string]any) { delete(ev, "previous_message"); ev["thread_ts"] = messageAddressRootTS }},
		{"no previous cannot infer embedded root", func(ev map[string]any) {
			delete(ev, "previous_message")
			ev["root"] = map[string]any{"ts": messageAddressRootTS}
		}},
		{"null previous is malformed", func(ev map[string]any) { ev["previous_message"] = nil }},
		{"empty original ID", func(ev map[string]any) { ev["deleted_ts"] = "" }},
		{"zero original ID", func(ev map[string]any) { ev["deleted_ts"] = "0.000000" }},
		{"invalid event time", func(ev map[string]any) { ev["ts"] = "synthetic-invalid" }},
		{"nested message is not deletion", func(ev map[string]any) { ev["message"] = ev["previous_message"] }},
		{"previous mutation is unsupported", func(ev map[string]any) { ev["previous_message"].(map[string]any)["deleted_ts"] = messageAddressReplyTS }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := messageAddressMutate(t, event, tc.mutate)
			messageDeleteWantRefusal(t, messageAddressWireInput{Workspace: workspace}, data)
		})
	}
	for _, in := range []messageAddressWireInput{{}, {Workspace: workspace, Channel: "synthetic-other-channel"}} {
		messageDeleteWantRefusal(t, in, event)
	}
	for _, file := range []string{"00009-envelope.json", "00012-envelope.json", "00015-envelope.json", "00023-envelope.json"} {
		_, data := messageAddressEnvelope(t, file)
		messageDeleteWantRefusal(t, messageAddressWireInput{Workspace: workspace}, data)
	}
	for _, data := range [][]byte{[]byte("null"), []byte("[]"), append(append([]byte{}, event...), event...)} {
		messageDeleteWantRefusal(t, messageAddressWireInput{Workspace: workspace}, data)
	}
}

func TestMessageDeleteWireSyntheticRejectsAmbiguousReadKeys(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, "00018-envelope.json")
	// Add matching redundant identities first and prove they are accepted.
	data := messageAddressMutate(t, event, func(ev map[string]any) {
		ev["thread_ts"] = messageAddressRootTS
		prev := ev["previous_message"].(map[string]any)
		prev["channel"] = messageAddressCapturedChannel
		root := map[string]any{"type": "message", "ts": messageAddressRootTS, "thread_ts": messageAddressRootTS, "channel": messageAddressCapturedChannel}
		ev["root"], prev["root"] = root, root
	})
	in := messageAddressWireInput{Workspace: workspace}
	if _, err := decodeMessageDeleteWire(in, data); err != nil {
		t.Fatalf("matching synthetic identities refused: %v", err)
	}
	for _, path := range [][]string{nil, {"previous_message"}, {"root"}, {"previous_message", "root"}} {
		fields := messageDeleteObjectAt(t, data, path)
		for _, key := range []string{"type", "subtype", "channel", "channel_type", "ts", "thread_ts", "deleted_ts", "previous_message", "root"} {
			value, present := fields[key]
			if !present {
				continue
			}
			for _, variant := range []string{key, strings.ToUpper(key)} {
				t.Run(strings.Join(path, "/")+"/"+variant, func(t *testing.T) {
					mutated := messageDeleteInsertKey(t, data, path, variant, value)
					messageDeleteWantRefusal(t, in, mutated)
				})
			}
		}
	}
}

func TestMessageDeleteWireSyntheticRejectsNestedRootMutations(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, "00018-envelope.json")
	for _, location := range []string{"outer", "previous"} {
		for _, key := range []string{"deleted_ts", "message", "previous_message", "root"} {
			t.Run(location+"/"+key, func(t *testing.T) {
				data := messageAddressMutate(t, event, func(ev map[string]any) {
					root := map[string]any{"ts": messageAddressRootTS}
					if key == "deleted_ts" {
						root[key] = messageAddressReplyTS
					} else {
						root[key] = map[string]any{"ts": messageAddressReplyTS, "channel": "synthetic-other-channel"}
					}
					if location == "outer" {
						ev["root"] = root
					} else {
						ev["previous_message"].(map[string]any)["root"] = root
					}
				})
				messageDeleteWantRefusal(t, messageAddressWireInput{Workspace: workspace}, data)
			})
		}
	}
}

func messageDeleteWantRefusal(t *testing.T, in messageAddressWireInput, data []byte) {
	t.Helper()
	got, err := decodeMessageDeleteWire(in, data)
	if err == nil || got != (messageDeleteFacts{}) {
		t.Fatalf("synthetic malformed deletion returned facts: %+v, %v", got, err)
	}
	switch err {
	case errMessageDeleteMalformed, errMessageAddressMalformed, errMessageAddressIdentity, errMessageAddressInput, errMessageAddressUnsupported:
	default:
		t.Fatalf("non-fixed diagnostic: %v", err)
	}
}

func messageDeleteObjectAt(t *testing.T, data []byte, path []string) map[string]json.RawMessage {
	t.Helper()
	fields, ok := decodeAuthTestObject(data)
	if !ok {
		t.Fatal("invalid synthetic base object")
	}
	if len(path) != 0 {
		return messageDeleteObjectAt(t, fields[path[0]], path[1:])
	}
	return fields
}

func messageDeleteInsertKey(t *testing.T, data []byte, path []string, key string, value json.RawMessage) []byte {
	t.Helper()
	if len(path) == 0 {
		encodedKey, _ := json.Marshal(key)
		prefix := append([]byte("{"), encodedKey...)
		prefix = append(prefix, ':')
		prefix = append(prefix, value...)
		prefix = append(prefix, ',')
		return append(prefix, data[1:]...)
	}
	fields := messageDeleteObjectAt(t, data, nil)
	fields[path[0]] = messageDeleteInsertKey(t, fields[path[0]], path[1:], key, value)
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}
