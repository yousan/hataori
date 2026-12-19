package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// All bodies below are explicitly adversarial in-memory mutations of the
// committed update/delete captures loaded by loadMutationCapture. They are
// not additional service recordings. Keep duplicate keys in the raw bytes:
// a map round trip would erase the ambiguity this regression exercises.
func mutationAddMember(t *testing.T, body []byte, key string, value []byte, first bool) []byte {
	t.Helper()
	body = bytes.TrimSpace(body)
	if len(body) < 2 || body[0] != '{' || body[len(body)-1] != '}' {
		t.Fatal("capture mutation requires an object")
	}
	member := append([]byte(key+":"), value...)
	if first {
		return append(append(append([]byte{'{'}, member...), ','), body[1:]...)
	}
	return append(append(append(bytes.Clone(body[:len(body)-1]), ','), member...), '}')
}

func mutationReplaceMessage(t *testing.T, body, message []byte) []byte {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	fields["message"] = message
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMutationResponseAmbiguousMembers(t *testing.T) {
	for _, capture := range []string{captureUpdate, captureDelete1, captureDelete2} {
		t.Run(capture, func(t *testing.T) {
			c := loadMutationCapture(t, capture)
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(c.resp.body, &fields); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"ok", "channel", "ts", "error", "message"} {
				value, present := fields[key]
				if !present {
					continue
				}
				for _, first := range []bool{true, false} {
					// Identical copies are still ambiguous; contradictory copies
					// precede and follow the valid captured value to cover both orders.
					for label, duplicate := range map[string][]byte{
						"identical": value,
						"conflict":  []byte("null"),
					} {
						t.Run(fmt.Sprintf("%s/%s/first=%t", key, label, first), func(t *testing.T) {
							resp := c.resp
							resp.body = mutationAddMember(t, resp.body, `"`+key+`"`, duplicate, first)
							requireNotApplied(t, label, c.req, resp)
						})
					}
					// Escapes must be resolved before detecting duplicate keys.
					escaped := fmt.Sprintf(`"\u%04x%s"`, key[0], key[1:])
					resp := c.resp
					resp.body = mutationAddMember(t, resp.body, escaped, value, first)
					requireNotApplied(t, "escaped duplicate "+key, c.req, resp)
				}
			}
			// Refuse variants both beside a canonical key and on their own.
			// Absent fields matter too: ERROR must not hide an error on success,
			// nor may Channel hide contradictory evidence on a gone response.
			for _, key := range []string{"ok", "channel", "ts", "error", "message", "thread_ts"} {
				for _, variant := range []string{strings.ToUpper(key), strings.ToUpper(key[:1]) + key[1:]} {
					resp := c.resp
					resp.body = mutationAddMember(t, resp.body, `"`+variant+`"`, []byte(`"private-provider-detail"`), true)
					requireNotApplied(t, "case alias "+variant, c.req, resp, "private-provider-detail")
					if _, present := fields[key]; present {
						resp.body = bytes.Replace(c.resp.body, []byte(`"`+key+`":`), []byte(`"`+variant+`":`), 1)
						requireNotApplied(t, "case replacement "+variant, c.req, resp)
					}
				}
			}
		})
	}
}

func TestMutationResponseAmbiguousUpdatedMessage(t *testing.T) {
	c := loadMutationCapture(t, captureUpdate)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(c.resp.body, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"channel", "ts", "thread_ts"} {
		message := fields["message"]
		// channel and ts are absent in the capture's nested object; adding
		// them here is an adversarial mutation, not a captured identity fact.
		if key != "thread_ts" {
			message = mutationAddMember(t, message, `"`+key+`"`, fields[key], false)
		}
		for _, first := range []bool{true, false} {
			resp := c.resp
			changed := mutationAddMember(t, message, `"`+key+`"`, []byte(`"other-message-secret"`), first)
			resp.body = mutationReplaceMessage(t, resp.body, changed)
			requireNotApplied(t, "nested duplicate "+key, c.req, resp, "other-message-secret")
		}
		for _, variant := range []string{strings.ToUpper(key), strings.ToUpper(key[:1]) + key[1:]} {
			resp := c.resp
			changed := mutationAddMember(t, fields["message"], `"`+variant+`"`, []byte(`"other-message-secret"`), false)
			resp.body = mutationReplaceMessage(t, resp.body, changed)
			requireNotApplied(t, "nested case alias "+variant, c.req, resp, "other-message-secret")
		}
	}
}

func TestMutationResponseAmbiguousEncodingAndResults(t *testing.T) {
	for _, capture := range []string{captureUpdate, captureDelete1, captureDelete2} {
		c := loadMutationCapture(t, capture)
		for label, body := range map[string][]byte{
			"trailing object": append(bytes.Clone(c.resp.body), []byte(` {"ok":true}`)...),
			"trailing null":   append(bytes.Clone(c.resp.body), []byte(` null`)...),
			"invalid UTF-8": mutationAddMember(t, c.resp.body, `"opaque"`,
				[]byte{'"', 'p', 0xff, '"'}, false),
		} {
			resp := c.resp
			resp.body = body
			requireNotApplied(t, label, c.req, resp)
		}
		// Whitespace and unrelated extension fields do not change the exact
		// reference or the captured applied/gone distinction.
		resp := c.resp
		resp.body = append(mutationAddMember(t, c.resp.body, `"extension"`, []byte(`{"opaque":true}`), false), '\n')
		want, err := decodeMessageMutationResponse(c.req, c.resp)
		got, gotErr := decodeMessageMutationResponse(c.req, resp)
		if err != nil || gotErr != nil || got != want {
			t.Fatalf("%s with extension: = %+v, %v; want %+v, %v", capture, got, gotErr, want, err)
		}
	}

	update := loadMutationCapture(t, captureUpdate)
	resp := update.resp
	resp.body = bytes.ReplaceAll(resp.body, []byte("edited root"), []byte{'p', 0xff})
	requireNotApplied(t, "invalid UTF-8 in updated text", update.req, resp)
	for _, value := range []string{`null`, `"private-provider-detail"`} {
		resp.body = mutationAddMember(t, update.resp.body, `"error"`, []byte(value), false)
		requireNotApplied(t, "success with error", update.req, resp, "private-provider-detail")
	}
	gone := loadMutationCapture(t, captureDelete2)
	for _, key := range []string{"channel", "ts", "message"} {
		resp := gone.resp
		resp.body = mutationAddMember(t, resp.body, `"`+key+`"`, []byte(`"private-provider-detail"`), false)
		requireNotApplied(t, "gone with success field "+key, gone.req, resp, "private-provider-detail")
	}
}

func TestMutationResponseAmbiguityKeepsTransportUncertain(t *testing.T) {
	c := loadMutationCapture(t, captureDelete2)
	c.resp.body = mutationAddMember(t, c.resp.body, `"ok"`, []byte("true"), true)
	secret := errors.New("private-provider-transport")
	for _, cause := range []error{nil, context.Canceled, context.DeadlineExceeded} {
		resp := c.resp
		resp.err = errors.Join(secret, cause)
		requireNotApplied(t, "ambiguous transport", c.req, resp, secret.Error())
		_, err := decodeMessageMutationResponse(c.req, resp)
		if !errors.Is(err, errMessageMutationUncertain) || errors.Is(err, secret) {
			t.Fatalf("transport error retains unsafe cause or loses uncertainty: %v", err)
		}
		if cause != nil && !errors.Is(err, cause) {
			t.Fatalf("transport error loses cancellation cause: %v", err)
		}
	}
}
