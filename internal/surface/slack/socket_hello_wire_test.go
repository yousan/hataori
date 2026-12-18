package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// socketHelloRecordings names every committed received hello. The shape test
// fails when a recording is added or removed, so a new shape is looked at
// before the decoder is trusted with it.
var socketHelloRecordings = []string{
	"ack-2026-11-28/00005-envelope.json",
	"bot-2026-11-28/00005-envelope.json",
	"formats-2026-11-28/00005-envelope.json",
	"person-2026-11-28/00005-envelope.json",
	"ui-deadline-2026-12-02/00004-ui-hello.json",
	"webhooks-2026-11-28/00005-envelope.json",
}

// The recorded (scrubbed) application ID every hello recording carries.
const socketHelloRecordedAppID = "A0000000001"

// The committed recordings are checked before the decoder relies on their
// shape: every received hello has connection_info holding only a non-empty
// string app_id, and no other application identity anywhere in the frame.
func TestSocketHelloRecordingsShareOneShape(t *testing.T) {
	files, err := filepath.Glob(socketCaptures + "*/*.json")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var record struct {
			Source string          `json:"source"`
			Raw    json.RawMessage `json:"body"`
			Body   map[string]any  `json:"-"`
		}
		if err := json.Unmarshal(data, &record); err != nil {
			t.Fatal(err)
		}
		if record.Source != "socket-receive" {
			continue
		}
		if err := json.Unmarshal(record.Raw, &record.Body); err != nil {
			t.Fatalf("%s: received frame is not an object: %v", path, err)
		}
		if record.Body["type"] != "hello" {
			continue
		}
		name := strings.TrimPrefix(filepath.ToSlash(path), socketCaptures)
		found = append(found, name)
		info, ok := record.Body[socketHelloConnectionKey].(map[string]any)
		if !ok || len(info) != 1 {
			t.Errorf("%s: connection_info is %#v, want an object with app_id alone", name, record.Body[socketHelloConnectionKey])
			continue
		}
		if appID, ok := info[socketHelloAppIDKey].(string); !ok || appID == "" {
			t.Errorf("%s: app_id is %#v, want a non-empty string", name, info[socketHelloAppIDKey])
		}
		for key, value := range record.Body {
			if key == socketHelloConnectionKey {
				continue
			}
			if text, _ := json.Marshal(value); bytes.Contains(text, []byte(`"app_id"`)) {
				t.Errorf("%s: %s also names an app_id", name, key)
			}
		}
	}
	slices.Sort(found)
	if !slices.Equal(found, socketHelloRecordings) {
		t.Fatalf("recorded hellos %v, want %v", found, socketHelloRecordings)
	}
}

