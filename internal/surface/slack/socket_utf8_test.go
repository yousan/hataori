package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// Every malformed frame in this file is a negative mutation: a committed
// recording changed in memory by the test. None of them is a Slack
// observation, and no fixture file is changed or added.

const (
	socketUTF8Event       = "ack-2026-11-28/00008-envelope.json"
	socketUTF8Interactive = "person-2026-11-28/00031-envelope.json"
	socketUTF8Hello       = "ui-deadline-2026-12-02/00004-ui-hello.json"

	// socketUTF8Mark stands where the test splices bytes into a value. It is
	// plain ASCII, so json.Marshal leaves it as it is.
	socketUTF8Mark = "UTF8MUTATIONMARK"
)

// socketUTF8Malformed are byte sequences that are not UTF-8. Go's JSON
// decoder turns each into U+FFFD instead of failing.
var socketUTF8Malformed = []struct{ name, bytes string }{
	{"invalid byte", "\xff"},
	{"truncated sequence", "\xe2\x82"},
	{"overlong encoding", "\xc0\xaf"},
	{"surrogate half", "\xed\xa0\x80"},
}

// socketUTF8Position is one identity a frame carries: where it is in the
// recording, and what the decoder reads there.
type socketUTF8Position struct {
	name    string
	capture string
	field   func(body map[string]any) (map[string]any, string)
	read    func(t *testing.T, data []byte) (string, error)
	refused error
}

func socketUTF8Envelope(pick func(socketEnvelope) string) func(*testing.T, []byte) (string, error) {
	return func(t *testing.T, data []byte) (string, error) {
		t.Helper()
		env, err := decodeSocketEnvelope(data)
		if err != nil {
			if !zeroSocketEnvelope(env) {
				t.Errorf("failed decode returned facts %+v", env)
			}
			return "", err
		}
		return pick(env), nil
	}
}

// socketUTF8PayloadAppID reads api_app_id from the opaque payload the decoder
// passes on, which is where a later reader takes the application identity.
func socketUTF8PayloadAppID(env socketEnvelope) string {
	var payload struct {
		AppID string `json:"api_app_id"`
	}
	if json.Unmarshal(env.Payload, &payload) != nil {
		return ""
	}
	return payload.AppID
}

func zeroSocketEnvelope(env socketEnvelope) bool {
	return env.Kind == 0 && env.AckID == "" && env.Payload == nil &&
		env.Event == (socketEventFacts{}) && env.Action == (socketActionIdentity{})
}

func socketUTF8Positions() []socketUTF8Position {
	body := func(b map[string]any) map[string]any { return b }
	info := func(b map[string]any) map[string]any { return b[socketHelloConnectionKey].(map[string]any) }
	at := func(of func(map[string]any) map[string]any, key string) func(map[string]any) (map[string]any, string) {
		return func(b map[string]any) (map[string]any, string) { return of(b), key }
	}
	return []socketUTF8Position{
		{"event envelope_id", socketUTF8Event, at(body, "envelope_id"),
			socketUTF8Envelope(func(e socketEnvelope) string { return e.AckID }), errSocketEnvelopeMalformed},
		{"event event_id", socketUTF8Event, at(socketPayloadOf, "event_id"),
			socketUTF8Envelope(func(e socketEnvelope) string { return e.Event.ID }), errSocketEnvelopeMalformed},
		{"event api_app_id", socketUTF8Event, at(socketPayloadOf, "api_app_id"),
			socketUTF8Envelope(socketUTF8PayloadAppID), errSocketEnvelopeMalformed},
		{"interactive envelope_id", socketUTF8Interactive, at(body, "envelope_id"),
			socketUTF8Envelope(func(e socketEnvelope) string { return e.AckID }), errSocketEnvelopeMalformed},
		{"interactive trigger_id", socketUTF8Interactive, at(socketPayloadOf, "trigger_id"),
			socketUTF8Envelope(func(e socketEnvelope) string { return e.Action.Trigger }), errSocketEnvelopeMalformed},
		{"interactive block_id", socketUTF8Interactive, at(socketActionOf, "block_id"),
			socketUTF8Envelope(func(e socketEnvelope) string { return e.Action.Block }), errSocketEnvelopeMalformed},
		{"interactive action_id", socketUTF8Interactive, at(socketActionOf, "action_id"),
			socketUTF8Envelope(func(e socketEnvelope) string { return e.Action.Action }), errSocketEnvelopeMalformed},
		{"interactive action_ts", socketUTF8Interactive, at(socketActionOf, "action_ts"),
			socketUTF8Envelope(func(e socketEnvelope) string { return e.Action.Time }), errSocketEnvelopeMalformed},
		{"interactive api_app_id", socketUTF8Interactive, at(socketPayloadOf, "api_app_id"),
			socketUTF8Envelope(socketUTF8PayloadAppID), errSocketEnvelopeMalformed},
		{"hello app_id", socketUTF8Hello, at(info, socketHelloAppIDKey),
			func(t *testing.T, data []byte) (string, error) {
				t.Helper()
				facts, err := decodeSocketHello(data)
				if err != nil && facts != (socketHelloFacts{}) {
					t.Errorf("failed decode returned facts %+v", facts)
				}
				return facts.AppID, err
			}, errSocketHelloMalformed},
	}
}

