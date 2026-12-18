package slack

import (
	"encoding/json"
	"errors"
	"strings"
)

// socketHelloFacts is what one Socket Mode hello says about the connection it
// opens. AppID is an observation only: nothing here compares it with the
// configured app or decides anything from it.
type socketHelloFacts struct {
	AppID string
}

// Hello decode failures form a closed set. Like the envelope errors, they never
// wrap a decoder error or quote a received value, so no app ID, token or debug
// value can reach a log.
var (
	errSocketHelloMalformed = errors.New("slack: socket hello is malformed")
	errSocketHelloIdentity  = errors.New("slack: socket hello lacks the application identity")
	errSocketHelloNotHello  = errors.New("slack: socket frame is not a hello")
)

// The one supported shape is the one every committed hello recording has:
// the application ID is a string at connection_info.app_id.
const (
	socketHelloConnectionKey = "connection_info"
	socketHelloAppIDKey      = "app_id"
)

// decodeSocketHello reads the application identity from the bytes of one
// received Socket Mode hello frame. It is pure: it sends no ACK, calls no
// callback and opens no connection, and a hello has no ACK ID, event or
// payload to return. Every failure returns the zero facts.
//
// Keys match exactly. A repeated key, or a key that differs from
// connection_info or app_id only in case, is malformed, so no shadowed or
// case-folded field can supply the identity. A missing, empty or JSON null
// app_id, or a missing connection_info, lacks the identity. A well-formed
// frame of another type is not a hello. debug_info and the other fields are
// never read. A frame that is not valid UTF-8 is malformed, so no malformed
// byte can be replaced and read as a different application identity.
func decodeSocketHello(data []byte) (socketHelloFacts, error) {
	if !socketText(data) {
		return socketHelloFacts{}, errSocketHelloMalformed
	}
	body, ok := socketObject(data)
	if !ok {
		return socketHelloFacts{}, errSocketHelloMalformed
	}
	kind, present, ok := socketString(body, "type")
	if !ok || !present {
		return socketHelloFacts{}, errSocketHelloMalformed
	}
	if kind != "hello" {
		return socketHelloFacts{}, errSocketHelloNotHello
	}
	if socketHelloAliased(body, socketHelloConnectionKey) {
		return socketHelloFacts{}, errSocketHelloMalformed
	}
	raw, present := body[socketHelloConnectionKey]
	if !present {
		return socketHelloFacts{}, errSocketHelloIdentity
	}
	if string(raw) == "null" {
		return socketHelloFacts{}, errSocketHelloIdentity
	}
	info, ok := socketObject(raw)
	if !ok {
		return socketHelloFacts{}, errSocketHelloMalformed
	}
	if socketHelloAliased(info, socketHelloAppIDKey) {
		return socketHelloFacts{}, errSocketHelloMalformed
	}
	raw, present = info[socketHelloAppIDKey]
	if !present || string(raw) == "null" {
		return socketHelloFacts{}, errSocketHelloIdentity
	}
	appID, _, ok := socketString(info, socketHelloAppIDKey)
	if !ok {
		return socketHelloFacts{}, errSocketHelloMalformed
	}
	if appID == "" {
		return socketHelloFacts{}, errSocketHelloIdentity
	}
	return socketHelloFacts{AppID: appID}, nil
}

// socketHelloAliased reports whether fields holds a key that differs from key
// only in case. A decoder that folds case would read such a key as key.
func socketHelloAliased(fields map[string]json.RawMessage, key string) bool {
	for name := range fields {
		if name != key && strings.EqualFold(name, key) {
			return true
		}
	}
	return false
}
