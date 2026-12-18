package slack

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"unicode/utf8"
)

// socketOpenWithURL is an in-memory mutation of a committed capture: it swaps
// the captured url string for raw JSON string text. It is not Slack evidence.
func socketOpenWithURL(t *testing.T, base socketOpenResponse, rawString string) socketOpenResponse {
	t.Helper()
	const captured = `"REDACTED-SOCKET-URL"`
	if bytes.Count(base.body, []byte(captured)) != 1 {
		t.Fatal("capture does not hold exactly one scrubbed url")
	}
	observation := *base.socketOpenObservation
	observation.body = bytes.Replace(base.body, []byte(captured), []byte(rawString), 1)
	return socketOpenResponse{&observation}
}

// socketOpenNormalizedSuccess is the negative control: it reports whether the
// body passes every gate the decoder had before escapes were checked (valid
// UTF-8, one distinct-key object, literal ok=true, no error, nonempty string
// url). A case it accepts was accepted, after U+FFFD normalization, before.
func socketOpenNormalizedSuccess(body []byte) bool {
	if !utf8.Valid(body) {
		return false
	}
	fields, ok := decodeAuthTestObject(body)
	if !ok {
		return false
	}
	for _, key := range []string{"ok", "url", "error"} {
		if socketHelloAliased(fields, key) {
			return false
		}
	}
	success, isBool := wireBool(fields["ok"])
	_, hasError := fields["error"]
	url, isString := wireString(fields["url"])
	return isBool && success && !hasError && isString && url != ""
}

// Every malformed case is synthetic, derived from a committed capture, and was
// accepted before: encoding/json silently replaced the escape with U+FFFD.
func TestSocketOpenRejectsMalformedUnicodeEscapes(t *testing.T) {
	base := loadSocketOpenCapture(t, socketOpenCaptures[0])
	cases := []struct {
		name string
		resp socketOpenResponse
	}{
		{"url ends in a high surrogate", socketOpenWithURL(t, base, `"secret-handle\ud800"`)},
		{"url holds a lone high surrogate", socketOpenWithURL(t, base, `"secret-\ud800handle"`)},
		{"url holds an upper-case lone high surrogate", socketOpenWithURL(t, base, `"secret-\uD83Dhandle"`)},
		{"url holds a lone low surrogate", socketOpenWithURL(t, base, `"secret-\udc00handle"`)},
		{"url starts with a low surrogate", socketOpenWithURL(t, base, `"\udfffsecret-handle"`)},
		{"url holds a reversed pair", socketOpenWithURL(t, base, `"secret-\ude00\ud83dhandle"`)},
		{"url high surrogate before a non-surrogate escape", socketOpenWithURL(t, base, `"secret-\ud800Ahandle"`)},
		{"url high surrogate before another high", socketOpenWithURL(t, base, `"secret-\ud800\udbffhandle"`)},
		{"url high surrogate before an escaped backslash", socketOpenWithURL(t, base, `"secret-handle\ud800\\udc00"`)},
		{"url high surrogate before a literal low-surrogate spelling", socketOpenWithURL(t, base, `"secret-handle\ud800udc00"`)},
		{"recognized key with a trailing high surrogate", socketOpenRepeat(t, base, `"url\ud800"`, `"secret-handle"`)},
		{"recognized key with a leading low surrogate", socketOpenRepeat(t, base, `"\udc00ok"`, `true`)},
		{"error key spelled with a lone surrogate", socketOpenRepeat(t, base, `"error\udfff"`, `"secret-api-error"`)},
		{"ignored value with a lone surrogate", socketOpenRepeat(t, base, `"ignored"`, `"secret-handle\ud800"`)},
		{"nested ignored value with a lone surrogate", socketOpenRepeat(t, base, `"response_metadata"`, `{"warnings":["\udc00"]}`)},
	}
	for _, c := range cases {
		t.Run("synthetic: "+c.name, func(t *testing.T) {
			if bytes.Equal(c.resp.body, base.body) {
				t.Fatal("mutation left the capture unchanged")
			}
			if !socketOpenNormalizedSuccess(c.resp.body) {
				t.Fatal("negative control: case was already refused before escapes were checked")
			}
			requireSocketOpenRejected(t, c.resp)
		})
	}
}

func socketOpenRepeat(t *testing.T, base socketOpenResponse, key, value string) socketOpenResponse {
	t.Helper()
	observation := *base.socketOpenObservation
	observation.body = repeatAuthField(t, base.body, key, value)
	return socketOpenResponse{&observation}
}

// Compatibility check, not a negative control: valid Unicode must keep the
// exact handle both before and after the escape check.
func TestSocketOpenKeepsValidUnicodeExactly(t *testing.T) {
	for _, name := range socketOpenCaptures {
		resp := loadSocketOpenCapture(t, name)
		handle, err := decodeSocketOpen(resp)
		if err != nil || handle.url == nil || *handle.url != "REDACTED-SOCKET-URL" {
			t.Fatalf("%s: unchanged capture lost its exact handle: %v", name, err)
		}
	}
	base := loadSocketOpenCapture(t, socketOpenCaptures[0])
	cases := []struct{ name, raw, want string }{
		{"escaped surrogate pair", `"REDACTED-SOCKET-URL\ud83d\ude00"`, "REDACTED-SOCKET-URL\U0001F600"},
		{"upper-case escaped surrogate pair", `"REDACTED-SOCKET-URL\uD83D\uDE00"`, "REDACTED-SOCKET-URL\U0001F600"},
		{"literal supplementary rune", "\"REDACTED-SOCKET-URL\U0001F600\"", "REDACTED-SOCKET-URL\U0001F600"},
		{"literal replacement character", "\"REDACTED-SOCKET-URL\uFFFD\"", "REDACTED-SOCKET-URL\uFFFD"},
		{"escaped replacement character", `"REDACTED-SOCKET-URL\ufffd"`, "REDACTED-SOCKET-URL\uFFFD"},
		{"escaped backslash before surrogate text", `"REDACTED-SOCKET-URL\\ud800"`, `REDACTED-SOCKET-URL\ud800`},
		{"non-ASCII escapes outside surrogates", `"REDACTED-SOCKET-URL\u00e9\ud7ff\ue000"`, "REDACTED-SOCKET-URL\u00e9\ud7ff\ue000"},
	}
	for _, c := range cases {
		t.Run("synthetic: "+c.name, func(t *testing.T) {
			handle, err := decodeSocketOpen(socketOpenWithURL(t, base, c.raw))
			if err != nil || handle.url == nil || *handle.url != c.want {
				t.Fatalf("valid Unicode handle not kept exactly: %v", err)
			}
		})
	}
}

// Compatibility check: a transport failure still keeps only its standard
// context causes when the body would also be refused for its escapes.
func TestSocketOpenMalformedEscapeKeepsContextCauses(t *testing.T) {
	base := loadSocketOpenCapture(t, socketOpenCaptures[0])
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		resp := socketOpenWithURL(t, base, `"secret-handle\ud800"`)
		resp.err = errors.Join(errors.New("secret-transport"), cause)
		if err := requireSocketOpenRejected(t, resp); !errors.Is(err, cause) {
			t.Errorf("lost the standard context cause %v", cause)
		}
	}
}
