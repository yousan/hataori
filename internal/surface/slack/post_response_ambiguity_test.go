package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// Every body below is an explicitly adversarial in-memory mutation of a
// committed chat.postMessage capture, not another service recording. Keys
// that differ only in case are distinct JSON keys, so json.Marshal keeps
// both; duplicate keys are spliced into the raw bytes instead, because a map
// round trip would erase them.

const (
	postAmbiguityChannel = "bot-2026-11-28/00012-post-metadata.json"
	postAmbiguityReply   = "bot-2026-11-28/00015-post-thread-0.json"
	// postAmbiguitySecret stands for provider detail an alias might carry.
	postAmbiguitySecret = "private-provider-detail"
)

// postAmbiguityFields reads a capture body as raw members, so values stay
// byte for byte as captured.
func postAmbiguityFields(t *testing.T, body []byte) map[string]json.RawMessage {
	t.Helper()
	fields, ok := postAckObject(body)
	if !ok {
		t.Fatal("capture body is not one unambiguous object")
	}
	return fields
}

func postAmbiguityEncode(t *testing.T, fields map[string]json.RawMessage) []byte {
	t.Helper()
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// postAmbiguitySplice adds one raw member to an object's raw bytes, as its
// first or last member, leaving every other byte unchanged.
func postAmbiguitySplice(t *testing.T, object []byte, key string, value []byte, first bool) []byte {
	t.Helper()
	object = bytes.TrimSpace(object)
	if len(object) < 2 || object[0] != '{' || object[len(object)-1] != '}' {
		t.Fatal("splice requires an object")
	}
	member := append([]byte(key+":"), value...)
	if first {
		return append(append(append([]byte{'{'}, member...), ','), object[1:]...)
	}
	return append(append(append(bytes.Clone(object[:len(object)-1]), ','), member...), '}')
}

// postAmbiguityVariants are case aliases of key: upper case, title case and,
// where key holds an s or a k, a Unicode fold (U+017F, U+212A) that
// strings.EqualFold and case-folding JSON readers equate with it.
func postAmbiguityVariants(key string) []string {
	variants := []string{strings.ToUpper(key), strings.ToUpper(key[:1]) + key[1:]}
	if i := strings.IndexAny(key, "sk"); i >= 0 {
		fold := map[byte]string{'s': "ſ", 'k': "K"}[key[i]]
		variants = append(variants, key[:i]+fold+key[i+1:])
	}
	return variants
}

// postAmbiguityIdentity is the value an alias carries when it repeats the
// canonical identity: the copy that would otherwise pass unnoticed.
func postAmbiguityIdentity(c postAckCapture, key string) []byte {
	switch key {
	case "ok":
		return []byte("true")
	case "channel":
		return []byte(`"` + c.pending.Channel + `"`)
	case "thread_ts":
		if c.pending.Thread != "" {
			return []byte(`"` + c.pending.Thread + `"`)
		}
		return []byte(`"1000000001.000001"`)
	}
	return []byte(`"` + postAmbiguitySecret + `"`)
}

// TestPostAckAmbiguousCapturesStillAccepted: the unchanged captures, and the
// captures with unrelated or merely similar fields, keep their exact pending
// reference, so the refusals below are about the aliases alone.
func TestPostAckAmbiguousCapturesStillAccepted(t *testing.T) {
	for _, file := range []string{postAmbiguityChannel, postAmbiguityReply, "formats-2026-11-28/00030-format-thread-buttons.json"} {
		c := loadPostAckCapture(t, file)
		want, err := decodePostAcknowledgement(c.pending, c.result)
		if err != nil || want.Conv != c.pending || want.ID == "" {
			t.Fatalf("%s unchanged: got %+v, %v", file, want, err)
		}
		fields := postAmbiguityFields(t, c.result.Body)
		message := postAmbiguityFields(t, fields["message"])
		for label, body := range map[string][]byte{
			"unrelated top-level fields": postAmbiguitySplice(t, postAmbiguitySplice(t, c.result.Body,
				`"response_metadata"`, []byte(`{"warnings":["superfluous_charset"]}`), false), `"warning"`, []byte(`"superfluous_charset"`), true),
			"names that only resemble read keys": postAmbiguitySplice(t, postAmbiguitySplice(t, c.result.Body,
				`"okay"`, []byte("false"), true), `"tss"`, []byte(`"1000000001.000001"`), false),
			"case aliases of unread message fields": func() []byte {
				m := postAmbiguitySplice(t, postAmbiguitySplice(t, fields["message"], `"TEXT"`, []byte(`"other"`), true), `"User"`, message["user"], false)
				return postAmbiguityEncode(t, postAmbiguityWith(fields, "message", m))
			}(),
		} {
			got, err := decodePostAcknowledgement(c.pending, postHTTPResult{Status: http.StatusOK, Body: body})
			if err != nil || got != want {
				t.Fatalf("%s %s: got %+v, %v; want %+v", file, label, got, err, want)
			}
		}
	}
}

// postAmbiguityWith returns a copy of fields with key set to value.
func postAmbiguityWith(fields map[string]json.RawMessage, key string, value []byte) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(fields)+1)
	for k, v := range fields {
		out[k] = v
	}
	out[key] = value
	return out
}