// recorded returns the identity the committed recording holds at p.
func (p socketUTF8Position) recorded(t *testing.T) string {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(socketBody(t, p.capture), &body); err != nil {
		t.Fatal(err)
	}
	fields, key := p.field(body)
	value, ok := fields[key].(string)
	if !ok || value == "" {
		t.Fatalf("%s: recording holds no %s", p.capture, key)
	}
	return value
}

// mutate returns the recording with insert spliced into the identity at p,
// after its recorded value. This is a negative mutation, not an observation.
func (p socketUTF8Position) mutate(t *testing.T, insert string) []byte {
	t.Helper()
	data := mutateSocketBody(t, p.capture, func(body map[string]any) {
		fields, key := p.field(body)
		fields[key] = fields[key].(string) + socketUTF8Mark
	})
	if bytes.Count(data, []byte(socketUTF8Mark)) != 1 {
		t.Fatalf("%s: mutation mark is not unique", p.name)
	}
	return bytes.Replace(data, []byte(socketUTF8Mark), []byte(insert), 1)
}

// The unmutated recordings still decode to the identities and payload bytes
// they carry.
func TestSocketUTF8RecordedFramesKeepTheirIdentities(t *testing.T) {
	for _, p := range socketUTF8Positions() {
		got, err := p.read(t, socketBody(t, p.capture))
		if err != nil {
			t.Errorf("%s: %v", p.name, err)
			continue
		}
		if want := p.recorded(t); got != want {
			t.Errorf("%s: decoded %q, recorded %q", p.name, got, want)
		}
	}
	for _, name := range []string{socketUTF8Event, socketUTF8Interactive} {
		var frame struct {
			Payload json.RawMessage `json:"payload"`
		}
		if err := json.Unmarshal(socketBody(t, name), &frame); err != nil {
			t.Fatal(err)
		}
		if env := decodeSocketCapture(t, name); !bytes.Equal(env.Payload, frame.Payload) {
			t.Errorf("%s: payload bytes differ from the recording", name)
		}
	}
	if env := decodeSocketCapture(t, socketUTF8Hello); env.Kind != socketEnvelopeHello {
		t.Errorf("%s: decoded as %+v", socketUTF8Hello, env)
	}
}

// A malformed byte in any identity refuses the whole frame with the fixed
// malformed error and no facts. json.Valid alone accepts every one of these
// frames, so the refusal comes from the UTF-8 check.
func TestSocketUTF8MalformedIdentityIsRefused(t *testing.T) {
	for _, p := range socketUTF8Positions() {
		recorded := p.recorded(t)
		for _, bad := range socketUTF8Malformed {
			data := p.mutate(t, bad.bytes)
			if !json.Valid(data) {
				t.Fatalf("%s, %s: json.Valid refuses the mutation, so it tests nothing", p.name, bad.name)
			}
			got, err := p.read(t, data)
			if got != "" || !errors.Is(err, p.refused) || err.Error() != p.refused.Error() {
				t.Errorf("%s, %s: decoded %q, %v; want no identity and %v", p.name, bad.name, got, err, p.refused)
				continue
			}
			socketUTF8QuotesNothing(t, p.name+", "+bad.name, err, recorded, bad.bytes)
		}
	}
	// The envelope decoder refuses a malformed hello too, before it can call
	// the frame a hello.
	hello := socketUTF8Positions()[len(socketUTF8Positions())-1]
	for _, bad := range socketUTF8Malformed {
		env, err := decodeSocketEnvelope(hello.mutate(t, bad.bytes))
		if !zeroSocketEnvelope(env) || !errors.Is(err, errSocketEnvelopeMalformed) {
			t.Errorf("hello via envelope, %s: %+v, %v", bad.name, env, err)
		}
	}
}

func socketUTF8QuotesNothing(t *testing.T, name string, err error, recorded, bad string) {
	t.Helper()
	msg := err.Error()
	for _, leak := range []string{recorded, bad, socketUTF8Mark, "�"} {
		if strings.Contains(msg, leak) {
			t.Errorf("%s: error %q quotes received bytes", name, msg)
		}
	}
	if len(msg) > 80 {
		t.Errorf("%s: error is %d bytes long", name, len(msg))
	}
}

// A real U+FFFD in an identity is a valid character and decodes as itself.
// The same frame with a malformed byte instead is refused, so the two stay
// distinct. A lenient reader that skips the UTF-8 check reads both as the same
// identity, which is the collision the check prevents.
func TestSocketUTF8ReplacementCharacterStaysDistinct(t *testing.T) {
	for _, p := range socketUTF8Positions() {
		want := p.recorded(t) + "�"
		valid := p.mutate(t, "�")
		got, err := p.read(t, valid)
		if err != nil || got != want {
			t.Errorf("%s: literal U+FFFD decoded %q, %v; want %q", p.name, got, err, want)
		}
		malformed := p.mutate(t, "\xff")
		if got, err := p.read(t, malformed); err == nil {
			t.Errorf("%s: malformed byte decoded as %q, indistinguishable from U+FFFD", p.name, got)
		}
		if lenient, strict := socketUTF8Lenient(t, p, malformed), socketUTF8Lenient(t, p, valid); lenient != strict {
			t.Errorf("%s: lenient reader saw %q and %q; the mutation no longer shows the collision", p.name, lenient, strict)
		}
	}
}

// socketUTF8Lenient reads the identity at p the way a decoder without the
// UTF-8 check would: json.Unmarshal replaces malformed bytes silently.
func socketUTF8Lenient(t *testing.T, p socketUTF8Position, data []byte) string {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	fields, key := p.field(body)
	return fields[key].(string)
}