// Each unchanged recording yields its recorded application ID and nothing
// else, and the envelope reader still treats the same bytes as a hello with no
// ACK ID, payload, event or action.
func TestSocketHelloReplaysRecordedAppID(t *testing.T) {
	for _, name := range socketHelloRecordings {
		data := socketBody(t, name)
		before := bytes.Clone(data)
		facts, err := decodeSocketHello(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if facts != (socketHelloFacts{AppID: socketHelloRecordedAppID}) {
			t.Errorf("%s: decoded %+v", name, facts)
		}
		if !bytes.Equal(data, before) {
			t.Errorf("%s: decoding changed the frame", name)
		}
		env, err := decodeSocketEnvelope(data)
		if err != nil || !reflect.DeepEqual(env, socketEnvelope{Kind: socketEnvelopeHello}) {
			t.Errorf("%s: envelope %+v, %v; want a bare hello", name, env, err)
		}
	}
}

const (
	socketHelloSecretToken = "xox" + "b-0000-socket-hello-secret"
	socketHelloSecretURL   = "wss://wss.example.invalid/link/?ticket=socket-hello-secret"
)

// plantSocketHelloSecrets puts values that must never be returned or quoted
// into the fields a careless decoder might read.
func plantSocketHelloSecrets(body map[string]any) {
	debug := body["debug_info"].(map[string]any)
	debug["token"] = socketHelloSecretToken
	debug["debug_url"] = socketHelloSecretURL
}

// socketHelloCorruption is a labelled synthetic change to a recorded hello. It
// exists only in memory and is not a Slack recording.
type socketHelloCorruption struct {
	name string
	data []byte
	want error
}

func socketHelloCorruptions(t *testing.T) []socketHelloCorruption {
	const hello = "ui-deadline-2026-12-02/00004-ui-hello.json"
	planted := func(change func(map[string]any)) []byte {
		return mutateSocketBody(t, hello, func(b map[string]any) {
			plantSocketHelloSecrets(b)
			change(b)
		})
	}
	info := func(b map[string]any) map[string]any { return b[socketHelloConnectionKey].(map[string]any) }
	base := planted(func(map[string]any) {})
	replace := func(old, new string) []byte {
		if bytes.Count(base, []byte(old)) != 1 {
			t.Fatalf("synthetic change: %q is not unique in the frame", old)
		}
		return bytes.Replace(base, []byte(old), []byte(new), 1)
	}
	return []socketHelloCorruption{
		{"synthetic: empty", nil, errSocketHelloMalformed},
		{"synthetic: truncated", base[:len(base)/2], errSocketHelloMalformed},
		{"synthetic: trailing data", append(bytes.Clone(base), []byte(` {"type":"hello"}`)...), errSocketHelloMalformed},
		{"synthetic: array", []byte(`[` + string(base) + `]`), errSocketHelloMalformed},
		{"synthetic: no type", planted(func(b map[string]any) { delete(b, "type") }), errSocketHelloMalformed},
		{"synthetic: numeric type", planted(func(b map[string]any) { b["type"] = 1 }), errSocketHelloMalformed},
		{"synthetic: disconnect", planted(func(b map[string]any) { b["type"] = "disconnect" }), errSocketHelloNotHello},
		{"synthetic: case-aliased type", planted(func(b map[string]any) { b["type"] = "Hello" }), errSocketHelloNotHello},
		{"synthetic: no connection_info", planted(func(b map[string]any) { delete(b, socketHelloConnectionKey) }), errSocketHelloIdentity},
		{"synthetic: null connection_info", planted(func(b map[string]any) { b[socketHelloConnectionKey] = nil }), errSocketHelloIdentity},
		{"synthetic: string connection_info", planted(func(b map[string]any) { b[socketHelloConnectionKey] = socketHelloRecordedAppID }), errSocketHelloMalformed},
		{"synthetic: no app_id", planted(func(b map[string]any) { delete(info(b), socketHelloAppIDKey) }), errSocketHelloIdentity},
		{"synthetic: null app_id", planted(func(b map[string]any) { info(b)[socketHelloAppIDKey] = nil }), errSocketHelloIdentity},
		{"synthetic: empty app_id", planted(func(b map[string]any) { info(b)[socketHelloAppIDKey] = "" }), errSocketHelloIdentity},
		{"synthetic: numeric app_id", planted(func(b map[string]any) { info(b)[socketHelloAppIDKey] = 1 }), errSocketHelloMalformed},
		{"synthetic: object app_id", planted(func(b map[string]any) {
			info(b)[socketHelloAppIDKey] = map[string]any{"id": socketHelloRecordedAppID}
		}), errSocketHelloMalformed},
		{"synthetic: app_id moved to the top level", planted(func(b map[string]any) {
			b[socketHelloAppIDKey] = info(b)[socketHelloAppIDKey]
			delete(b, socketHelloConnectionKey)
		}), errSocketHelloIdentity},
		{"synthetic: app_id moved into debug_info", planted(func(b map[string]any) {
			b["debug_info"].(map[string]any)[socketHelloAppIDKey] = info(b)[socketHelloAppIDKey]
			delete(b, socketHelloConnectionKey)
		}), errSocketHelloIdentity},
		{"synthetic: case-aliased app_id", planted(func(b map[string]any) {
			info(b)["App_ID"] = info(b)[socketHelloAppIDKey]
			delete(info(b), socketHelloAppIDKey)
		}), errSocketHelloMalformed},
		{"synthetic: case-aliased app_id beside app_id", planted(func(b map[string]any) {
			info(b)["APP_ID"] = "A0000000099"
		}), errSocketHelloMalformed},
		{"synthetic: case-aliased connection_info", planted(func(b map[string]any) {
			b["Connection_Info"] = b[socketHelloConnectionKey]
			delete(b, socketHelloConnectionKey)
		}), errSocketHelloMalformed},
		{"synthetic: duplicate app_id", replace(`"app_id":`, `"app_id":"A0000000099","app_id":`), errSocketHelloMalformed},
		{"synthetic: duplicate connection_info", replace(`"connection_info":`, `"connection_info":{"app_id":"A0000000099"},"connection_info":`), errSocketHelloMalformed},
	}
}

// Every corruption returns the zero facts and one fixed error that quotes
// nothing received.
func TestSocketHelloRejectsWithoutFacts(t *testing.T) {
	recorded := socketBody(t, "ui-deadline-2026-12-02/00004-ui-hello.json")
	for _, c := range socketHelloCorruptions(t) {
		if bytes.Equal(c.data, recorded) {
			t.Fatalf("%s: change left the recording unchanged", c.name)
		}
		facts, err := decodeSocketHello(c.data)
		if !errors.Is(err, c.want) || err.Error() != c.want.Error() {
			t.Errorf("%s: error %v, want %v", c.name, err, c.want)
		}
		if facts != (socketHelloFacts{}) {
			t.Errorf("%s: returned facts %+v", c.name, facts)
		}
	}
}

// Recorded event and interactive envelopes are not hellos: they yield no
// facts, however well formed.
func TestSocketHelloRefusesOtherRecordedFrames(t *testing.T) {
	for _, name := range []string{"ack-2026-11-28/00008-envelope.json", "person-2026-11-28/00031-envelope.json"} {
		facts, err := decodeSocketHello(socketBody(t, name))
		if err != errSocketHelloNotHello || facts != (socketHelloFacts{}) {
			t.Errorf("%s: %+v, %v; want %v", name, facts, err, errSocketHelloNotHello)
		}
	}
}

// A planted token or debug URL is never returned or quoted, whether the frame
// decodes or not.
func TestSocketHelloReturnsNoTokenOrDebugURL(t *testing.T) {
	planted := mutateSocketBody(t, "ui-deadline-2026-12-02/00004-ui-hello.json", plantSocketHelloSecrets)
	facts, err := decodeSocketHello(planted)
	if err != nil || facts != (socketHelloFacts{AppID: socketHelloRecordedAppID}) {
		t.Fatalf("planted hello decoded %+v, %v", facts, err)
	}
	for _, c := range socketHelloCorruptions(t) {
		_, err := decodeSocketHello(c.data)
		if err == nil {
			continue
		}
		for _, secret := range []string{socketHelloSecretToken, socketHelloSecretURL, "socket-hello-secret", socketHelloRecordedAppID, "A0000000099", "opaque-"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: error quotes received data", c.name)
			}
		}
	}
}

