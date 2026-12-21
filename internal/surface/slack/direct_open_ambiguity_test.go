package slack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// Every mutation below is adversarial test input derived from a committed
// conversations.open capture, not an additional observation of Slack.
func TestDirectOpenAmbiguityRefusesCaseAliases(t *testing.T) {
	for _, name := range directOpenWireCaptures {
		capture := loadDirectOpenWireCapture(t, name)
		for _, field := range []struct {
			key     string
			nested  bool
			aliases []string // JSON spellings, including escaped and Unicode folds.
			value   json.RawMessage
		}{
			{"ok", false, []string{`"OK"`, `"Ok"`, `"oK"`, `"\u004fk"`}, json.RawMessage(`false`)},
			{"error", false, []string{`"ERROR"`, `"Error"`, `"\u0045rror"`}, json.RawMessage(`"synthetic-private-service-error"`)},
			{"channel", false, []string{`"CHANNEL"`, `"Channel"`, `"\u0043hannel"`}, json.RawMessage(`{"id":"synthetic-private-channel"}`)},
			{"no_op", false, []string{`"NO_OP"`, `"No_Op"`, `"\u004eo_op"`}, json.RawMessage(`true`)},
			{"already_open", false, []string{`"ALREADY_OPEN"`, `"Already_Open"`, `"\u0041lready_open"`}, json.RawMessage(`true`)},
			{"id", true, []string{`"ID"`, `"Id"`, `"\u0049d"`}, json.RawMessage(`"synthetic-private-channel"`)},
		} {
			for _, alias := range field.aliases {
				for _, mode := range []string{"alone", "before", "after"} {
					for _, identical := range []bool{false, true} {
						label := name + "/" + field.key + "/" + alias + "/" + mode
						if identical {
							label += "/identical"
						}
						t.Run(label, func(t *testing.T) {
							body := directOpenAmbiguityEdit(t, capture.result.Body, field.nested, func(fields map[string]json.RawMessage) []byte {
								// Successful captures have no error. Add one only
								// for the explicitly conflicting canonical-error case.
								canonical, present := fields[field.key]
								if !present {
									canonical = json.RawMessage(`"synthetic-canonical-service-error"`)
									fields[field.key] = canonical
								}
								value := field.value
								if identical {
									value = canonical
								}
								if mode == "alone" {
									delete(fields, field.key)
								}
								return directOpenAmbiguityAdd(t, fields, alias, value, mode == "before")
							})
							requireDirectOpenAmbiguityRefused(t, capture, body)
						})
					}
				}
			}
		}
	}
}

func TestDirectOpenAmbiguityKeepsDuplicatesAndFramingRefused(t *testing.T) {
	for _, name := range directOpenWireCaptures {
		capture := loadDirectOpenWireCapture(t, name)
		for _, key := range []string{"ok", "error", "channel", "no_op", "already_open", "id"} {
			for _, escaped := range []bool{false, true} {
				for _, first := range []bool{false, true} {
					body := directOpenAmbiguityEdit(t, capture.result.Body, key == "id", func(fields map[string]json.RawMessage) []byte {
						value, present := fields[key]
						if !present {
							value = json.RawMessage(`"synthetic-private-error"`)
							fields[key] = value
						}
						spelling := `"` + key + `"`
						if escaped {
							// Escape the first character without changing the key.
							spelling = fmt.Sprintf(`"\u%04x%s"`, key[0], key[1:])
						}
						return directOpenAmbiguityAdd(t, fields, spelling, value, first)
					})
					requireDirectOpenAmbiguityRefused(t, capture, body)
				}
			}
		}
		trimmed := bytes.TrimSpace(capture.result.Body)
		for _, body := range [][]byte{
			append(bytes.Clone(trimmed), []byte(` {}`)...),
			append(bytes.Clone(trimmed), []byte(` synthetic-private-tail`)...),
			trimmed[:len(trimmed)-1],
			append(append([]byte(`[`), trimmed...), ']'),
		} {
			requireDirectOpenAmbiguityRefused(t, capture, body)
		}
	}
}

