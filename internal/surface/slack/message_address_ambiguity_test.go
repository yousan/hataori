package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

type messageAddressAmbiguityCapture struct {
	name string
	in   messageAddressWireInput
	data []byte
	path []string
}

func messageAddressAmbiguityCaptures(t *testing.T) []messageAddressAmbiguityCapture {
	t.Helper()
	var captures []messageAddressAmbiguityCapture
	for _, file := range []string{"00009-envelope.json", "00012-envelope.json", "00015-envelope.json",
		"00018-envelope.json", "00023-envelope.json", "00028-envelope.json"} {
		workspace, data := messageAddressEnvelope(t, file)
		in := messageAddressWireInput{Workspace: workspace}
		captures = append(captures, messageAddressAmbiguityCapture{name: file, in: in, data: data})
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"message", "previous_message", "root"} {
			if _, present := fields[key]; present {
				captures = append(captures, messageAddressAmbiguityCapture{
					name: file + "/" + key, in: in, data: data, path: []string{key},
				})
			}
		}
	}
	channel, _, team, messages := messageAddressReplies(t)
	for i, data := range messages {
		captures = append(captures, messageAddressAmbiguityCapture{
			name: fmt.Sprintf("captured-replies/%d", i),
			in:   messageAddressWireInput{Workspace: team, Channel: channel}, data: data,
		})
	}
	return captures
}

// Mutations below are adversarial edits of committed real captures. Raw
// members are inserted only after marshaling, so duplicates survive the helper.
func messageAddressAmbiguityObject(t *testing.T, data []byte, path []string, change func([]byte) []byte) []byte {
	t.Helper()
	if len(path) == 0 {
		return change(bytes.TrimSpace(data))
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	child, present := fields[path[0]]
	if !present {
		t.Fatalf("capture has no %s object", path[0])
	}
	fields[path[0]] = messageAddressAmbiguityObject(t, child, path[1:], change)
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func messageAddressAmbiguityPrepend(object []byte, members string) []byte {
	return append([]byte("{"+members+","), object[1:]...)
}

func messageAddressAmbiguityRefused(t *testing.T, in messageAddressWireInput, data []byte) {
	t.Helper()
	got, err := decodeMessageAddressWire(in, data)
	if !errors.Is(err, errMessageAddressMalformed) || got != (messageAddressFacts{}) {
		t.Fatalf("mutated capture returned facts or wrong diagnostic: %+v, %v", got, err)
	}
	if err.Error() != errMessageAddressMalformed.Error() {
		t.Fatalf("diagnostic contains payload data: %q", err)
	}
}

func TestMessageAddressWireCaptureMemberAmbiguityMutations(t *testing.T) {
	for _, capture := range messageAddressAmbiguityCaptures(t) {
		t.Run(capture.name, func(t *testing.T) {
			if _, err := decodeMessageAddressWire(capture.in, capture.data); err != nil {
				t.Fatalf("unchanged capture refused: %v", err)
			}
			messageAddressAmbiguityObject(t, capture.data, capture.path, func(object []byte) []byte {
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(object, &fields); err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"type", "subtype", "channel", "channel_type", "ts", "thread_ts",
					"deleted_ts", "message", "previous_message", "root"} {
					value, present := fields[key]
					if !present {
						continue
					}
					// A contradictory first string/object is overwritten by the
					// original under the old last-key behavior. Identical values
					// are ambiguous too, including escaped key spellings.
					conflict := `"adversarial-address-marker"`
					if bytes.HasPrefix(value, []byte("{")) {
						conflict = `{}`
					}
					escapedKey := fmt.Sprintf(`"\u%04x%s"`, key[0], key[1:])
					mutations := []struct {
						name    string
						members string
					}{
						{"duplicate-identical", fmt.Sprintf("%q:%s", key, value)},
						{"duplicate-conflicting-first", fmt.Sprintf("%q:%s", key, conflict)},
						{"escaped-duplicate", escapedKey + ":" + string(value)},
						{"case-alias-before-canonical", fmt.Sprintf("%q:%s", strings.ToUpper(key), conflict)},
					}
					for _, mutation := range mutations {
						t.Run(key+"/"+mutation.name, func(t *testing.T) {
							data := messageAddressAmbiguityObject(t, capture.data, capture.path, func(object []byte) []byte {
								return messageAddressAmbiguityPrepend(object, mutation.members)
							})
							messageAddressAmbiguityRefused(t, capture.in, data)
						})
					}
					for _, alias := range []string{strings.ToUpper(key), strings.Replace(key, "s", "ſ", 1)} {
						if alias == key {
							continue
						}
						t.Run(key+"/alias-only/"+alias, func(t *testing.T) {
							data := messageAddressAmbiguityObject(t, capture.data, capture.path, func(object []byte) []byte {
								var renamed map[string]json.RawMessage
								if err := json.Unmarshal(object, &renamed); err != nil {
									t.Fatal(err)
								}
								delete(renamed, key)
								renamed[alias] = value
								out, err := json.Marshal(renamed)
								if err != nil {
									t.Fatal(err)
								}
								return out
							})
							messageAddressAmbiguityRefused(t, capture.in, data)
						})
					}
				}
				return object
			})
		})
	}
}

func TestMessageAddressWireCaptureUTF8Mutations(t *testing.T) {
	for _, capture := range messageAddressAmbiguityCaptures(t) {
		t.Run(capture.name, func(t *testing.T) {
			for _, invalid := range [][]byte{{0xff}, {0xc0, 0xaf}, {0xed, 0xa0, 0x80}, {0xe2, 0x82}} {
				for _, member := range []string{
					`"opaque":"` + string(invalid) + `"`,
					`"opaque` + string(invalid) + `":true`,
				} {
					data := messageAddressAmbiguityObject(t, capture.data, capture.path, func(object []byte) []byte {
						return messageAddressAmbiguityPrepend(object, member)
					})
					messageAddressAmbiguityRefused(t, capture.in, data)
				}
			}
		})
	}
	workspace, data := messageAddressEnvelope(t, "00009-envelope.json")
	// An invalid byte in the actual channel must not become a replacement
	// rune in returned facts, even when no trusted channel was supplied.
	data = bytes.Replace(data, []byte(messageAddressCapturedChannel), []byte("channel-\xff"), 1)
	messageAddressAmbiguityRefused(t, messageAddressWireInput{Workspace: workspace}, data)
}

func TestMessageAddressWireCaptureOpaqueMutationsKeepFacts(t *testing.T) {
	for _, capture := range messageAddressAmbiguityCaptures(t) {
		t.Run(capture.name, func(t *testing.T) {
			// Normalized caller context deliberately differs from the
			// captured author's team. Wire metadata never supplies it.
			in := capture.in
			in.Workspace = "normalized-caller-workspace"
			want, err := decodeMessageAddressWire(in, capture.data)
			if err != nil {
				t.Fatal(err)
			}
			data := messageAddressAmbiguityObject(t, capture.data, capture.path, func(object []byte) []byte {
				return messageAddressAmbiguityPrepend(object,
					`"user":null,"user":{"permission":true},"team":"opaque-team",`+
						`"text":"opaque","bot_profile":{"TS":"ignored","ts":1,"ts":2},`+
						`"opaque":{"channel":"ignored","channel":"also ignored","root":null}`)
			})
			got, err := decodeMessageAddressWire(in, data)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("opaque fields changed address facts: %+v, %v; want %+v", got, err, want)
			}
		})
	}
}