// lenientSocketHelloAppID is the reader the checks guard against: plain
// encoding/json folds key case and lets the last repeated key win. It exists
// only in this test.
func lenientSocketHelloAppID(data []byte) string {
	var frame struct {
		Type           string `json:"type"`
		ConnectionInfo struct {
			AppID string `json:"app_id"`
		} `json:"connection_info"`
	}
	if json.Unmarshal(data, &frame) != nil || !strings.EqualFold(frame.Type, "hello") {
		return ""
	}
	return frame.ConnectionInfo.AppID
}

// Negative control: the lenient reader replays every recording just as well,
// so the replay alone cannot tell the readers apart. It accepts the duplicate
// and case-aliased corruptions, some with an app ID that is not the recorded
// one; decodeSocketHello refuses all of them.
func TestSocketHelloCorruptionsFoolALenientReader(t *testing.T) {
	for _, name := range socketHelloRecordings {
		if got := lenientSocketHelloAppID(socketBody(t, name)); got != socketHelloRecordedAppID {
			t.Fatalf("%s: lenient reader read %q", name, got)
		}
	}
	fooled := map[string]bool{
		"synthetic: case-aliased type":                 true,
		"synthetic: case-aliased app_id":               true,
		"synthetic: case-aliased app_id beside app_id": true,
		"synthetic: case-aliased connection_info":      true,
		"synthetic: duplicate app_id":                  true,
		"synthetic: duplicate connection_info":         true,
	}
	seen := 0
	for _, c := range socketHelloCorruptions(t) {
		if !fooled[c.name] {
			continue
		}
		seen++
		if lenientSocketHelloAppID(c.data) == "" {
			t.Errorf("%s: the lenient reader refused it, so the case guards nothing", c.name)
		}
		if facts, err := decodeSocketHello(c.data); err == nil || facts != (socketHelloFacts{}) {
			t.Errorf("%s: decoded %+v, %v", c.name, facts, err)
		}
	}
	if seen != len(fooled) {
		t.Fatalf("matched %d of %d named corruptions", seen, len(fooled))
	}
}
