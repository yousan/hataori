package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// socketHelloExpectedApp is written here by hand, as the caller's own
// expectation. It is not read from auth.test, a bot ID, a webhook or another
// recording: the scrubbed runs reuse one placeholder, so equal recorded values
// would prove nothing about the application.
const socketHelloExpectedApp = "A0000000001"

// socketHelloForeignApps are expectations that are not the recorded
// application. Each differs from it in a way a loose comparison would forgive
// or a careless caller might produce.
var socketHelloForeignApps = []string{
	"A0000000099",
	"a0000000001",
	"A0000000001 ",
	" A0000000001",
	"\tA0000000001\n",
	"A000000000",
	"A00000000011",
	"A0000000001\x00",
}

// socketHelloAuthTestIdentities returns every string identity value that the
// committed auth.test recordings report. They are collected to be refused as
// expectations, never to be used as one. Each recording is also checked to
// report no application ID, so auth.test cannot be a source of one.
func socketHelloAuthTestIdentities(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(socketCaptures + "*/*.json")
	if err != nil {
		t.Fatal(err)
	}
	var values []string
	recordings := 0
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var record struct {
			Source  string `json:"source"`
			Request struct {
				Method string `json:"method"`
			} `json:"request"`
			Raw json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(data, &record); err != nil {
			t.Fatal(err)
		}
		if record.Source != "http" || record.Request.Method != "auth.test" {
			continue
		}
		recordings++
		var body map[string]any
		if err := json.Unmarshal(record.Raw, &body); err != nil {
			t.Fatalf("%s: auth.test body is not an object: %v", path, err)
		}
		for key := range body {
			if strings.Contains(strings.ToLower(key), "app") {
				t.Fatalf("%s: auth.test reports %q; an application ID would need its own review", path, key)
			}
		}
		for _, key := range []string{"team_id", "user_id", "bot_id"} {
			value, ok := body[key].(string)
			if !ok || value == "" {
				t.Fatalf("%s: auth.test %s is %#v", path, key, body[key])
			}
			values = append(values, value)
		}
	}
	if recordings == 0 {
		t.Fatal("no auth.test recording found")
	}
	return values
}

// Each unchanged recording binds to the explicit expectation and yields only
// the recorded application ID, without changing the frame.
func TestSocketHelloBindingAcceptsExpectedApp(t *testing.T) {
	for _, name := range socketHelloRecordings {
		data := socketBody(t, name)
		before := bytes.Clone(data)
		facts, err := bindSocketHelloApp(socketHelloExpectedApp, data)
		if err != nil || facts != (socketHelloFacts{AppID: socketHelloExpectedApp}) {
			t.Errorf("%s: bound %+v, %v", name, facts, err)
		}
		if !bytes.Equal(data, before) {
			t.Errorf("%s: binding changed the frame", name)
		}
	}
}

// A blank expectation refuses before the frame is read, so even a valid
// recorded hello and a frame the decoder would refuse give the same error.
func TestSocketHelloBindingRefusesMissingExpectation(t *testing.T) {
	for _, expected := range []string{"", " ", "\t\n"} {
		for _, name := range socketHelloRecordings {
			facts, err := bindSocketHelloApp(expected, socketBody(t, name))
			if err != errSocketHelloExpectationMissing || facts != (socketHelloFacts{}) {
				t.Errorf("%q, %s: %+v, %v; want %v", expected, name, facts, err, errSocketHelloExpectationMissing)
			}
		}
		facts, err := bindSocketHelloApp(expected, nil)
		if err != errSocketHelloExpectationMissing || facts != (socketHelloFacts{}) {
			t.Errorf("%q, no frame: %+v, %v; want %v", expected, facts, err, errSocketHelloExpectationMissing)
		}
	}
}

// Behavioral regression for the exact comparison: every recorded hello names
// the recorded application, so each foreign expectation must be refused with
// the fixed mismatch error and no facts.
func TestSocketHelloBindingRefusesForeignExpectation(t *testing.T) {
	for _, expected := range socketHelloForeignApps {
		for _, name := range socketHelloRecordings {
			facts, err := bindSocketHelloApp(expected, socketBody(t, name))
			if err != errSocketHelloAppMismatch || facts != (socketHelloFacts{}) {
				t.Errorf("%q, %s: %+v, %v; want %v", expected, name, facts, err, errSocketHelloAppMismatch)
			}
		}
	}
}

// auth.test reports no application ID. Its team, user and bot IDs are not
// applications: given as the expectation, each is refused.
func TestSocketHelloBindingRefusesAuthTestIdentities(t *testing.T) {
	for _, expected := range socketHelloAuthTestIdentities(t) {
		for _, name := range socketHelloRecordings {
			facts, err := bindSocketHelloApp(expected, socketBody(t, name))
			if err != errSocketHelloAppMismatch || facts != (socketHelloFacts{}) {
				t.Errorf("%q, %s: %+v, %v; want %v", expected, name, facts, err, errSocketHelloAppMismatch)
			}
		}
	}
}

