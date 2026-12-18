package slack

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// socketOpenResponse is the complete apps.connections.open HTTP observation.
// A transport error makes status and body unusable. No transport or credential
// access belongs to this boundary.
type socketOpenResponse struct {
	// fmt does not call Format on an enclosing struct's unexported fields.
	// Keep received data behind a pointer so that fallback traversal prints
	// only its address, never the body or the transport error.
	*socketOpenObservation
}

type socketOpenObservation struct {
	status int
	body   []byte
	err    error
}

func (socketOpenResponse) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "slack socket open response (redacted)")
}

// socketOpenHandle holds only the opaque URL returned by apps.connections.open.
// It proves no workspace or app identity, and makes no URL-policy decision:
// the committed fixture deliberately replaces the URL with a non-URL string.
// Only an eventual transport may consume url; diagnostic formatting redacts it.
type socketOpenHandle struct {
	// The indirection also redacts fallback formatting through unexported
	// fields, where fmt cannot invoke this type's Format method.
	url *string
}

func (socketOpenHandle) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "slack socket open handle (redacted)")
}

var errSocketOpenRejected = errors.New("slack: socket open response rejected")

// decodeSocketOpen accepts exactly HTTP 200 and one UTF-8 JSON object with
// literal ok=true, no error field, and a nonempty string url. Repeated fields
// and case aliases of recognized fields are refused, as is trailing JSON.
// Invalid UTF-8 and unpaired UTF-16 surrogate escapes anywhere in the body are
// refused too: encoding/json would turn them into U+FFFD, and the handle must
// hold the observed text, not a normalized replacement of malformed evidence.
// Every failure returns no handle and fixed diagnostics. Only standard context
// causes survive a transport failure; arbitrary error text is never retained.
// This helper opens no connection and authenticates no identity.
func decodeSocketOpen(resp socketOpenResponse) (socketOpenHandle, error) {
	if resp.socketOpenObservation == nil {
		return socketOpenHandle{}, errSocketOpenRejected
	}
	if resp.err != nil {
		causes := []error{errSocketOpenRejected}
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(resp.err, cause) {
				causes = append(causes, cause)
			}
		}
		return socketOpenHandle{}, errors.Join(causes...)
	}
	if resp.status != http.StatusOK || !interactionFieldsEncoding(resp.body) {
		return socketOpenHandle{}, errSocketOpenRejected
	}
	fields, ok := decodeAuthTestObject(resp.body)
	if !ok {
		return socketOpenHandle{}, errSocketOpenRejected
	}
	for _, key := range []string{"ok", "url", "error"} {
		if socketHelloAliased(fields, key) {
			return socketOpenHandle{}, errSocketOpenRejected
		}
	}
	if success, isBool := wireBool(fields["ok"]); !isBool || !success {
		return socketOpenHandle{}, errSocketOpenRejected
	}
	if _, present := fields["error"]; present {
		return socketOpenHandle{}, errSocketOpenRejected
	}
	url, isString := wireString(fields["url"])
	if !isString || url == "" {
		return socketOpenHandle{}, errSocketOpenRejected
	}
	return socketOpenHandle{url: &url}, nil
}