// Regression for #2847: a case alias of any field the decoder reads at the
// top level refuses the acknowledgement, whether it stands beside the
// canonical key or replaces it. Without the alias check, the "beside" cases
// that repeat the identity, an alias of an absent optional key and an alias
// replacing an optional key are all accepted.
func TestPostAckRefusesTopLevelCaseAliases(t *testing.T) {
	for _, file := range []string{postAmbiguityChannel, postAmbiguityReply} {
		c := loadPostAckCapture(t, file)
		fields := postAmbiguityFields(t, c.result.Body)
		for _, key := range postAckTopFields {
			for _, alias := range postAmbiguityVariants(key) {
				value, present := fields[key]
				if !present {
					value = postAmbiguityIdentity(c, key)
				}
				beside := postAmbiguityWith(fields, alias, value)
				if key == "thread_ts" && c.pending.Thread != "" {
					beside["thread_ts"] = value
				}
				label := fmt.Sprintf("%s %s beside canonical", file, alias)
				requirePostAckAmbiguous(t, label, c, postAmbiguityEncode(t, beside))

				if present {
					alone := postAmbiguityWith(fields, alias, value)
					delete(alone, key)
					requirePostAckAmbiguous(t, fmt.Sprintf("%s %s alone", file, alias), c, postAmbiguityEncode(t, alone))
				}
				// An escaped spelling decodes to the same alias.
				escaped := fmt.Sprintf(`"\u%04x%s"`, []rune(alias)[0], string([]rune(alias)[1:]))
				spliced := postAmbiguitySplice(t, c.result.Body, escaped, value, true)
				requirePostAckAmbiguous(t, fmt.Sprintf("%s escaped %s", file, alias), c, spliced)
			}
		}
	}
}

// Regression for #2847: the same holds for the message echo's identity
// fields, which confirm the posted ts, the channel and the thread root.
func TestPostAckRefusesMessageIdentityCaseAliases(t *testing.T) {
	for _, file := range []string{postAmbiguityChannel, postAmbiguityReply} {
		c := loadPostAckCapture(t, file)
		fields := postAmbiguityFields(t, c.result.Body)
		message := postAmbiguityFields(t, fields["message"])
		for _, key := range postAckMessageFields {
			value, present := message[key]
			if !present {
				// Absent from the capture's echo: repeat the agreeing identity,
				// labelled as an adversarial addition, not a captured fact.
				value = map[string][]byte{"ts": fields["ts"], "channel": fields["channel"]}[key]
				if key == "thread_ts" {
					value = postAmbiguityIdentity(c, key)
				}
			}
			for _, alias := range postAmbiguityVariants(key) {
				beside := postAmbiguityWith(message, alias, value)
				requirePostAckAmbiguous(t, fmt.Sprintf("%s message %s beside canonical", file, alias), c,
					postAmbiguityEncode(t, postAmbiguityWith(fields, "message", postAmbiguityEncode(t, beside))))
				if present {
					alone := postAmbiguityWith(message, alias, value)
					delete(alone, key)
					requirePostAckAmbiguous(t, fmt.Sprintf("%s message %s alone", file, alias), c,
						postAmbiguityEncode(t, postAmbiguityWith(fields, "message", postAmbiguityEncode(t, alone))))
				}
			}
		}
	}
}