func TestDirectOpenAmbiguityPreservesObservations(t *testing.T) {
	for _, name := range directOpenWireCaptures {
		capture := loadDirectOpenWireCapture(t, name)
		want := capture.resultFlags()
		want.Channel = capture.channel
		got, err := decodeDirectOpenResponse(capture.request(t), capture.result)
		if err != nil || got != want {
			t.Fatalf("%s unchanged: got %+v, %v; want %+v", name, got, err, want)
		}
		for _, id := range []string{capture.channel, "C-synthetic", "G-synthetic", "opaque-synthetic"} {
			// All combinations of absent/false/true flags remain observations,
			// never inferred person/workspace/direct-conversation evidence.
			flags := []directOpenWireFlag{{}, {Present: true}, {Present: true, Value: true}}
			for _, noOp := range flags {
				for _, alreadyOpen := range flags {
					body := directOpenWireMutate(t, capture.result.Body, func(top map[string]any) {
						channel := directOpenWireChannelObject(top)
						channel["id"] = id
						// These unread hints, near-names and aliases in opaque
						// metadata confer no identity and must remain harmless.
						channel["is_im"] = true
						top["user"] = "synthetic-unverified-person"
						top["workspace"] = "synthetic-unverified-workspace"
						top["okay"] = false
						top["response_metadata"] = map[string]any{"OK": false, "ID": "ignored"}
						for key, flag := range map[string]directOpenWireFlag{"no_op": noOp, "already_open": alreadyOpen} {
							delete(top, key)
							if flag.Present {
								top[key] = flag.Value
							}
						}
					})
					want := directOpenWireResult{Channel: id, NoOp: noOp, AlreadyOpen: alreadyOpen}
					got, err := decodeDirectOpenResponse(capture.request(t), directOpenHTTPResult{Status: http.StatusOK, Body: body})
					if err != nil || got != want {
						t.Fatalf("%s mutated observations: got %+v, %v; want %+v", name, got, err, want)
					}
				}
			}
		}
	}
}

// Edit either the captured top-level object or its channel object. RawMessage
// preserves the injected duplicate/escaped member instead of normalizing it.
func directOpenAmbiguityEdit(t *testing.T, body []byte, nested bool, edit func(map[string]json.RawMessage) []byte) []byte {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if !nested {
		return edit(fields)
	}
	var channel map[string]json.RawMessage
	if err := json.Unmarshal(fields["channel"], &channel); err != nil {
		t.Fatal(err)
	}
	fields["channel"] = edit(channel)
	return directOpenAmbiguityMarshal(t, fields)
}

func directOpenAmbiguityMarshal(t *testing.T, fields map[string]json.RawMessage) []byte {
	t.Helper()
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func directOpenAmbiguityAdd(t *testing.T, fields map[string]json.RawMessage, key string, value json.RawMessage, first bool) []byte {
	t.Helper()
	body := directOpenAmbiguityMarshal(t, fields)
	member := []byte(key + ":" + string(value))
	if len(fields) == 0 {
		return append(append([]byte{'{'}, member...), '}')
	}
	if first {
		return append(append(append([]byte{'{'}, member...), ','), body[1:]...)
	}
	return append(append(append(body[:len(body)-1], ','), member...), '}')
}

func requireDirectOpenAmbiguityRefused(t *testing.T, capture directOpenWireCapture, body []byte) {
	t.Helper()
	got, err := decodeDirectOpenResponse(capture.request(t), directOpenHTTPResult{Status: http.StatusOK, Body: body})
	// Exact singleton equality also rules out payload-bearing error wrappers:
	// no captured identity, service code, alias value or trailing text escapes.
	if got != (directOpenWireResult{}) || err != errDirectOpenMalformed {
		t.Fatalf("got %+v, %v; want zero result and the fixed malformed diagnostic", got, err)
	}
}
