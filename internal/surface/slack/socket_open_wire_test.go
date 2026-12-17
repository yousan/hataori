package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// All committed apps.connections.open observations, read without rewriting.
var socketOpenCaptures = []string{
	"ack-2026-11-28/00004-open-socket.json",
	"bot-2026-11-28/00004-open-socket.json",
	"formats-2026-11-28/00004-open-socket.json",
	"person-2026-11-28/00004-open-socket.json",
	"ui-deadline-2026-12-02/00003-ui-open-socket.json",
	"webhooks-2026-11-28/00004-open-socket.json",
}

func loadSocketOpenCapture(t *testing.T, name string) socketOpenResponse {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "captures", name))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Source  string `json:"source"`
		Request struct {
			Method string `json:"method"`
		} `json:"request"`
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if record.Source != "http" || record.Request.Method != "apps.connections.open" || record.Status != 200 {
		t.Fatal("not a successful apps.connections.open capture")
	}
	return socketOpenResponse{&socketOpenObservation{status: record.Status, body: record.Body}}
}

func TestSocketOpenAcceptsCaptures(t *testing.T) {
	for _, name := range socketOpenCaptures {
		t.Run(name, func(t *testing.T) {
			resp := loadSocketOpenCapture(t, name)
			before := bytes.Clone(resp.body)
			handle, err := decodeSocketOpen(resp)
			// The scrubbed value is deliberately not a URL. No URL policy or
			// workspace/app identity can be inferred from this observation.
			if err != nil || (handle.url == nil || *handle.url != "REDACTED-SOCKET-URL") {
				t.Fatalf("capture did not yield its opaque handle: %v", err)
			}
			if !bytes.Equal(before, resp.body) {
				t.Fatal("decoder changed the captured body")
			}
		})
	}
}

// Every mutation below is synthetic, in memory, and derived from a capture.
// It is adversarial input coverage, not additional Slack service evidence.
func TestSocketOpenRejectsSyntheticMutations(t *testing.T) {
	t.Run("synthetic: zero response", func(t *testing.T) {
		requireSocketOpenRejected(t, socketOpenResponse{})
	})
	base := loadSocketOpenCapture(t, socketOpenCaptures[0])
	mutate := func(change func(map[string]any)) []byte {
		return corruptAuthBody(t, base.body, change)
	}
	type mutation struct {
		name string
		body []byte
	}
	cases := []mutation{
		{"empty body", nil},
		{"truncated body", base.body[:len(base.body)/2]},
		{"array", append(append([]byte("["), base.body...), ']')},
		{"null", []byte("null")},
		{"trailing JSON", append(bytes.Clone(base.body), []byte(" {}")...)},
		{"trailing garbage", append(bytes.Clone(base.body), '!')},
		{"missing ok", mutate(func(b map[string]any) { delete(b, "ok") })},
		{"false ok", mutate(func(b map[string]any) { b["ok"] = false })},
		{"string ok", mutate(func(b map[string]any) { b["ok"] = "true" })},
		{"numeric ok", mutate(func(b map[string]any) { b["ok"] = 1 })},
		{"null ok", mutate(func(b map[string]any) { b["ok"] = nil })},
		{"missing url", mutate(func(b map[string]any) { delete(b, "url") })},
		{"empty url", mutate(func(b map[string]any) { b["url"] = "" })},
		{"null url", mutate(func(b map[string]any) { b["url"] = nil })},
		{"numeric url", mutate(func(b map[string]any) { b["url"] = 1 })},
		{"boolean url", mutate(func(b map[string]any) { b["url"] = true })},
		{"array url", mutate(func(b map[string]any) { b["url"] = []string{"secret-handle"} })},
		{"object url", mutate(func(b map[string]any) { b["url"] = map[string]any{"url": "secret-handle"} })},
		{"API failure", mutate(func(b map[string]any) { b["ok"] = false; b["error"] = "secret-api-error" })},
		{"contradictory error", mutate(func(b map[string]any) { b["error"] = "secret-api-error" })},
		{"null error", mutate(func(b map[string]any) { b["error"] = nil })},
		{"empty error", mutate(func(b map[string]any) { b["error"] = "" })},
		{"invalid UTF-8 handle", bytes.Replace(base.body, []byte("REDACTED-SOCKET-URL"), []byte{0xff}, 1)},
		{"invalid UTF-8 ignored value", repeatAuthField(t, base.body, `"ignored"`, string([]byte{'"', 0xff, '"'}))},
		{"invalid UTF-8 key", repeatAuthField(t, base.body, string([]byte{'"', 0xff, '"'}), `true`)},
	}
	for _, field := range []struct{ key, value string }{
		{"ok", "true"}, {"url", `"secret-handle"`}, {"error", `"secret-api-error"`},
	} {
		key := field.key
		body := base.body
		if key == "error" {
			body = mutate(func(b map[string]any) { b["error"] = "secret-api-error" })
		}
		cases = append(cases,
			mutation{"duplicate " + key, repeatAuthField(t, body, fmt.Sprintf("%q", key), field.value)},
			mutation{"escaped duplicate " + key, repeatAuthField(t, body, `"\u00`+fmt.Sprintf("%02x", key[0])+key[1:]+`"`, field.value)},
			mutation{"case alias beside " + key, repeatAuthField(t, base.body, fmt.Sprintf("%q", strings.ToUpper(key)), field.value)},
			mutation{"case alias alone " + key, mutate(func(b map[string]any) {
				delete(b, key)
				b[strings.ToUpper(key)] = "secret-alias"
			})},
		)
	}
	for _, c := range cases {
		t.Run("synthetic: "+c.name, func(t *testing.T) {
			if bytes.Equal(c.body, base.body) {
				t.Fatal("mutation left the capture unchanged")
			}
			observation := *base.socketOpenObservation
			resp := socketOpenResponse{&observation}
			resp.body = c.body
			requireSocketOpenRejected(t, resp)
		})
	}
	for _, status := range []int{0, 101, 201, 204, 299, 301, 400, 429, 500} {
		t.Run(fmt.Sprintf("synthetic: HTTP %d", status), func(t *testing.T) {
			observation := *base.socketOpenObservation
			resp := socketOpenResponse{&observation}
			resp.status = status
			requireSocketOpenRejected(t, resp)
		})
	}
}