// Duplicate keys, plain or escaped, at either level and in either order,
// still refuse after the alias check was added.
func TestPostAckAmbiguousDuplicatesStillRefused(t *testing.T) {
	for _, file := range []string{postAmbiguityChannel, postAmbiguityReply} {
		c := loadPostAckCapture(t, file)
		fields := postAmbiguityFields(t, c.result.Body)
		message := postAmbiguityFields(t, fields["message"])
		for _, first := range []bool{true, false} {
			for _, key := range postAckTopFields {
				value, present := fields[key]
				if !present {
					continue
				}
				escaped := fmt.Sprintf(`"\u%04x%s"`, key[0], key[1:])
				for label, name := range map[string]string{"duplicate": `"` + key + `"`, "escaped duplicate": escaped} {
					body := postAmbiguitySplice(t, c.result.Body, name, value, first)
					requirePostAckAmbiguous(t, fmt.Sprintf("%s %s %s first=%t", file, label, key, first), c, body)
				}
			}
			for _, key := range postAckMessageFields {
				value, present := message[key]
				if !present {
					continue
				}
				escaped := fmt.Sprintf(`"\u%04x%s"`, key[0], key[1:])
				for label, name := range map[string]string{"duplicate": `"` + key + `"`, "escaped duplicate": escaped} {
					m := postAmbiguitySplice(t, fields["message"], name, value, first)
					body := postAmbiguityEncode(t, postAmbiguityWith(fields, "message", m))
					requirePostAckAmbiguous(t, fmt.Sprintf("%s message %s %s first=%t", file, label, key, first), c, body)
				}
			}
		}
	}
}

// requirePostAckAmbiguous checks one ambiguous body refuses with no reference
// and an error that echoes nothing from the response or the pending target.
func requirePostAckAmbiguous(t *testing.T, label string, c postAckCapture, body []byte) {
	t.Helper()
	ref, err := decodePostAcknowledgement(c.pending, postHTTPResult{Status: http.StatusOK, Body: body})
	if err == nil || ref != (surface.MessageRef{}) {
		t.Fatalf("%s: got %+v, %v; want no reference and an error", label, ref, err)
	}
	if !errors.Is(err, errPostAckMalformed) && !errors.Is(err, errPostAckRejected) {
		t.Fatalf("%s: error %v is neither malformed nor rejected", label, err)
	}
	fields := postAmbiguityFields(t, c.result.Body)
	leaks := []string{postAmbiguitySecret, postAckCapturedText, c.pending.Channel, c.pending.Thread, strings.Trim(string(fields["ts"]), `"`)}
	for _, leak := range leaks {
		if leak != "" && strings.Contains(err.Error(), leak) {
			t.Fatalf("%s: error %q echoes %q", label, err, leak)
		}
	}
}

// Through exchangePost, an ambiguous acknowledgement stays uncertain: one
// exchange, no accepted result, and an error with no payload, target or ID.
func TestPostExchangeAmbiguousAcknowledgementStaysUncertain(t *testing.T) {
	for _, file := range []string{postAmbiguityChannel, postAmbiguityReply} {
		c := loadPostAckCapture(t, file)
		fields := postAmbiguityFields(t, c.result.Body)
		message := postAmbiguityFields(t, fields["message"])
		ts := strings.Trim(string(fields["ts"]), `"`)
		for label, body := range map[string][]byte{
			"top-level TS beside ts":      postAmbiguityEncode(t, postAmbiguityWith(fields, "TS", []byte(`"1000000001.000001"`))),
			"top-level Ok beside ok":      postAmbiguityEncode(t, postAmbiguityWith(fields, "Ok", []byte("false"))),
			"top-level Error beside ok":   postAmbiguityEncode(t, postAmbiguityWith(fields, "Error", []byte(`"`+postAmbiguitySecret+`"`))),
			"message Thread_ts in echo":   postAmbiguityEncode(t, postAmbiguityWith(fields, "message", postAmbiguityEncode(t, postAmbiguityWith(message, "Thread_ts", []byte(`"1000000001.000001"`))))),
			"escaped duplicate top ts":    postAmbiguitySplice(t, c.result.Body, `"ts"`, fields["ts"], false),
			"escaped CHANNEL alias first": postAmbiguitySplice(t, c.result.Body, `"CHANNEL"`, fields["channel"], true),
		} {
			t.Run(file+"/"+label, func(t *testing.T) {
				f := &exchangeFake{answers: []func(context.Context) postHTTPResult{
					answer(postHTTPResult{Status: http.StatusOK, Body: body}),
				}}
				got, err := exchangePost(context.Background(), f.exchange, c.pending, "outbox-1",
					exchangeContent(t, c.pending, postAckCapturedText+" body", "outbox-1"))
				if err == nil || got.Accepted || got != (deliveryResult{}) || len(f.bodies) != 1 {
					t.Fatalf("got %+v, %v after %d exchanges; want no acceptance after one", got, err, len(f.bodies))
				}
				if !errors.Is(err, errPostAckMalformed) && !errors.Is(err, errPostAckRejected) {
					t.Fatalf("error %v is not an uncertain acknowledgement", err)
				}
				requireNoLeak(t, label, err, "outbox-1", c.pending.Channel, c.pending.Thread, ts, postAmbiguitySecret, "1000000001.000001")
			})
		}
	}
}