// A malformed, ambiguous or identity-less hello, and a recorded frame that is
// not a hello, refuse with the decoder's own fixed error even when the
// expectation is the recorded application. Some of these corruptions carry the
// expected ID in a shadowed or case-folded field.
func TestSocketHelloBindingRefusesUndecodableFrames(t *testing.T) {
	for _, c := range socketHelloCorruptions(t) {
		facts, err := bindSocketHelloApp(socketHelloExpectedApp, c.data)
		if !errors.Is(err, c.want) || err.Error() != c.want.Error() {
			t.Errorf("%s: error %v, want %v", c.name, err, c.want)
		}
		if facts != (socketHelloFacts{}) {
			t.Errorf("%s: returned facts %+v", c.name, facts)
		}
	}
	for _, name := range []string{"ack-2026-11-28/00008-envelope.json", "person-2026-11-28/00031-envelope.json", "webhooks-2026-11-28/00008-envelope.json"} {
		facts, err := bindSocketHelloApp(socketHelloExpectedApp, socketBody(t, name))
		if err != errSocketHelloNotHello || facts != (socketHelloFacts{}) {
			t.Errorf("%s: %+v, %v; want %v", name, facts, err, errSocketHelloNotHello)
		}
	}
}

// No refusal quotes the expected or the received application ID, an auth.test
// identity, or a planted token or debug URL.
func TestSocketHelloBindingErrorsQuoteNothing(t *testing.T) {
	quoted := []string{socketHelloExpectedApp, "A0000000099", "A000000000", socketHelloSecretToken, socketHelloSecretURL, "socket-hello-secret", "opaque-"}
	quoted = append(quoted, socketHelloAuthTestIdentities(t)...)
	var errs []error
	planted := mutateSocketBody(t, "ui-deadline-2026-12-02/00004-ui-hello.json", plantSocketHelloSecrets)
	for _, expected := range append(slices.Clone(socketHelloForeignApps), "", " ") {
		_, err := bindSocketHelloApp(expected, planted)
		errs = append(errs, err)
	}
	for _, c := range socketHelloCorruptions(t) {
		_, err := bindSocketHelloApp(socketHelloExpectedApp, c.data)
		errs = append(errs, err)
	}
	for _, err := range errs {
		if err == nil {
			t.Fatal("a refusal case was accepted")
		}
		for _, value := range quoted {
			if strings.Contains(err.Error(), value) {
				t.Errorf("error %q quotes received or expected data", err)
			}
		}
	}
}

// Negative controls: the readers the comparison guards against. One decodes
// and skips the comparison; one forgives case and surrounding space. They
// exist only in this test.
func bindSocketHelloAppUncompared(expected string, data []byte) (socketHelloFacts, error) {
	if strings.TrimSpace(expected) == "" {
		return socketHelloFacts{}, errSocketHelloExpectationMissing
	}
	return decodeSocketHello(data)
}

func bindSocketHelloAppFolded(expected string, data []byte) (socketHelloFacts, error) {
	if strings.TrimSpace(expected) == "" {
		return socketHelloFacts{}, errSocketHelloExpectationMissing
	}
	facts, err := decodeSocketHello(data)
	if err != nil {
		return socketHelloFacts{}, err
	}
	if !strings.EqualFold(strings.TrimSpace(facts.AppID), strings.TrimSpace(expected)) {
		return socketHelloFacts{}, errSocketHelloAppMismatch
	}
	return facts, nil
}

// The weakened readers replay the recordings with the expected application
// just as well, so the acceptance test alone cannot tell them apart. On the
// same recordings they accept foreign expectations that bindSocketHelloApp
// refuses; the uncompared reader accepts every auth.test identity too.
func TestSocketHelloBindingForeignExpectationsFoolWeakenedReaders(t *testing.T) {
	foldedFooled := map[string]bool{
		"a0000000001":     true,
		"A0000000001 ":    true,
		" A0000000001":    true,
		"\tA0000000001\n": true,
	}
	foreign := append(slices.Clone(socketHelloForeignApps), socketHelloAuthTestIdentities(t)...)
	for _, name := range socketHelloRecordings {
		data := socketBody(t, name)
		for _, weak := range []func(string, []byte) (socketHelloFacts, error){bindSocketHelloAppUncompared, bindSocketHelloAppFolded} {
			if facts, err := weak(socketHelloExpectedApp, data); err != nil || facts.AppID != socketHelloExpectedApp {
				t.Fatalf("%s: weakened reader refused the expected app: %+v, %v", name, facts, err)
			}
		}
		for _, expected := range foreign {
			if _, err := bindSocketHelloAppUncompared(expected, data); err != nil {
				t.Errorf("%q, %s: the uncompared reader refused it, so the case guards nothing", expected, name)
			}
			_, err := bindSocketHelloAppFolded(expected, data)
			if foldedFooled[expected] != (err == nil) {
				t.Errorf("%q, %s: folded reader returned %v", expected, name, err)
			}
			if facts, err := bindSocketHelloApp(expected, data); err == nil || facts != (socketHelloFacts{}) {
				t.Errorf("%q, %s: bound %+v, %v", expected, name, facts, err)
			}
		}
	}
	for expected := range foldedFooled {
		if !slices.Contains(socketHelloForeignApps, expected) {
			t.Fatalf("%q is not a listed foreign expectation", expected)
		}
	}
}