func requireSocketOpenRejected(t *testing.T, resp socketOpenResponse) error {
	t.Helper()
	handle, err := decodeSocketOpen(resp)
	if handle != (socketOpenHandle{}) || !errors.Is(err, errSocketOpenRejected) {
		t.Fatalf("invalid response returned a handle or unexpected error: %v", err)
	}
	// Inspect the entire error tree, including %#v: no arbitrary wrapper,
	// response body, API error or handle may be retained behind a safe Error().
	var inspect func(error)
	inspect = func(e error) {
		if e == errSocketOpenRejected || e == context.Canceled || e == context.DeadlineExceeded {
			return
		}
		if joined, ok := e.(interface{ Unwrap() []error }); ok {
			for _, child := range joined.Unwrap() {
				inspect(child)
			}
			return
		}
		t.Errorf("unexpected error retained in diagnostic tree: %T", e)
	}
	inspect(err)
	var body []byte
	if resp.socketOpenObservation != nil {
		body = resp.body
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		text := fmt.Sprintf(format, err)
		for _, secret := range []string{string(body), "REDACTED-SOCKET-URL", "secret-handle", "secret-api-error", "secret-transport", "secret-alias"} {
			if secret != "" && strings.Contains(text, secret) {
				t.Error("diagnostic exposed received data")
			}
		}
	}
	return err
}

func TestSocketOpenTransportFailureKeepsOnlyContextCauses(t *testing.T) {
	for _, cause := range []error{nil, context.Canceled, context.DeadlineExceeded, errors.Join(context.Canceled, context.DeadlineExceeded)} {
		resp := loadSocketOpenCapture(t, socketOpenCaptures[0])
		private := errors.New("secret-transport")
		resp.err = errors.Join(private, cause)
		err := requireSocketOpenRejected(t, resp)
		if errors.Is(err, private) {
			t.Error("retained arbitrary transport error")
		}
		for _, standard := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(err, standard) != errors.Is(cause, standard) {
				t.Errorf("did not preserve the standard context cause %v", standard)
			}
		}
	}
}

func TestSocketOpenHandleAndResponseFormattingRedacts(t *testing.T) {
	resp := loadSocketOpenCapture(t, socketOpenCaptures[0])
	// Synthetic credential and unrelated identity fields; no identity is
	// extracted and the opaque handle is preserved without URL validation.
	const secret = "wss://example.invalid/socket?ticket=secret-handle"
	resp.body = corruptAuthBody(t, resp.body, func(b map[string]any) {
		b["url"] = secret
		b["team_id"] = "secret-workspace"
		b["app_id"] = "secret-app"
	})
	handle, err := decodeSocketOpen(resp)
	if err != nil || (handle.url == nil || *handle.url != secret) {
		t.Fatalf("synthetic opaque handle lost: %v", err)
	}
	resp.err = errors.New("secret-transport")
	for _, value := range []any{handle, &handle, []socketOpenHandle{handle}, struct{ Handle socketOpenHandle }{handle}, struct{ handle socketOpenHandle }{handle}, resp, &resp, struct{ response socketOpenResponse }{resp}} {
		for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%#x", "%d"} {
			text := fmt.Sprintf(format, value)
			for _, secret := range []string{secret, "secret-handle", "secret-transport", "secret-workspace", "secret-app", string(resp.body)} {
				if strings.Contains(text, secret) {
					t.Error("formatting exposed received data")
				}
			}
		}
		data, err := json.Marshal(value)
		if err != nil || bytes.Contains(data, []byte("secret")) {
			t.Error("JSON formatting exposed received data or failed")
		}
	}
}

func TestSocketOpenAllowsWhitespaceAndIgnoresUnrelatedFacts(t *testing.T) {
	resp := loadSocketOpenCapture(t, socketOpenCaptures[0])
	resp.body = append(append([]byte(" \n\t"), resp.body...), []byte("\n \r")...)
	if handle, err := decodeSocketOpen(resp); err != nil || (handle.url == nil || *handle.url != "REDACTED-SOCKET-URL") {
		t.Fatalf("legal surrounding whitespace rejected: %v", err)
	}
}
