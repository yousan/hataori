package slack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

const interactionFieldsCapture = "testdata/captures/person-2026-11-28/"

func interactionFieldsFrame(t *testing.T, record string) []byte {
	t.Helper()
	data, err := os.ReadFile(interactionFieldsCapture + record + "-envelope.json")
	if err != nil {
		t.Fatal(err)
	}
	var capture struct {
		Source string          `json:"source"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &capture); err != nil || capture.Source != "socket-receive" {
		t.Fatal("not a captured socket frame", err)
	}
	return capture.Body
}

// Every mutation below is synthetic, applied in memory to the committed frame.
func interactionFieldsSynthetic(t *testing.T, change func(map[string]any)) []byte {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(interactionFieldsFrame(t, "00031"), &body); err != nil {
		t.Fatal(err)
	}
	change(body)
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func interactionFieldsAt(body map[string]any, path string) map[string]any {
	if path == "" {
		return body
	}
	for _, key := range strings.Split(path, ".") {
		if key == "0" {
			body = body["actions"].([]any)[0].(map[string]any)
		} else {
			body = body[key].(map[string]any)
		}
	}
	return body
}

func TestInteractionFieldsCapturedButtons(t *testing.T) {
	var got []interactionFieldsFacts
	for _, c := range []struct{ record, ack, trigger, action, stamp string }{
		{"00031", "00000000-0000-0000-0000-000000000014", "opaque-10", "capture_twice", "1000000224.892057"},
		{"00034", "00000000-0000-0000-0000-000000000015", "opaque-11", "capture_twice", "1000000233.808489"},
		{"00037", "00000000-0000-0000-0000-000000000016", "opaque-12", "capture_late", "1000000251.333897"},
		{"00051", "00000000-0000-0000-0000-000000000016", "opaque-12", "capture_late", "1000000251.333897"},
	} {
		data := interactionFieldsFrame(t, c.record)
		facts, err := decodeInteractionFieldsWire(data)
		if err != nil {
			t.Fatalf("%s: %v", c.record, err)
		}
		want := interactionFieldsFacts{
			AckID: c.ack, Action: socketActionIdentity{Trigger: c.trigger, Block: "opaque-2", Action: c.action, Time: c.stamp},
			TeamID: "T0000000022", AppID: "A0000000001", UserID: "U0000000023",
			ChannelID: "C0000000005", MessageTS: "1000000000.527729", ThreadTS: "1000000000.527729", Value: "name-3",
		}
		if facts != want {
			t.Errorf("%s: got %+v, want %+v", c.record, facts, want)
		}
		env, err := decodeSocketEnvelope(data)
		if err != nil || facts.AckID != env.AckID || facts.Action != env.Action {
			t.Fatalf("%s: identities differ from the envelope codec: %v", c.record, err)
		}
		got = append(got, facts)
		for i := range data {
			data[i] = ' '
		}
		if facts != want {
			t.Fatal("facts alias input bytes")
		}
	}
	if got[0].Action == got[1].Action || got[0].AckID == got[1].AckID {
		t.Fatal("distinct captured clicks collapsed")
	}
	if got[2] != got[3] {
		t.Fatal("identical redelivery changed facts")
	}
}

func TestInteractionFieldsSyntheticClickedValueOnly(t *testing.T) {
	data := interactionFieldsSynthetic(t, func(b map[string]any) {
		// The captures have equal button values. Give both message buttons
		// different decoys, keeping actions[0].value as the only source.
		message := interactionFieldsAt(b, "payload.message")
		buttons := message["blocks"].([]any)[0].(map[string]any)["elements"].([]any)
		buttons[0].(map[string]any)["value"] = "synthetic-same-button-decoy"
		buttons[1].(map[string]any)["value"] = "synthetic-other-button-decoy"
		interactionFieldsAt(b, "payload.0")["value"] = "synthetic-clicked-<&amp;>-日本語\n"
	})
	facts, err := decodeInteractionFieldsWire(data)
	if err != nil || facts.Value != "synthetic-clicked-<&amp;>-日本語\n" {
		t.Fatalf("clicked value was replaced or formatted: %+v, %v", facts, err)
	}
}

func TestInteractionFieldsSyntheticUnicode(t *testing.T) {
	const marker = "synthetic-value-marker"
	base := interactionFieldsSynthetic(t, func(b map[string]any) {
		interactionFieldsAt(b, "payload.0")["value"] = marker
	})
	for _, c := range []struct{ wire, want string }{
		{`"\ud83d\ude00"`, "😀"},
		{`"\uD83D\uDE00"`, "😀"},
		{`"\\ud800"`, `\ud800`},
		{`"\ufffd"`, "�"},
		{`"日本語"`, "日本語"},
	} {
		t.Run(c.wire, func(t *testing.T) {
			data := bytes.Replace(base, []byte(`"`+marker+`"`), []byte(c.wire), 1)
			facts, err := decodeInteractionFieldsWire(data)
			if err != nil || facts.Value != c.want {
				t.Fatalf("valid Unicode value changed: %q, %v", facts.Value, err)
			}
		})
	}
	for _, wire := range []string{`"\ud800"`, `"\udfff"`, `"\ud800\u0041"`, `"\ud800x"`, `"\ud800\\udc00"`, "\"\xff\""} {
		t.Run(wire, func(t *testing.T) {
			interactionFieldsReject(t, bytes.Replace(base, []byte(`"`+marker+`"`), []byte(wire), 1))
		})
	}
	// The same replacement risk affects identities, including both matching
	// target references. Replacing all occurrences must not hide the damage.
	for _, identity := range []string{"C0000000005", "U0000000023", "opaque-10", "00000000-0000-0000-0000-000000000014"} {
		for _, invalid := range []string{`"\ud800"`, "\"\xff\""} {
			interactionFieldsReject(t, bytes.ReplaceAll(base, []byte(`"`+identity+`"`), []byte(invalid)))
		}
	}
}

func TestInteractionFieldsSyntheticTargetReferences(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(map[string]any)
		root   string
	}{
		{"channel post", func(b map[string]any) {
			delete(interactionFieldsAt(b, "payload.container"), "thread_ts")
			delete(interactionFieldsAt(b, "payload.message"), "thread_ts")
		}, ""},
		{"container root only", func(b map[string]any) { delete(interactionFieldsAt(b, "payload.message"), "thread_ts") }, "1000000000.527729"},
		{"message root only", func(b map[string]any) { delete(interactionFieldsAt(b, "payload.container"), "thread_ts") }, "1000000000.527729"},
		{"reply", func(b map[string]any) {
			interactionFieldsAt(b, "payload.container")["message_ts"] = "1000000180.267269"
			interactionFieldsAt(b, "payload.message")["ts"] = "1000000180.267269"
		}, "1000000000.527729"},
		{"message channel agrees", func(b map[string]any) { interactionFieldsAt(b, "payload.message")["channel"] = "C0000000005" }, "1000000000.527729"},
		{"author fields are not click identity", func(b map[string]any) {
			interactionFieldsAt(b, "payload.user")["team_id"] = "synthetic-user-team"
			message := interactionFieldsAt(b, "payload.message")
			message["team"], message["app_id"], message["user"] = "synthetic-author-team", "synthetic-author-app", "synthetic-author-user"
		}, "1000000000.527729"},
	} {
		t.Run(c.name, func(t *testing.T) {
			facts, err := decodeInteractionFieldsWire(interactionFieldsSynthetic(t, c.change))
			if err != nil || facts.ThreadTS != c.root || facts.UserID != "U0000000023" || facts.TeamID != "T0000000022" || facts.AppID != "A0000000001" {
				t.Fatalf("incorrect observed target/user: %+v, %v", facts, err)
			}
			if c.name == "reply" && facts.MessageTS != "1000000180.267269" {
				t.Fatal("reply was replaced by its root")
			}
		})
	}
}

func interactionFieldsReject(t *testing.T, data []byte) {
	t.Helper()
	facts, err := decodeInteractionFieldsWire(data)
	if err == nil || facts != (interactionFieldsFacts{}) {
		t.Fatalf("wanted failure with zero facts, got %+v, %v", facts, err)
	}
	for _, secret := range []string{socketSecretToken, socketSecretURL, socketSecretText, "opaque-", "1000000", "C000000", "T000000"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatal("error contains payload data")
		}
	}
}

func TestInteractionFieldsSyntheticConflictingTargets(t *testing.T) {
	for _, c := range []struct{ path, key, value string }{
		{"payload.container", "channel_id", "synthetic-other-channel"},
		{"payload.channel", "id", "synthetic-other-channel"},
		{"payload.message", "channel", "synthetic-other-channel"},
		{"payload.container", "message_ts", "1000000180.267269"},
		{"payload.message", "ts", "1000000180.267269"},
		{"payload.container", "message_ts", "1000000000.5277290"},
		{"payload.message", "thread_ts", "1000000180.267269"},
		{"payload.container", "thread_ts", "1000000180.267269"},
		{"payload.message", "thread_ts", "1000000000.5277290"},
	} {
		t.Run(c.path+"/"+c.key+"/"+c.value, func(t *testing.T) {
			interactionFieldsReject(t, interactionFieldsSynthetic(t, func(b map[string]any) {
				interactionFieldsAt(b, c.path)[c.key] = c.value
			}))
		})
	}
}

func TestInteractionFieldsSyntheticIdentityFields(t *testing.T) {
	for _, field := range []struct{ path, key string }{
		{"", "type"}, {"", "envelope_id"}, {"", "payload"},
		{"payload", "type"}, {"payload", "api_app_id"}, {"payload", "trigger_id"}, {"payload", "actions"},
		{"payload", "team"}, {"payload", "user"}, {"payload", "channel"}, {"payload", "container"}, {"payload", "message"},
		{"payload.team", "id"}, {"payload.user", "id"}, {"payload.channel", "id"},
		{"payload.container", "type"}, {"payload.container", "channel_id"}, {"payload.container", "message_ts"},
		{"payload.message", "type"}, {"payload.message", "ts"},
		{"payload.0", "type"}, {"payload.0", "block_id"}, {"payload.0", "action_id"}, {"payload.0", "action_ts"}, {"payload.0", "value"},
		// Optional target references must still be exact, unique strings.
		{"payload.container", "thread_ts"}, {"payload.message", "thread_ts"}, {"payload.message", "channel"},
	} {
		variants := []string{"empty", "null", "number", "bool", "array", "object", "alias only", "alias alongside", "duplicate", "escaped duplicate"}
		if field.key != "thread_ts" && !(field.path == "payload.message" && field.key == "channel") {
			variants = append(variants, "missing")
		}
		for _, variant := range variants {
			t.Run(field.path+"/"+field.key+"/"+variant, func(t *testing.T) {
				data := interactionFieldsSynthetic(t, func(b map[string]any) {
					parent := interactionFieldsAt(b, field.path)
					if field.path == "payload.message" && field.key == "channel" {
						parent["channel"] = "C0000000005"
					}
					value := parent[field.key]
					switch variant {
					case "missing":
						delete(parent, field.key)
					case "empty":
						parent[field.key] = ""
					case "null":
						parent[field.key] = nil
					case "number":
						parent[field.key] = 1
					case "bool":
						parent[field.key] = false
					case "array":
						parent[field.key] = []any{}
					case "object":
						parent[field.key] = map[string]any{}
					case "alias only", "alias alongside":
						parent[strings.ToUpper(field.key)] = value
						if variant == "alias only" {
							delete(parent, field.key)
						}
					case "duplicate", "escaped duplicate":
						encoded, err := json.Marshal(parent)
						if err != nil {
							t.Fatal(err)
						}
						key := `"` + field.key + `"`
						alias := key
						if variant == "escaped duplicate" {
							alias = fmt.Sprintf(`"\u%04x%s"`, field.key[0], field.key[1:])
						}
						// A RawMessage preserves both keys through the outer marshal.
						raw := append([]byte("{"+alias+`:null,`), encoded[1:]...)
						for k := range parent {
							delete(parent, k)
						}
						// Replace this object at its parent, including actions[0].
						if field.path == "" {
							b["synthetic_raw_frame"] = json.RawMessage(raw)
						} else if field.path == "payload.0" {
							interactionFieldsAt(b, "payload")["actions"].([]any)[0] = json.RawMessage(raw)
						} else {
							prefix, last, _ := strings.Cut(field.path, ".")
							if last == "" {
								b[prefix] = json.RawMessage(raw)
							} else {
								interactionFieldsAt(b, prefix)[last] = json.RawMessage(raw)
							}
						}
					}
				})
				if field.path == "" && strings.Contains(variant, "duplicate") {
					var wrapper map[string]json.RawMessage
					if err := json.Unmarshal(data, &wrapper); err != nil {
						t.Fatal(err)
					}
					data = wrapper["synthetic_raw_frame"]
				}
				interactionFieldsReject(t, data)
			})
		}
	}
}

func TestInteractionFieldsSyntheticUnsupportedAndMalformed(t *testing.T) {
	for name, change := range map[string]func(map[string]any){
		"other payload":  func(b map[string]any) { interactionFieldsAt(b, "payload")["type"] = "view_submission" },
		"view container": func(b map[string]any) { interactionFieldsAt(b, "payload.container")["type"] = "view" },
		"other message":  func(b map[string]any) { interactionFieldsAt(b, "payload.message")["type"] = "other" },
		"select action":  func(b map[string]any) { interactionFieldsAt(b, "payload.0")["type"] = "static_select" },
		"multiple actions": func(b map[string]any) {
			p := interactionFieldsAt(b, "payload")
			p["actions"] = append(p["actions"].([]any), interactionFieldsAt(b, "payload.0"))
		},
		"action null": func(b map[string]any) { interactionFieldsAt(b, "payload")["actions"] = []any{nil} },
		"zero message stamp": func(b map[string]any) {
			interactionFieldsAt(b, "payload.message")["ts"] = "0.0"
			interactionFieldsAt(b, "payload.container")["message_ts"] = "0.0"
		},
		"malformed message stamp": func(b map[string]any) {
			interactionFieldsAt(b, "payload.message")["ts"] = "not-a-stamp"
			interactionFieldsAt(b, "payload.container")["message_ts"] = "not-a-stamp"
		},
		"malformed root":        func(b map[string]any) { interactionFieldsAt(b, "payload.message")["thread_ts"] = "not-a-stamp" },
		"zero root":             func(b map[string]any) { interactionFieldsAt(b, "payload.message")["thread_ts"] = "0.0" },
		"malformed action time": func(b map[string]any) { interactionFieldsAt(b, "payload.0")["action_ts"] = "not-a-stamp" },
	} {
		t.Run(name, func(t *testing.T) { interactionFieldsReject(t, interactionFieldsSynthetic(t, change)) })
	}
	base := interactionFieldsFrame(t, "00031")
	for _, data := range [][]byte{nil, []byte("null"), []byte("[]"), base[:len(base)-1], append(bytes.Clone(base), []byte(" {}")...)} {
		interactionFieldsReject(t, data)
	}
	interactionFieldsReject(t, interactionFieldsFrame(t, "00005")) // captured hello
	interactionFieldsReject(t, interactionFieldsFrame(t, "00054")) // captured events_api
}

func TestInteractionFieldsSyntheticSecretsStayOut(t *testing.T) {
	data := interactionFieldsSynthetic(t, func(b map[string]any) {
		p := interactionFieldsAt(b, "payload")
		p["token"], p["response_url"] = socketSecretToken, socketSecretURL
		interactionFieldsAt(b, "payload.message")["text"] = socketSecretText
	})
	facts, err := decodeInteractionFieldsWire(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{socketSecretToken, socketSecretURL, socketSecretText} {
		if strings.Contains(fmt.Sprintf("%+v", facts), secret) {
			t.Fatal("facts contain unrelated payload data")
		}
	}
	var b map[string]any
	if err := json.Unmarshal(data, &b); err != nil {
		t.Fatal(err)
	}
	interactionFieldsAt(b, "payload.container")["channel_id"] = "synthetic-conflict"
	bad, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	interactionFieldsReject(t, bad)
}
